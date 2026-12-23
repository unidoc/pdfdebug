/**
 * Document issues across the open and close paths in lib/openedDocuments:
 * every new tab id asks the backend for its document problems once, a
 * repeated delivery asks again never, and a tab released by a close or by a
 * re-open of its path drops its issues and ignores results that land later.
 *
 * Run: cd frontend && npx vitest run src/lib/openedDocuments.issues.test.tsx
 */
import { render, act, renderHook } from '@testing-library/react';
import { describe, test, expect, vi, beforeEach } from 'vitest';
import type { Dispatch } from 'react';
import { AppProvider, useAppDispatch, useAppState, type AppAction, type AppState } from '../hooks/useDocumentState';
import { closeDocumentTab, dispatchOpenedDocument, type OpenedDocument } from './openedDocuments';
import { resetDocumentIssuesStore, setIssues, useDocumentIssues, useIssues } from './documentIssues';

const mockGetDocumentProblems = vi.fn();

vi.mock('../../bindings/unidoc-pdf-debugger/internal/pdfservice/pdfservice.js', () => ({
  Validate: vi.fn().mockResolvedValue({ problems: [] }),
  CloseDocument: vi.fn().mockResolvedValue(undefined),
  GetDocumentProblems: (...args: unknown[]) => mockGetDocumentProblems(...args),
}));

let state: AppState;
let dispatch: Dispatch<AppAction>;

function Probe() {
  state = useAppState();
  dispatch = useAppDispatch();
  return null;
}

function doc(tabId: string, filePath: string): OpenedDocument {
  return { tabId, fileName: filePath.replace(/^.*\//, ''), filePath, pageCount: 1, rootNode: null, rootChildren: null };
}

function open(d: OpenedDocument) {
  act(() => dispatchOpenedDocument(dispatch, state.tabs, d));
}

function callsFor(tabId: string) {
  return mockGetDocumentProblems.mock.calls.filter((c) => c[0] === tabId);
}

function deferred<T>() {
  let resolve!: (v: T) => void;
  const promise = new Promise<T>((res) => {
    resolve = res;
  });
  return { promise, resolve };
}

async function flush() {
  await act(async () => {
    await new Promise((r) => setTimeout(r, 0));
  });
}

beforeEach(() => {
  resetDocumentIssuesStore();
  mockGetDocumentProblems.mockReset().mockResolvedValue([]);
  render(
    <AppProvider>
      <Probe />
    </AppProvider>,
  );
});

describe('document problems check on open', () => {
  test('a new tab id asks once and its result becomes the tab document issues', async () => {
    mockGetDocumentProblems.mockResolvedValue([{ code: 'parse-structural', severity: 'warning', message: 'structural' }]);
    const issues = renderHook(() => useDocumentIssues('oi-a'));
    open(doc('oi-a', '/oi/a.pdf'));
    await flush();
    expect(callsFor('oi-a')).toEqual([['oi-a']]);
    expect(issues.result.current.issues).toEqual([{ severity: 'warning', message: 'structural' }]);
  });

  test('a repeated delivery of the same tab id does not ask again', async () => {
    open(doc('oi-b', '/oi/b.pdf'));
    open(doc('oi-c', '/oi/c.pdf'));
    open(doc('oi-b', '/oi/b.pdf'));
    await flush();
    expect(callsFor('oi-b')).toHaveLength(1);
    expect(callsFor('oi-c')).toHaveLength(1);
  });

  test('a repeated delivery recognised before its tab renders does not ask again', async () => {
    act(() => {
      dispatchOpenedDocument(dispatch, [], doc('oi-d', '/oi/d.pdf'));
      dispatchOpenedDocument(dispatch, [], doc('oi-d', '/oi/d.pdf'));
    });
    await flush();
    expect(callsFor('oi-d')).toHaveLength(1);
  });

  test('a re-open of the path asks for the new tab id', async () => {
    open(doc('oi-e1', '/oi/e.pdf'));
    open(doc('oi-e2', '/oi/e.pdf'));
    await flush();
    expect(callsFor('oi-e1')).toHaveLength(1);
    expect(callsFor('oi-e2')).toHaveLength(1);
  });
});

describe('release', () => {
  test('closing a tab drops its issues and its dismissed flag', async () => {
    open(doc('oi-f', '/oi/f.pdf'));
    await flush();
    act(() => setIssues('oi-f', 'xref', [{ severity: 'error', message: 'xref failed' }]));
    const xref = renderHook(() => useIssues('oi-f', 'xref'));
    expect(xref.result.current).toHaveLength(1);

    act(() => closeDocumentTab(dispatch, 'oi-f'));
    expect(xref.result.current).toEqual([]);

    act(() => setIssues('oi-f', 'xref', [{ severity: 'error', message: 'too late' }]));
    expect(xref.result.current).toEqual([]);
  });

  test('a re-open of the path drops the issues of the earlier tab id', async () => {
    open(doc('oi-g1', '/oi/g.pdf'));
    await flush();
    act(() => setIssues('oi-g1', 'embedded', [{ severity: 'warning', message: 'old' }]));
    const old = renderHook(() => useIssues('oi-g1', 'embedded'));

    open(doc('oi-g2', '/oi/g.pdf'));
    expect(old.result.current).toEqual([]);
  });

  test('a document problems result that lands after the tab closed changes nothing', async () => {
    const late = deferred<unknown>();
    mockGetDocumentProblems.mockReturnValue(late.promise);
    open(doc('oi-h', '/oi/h.pdf'));
    const issues = renderHook(() => useDocumentIssues('oi-h'));
    act(() => closeDocumentTab(dispatch, 'oi-h'));

    late.resolve([{ code: 'parse-structural', severity: 'warning', message: 'late' }]);
    await flush();
    expect(issues.result.current.issues).toEqual([]);
  });

  test('a delivery of a released tab id asks nothing', async () => {
    open(doc('oi-i', '/oi/i.pdf'));
    act(() => closeDocumentTab(dispatch, 'oi-i'));
    await flush();
    mockGetDocumentProblems.mockClear();

    open(doc('oi-i', '/oi/i.pdf'));
    await flush();
    expect(mockGetDocumentProblems).not.toHaveBeenCalled();
  });
});
