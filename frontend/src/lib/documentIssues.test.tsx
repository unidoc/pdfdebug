/**
 * The document issue store in lib/documentIssues: per tab and source issue
 * lists that replace on every report, no-op on an equal list, ignore empty
 * and released tab ids, accept a tab id before its tab exists, and notify
 * only the subscribers of the key that changed. Also the marker summary
 * (highest severity, titles joined with "; ") and the once-per-tab document
 * problems check with its severity mapping, rejection text and late results.
 * The store keeps its own copy of a reported list, the document snapshot is
 * stable while its issues and dismissed flag are unchanged, and a dismissal
 * survives later reports for the tab.
 *
 * Run: cd frontend && npx vitest run src/lib/documentIssues.test.tsx
 */
import { act, renderHook } from '@testing-library/react';
import { describe, test, expect, vi, beforeEach } from 'vitest';
import {
  dismissDocumentIssues,
  markerFor,
  releaseIssues,
  resetDocumentIssuesStore,
  setIssues,
  startDocumentProblemsCheck,
  useDocumentIssues,
  useIssues,
  type Issue,
  type IssueSource,
} from './documentIssues';

const mockGetDocumentProblems = vi.fn();

vi.mock('../../bindings/unidoc-pdf-debugger/internal/pdfservice/pdfservice.js', () => ({
  GetDocumentProblems: (...args: unknown[]) => mockGetDocumentProblems(...args),
}));

const err = (message: string): Issue => ({ severity: 'error', message });
const warn = (message: string): Issue => ({ severity: 'warning', message });

function deferred<T>() {
  let resolve!: (v: T) => void;
  let reject!: (e: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

async function flush() {
  await act(async () => {
    await new Promise((r) => setTimeout(r, 0));
  });
}

/** Renders useIssues(tabId, source) and counts its renders. */
function watch(tabId: string, source: IssueSource) {
  let renders = 0;
  const hook = renderHook(() => {
    renders += 1;
    return useIssues(tabId, source);
  });
  return { hook, renders: () => renders };
}

beforeEach(() => {
  resetDocumentIssuesStore();
  mockGetDocumentProblems.mockReset().mockResolvedValue([]);
});

describe('setIssues', () => {
  test('replaces the list of a source for a tab', () => {
    const { hook } = watch('s-1', 'xref');
    expect(hook.result.current).toEqual([]);

    act(() => setIssues('s-1', 'xref', [err('first')]));
    expect(hook.result.current).toEqual([err('first')]);

    act(() => setIssues('s-1', 'xref', [warn('second'), warn('third')]));
    expect(hook.result.current).toEqual([warn('second'), warn('third')]);
  });

  test('an empty list removes the entry', () => {
    const { hook } = watch('s-2', 'embedded');
    act(() => setIssues('s-2', 'embedded', [warn('one')]));
    act(() => setIssues('s-2', 'embedded', []));
    expect(hook.result.current).toEqual([]);
  });

  test('an equal list changes nothing and re-renders no subscriber', () => {
    const { hook, renders } = watch('s-3', 'metadata');
    act(() => setIssues('s-3', 'metadata', [err('a'), warn('b')]));
    const before = renders();
    const snapshot = hook.result.current;

    act(() => setIssues('s-3', 'metadata', [err('a'), warn('b')]));
    expect(renders()).toBe(before);
    expect(hook.result.current).toBe(snapshot);
  });

  test('an empty list for a source with no entry re-renders no subscriber', () => {
    const { renders } = watch('s-4', 'validate');
    const before = renders();
    act(() => setIssues('s-4', 'validate', []));
    expect(renders()).toBe(before);
  });

  test('a list that differs only in severity or order is a change', () => {
    const { hook } = watch('s-5', 'images');
    act(() => setIssues('s-5', 'images', [err('a'), warn('b')]));
    act(() => setIssues('s-5', 'images', [warn('a'), warn('b')]));
    expect(hook.result.current).toEqual([warn('a'), warn('b')]);
    act(() => setIssues('s-5', 'images', [warn('b'), warn('a')]));
    expect(hook.result.current).toEqual([warn('b'), warn('a')]);
  });

  test('a report for an empty tab id is ignored', () => {
    const { hook, renders } = watch('', 'xref');
    const before = renders();
    act(() => setIssues('', 'xref', [err('nobody')]));
    expect(hook.result.current).toEqual([]);
    expect(renders()).toBe(before);
  });

  test('a report for a released tab id is ignored', () => {
    act(() => releaseIssues('s-6'));
    const { hook } = watch('s-6', 'pages');
    act(() => setIssues('s-6', 'pages', [err('late')]));
    expect(hook.result.current).toEqual([]);
  });

  test('the store keeps its own copy, so changing the reported list afterwards changes nothing', () => {
    const { hook } = watch('s-8', 'xref');
    const reported = [err('original')];
    act(() => setIssues('s-8', 'xref', reported));

    reported[0].message = 'mutated';
    reported.push(warn('added'));

    expect(hook.result.current).toEqual([err('original')]);
    expect(Object.isFrozen(hook.result.current)).toBe(true);
  });

  test('a null tab id reads no issues', () => {
    act(() => setIssues('s-9', 'xref', [err('x')]));
    const issues = renderHook(() => useIssues(null, 'xref'));
    const doc = renderHook(() => useDocumentIssues(null));
    expect(issues.result.current).toEqual([]);
    expect(doc.result.current).toEqual({ issues: [], dismissed: false });
  });

  test('a tab id that was never released is accepted before any tab exists for it', () => {
    act(() => setIssues('s-7-not-yet-a-tab', 'structure', [err('early')]));
    const { hook } = watch('s-7-not-yet-a-tab', 'structure');
    expect(hook.result.current).toEqual([err('early')]);
  });
});

describe('releaseIssues', () => {
  test('drops every source of the tab and its dismissed flag, and leaves other tabs alone', () => {
    act(() => {
      setIssues('r-1', 'xref', [err('x')]);
      setIssues('r-1', 'document', [warn('d')]);
      setIssues('r-2', 'xref', [err('other')]);
      dismissDocumentIssues('r-1');
    });
    const xref = watch('r-1', 'xref');
    const doc = renderHook(() => useDocumentIssues('r-1'));
    const other = watch('r-2', 'xref');
    expect(doc.result.current).toEqual({ issues: [warn('d')], dismissed: true });

    act(() => releaseIssues('r-1'));

    expect(xref.hook.result.current).toEqual([]);
    expect(doc.result.current.issues).toEqual([]);
    expect(doc.result.current.dismissed).toBe(false);
    expect(other.hook.result.current).toEqual([err('other')]);
  });
});

describe('dismissDocumentIssues', () => {
  test('marks the tab dismissed and keeps its issues', () => {
    act(() => setIssues('d-1', 'document', [warn('w')]));
    const doc = renderHook(() => useDocumentIssues('d-1'));
    expect(doc.result.current).toEqual({ issues: [warn('w')], dismissed: false });

    act(() => dismissDocumentIssues('d-1'));
    expect(doc.result.current).toEqual({ issues: [warn('w')], dismissed: true });
  });

  test('a later document report keeps the tab dismissed', () => {
    act(() => {
      setIssues('d-4', 'document', [warn('first')]);
      dismissDocumentIssues('d-4');
    });
    const doc = renderHook(() => useDocumentIssues('d-4'));

    act(() => setIssues('d-4', 'document', [warn('first'), err('second')]));

    expect(doc.result.current).toEqual({ issues: [warn('first'), err('second')], dismissed: true });
  });

  test('dismissing a tab with no issues is kept for a report that lands later', () => {
    act(() => dismissDocumentIssues('d-5'));
    const doc = renderHook(() => useDocumentIssues('d-5'));
    expect(doc.result.current).toEqual({ issues: [], dismissed: true });

    act(() => setIssues('d-5', 'document', [warn('late')]));
    expect(doc.result.current).toEqual({ issues: [warn('late')], dismissed: true });
  });

  test('dismissing twice re-renders a subscriber once', () => {
    act(() => setIssues('d-6', 'document', [warn('w')]));
    let renders = 0;
    renderHook(() => {
      renders += 1;
      return useDocumentIssues('d-6');
    });
    const before = renders;

    act(() => dismissDocumentIssues('d-6'));
    act(() => dismissDocumentIssues('d-6'));

    expect(renders).toBe(before + 1);
  });

  test('an empty or released tab id is never dismissed', () => {
    act(() => releaseIssues('d-7'));
    act(() => {
      dismissDocumentIssues('');
      dismissDocumentIssues('d-7');
    });
    expect(renderHook(() => useDocumentIssues('')).result.current.dismissed).toBe(false);
    expect(renderHook(() => useDocumentIssues('d-7')).result.current.dismissed).toBe(false);
  });

  test('dismissing one tab leaves another tab undismissed', () => {
    act(() => {
      setIssues('d-2', 'document', [warn('a')]);
      setIssues('d-3', 'document', [warn('b')]);
      dismissDocumentIssues('d-2');
    });
    const other = renderHook(() => useDocumentIssues('d-3'));
    expect(other.result.current.dismissed).toBe(false);
  });
});

describe('render isolation', () => {
  test('a subscriber of one tab and source does not re-render on another key', () => {
    const watched = watch('i-a', 'xref');
    const before = watched.renders();

    act(() => setIssues('i-a', 'embedded', [warn('other source')]));
    act(() => setIssues('i-b', 'xref', [err('other tab')]));
    act(() => setIssues('i-b', 'document', [warn('other tab banner')]));
    expect(watched.renders()).toBe(before);

    act(() => setIssues('i-a', 'xref', [err('mine')]));
    expect(watched.renders()).toBe(before + 1);
  });

  test('releasing another tab does not re-render a subscriber', () => {
    act(() => setIssues('i-c', 'pages', [err('c')]));
    const watched = watch('i-d', 'pages');
    const before = watched.renders();
    act(() => releaseIssues('i-c'));
    expect(watched.renders()).toBe(before);
  });

  test('a document subscriber keeps the same snapshot and does not re-render on another source of its tab', () => {
    act(() => setIssues('i-f', 'document', [warn('banner')]));
    let renders = 0;
    const doc = renderHook(() => {
      renders += 1;
      return useDocumentIssues('i-f');
    });
    const first = doc.result.current;
    const before = renders;

    act(() => setIssues('i-f', 'xref', [err('xref')]));
    act(() => setIssues('i-g', 'document', [warn('other tab')]));
    doc.rerender();

    expect(doc.result.current).toBe(first);
    expect(renders).toBe(before + 1);
  });

  test('a document subscriber of a dismissed tab keeps the same snapshot across unrelated reports', () => {
    act(() => {
      setIssues('i-h', 'document', [warn('banner')]);
      dismissDocumentIssues('i-h');
    });
    let renders = 0;
    const doc = renderHook(() => {
      renders += 1;
      return useDocumentIssues('i-h');
    });
    const first = doc.result.current;
    const before = renders;

    act(() => setIssues('i-h', 'pages', [err('pages')]));

    expect(renders).toBe(before);
    expect(doc.result.current).toBe(first);
  });

  test('an empty key returns the same snapshot every time', () => {
    const a = renderHook(() => useIssues('i-e', 'diff'));
    const first = a.result.current;
    a.rerender();
    expect(a.result.current).toBe(first);
  });
});

describe('markerFor', () => {
  test('returns null for an empty list', () => {
    expect(markerFor([])).toBeNull();
  });

  test('one warning gives a warning tone and its message as title', () => {
    expect(markerFor([warn('only one')])).toEqual({ tone: 'warning', title: 'only one' });
  });

  test('the highest severity wins and titles are joined with "; " in order', () => {
    expect(markerFor([warn('first'), err('second'), warn('third')])).toEqual({
      tone: 'error',
      title: 'first; second; third',
    });
  });
});

describe('startDocumentProblemsCheck', () => {
  test('asks the backend once per tab id and reports the result as document issues', async () => {
    mockGetDocumentProblems.mockResolvedValue([
      { code: 'parse-structural', severity: 'warning', message: 'structural' },
      { code: 'something-bad', severity: 'error', message: 'bad' },
    ]);
    const doc = renderHook(() => useDocumentIssues('c-1'));

    act(() => startDocumentProblemsCheck('c-1'));
    act(() => startDocumentProblemsCheck('c-1'));
    await flush();

    expect(mockGetDocumentProblems).toHaveBeenCalledTimes(1);
    expect(mockGetDocumentProblems).toHaveBeenCalledWith('c-1');
    expect(doc.result.current).toEqual({ issues: [warn('structural'), err('bad')], dismissed: false });
  });

  test('a severity other than error is reported as a warning', async () => {
    mockGetDocumentProblems.mockResolvedValue([{ code: 'odd', severity: 'notice', message: 'odd one' }]);
    const doc = renderHook(() => useDocumentIssues('c-2'));
    act(() => startDocumentProblemsCheck('c-2'));
    await flush();
    expect(doc.result.current.issues).toEqual([warn('odd one')]);
  });

  test('an empty result reports nothing', async () => {
    const doc = renderHook(() => useDocumentIssues('c-3'));
    act(() => startDocumentProblemsCheck('c-3'));
    await flush();
    expect(mockGetDocumentProblems).toHaveBeenCalledWith('c-3');
    expect(doc.result.current.issues).toEqual([]);
  });

  test('a rejection reports one warning with the extracted message', async () => {
    mockGetDocumentProblems.mockRejectedValue(new Error('document not found: tab "c-4"'));
    const doc = renderHook(() => useDocumentIssues('c-4'));
    act(() => startDocumentProblemsCheck('c-4'));
    await flush();
    expect(doc.result.current.issues).toEqual([
      warn('Could not check the document for problems: document not found: tab "c-4"'),
    ]);
  });

  test('a released tab id never asks the backend', async () => {
    act(() => releaseIssues('c-5'));
    act(() => startDocumentProblemsCheck('c-5'));
    await flush();
    expect(mockGetDocumentProblems).not.toHaveBeenCalled();
  });

  test('a result that lands after the tab was released changes nothing', async () => {
    const late = deferred<unknown>();
    mockGetDocumentProblems.mockReturnValue(late.promise);
    const doc = renderHook(() => useDocumentIssues('c-6'));
    act(() => startDocumentProblemsCheck('c-6'));
    act(() => releaseIssues('c-6'));

    late.resolve([{ code: 'parse-structural', severity: 'warning', message: 'too late' }]);
    await flush();
    expect(doc.result.current.issues).toEqual([]);
  });

  test('a rejection that lands after the tab was released changes nothing', async () => {
    const late = deferred<unknown>();
    mockGetDocumentProblems.mockReturnValue(late.promise);
    const doc = renderHook(() => useDocumentIssues('c-7'));
    act(() => startDocumentProblemsCheck('c-7'));
    act(() => releaseIssues('c-7'));

    late.reject(new Error('gone'));
    await flush();
    expect(doc.result.current.issues).toEqual([]);
  });

  test('a result that resolves synchronously is kept for a tab that has not rendered yet', async () => {
    mockGetDocumentProblems.mockImplementation(() =>
      Promise.resolve([{ code: 'page-count-mismatch', severity: 'warning', message: 'early' }]),
    );
    act(() => startDocumentProblemsCheck('c-8'));
    await flush();
    const doc = renderHook(() => useDocumentIssues('c-8'));
    expect(doc.result.current.issues).toEqual([warn('early')]);
  });
});
