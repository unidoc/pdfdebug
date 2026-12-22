/**
 * Pages navigator problem reporting. A rejected GetPageIndex reports an
 * error on the pages source for the tab it was fetched for, and a later
 * successful fetch on the next activation clears it. A rejected lazy
 * GetChildren on a page row reports "Could not expand 1 row: <msg>" and
 * shows a callout at the top of the panel; a successful retry of that row
 * clears both. Error rows in the page index are content and mark nothing.
 * A report from another view or for another tab does not re-render the
 * panel (counted through its useAppState calls), move focus or open a dialog.
 *
 * Run: cd frontend && npx vitest run src/components/PagesPanel.issues.test.tsx
 */
import { render, screen, act, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, test, expect, vi, beforeEach, afterEach } from 'vitest';
import type { Dispatch } from 'react';
import { AppProvider, useAppDispatch, type AppAction } from '../hooks/useDocumentState';
import { PagesPanel } from './PagesPanel';
import { resetDocumentIssuesStore, setIssues, useIssues } from '../lib/documentIssues';

const appStateCalls = vi.hoisted(() => ({ count: 0 }));
vi.mock('../hooks/useDocumentState', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../hooks/useDocumentState')>();
  return {
    ...actual,
    useAppState: () => {
      appStateCalls.count += 1;
      return actual.useAppState();
    },
  };
});

const mockGetPageIndex = vi.fn();
const mockGetChildren = vi.fn();
vi.mock('../../bindings/unidoc-pdf-debugger/internal/pdfservice/pdfservice.js', () => ({
  GetPageIndex: (...args: unknown[]) => mockGetPageIndex(...args),
  GetChildren: (...args: unknown[]) => mockGetChildren(...args),
  GetAncestorPath: vi.fn().mockResolvedValue([]),
  GetDocumentProblems: vi.fn().mockResolvedValue([]),
  CloseDocument: vi.fn().mockResolvedValue(undefined),
}));

class MockResizeObserver {
  callback: ResizeObserverCallback;
  constructor(callback: ResizeObserverCallback) {
    this.callback = callback;
  }
  observe(target: Element) {
    this.callback(
      [{ target, contentRect: { width: 300, height: 600 } as DOMRectReadOnly } as ResizeObserverEntry],
      this as unknown as ResizeObserver,
    );
  }
  unobserve() {}
  disconnect() {}
}

function envelope(message: string): Error {
  return new Error(JSON.stringify({ message, cause: {}, kind: 'RuntimeError' }));
}

function page(pageNum: number, objNum: number, error = '') {
  return {
    pageNum, objNum, gen: 0, nodeId: `obj:0:${objNum}`, contentNodeId: `obj:0:${objNum + 1}`,
    mediaBox: [0, 0, 612, 792], rotate: 0, inherited: 0, annotCount: 0, contentLen: 15, error,
  };
}

const nullKid = {
  pageNum: 0, objNum: 0, gen: 0, nodeId: '', contentNodeId: '', mediaBox: [0, 0, 0, 0],
  rotate: 0, inherited: 0, annotCount: 0, contentLen: 0, error: 'Kids entry 1 is null',
};

const pageChildren = [
  { id: 'dict:obj:0:3:Contents', label: 'Contents', rawKey: '/Contents', nodeType: 'stream', valueType: 'reference', hasChildren: false, childCount: 0, iconHint: 'stream', error: '' },
];

let dispatch: Dispatch<AppAction>;

function Probe() {
  dispatch = useAppDispatch();
  return null;
}

function PagesIssues({ tabId }: { tabId: string }) {
  const issues = useIssues(tabId, 'pages');
  return <span data-testid="pages-issues">{issues.map((i) => `${i.severity}:${i.message}`).join('|')}</span>;
}

function Harness({ active }: { active: boolean }) {
  return (
    <AppProvider>
      <Probe />
      <PagesPanel active={active} />
      <PagesIssues tabId="tab-1" />
    </AppProvider>
  );
}

function openTab(tabId = 'tab-1') {
  act(() =>
    dispatch({
      type: 'OPEN_DOCUMENT',
      payload: { tabId, fileName: `${tabId}.pdf`, filePath: `/tmp/${tabId}.pdf`, pageCount: 2, rootNode: null, rootChildren: [] },
    }),
  );
}

function issuesText() {
  return screen.getByTestId('pages-issues').textContent;
}

function rowByText(text: string) {
  const row = screen.getAllByTestId('tree-node').find((r) => (r.textContent ?? '').includes(text));
  expect(row).toBeDefined();
  return row!;
}

beforeEach(() => {
  resetDocumentIssuesStore();
  (globalThis as Record<string, unknown>).ResizeObserver = MockResizeObserver;
  mockGetPageIndex.mockReset().mockResolvedValue([page(1, 3), page(2, 8)]);
  mockGetChildren.mockReset().mockResolvedValue(pageChildren);
});

afterEach(() => {
  delete (globalThis as Record<string, unknown>).ResizeObserver;
});

describe('page index fetch', () => {
  test('a rejected fetch marks the pages source and shows the extracted message in an error callout', async () => {
    mockGetPageIndex.mockReset().mockRejectedValue(envelope('page tree unreadable'));
    render(<Harness active />);
    openTab();
    await waitFor(() => expect(issuesText()).toBe('error:Could not load the page index: page tree unreadable'));
    const callout = await screen.findByTestId('pages-error');
    expect(callout).toHaveTextContent('Could not load the page index: page tree unreadable');
    expect(callout.className).toContain('border-error');
  });

  test('a successful fetch on the next activation clears the mark', async () => {
    mockGetPageIndex.mockReset().mockRejectedValueOnce(envelope('page tree unreadable')).mockResolvedValue([page(1, 3)]);
    const { rerender } = render(<Harness active />);
    openTab();
    await waitFor(() => expect(issuesText()).not.toBe(''));

    rerender(<Harness active={false} />);
    rerender(<Harness active />);

    await waitFor(() => expect(mockGetPageIndex).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(issuesText()).toBe(''));
  });

  test('error rows in the index are content and mark nothing', async () => {
    mockGetPageIndex.mockReset().mockResolvedValue([page(1, 3), nullKid, page(2, 8, 'no MediaBox, own or inherited')]);
    render(<Harness active />);
    openTab();
    await waitFor(() => expect(screen.getAllByTestId('tree-node').length).toBeGreaterThan(0));
    expect(issuesText()).toBe('');
    expect(screen.queryByTestId('pages-expand-error')).toBeNull();
  });
});

describe('lazy expand of a page row', () => {
  test('a rejection marks the pages source and shows the expand callout', async () => {
    mockGetChildren.mockReset().mockRejectedValueOnce(envelope('page 3 is damaged'));
    const user = userEvent.setup();
    render(<Harness active />);
    openTab();
    await waitFor(() => expect(screen.getAllByTestId('tree-node').length).toBeGreaterThan(0));

    await user.click(rowByText('1: Page'));
    await user.keyboard('{ArrowRight}');

    await waitFor(() => expect(issuesText()).toBe('error:Could not expand 1 row: page 3 is damaged'));
    const callout = screen.getByTestId('pages-expand-error');
    expect(callout.textContent).toContain('Could not expand 1 row: page 3 is damaged');
    expect(callout.className).toContain('text-error');
  });

  test('a successful retry of the failed row clears the marker and the callout', async () => {
    mockGetChildren.mockReset().mockRejectedValueOnce(envelope('page 3 is damaged')).mockResolvedValue(pageChildren);
    const user = userEvent.setup();
    render(<Harness active />);
    openTab();
    await waitFor(() => expect(screen.getAllByTestId('tree-node').length).toBeGreaterThan(0));

    await user.click(rowByText('1: Page'));
    await user.keyboard('{ArrowRight}');
    await waitFor(() => expect(screen.getByTestId('pages-expand-error')).toBeTruthy());

    await user.keyboard('{ArrowLeft}');
    await user.keyboard('{ArrowRight}');

    await waitFor(() => expect(within(document.body).getByText('Contents')).toBeTruthy());
    expect(screen.queryByTestId('pages-expand-error')).toBeNull();
    expect(issuesText()).toBe('');
  });
});

describe('reports from other views', () => {
  test('a report for another source or another tab does not re-render the panel, move focus or open a dialog', async () => {
    const user = userEvent.setup();
    render(<Harness active />);
    openTab();
    await waitFor(() => expect(screen.getAllByTestId('tree-node').length).toBeGreaterThan(0));
    await user.click(rowByText('1: Page'));
    const focused = document.activeElement;
    expect(focused).not.toBe(document.body);
    const before = appStateCalls.count;
    expect(before).toBeGreaterThan(0);

    act(() => setIssues('tab-1', 'structure', [{ severity: 'error', message: 'expand failed' }]));
    act(() => setIssues('tab-1', 'images', [{ severity: 'warning', message: 'image walk incomplete' }]));
    act(() => setIssues('tab-1', 'document', [{ severity: 'warning', message: 'count mismatch' }]));
    act(() => setIssues('tab-2', 'pages', [{ severity: 'error', message: 'other tab' }]));

    expect(appStateCalls.count).toBe(before);
    expect(document.activeElement).toBe(focused);
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(screen.queryByRole('alertdialog')).toBeNull();
  });
});
