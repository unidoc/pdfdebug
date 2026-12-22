/**
 * Embedded view problem reporting: a rejected GetEmbeddedFiles shows the
 * extracted message in an error callout and marks the Embedded source; a list
 * with entries that carry a warning shows a warning summary at the top, marks
 * the source as a warning, flags each such row without selecting it and shows
 * the entry warning once selected, also when the entry has an embedded-file
 * ref. A preview fetch failure lands in the preview slot, not the save slot.
 *
 * Run: cd frontend && npx vitest run src/components/EmbeddedDataView.issues.test.tsx
 */
import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import { describe, test, expect, vi, beforeEach } from 'vitest';
import { EmbeddedDataView } from './EmbeddedDataView';
import { SourceIssueMarker } from './SourceIssueMarker';
import { resetDocumentIssuesStore, setIssues } from '../lib/documentIssues';

const mockGetEmbeddedFiles = vi.fn();
const mockGetEmbeddedFileBytes = vi.fn();
const mockSaveEmbeddedFileToFile = vi.fn();
vi.mock('../../bindings/unidoc-pdf-debugger/internal/pdfservice/pdfservice.js', () => ({
  GetEmbeddedFiles: (...a: unknown[]) => mockGetEmbeddedFiles(...a),
  GetEmbeddedFileBytes: (...a: unknown[]) => mockGetEmbeddedFileBytes(...a),
  SaveEmbeddedFileToFile: (...a: unknown[]) => mockSaveEmbeddedFileToFile(...a),
}));

const envelope = (message: string) => new Error(JSON.stringify({ message, cause: null, kind: 'RuntimeError' }));

const cleanEntry = {
  name: 'factur-x.xml',
  filespecRef: '6 0 R',
  embeddedFileRef: '4 0 R',
  embeddedFileNodeId: 'obj:0:4',
  afRelationship: 'Data',
  subtype: 'text/xml',
  size: 42,
};

const warnedEntry = {
  name: 'broken.bin',
  filespecRef: '12 0 R',
  embeddedFileRef: '10 0 R',
  embeddedFileNodeId: '',
  afRelationship: 'Supplement',
  subtype: 'application/octet-stream',
  size: 0,
  warning: 'embedded-file target is not a stream',
};

function renderView(tabId = 'tab-e') {
  return render(
    <>
      <EmbeddedDataView tabId={tabId} active onNavigate={vi.fn()} />
      <SourceIssueMarker tabId={tabId} source="embedded" />
    </>,
  );
}

beforeEach(() => {
  vi.clearAllMocks();
  mockGetEmbeddedFiles.mockReset();
  mockGetEmbeddedFileBytes.mockReset();
  resetDocumentIssuesStore();
});

describe('embedded fetch failure', () => {
  test('shows the extracted message in an error callout and marks the tab', async () => {
    mockGetEmbeddedFiles.mockRejectedValueOnce(envelope('names tree is broken'));
    renderView();

    const callout = await screen.findByTestId('embedded-error');
    expect(callout.textContent).toContain('names tree is broken');
    expect(callout.textContent).not.toContain('"message"');
    expect(callout.className).toContain('text-error');
    expect(callout.className).toContain('border-error/60');

    const marker = await screen.findByTestId('tab-issue-embedded');
    expect(marker.getAttribute('data-tone')).toBe('error');
    expect(marker.getAttribute('title')).toContain('names tree is broken');
  });

  test('a clean result clears an earlier report', async () => {
    setIssues('tab-e', 'embedded', [{ severity: 'error', message: 'old failure' }]);
    mockGetEmbeddedFiles.mockResolvedValueOnce({ files: [cleanEntry] });
    renderView();

    await screen.findByText('factur-x.xml');
    await waitFor(() => expect(screen.queryByTestId('tab-issue-embedded')).toBeNull());
    expect(screen.queryByTestId('embedded-issues')).toBeNull();
  });
});

describe('entries with a warning', () => {
  test('mark the tab as a warning and show the summary callout', async () => {
    mockGetEmbeddedFiles.mockResolvedValueOnce({ files: [cleanEntry, warnedEntry] });
    renderView();

    const summary = await screen.findByTestId('embedded-issues');
    expect(summary.textContent).toContain('1 embedded file could not be read completely');
    expect(summary.className).toContain('text-warning');

    const marker = await screen.findByTestId('tab-issue-embedded');
    expect(marker.getAttribute('data-tone')).toBe('warning');
    expect(marker.getAttribute('title')).toBe('1 embedded file could not be read completely');
  });

  test('flag the row with the warning as its title before it is selected', async () => {
    mockGetEmbeddedFiles.mockResolvedValueOnce({ files: [cleanEntry, warnedEntry] });
    renderView();

    const flag = await screen.findByTestId('embedded-row-warning-10 0 R');
    expect(flag.getAttribute('title')).toBe('embedded-file target is not a stream');
    expect(screen.queryByTestId('embedded-detail')).toBeNull();
    expect(screen.queryByTestId('embedded-row-warning-4 0 R')).toBeNull();
  });

  test('show the entry warning in the warning tone once selected even though the entry has a ref', async () => {
    mockGetEmbeddedFiles.mockResolvedValueOnce({ files: [cleanEntry, warnedEntry] });
    renderView();

    fireEvent.click(await screen.findByTestId('embedded-row-10 0 R'));
    const warning = await screen.findByTestId('embedded-entry-warning');
    expect(warning.textContent).toContain('embedded-file target is not a stream');
    expect(warning.className).toContain('text-warning');
    expect(warning.className).not.toContain('text-error');
  });

  test('an entry without a warning or a ref keeps the no-stream text', async () => {
    const noStream = { ...cleanEntry, name: 'nostream', filespecRef: '20 0 R', embeddedFileRef: '', embeddedFileNodeId: '' };
    mockGetEmbeddedFiles.mockResolvedValueOnce({ files: [noStream] });
    renderView();

    fireEvent.click(await screen.findByTestId('embedded-row-20 0 R'));
    const warning = await screen.findByTestId('embedded-entry-warning');
    expect(warning.textContent).toContain('This filespec has no embedded-file stream.');
  });

  test('a clean entry shows no entry warning', async () => {
    mockGetEmbeddedFiles.mockResolvedValueOnce({ files: [cleanEntry] });
    mockGetEmbeddedFileBytes.mockResolvedValueOnce(btoa('<x/>'));
    renderView();

    fireEvent.click(await screen.findByTestId('embedded-row-4 0 R'));
    await screen.findByTestId('embedded-text-preview');
    expect(screen.queryByTestId('embedded-entry-warning')).toBeNull();
  });
});

describe('preview fetch failure', () => {
  test('shows the extracted message in the preview slot, not the save slot', async () => {
    mockGetEmbeddedFiles.mockResolvedValueOnce({ files: [cleanEntry] });
    mockGetEmbeddedFileBytes.mockRejectedValueOnce(envelope('stream filter failed'));
    renderView();

    fireEvent.click(await screen.findByTestId('embedded-row-4 0 R'));
    const err = await screen.findByTestId('embedded-preview-error');
    expect(err.textContent).toContain('stream filter failed');
    expect(screen.queryByTestId('embedded-save-error')).toBeNull();
  });
});
