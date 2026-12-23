/**
 * Structure tree problem reporting. A rejected lazy GetChildren on expand
 * reports an error on the structure source for the tab the expand ran in and
 * shows a callout at the top of the panel; a successful retry of the failed
 * row clears both. A failed reveal of a navigation target shows the
 * extracted error message, never the raw Wails JSON envelope. A report from
 * another view or for another tab does not re-render the panel (counted
 * through its useAppState calls), move focus or open a dialog.
 *
 * Run: cd frontend && npx vitest run src/components/TreePanel.issues.test.tsx
 */
import { render, screen, act, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, test, expect, vi, beforeEach, afterEach } from 'vitest';
import { AppProvider, useAppDispatch, type AppAction } from '../hooks/useDocumentState';
import { TreePanel } from './TreePanel';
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

vi.mock('allotment', () => {
  function Pane({ children }: { children: React.ReactNode }) {
    return <div>{children}</div>;
  }
  function Allotment({ children }: { children: React.ReactNode }) {
    return <div>{children}</div>;
  }
  Allotment.Pane = Pane;
  return { Allotment };
});

vi.mock('allotment/dist/style.css', () => ({}));

const mockGetChildren = vi.fn();
const mockGetAncestorPath = vi.fn();
vi.mock('../../bindings/unidoc-pdf-debugger/internal/pdfservice/pdfservice.js', () => ({
  GetChildren: (...args: unknown[]) => mockGetChildren(...args),
  GetAncestorPath: (...args: unknown[]) => mockGetAncestorPath(...args),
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

const node = (id: string, label: string, hasChildren: boolean) => ({
  id, label, rawKey: `/${label}`, nodeType: 'dict', valueType: 'reference', hasChildren, childCount: hasChildren ? 1 : 0, iconHint: 'default', error: '',
});

const catalogNode = { ...node('root', 'Catalog', true), valueType: '', iconHint: 'catalog' };
const rootChildren = [node('obj:0:2', 'Pages', true), node('obj:0:3', 'Metadata', true)];

function openAction(tabId: string): AppAction {
  return {
    type: 'OPEN_DOCUMENT',
    payload: { tabId, fileName: `${tabId}.pdf`, filePath: `/tmp/${tabId}.pdf`, rootNode: catalogNode, rootChildren },
  };
}

let dispatch: (a: AppAction) => void;

function Probe() {
  dispatch = useAppDispatch();
  return null;
}

function StructureIssues({ tabId }: { tabId: string }) {
  const issues = useIssues(tabId, 'structure');
  return <span data-testid="structure-issues">{issues.map((i) => `${i.severity}:${i.message}`).join('|')}</span>;
}

function renderPanel() {
  render(
    <AppProvider>
      <Probe />
      <TreePanel />
      <StructureIssues tabId="tab-1" />
    </AppProvider>,
  );
  act(() => dispatch(openAction('tab-1')));
}

async function expandPages(user: ReturnType<typeof userEvent.setup>) {
  const row = screen.getByText('Pages').closest('[data-testid="tree-node"]');
  await user.click(row!);
  await user.keyboard('{ArrowRight}');
}

beforeEach(() => {
  vi.clearAllMocks();
  resetDocumentIssuesStore();
  (globalThis as Record<string, unknown>).ResizeObserver = MockResizeObserver;
});

afterEach(() => {
  delete (globalThis as Record<string, unknown>).ResizeObserver;
});

describe('lazy expand failure', () => {
  test('marks the structure source and shows the expand callout with the extracted message', async () => {
    const user = userEvent.setup();
    mockGetChildren.mockRejectedValueOnce(envelope('object 2 is damaged'));
    renderPanel();

    await expandPages(user);

    await waitFor(() => {
      expect(screen.getByTestId('structure-issues').textContent).toBe('error:Could not expand 1 row: object 2 is damaged');
    });
    const callout = screen.getByTestId('tree-expand-error');
    expect(callout.textContent).toContain('Could not expand 1 row: object 2 is damaged');
    expect(callout.className).toContain('text-error');
    expect(callout.textContent).not.toContain('"message"');
  });

  test('a successful retry of the failed row clears the marker and the callout', async () => {
    const user = userEvent.setup();
    mockGetChildren
      .mockRejectedValueOnce(envelope('object 2 is damaged'))
      .mockResolvedValueOnce([node('obj:0:4', 'Page 1', false)]);
    renderPanel();

    await expandPages(user);
    await waitFor(() => expect(screen.getByTestId('tree-expand-error')).toBeTruthy());

    await user.keyboard('{ArrowLeft}');
    await user.keyboard('{ArrowRight}');

    await waitFor(() => expect(screen.getByText('Page 1')).toBeTruthy());
    expect(mockGetChildren).toHaveBeenCalledTimes(2);
    expect(screen.queryByTestId('tree-expand-error')).toBeNull();
    expect(screen.getByTestId('structure-issues').textContent).toBe('');
  });

  test('a successful expand reports nothing', async () => {
    const user = userEvent.setup();
    mockGetChildren.mockResolvedValueOnce([node('obj:0:4', 'Page 1', false)]);
    renderPanel();

    await expandPages(user);

    await waitFor(() => expect(screen.getByText('Page 1')).toBeTruthy());
    expect(screen.queryByTestId('tree-expand-error')).toBeNull();
    expect(screen.getByTestId('structure-issues').textContent).toBe('');
  });
});

describe('navigation reveal after a failed expand', () => {
  test('a reveal that loads the failed row clears the marker and the callout', async () => {
    const user = userEvent.setup();
    mockGetChildren
      .mockRejectedValueOnce(envelope('object 2 is damaged'))
      .mockResolvedValueOnce([node('obj:0:4', 'Page 1', false)]);
    mockGetAncestorPath.mockResolvedValueOnce(['root', 'obj:0:2', 'obj:0:4']);
    renderPanel();

    await expandPages(user);
    await waitFor(() => expect(screen.getByTestId('tree-expand-error')).toBeTruthy());

    act(() => dispatch({ type: 'NAVIGATE_TO_REF', payload: { targetNodeId: 'obj:0:4' } }));

    await waitFor(() => expect(screen.getByText('Page 1')).toBeTruthy());
    expect(mockGetChildren).toHaveBeenCalledTimes(2);
    await waitFor(() => expect(screen.queryByTestId('tree-expand-error')).toBeNull());
    expect(screen.getByTestId('structure-issues').textContent).toBe('');
  });
});

describe('navigation reveal failure', () => {
  test('shows the extracted message, not the JSON envelope', async () => {
    mockGetAncestorPath.mockRejectedValueOnce(envelope('ancestor walk failed'));
    renderPanel();

    act(() => dispatch({ type: 'NAVIGATE_TO_REF', payload: { targetNodeId: 'obj:0:9' } }));

    const toast = await screen.findByTestId('nav-error-toast');
    expect(toast.textContent).toContain('ancestor walk failed');
    expect(toast.textContent).not.toContain('{');
    expect(toast.textContent).not.toContain('RuntimeError');
  });
});

describe('reports from other views', () => {
  test('a report for another source or another tab does not re-render the panel, move focus or open a dialog', async () => {
    const user = userEvent.setup();
    renderPanel();
    await user.click(screen.getByText('Pages').closest('[data-testid="tree-node"]')!);
    const focused = document.activeElement;
    expect(focused).not.toBe(document.body);
    const before = appStateCalls.count;
    expect(before).toBeGreaterThan(0);

    act(() => setIssues('tab-1', 'xref', [{ severity: 'error', message: 'xref failed' }]));
    act(() => setIssues('tab-1', 'pages', [{ severity: 'error', message: 'page index failed' }]));
    act(() => setIssues('tab-1', 'document', [{ severity: 'warning', message: 'count mismatch' }]));
    act(() => setIssues('tab-2', 'structure', [{ severity: 'error', message: 'other tab' }]));

    expect(appStateCalls.count).toBe(before);
    expect(document.activeElement).toBe(focused);
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(screen.queryByRole('alertdialog')).toBeNull();
  });
});
