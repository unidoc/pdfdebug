/**
 * XREF view problem reporting: a rejected GetXRefTable shows the extracted
 * message in an error callout and marks the XREF source for the tab the
 * fetch was made for; a successful fetch clears an earlier report.
 *
 * Run: cd frontend && npx vitest run src/components/XRefTableView.issues.test.tsx
 */
import { render, screen, waitFor } from '@testing-library/react';
import { describe, test, expect, vi, beforeEach } from 'vitest';
import { XRefTableView } from './XRefTableView';
import { SourceIssueMarker } from './SourceIssueMarker';
import { resetDocumentIssuesStore, setIssues } from '../lib/documentIssues';

const mockGetXRefTable = vi.fn();
vi.mock('../../bindings/unidoc-pdf-debugger/internal/pdfservice/pdfservice.js', () => ({
  GetXRefTable: (...args: unknown[]) => mockGetXRefTable(...args),
}));

const envelope = (message: string) => new Error(JSON.stringify({ message, cause: null, kind: 'RuntimeError' }));

function renderView(tabId = 'tab-x') {
  return render(
    <>
      <XRefTableView tabId={tabId} active={true} onNavigate={vi.fn()} onLoaded={vi.fn()} />
      <SourceIssueMarker tabId={tabId} source="xref" />
    </>,
  );
}

beforeEach(() => {
  vi.clearAllMocks();
  mockGetXRefTable.mockReset();
  resetDocumentIssuesStore();
});

describe('xref fetch failure', () => {
  test('shows the extracted message in an error callout and marks the tab', async () => {
    mockGetXRefTable.mockRejectedValueOnce(envelope('xref stream is damaged'));
    renderView();

    const callout = await screen.findByTestId('xref-error');
    expect(callout.textContent).toContain('xref stream is damaged');
    expect(callout.textContent).not.toContain('"message"');
    expect(callout.className).toContain('text-error');
    expect(callout.className).toContain('border-error/60');

    const marker = await screen.findByTestId('tab-issue-xref');
    expect(marker.getAttribute('data-tone')).toBe('error');
    expect(marker.getAttribute('title')).toContain('xref stream is damaged');
  });

  test('a successful fetch for the tab clears an earlier report', async () => {
    setIssues('tab-x', 'xref', [{ severity: 'error', message: 'Could not load the xref table' }]);
    mockGetXRefTable.mockResolvedValueOnce({
      tabId: 'tab-x',
      entries: [{ objNum: 1, gen: 0, status: 'in-use', offset: 15, hostObjStm: 0, nodeID: 'obj:0:1' }],
    });
    renderView();

    await screen.findByText('Obj #');
    await waitFor(() => expect(screen.queryByTestId('tab-issue-xref')).toBeNull());
    expect(screen.queryByTestId('xref-error')).toBeNull();
  });

  test('a failure for one tab does not mark another tab', async () => {
    mockGetXRefTable.mockRejectedValueOnce(new Error('boom'));
    render(
      <>
        <XRefTableView tabId="tab-a" active={true} onNavigate={vi.fn()} onLoaded={vi.fn()} />
        <SourceIssueMarker tabId="tab-b" source="xref" />
        <SourceIssueMarker tabId="tab-a" source="xref" />
      </>,
    );
    const markers = await screen.findAllByTestId('tab-issue-xref');
    expect(markers).toHaveLength(1);
  });
});
