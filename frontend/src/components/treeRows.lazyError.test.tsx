/**
 * useLazyChildren forwards its optional failure and success callbacks: a
 * rejected GetChildren reaches onError with the tab id the request was made
 * in, the row id and the error, and leaves the row expandable; a successful
 * fetch reaches onLoaded with the tab id and row id. Without the callbacks
 * the hook behaves as before.
 *
 * Run: cd frontend && npx vitest run src/components/treeRows.lazyError.test.tsx
 */
import { act, renderHook } from '@testing-library/react';
import { beforeEach, describe, expect, test, vi } from 'vitest';
import { useLazyChildren, type TreeNodeData } from './treeRows';

const mockGetChildren = vi.fn();
vi.mock('../../bindings/unidoc-pdf-debugger/internal/pdfservice/pdfservice.js', () => ({
  GetChildren: (...args: unknown[]) => mockGetChildren(...args),
}));

const row = { id: 'r1', backendId: 'obj:0:5', children: [] } as unknown as TreeNodeData;

type LazyChildrenWithCallbacks = (
  tabId: string | null,
  getNode: (id: string) => TreeNodeData | null,
  applyChildren: (tabId: string, id: string, children: TreeNodeData[]) => void,
  onError?: (tabId: string, rowId: string, err: unknown) => void,
  onLoaded?: (tabId: string, rowId: string) => void,
) => { loadingNodeId: string | null; toggle: (id: string) => Promise<void> };

const useLazy = useLazyChildren as unknown as LazyChildrenWithCallbacks;

describe('lazy children callbacks', () => {
  beforeEach(() => {
    mockGetChildren.mockReset();
  });

  test('a rejected fetch reaches onError with the tab id, row id and error, and nothing is applied', async () => {
    const err = new Error('boom');
    mockGetChildren.mockRejectedValue(err);
    const onError = vi.fn();
    const onLoaded = vi.fn();
    const apply = vi.fn();
    const { result } = renderHook(() => useLazy('tab-a', () => row, apply, onError, onLoaded));

    await act(async () => { await result.current.toggle('r1'); });

    expect(onError).toHaveBeenCalledTimes(1);
    expect(onError).toHaveBeenCalledWith('tab-a', 'r1', err);
    expect(onLoaded).not.toHaveBeenCalled();
    expect(apply).not.toHaveBeenCalled();
  });

  test('a successful fetch reaches onLoaded with the tab id and row id', async () => {
    mockGetChildren.mockResolvedValue([{ id: 'obj:0:6', label: 'Six', hasChildren: false }]);
    const onError = vi.fn();
    const onLoaded = vi.fn();
    const apply = vi.fn();
    const { result } = renderHook(() => useLazy('tab-a', () => row, apply, onError, onLoaded));

    await act(async () => { await result.current.toggle('r1'); });

    expect(apply).toHaveBeenCalledTimes(1);
    expect(onLoaded).toHaveBeenCalledWith('tab-a', 'r1');
    expect(onError).not.toHaveBeenCalled();
  });

  test('a failed row can be retried and the retry reports success', async () => {
    mockGetChildren.mockRejectedValueOnce(new Error('boom')).mockResolvedValueOnce([]);
    const onError = vi.fn();
    const onLoaded = vi.fn();
    const { result } = renderHook(() => useLazy('tab-a', () => row, () => {}, onError, onLoaded));

    await act(async () => { await result.current.toggle('r1'); });
    await act(async () => { await result.current.toggle('r1'); });

    expect(mockGetChildren).toHaveBeenCalledTimes(2);
    expect(onError).toHaveBeenCalledTimes(1);
    expect(onLoaded).toHaveBeenCalledWith('tab-a', 'r1');
  });

  test('without callbacks a rejection stays contained', async () => {
    mockGetChildren.mockRejectedValue(new Error('boom'));
    const { result } = renderHook(() => useLazy('tab-a', () => row, () => {}));
    await act(async () => { await expect(result.current.toggle('r1')).resolves.toBeUndefined(); });
  });
});
