/**
 * Plain Text problem reporting: a rejected GetPlainText shows the extracted
 * message in an error callout and marks the Plain Text source; a retry that
 * succeeds or is cancelled clears the mark. A cancel, a file-changed refusal
 * and a file-busy refusal mark nothing, clear an earlier mark, and keep their
 * in-place messages.
 *
 * Run: cd frontend && npx vitest run src/components/PlainTextView.issues.test.tsx
 */
import { render, screen, waitFor, fireEvent } from '@testing-library/react';
import { describe, test, expect, vi, beforeEach } from 'vitest';
import type { ReactNode } from 'react';
import { PlainTextView } from './PlainTextView';
import { SourceIssueMarker } from './SourceIssueMarker';
import { AppProvider } from '../hooks/useDocumentState';
import { resetDiskStatusStore } from '../lib/diskStatusStore';
import { resetDocumentIssuesStore } from '../lib/documentIssues';
import { FILE_BUSY_MESSAGE, FILE_CHANGED_MESSAGE } from '../lib/fileChange';

function ProviderWrapper({ children }: { children: ReactNode }) {
  return <AppProvider>{children}</AppProvider>;
}

const mockGetPlainText = vi.fn();
const mockGetPlainTextSize = vi.fn();
const mockGetDiskStatus = vi.fn();

vi.mock('../../bindings/unidoc-pdf-debugger/internal/pdfservice/pdfservice.js', () => ({
  GetPlainText: (...args: unknown[]) => mockGetPlainText(...args),
  GetPlainTextSize: (...args: unknown[]) => mockGetPlainTextSize(...args),
  GetDiskStatus: (...args: unknown[]) => mockGetDiskStatus(...args),
}));

function envelope(message: string) {
  return new Error(JSON.stringify({ message, cause: {}, kind: 'RuntimeError' }));
}

function cancelError() {
  const e = new Error('call cancelled');
  e.name = 'CancelError';
  return e;
}

function renderView(tabId = 'tab-p') {
  return render(
    <>
      <PlainTextView tabId={tabId} active={true} />
      <SourceIssueMarker tabId={tabId} source="plaintext" />
    </>,
    { wrapper: ProviderWrapper },
  );
}

beforeEach(() => {
  vi.clearAllMocks();
  mockGetPlainText.mockReset();
  resetDiskStatusStore();
  resetDocumentIssuesStore();
  mockGetPlainTextSize.mockResolvedValue(17);
  mockGetDiskStatus.mockResolvedValue({ state: 'current', loadedModTime: 0, diskModTime: 0, diskSize: 0 });
});

describe('plain text fetch failure', () => {
  test('shows the extracted message in an error callout and marks the tab', async () => {
    mockGetPlainText.mockRejectedValueOnce(envelope('content stream could not be decoded'));
    renderView();

    const callout = await screen.findByTestId('plain-text-error');
    expect(callout.textContent).toContain('content stream could not be decoded');
    expect(callout.textContent).not.toContain('"message"');
    expect(callout.className).toContain('text-error');
    expect(callout.className).toContain('border-error/60');

    const marker = await screen.findByTestId('tab-issue-plaintext');
    expect(marker.getAttribute('data-tone')).toBe('error');
    expect(marker.getAttribute('title')).toContain('content stream could not be decoded');
  });

  test('a retry that succeeds clears the mark', async () => {
    mockGetPlainText.mockRejectedValueOnce(envelope('read failed'));
    renderView();
    await screen.findByTestId('tab-issue-plaintext');

    mockGetPlainText.mockResolvedValueOnce({ tabId: 'tab-p', content: 'hello', totalBytes: 5 });
    fireEvent.click(screen.getByTestId('plain-text-load-cta'));

    await waitFor(() => expect(screen.queryByTestId('tab-issue-plaintext')).toBeNull());
    expect(screen.queryByTestId('plain-text-error')).toBeNull();
  });

  test('a retry that is cancelled clears the mark', async () => {
    mockGetPlainText.mockRejectedValueOnce(envelope('read failed'));
    renderView();
    await screen.findByTestId('tab-issue-plaintext');

    mockGetPlainText.mockRejectedValueOnce(cancelError());
    fireEvent.click(screen.getByTestId('plain-text-load-cta'));

    await screen.findByText('Plain text load cancelled.');
    await waitFor(() => expect(screen.queryByTestId('tab-issue-plaintext')).toBeNull());
  });
});

describe('refusals that are not plain text problems', () => {
  test('a cancelled load marks nothing', async () => {
    mockGetPlainText.mockRejectedValueOnce(cancelError());
    renderView();
    await screen.findByText('Plain text load cancelled.');
    expect(screen.queryByTestId('tab-issue-plaintext')).toBeNull();
  });

  test('a file-changed refusal keeps the reload hint and marks nothing', async () => {
    mockGetPlainText.mockRejectedValueOnce(envelope('file changed on disk since it was opened'));
    renderView();
    expect(await screen.findByText(FILE_CHANGED_MESSAGE)).toBeInTheDocument();
    await waitFor(() => expect(mockGetDiskStatus).toHaveBeenCalled());
    expect(screen.queryByTestId('tab-issue-plaintext')).toBeNull();
  });

  test('a file-busy refusal keeps the busy hint and marks nothing', async () => {
    mockGetPlainText.mockRejectedValueOnce(envelope('file is busy: another process has it open'));
    renderView();
    expect(await screen.findByText(FILE_BUSY_MESSAGE)).toBeInTheDocument();
    expect(screen.queryByTestId('tab-issue-plaintext')).toBeNull();
  });

  test('a file-changed refusal after a failed load clears the earlier mark', async () => {
    mockGetPlainText.mockRejectedValueOnce(envelope('read failed'));
    renderView();
    await screen.findByTestId('tab-issue-plaintext');

    mockGetPlainText.mockRejectedValueOnce(envelope('file changed on disk since it was opened'));
    fireEvent.click(screen.getByTestId('plain-text-load-cta'));

    expect(await screen.findByText(FILE_CHANGED_MESSAGE)).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByTestId('tab-issue-plaintext')).toBeNull());
  });

  test('a file-busy refusal after a failed load clears the earlier mark', async () => {
    mockGetPlainText.mockRejectedValueOnce(envelope('read failed'));
    renderView();
    await screen.findByTestId('tab-issue-plaintext');

    mockGetPlainText.mockRejectedValueOnce(envelope('file is busy: another process has it open'));
    fireEvent.click(screen.getByTestId('plain-text-load-cta'));

    expect(await screen.findByText(FILE_BUSY_MESSAGE)).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByTestId('tab-issue-plaintext')).toBeNull());
  });
});
