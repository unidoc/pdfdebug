/**
 * Metadata view problem reporting: the metadata fetch and the encryption
 * summary fetch each report their own part and the view marks the Metadata
 * source with the union. A rejected metadata fetch and a rejected encryption
 * fetch show error callouts and mark the tab as an error; a metadata warning
 * is shown as a warning callout and an encryption summary warning marks the
 * tab as a warning. A later successful fetch replaces its own part.
 *
 * Run: cd frontend && npx vitest run src/components/DocumentMetadataView.issues.test.tsx
 */
import { render, screen, waitFor } from '@testing-library/react';
import { describe, test, expect, vi, beforeEach } from 'vitest';
import { DocumentMetadataView } from './DocumentMetadataView';
import { SourceIssueMarker } from './SourceIssueMarker';
import { resetDocumentIssuesStore } from '../lib/documentIssues';

const mockGetDocumentMetadata = vi.fn();
const mockGetEncryptionSummary = vi.fn();
vi.mock('../../bindings/unidoc-pdf-debugger/internal/pdfservice/pdfservice.js', () => ({
  GetDocumentMetadata: (...a: unknown[]) => mockGetDocumentMetadata(...a),
  GetEncryptionSummary: (...a: unknown[]) => mockGetEncryptionSummary(...a),
}));

const envelope = (message: string) => new Error(JSON.stringify({ message, cause: null, kind: 'RuntimeError' }));

const cleanMetadata = { info: { Title: 'Clean' }, xmp: '', warning: '' };

function renderView(tabId = 'tab-m', active = true) {
  return render(
    <>
      <DocumentMetadataView tabId={tabId} active={active} />
      <SourceIssueMarker tabId={tabId} source="metadata" />
    </>,
  );
}

beforeEach(() => {
  vi.clearAllMocks();
  mockGetDocumentMetadata.mockReset();
  mockGetEncryptionSummary.mockReset();
  resetDocumentIssuesStore();
  mockGetEncryptionSummary.mockResolvedValue({ encrypted: false });
  mockGetDocumentMetadata.mockResolvedValue(cleanMetadata);
});

describe('metadata fetch failure', () => {
  test('shows the extracted message in an error callout and marks the tab', async () => {
    mockGetDocumentMetadata.mockRejectedValueOnce(envelope('info dictionary is not a dictionary'));
    renderView();

    const callout = await screen.findByTestId('metadata-error');
    expect(callout.textContent).toContain('info dictionary is not a dictionary');
    expect(callout.textContent).not.toContain('"message"');
    expect(callout.className).toContain('text-error');
    expect(callout.className).toContain('border-error/60');

    const marker = await screen.findByTestId('tab-issue-metadata');
    expect(marker.getAttribute('data-tone')).toBe('error');
    expect(marker.getAttribute('title')).toContain('info dictionary is not a dictionary');
  });

  test('a later successful fetch for the same tab id clears the callout and the marker', async () => {
    mockGetDocumentMetadata.mockRejectedValueOnce(envelope('info dictionary is not a dictionary'));
    const view = (tabId: string) => (
      <>
        <DocumentMetadataView tabId={tabId} active />
        <SourceIssueMarker tabId="tab-m" source="metadata" />
      </>
    );
    const { rerender } = render(view('tab-m'));
    await screen.findByTestId('metadata-error');
    expect(screen.getByTestId('tab-issue-metadata').getAttribute('data-tone')).toBe('error');

    rerender(view('tab-other'));
    await waitFor(() => expect(mockGetDocumentMetadata).toHaveBeenCalledWith('tab-other'));
    rerender(view('tab-m'));

    await screen.findByText('Clean');
    expect(mockGetDocumentMetadata).toHaveBeenCalledTimes(3);
    expect(screen.queryByTestId('metadata-error')).toBeNull();
    await waitFor(() => expect(screen.queryByTestId('tab-issue-metadata')).toBeNull());
  });

  test('a later fetch that succeeds with a warning replaces the error with the warning', async () => {
    mockGetDocumentMetadata.mockRejectedValueOnce(new Error('transient'));
    const view = (tabId: string) => (
      <>
        <DocumentMetadataView tabId={tabId} active />
        <SourceIssueMarker tabId="tab-m" source="metadata" />
      </>
    );
    const { rerender } = render(view('tab-m'));
    await screen.findByTestId('metadata-error');

    mockGetDocumentMetadata.mockImplementation((tabId: string) =>
      Promise.resolve(tabId === 'tab-m' ? { info: { Title: 'T' }, xmp: '', warning: 'XMP stream could not be decoded' } : cleanMetadata),
    );
    rerender(view('tab-other'));
    await screen.findByText('Clean');
    rerender(view('tab-m'));

    await screen.findByTestId('metadata-warning');
    expect(screen.queryByTestId('metadata-error')).toBeNull();
    await waitFor(() => expect(screen.getByTestId('tab-issue-metadata').getAttribute('data-tone')).toBe('warning'));
    expect(screen.getByTestId('tab-issue-metadata').getAttribute('title')).toBe('XMP stream could not be decoded');
  });

  test('a clean metadata and encryption result marks nothing', async () => {
    renderView();
    await screen.findByText('Clean');
    await waitFor(() => expect(mockGetEncryptionSummary).toHaveBeenCalled());
    expect(screen.queryByTestId('tab-issue-metadata')).toBeNull();
  });
});

describe('encryption fetch failure', () => {
  test('shows an error callout and marks the tab with the encryption message', async () => {
    mockGetEncryptionSummary.mockReset().mockRejectedValueOnce(envelope('bad /Encrypt reference'));
    renderView();

    const callout = await screen.findByTestId('metadata-encryption-error');
    expect(callout.textContent).toContain('bad /Encrypt reference');
    expect(callout.className).toContain('text-error');
    expect(callout.className).toContain('border-error/60');

    const marker = await screen.findByTestId('tab-issue-metadata');
    expect(marker.getAttribute('data-tone')).toBe('error');
    expect(marker.getAttribute('title')).toContain('Could not read the encryption dictionary: bad /Encrypt reference');
  });

  test('a retry on the next activation that succeeds clears the encryption part', async () => {
    mockGetEncryptionSummary.mockReset().mockRejectedValueOnce(new Error('transient')).mockResolvedValue({ encrypted: false });
    const { rerender } = renderView();
    await screen.findByTestId('tab-issue-metadata');

    rerender(
      <>
        <DocumentMetadataView tabId="tab-m" active={false} />
        <SourceIssueMarker tabId="tab-m" source="metadata" />
      </>,
    );
    rerender(
      <>
        <DocumentMetadataView tabId="tab-m" active />
        <SourceIssueMarker tabId="tab-m" source="metadata" />
      </>,
    );

    await waitFor(() => expect(mockGetEncryptionSummary).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(screen.queryByTestId('tab-issue-metadata')).toBeNull());
  });
});

describe('metadata warnings', () => {
  test('a metadata warning is a warning callout and a warning marker', async () => {
    mockGetDocumentMetadata.mockResolvedValueOnce({ info: { Title: 'T' }, xmp: '', warning: 'XMP stream could not be decoded' });
    renderView();

    const callout = await screen.findByTestId('metadata-warning');
    expect(callout.textContent).toContain('XMP stream could not be decoded');
    expect(callout.className).toContain('text-warning');
    expect(callout.className).not.toContain('text-error');

    const marker = await screen.findByTestId('tab-issue-metadata');
    expect(marker.getAttribute('data-tone')).toBe('warning');
    expect(marker.getAttribute('title')).toContain('XMP stream could not be decoded');
  });

  test('an encryption summary warning marks the tab as a warning', async () => {
    mockGetEncryptionSummary.mockReset().mockResolvedValue({ encrypted: true, filter: 'Standard', warning: '/O entry is too short' });
    renderView();

    const marker = await screen.findByTestId('tab-issue-metadata');
    expect(marker.getAttribute('data-tone')).toBe('warning');
    expect(marker.getAttribute('title')).toContain('/O entry is too short');
  });

  test('both warnings are reported together', async () => {
    mockGetDocumentMetadata.mockResolvedValueOnce({ info: { Title: 'T' }, xmp: '', warning: 'XMP stream could not be decoded' });
    mockGetEncryptionSummary.mockReset().mockResolvedValue({ encrypted: true, filter: 'Standard', warning: '/O entry is too short' });
    renderView();

    await waitFor(() => {
      const title = screen.getByTestId('tab-issue-metadata').getAttribute('title') ?? '';
      expect(title).toContain('XMP stream could not be decoded');
      expect(title).toContain('/O entry is too short');
    });
  });

  test('an encryption error outranks a metadata warning', async () => {
    mockGetDocumentMetadata.mockResolvedValueOnce({ info: { Title: 'T' }, xmp: '', warning: 'XMP stream could not be decoded' });
    mockGetEncryptionSummary.mockReset().mockRejectedValue(new Error('bad /Encrypt'));
    renderView();

    await waitFor(() => expect(screen.getByTestId('tab-issue-metadata').getAttribute('data-tone')).toBe('error'));
  });
});

describe('switching documents', () => {
  test('returning to a tab keeps its encryption warning after the other tab ran its encryption fetch', async () => {
    mockGetEncryptionSummary.mockImplementation((tabId: string) =>
      Promise.resolve(tabId === 'tab-a' ? { encrypted: true, warning: 'crypt filter is unknown' } : { encrypted: false }),
    );
    const view = (tabId: string, active: boolean) => (
      <>
        <DocumentMetadataView tabId={tabId} active={active} />
        <SourceIssueMarker tabId="tab-a" source="metadata" />
      </>
    );
    const { rerender } = render(view('tab-a', true));
    await waitFor(() => expect(screen.getByTestId('tab-issue-metadata').getAttribute('title')).toBe('crypt filter is unknown'));

    rerender(view('tab-b', true));
    await waitFor(() => expect(mockGetEncryptionSummary).toHaveBeenCalledWith('tab-b'));
    rerender(view('tab-b', false));
    rerender(view('tab-a', false));
    await waitFor(() => expect(mockGetDocumentMetadata).toHaveBeenCalledTimes(3));
    await screen.findByText('Clean');

    expect(screen.getByTestId('tab-issue-metadata').getAttribute('title')).toBe('crypt filter is unknown');
  });
});
