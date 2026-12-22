/**
 * Diff view problem reporting: a rejected DiffDocuments shows the extracted
 * message in an error callout and marks the Diff source of the left tab; a
 * later success for the pair, a pair change and unmounting the view each
 * clear the mark. The right tab is never marked.
 *
 * Run: cd frontend && npx vitest run src/components/DiffView.issues.test.tsx
 */
import { render, screen, waitFor } from '@testing-library/react';
import { describe, test, expect, vi, beforeEach } from 'vitest';
import { DiffView } from './DiffView';
import { SourceIssueMarker } from './SourceIssueMarker';
import { resetDocumentIssuesStore, setIssues } from '../lib/documentIssues';

const mockDiffDocuments = vi.fn();
vi.mock('../../bindings/unidoc-pdf-debugger/internal/pdfservice/pdfservice.js', () => ({
  DiffDocuments: (...a: unknown[]) => mockDiffDocuments(...a),
}));

const envelope = (message: string) => new Error(JSON.stringify({ message, cause: null, kind: 'RuntimeError' }));

const identicalResult = {
  summary: {
    added: 0,
    removed: 0,
    changed: 0,
    pageCountLeft: 1,
    pageCountRight: 1,
    versionChanged: false,
    encryptionChanged: false,
    infoChanged: false,
    xmpChanged: false,
  },
  root: { path: '/Root', status: 'unchanged', kind: 'dict', leftSummary: '', rightSummary: '', children: [] },
};

function markers() {
  return (
    <>
      <span data-testid="left-marker"><SourceIssueMarker tabId="left" source="diff" /></span>
      <span data-testid="right-marker"><SourceIssueMarker tabId="right" source="diff" /></span>
    </>
  );
}

beforeEach(() => {
  vi.clearAllMocks();
  mockDiffDocuments.mockReset();
  resetDocumentIssuesStore();
});

describe('diff fetch failure', () => {
  test('shows the extracted message in an error callout and marks the left tab', async () => {
    mockDiffDocuments.mockRejectedValueOnce(envelope('right document is gone'));
    render(
      <>
        <DiffView leftTabId="left" rightTabId="right" active onClose={() => {}} />
        {markers()}
      </>,
    );

    const callout = await screen.findByTestId('diff-error');
    expect(callout.textContent).toContain('right document is gone');
    expect(callout.textContent).not.toContain('"message"');
    expect(callout.className).toContain('text-error');
    expect(callout.className).toContain('border-error/60');

    await waitFor(() => expect(screen.getByTestId('left-marker').querySelector('[data-testid="tab-issue-diff"]')).not.toBeNull());
    const marker = screen.getByTestId('left-marker').querySelector('[data-testid="tab-issue-diff"]')!;
    expect(marker.getAttribute('data-tone')).toBe('error');
    expect(marker.getAttribute('title')).toContain('right document is gone');
    expect(screen.getByTestId('right-marker').querySelector('[data-testid="tab-issue-diff"]')).toBeNull();
  });

  test('a success for the pair clears an earlier report', async () => {
    setIssues('left', 'diff', [{ severity: 'error', message: 'old failure' }]);
    mockDiffDocuments.mockResolvedValueOnce(identicalResult);
    render(
      <>
        <DiffView leftTabId="left" rightTabId="right" active onClose={() => {}} />
        {markers()}
      </>,
    );
    await waitFor(() => expect(mockDiffDocuments).toHaveBeenCalled());
    await waitFor(() => expect(screen.queryByTestId('tab-issue-diff')).toBeNull());
  });

  test('a pair change clears the mark', async () => {
    mockDiffDocuments.mockRejectedValueOnce(new Error('boom')).mockReturnValue(new Promise(() => {}));
    const { rerender } = render(
      <>
        <DiffView leftTabId="left" rightTabId="right" active onClose={() => {}} />
        {markers()}
      </>,
    );
    await screen.findByTestId('tab-issue-diff');

    rerender(
      <>
        <DiffView leftTabId="left" rightTabId="other" active onClose={() => {}} />
        {markers()}
      </>,
    );
    await waitFor(() => expect(screen.queryByTestId('tab-issue-diff')).toBeNull());
  });

  test('unmounting the view clears the mark', async () => {
    mockDiffDocuments.mockRejectedValueOnce(new Error('boom'));
    const { rerender } = render(
      <>
        <DiffView leftTabId="left" rightTabId="right" active onClose={() => {}} />
        {markers()}
      </>,
    );
    await screen.findByTestId('tab-issue-diff');

    rerender(<>{markers()}</>);
    await waitFor(() => expect(screen.queryByTestId('tab-issue-diff')).toBeNull());
  });
});
