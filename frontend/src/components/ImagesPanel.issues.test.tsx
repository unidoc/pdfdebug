/**
 * Images navigator problem reporting. Each of these marks the images source
 * for the tab it was fetched for: a rejected GetImageIndex, a rejected
 * GetImagePageGroups, a failed per-row page list fetch, and images that
 * carry a warning (also summarised in a warning callout at the top of the
 * panel). Error rows, annotation rows and pages the walk did not finish are
 * content and mark nothing. A successful retry of a failed part clears it.
 *
 * Run: cd frontend && npx vitest run src/components/ImagesPanel.issues.test.tsx
 */
import { render, screen, act, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, test, expect, vi, beforeEach, afterEach } from 'vitest';
import type { Dispatch } from 'react';
import { AppProvider, useAppDispatch, type AppAction } from '../hooks/useDocumentState';
import { ImagesPanel } from './ImagesPanel';
import { resetDocumentIssuesStore, useIssues } from '../lib/documentIssues';

const mockGetImageIndex = vi.fn();
const mockGetImagePages = vi.fn();
const mockGetImagePageGroups = vi.fn();
vi.mock('../../bindings/unidoc-pdf-debugger/internal/pdfservice/pdfservice.js', () => ({
  GetImageIndex: (...args: unknown[]) => mockGetImageIndex(...args),
  GetImagePages: (...args: unknown[]) => mockGetImagePages(...args),
  GetImagePageGroups: (...args: unknown[]) => mockGetImagePageGroups(...args),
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

const pageNodeId = (n: number) => `obj:0:${100 + n}`;
const range = (from: number, to: number) => Array.from({ length: to - from + 1 }, (_, i) => from + i);
const pageRefs = (from: number, to: number) => range(from, to).map((n) => ({ pageNum: n, nodeId: pageNodeId(n) }));

function img(objNum: number, over: Record<string, unknown> = {}) {
  const firstPages = (over.firstPages as number[] | undefined) ?? [1];
  return {
    objNum, gen: 0, nodeId: `obj:0:${objNum}`, width: 2, height: 2, bitsPerComponent: 8, colorSpace: 'DeviceGray',
    filters: [], imageMask: false, smask: null, decode: null, decodeNonDefault: false,
    sampleInterpretation: 'Normal (default)', adobeMarker: 'not-applicable', adobeTransform: null,
    estimatedBytes: 4, firstPage: 1, pageCount: 1, firstPages, firstPageNodeIds: firstPages.map(pageNodeId),
    warning: '', error: '', annotationCount: 0, annotations: [],
    ...over,
  };
}

const WALK_STOPPED = 'image walk stopped after 1000000 resource entries at page 412; pages 413 to 100000 were not walked';
const errorRow = img(0, { nodeId: '', width: 0, height: 0, firstPage: 0, pageCount: 0, firstPages: [], error: WALK_STOPPED });
const owner = {
  objNum: 7, gen: 0, nodeId: 'obj:0:7', subtype: 'Widget', fieldName: 'Signature1', appearance: 'N', state: '',
  pageNum: 1, pageNodeId: pageNodeId(1),
};
const plain = img(12);
const capped = img(19, { pageCount: 20, firstPages: range(1, 16) });
const withAnnotation = img(9, { annotationCount: 1, annotations: [owner] });

let dispatch: Dispatch<AppAction>;

function Probe() {
  dispatch = useAppDispatch();
  return null;
}

function ImagesIssues({ tabId }: { tabId: string }) {
  const issues = useIssues(tabId, 'images');
  return <span data-testid="images-source">{issues.map((i) => `${i.severity}:${i.message}`).join('|')}</span>;
}

function Harness({ active }: { active: boolean }) {
  return (
    <AppProvider>
      <Probe />
      <ImagesPanel active={active} />
      <ImagesIssues tabId="tab-1" />
    </AppProvider>
  );
}

function openTab(tabId = 'tab-1') {
  act(() =>
    dispatch({
      type: 'OPEN_DOCUMENT',
      payload: { tabId, fileName: `${tabId}.pdf`, filePath: `/tmp/${tabId}.pdf`, pageCount: 20, rootNode: null, rootChildren: [] },
    }),
  );
}

function sourceText() {
  return screen.getByTestId('images-source').textContent ?? '';
}

function imageRow(text: string) {
  const row = screen.queryAllByTestId('image-row').find((r) => (r.textContent ?? '').includes(text));
  expect(row).toBeDefined();
  return row!;
}

async function rowsShown() {
  await waitFor(() => expect(screen.getAllByTestId('image-row').length).toBeGreaterThan(0));
}

beforeEach(() => {
  resetDocumentIssuesStore();
  (globalThis as Record<string, unknown>).ResizeObserver = MockResizeObserver;
  mockGetImageIndex.mockReset().mockResolvedValue([plain, capped]);
  mockGetImagePages.mockReset().mockResolvedValue(pageRefs(1, 20));
  mockGetImagePageGroups.mockReset().mockResolvedValue([
    { pageNum: 1, nodeId: pageNodeId(1), images: [{ objNum: 12, gen: 0, path: ['Im1'] }], incomplete: false },
  ]);
});

afterEach(() => {
  delete (globalThis as Record<string, unknown>).ResizeObserver;
});

describe('image index fetch', () => {
  test('a rejection marks the images source and shows the extracted message in an error callout', async () => {
    mockGetImageIndex.mockReset().mockRejectedValue(envelope('image walk failed'));
    render(<Harness active />);
    openTab();
    await waitFor(() => expect(sourceText()).toBe('error:Could not load the image index: image walk failed'));
    const callout = await screen.findByTestId('images-error');
    expect(callout).toHaveTextContent('Could not load the image index: image walk failed');
    expect(callout.className).toContain('border-error');
  });

  test('a successful fetch on the next activation clears the mark', async () => {
    mockGetImageIndex.mockReset().mockRejectedValueOnce(envelope('image walk failed')).mockResolvedValue([plain]);
    const { rerender } = render(<Harness active />);
    openTab();
    await waitFor(() => expect(sourceText()).not.toBe(''));
    rerender(<Harness active={false} />);
    rerender(<Harness active />);
    await waitFor(() => expect(mockGetImageIndex).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(sourceText()).toBe(''));
  });

  test('a clean index marks nothing and shows no summary', async () => {
    render(<Harness active />);
    openTab();
    await rowsShown();
    expect(sourceText()).toBe('');
    expect(screen.queryByTestId('images-issues')).toBeNull();
  });
});

describe('images with warnings', () => {
  test('mark the images source with a warning and show the summary callout', async () => {
    mockGetImageIndex.mockReset().mockResolvedValue([
      img(12, { warning: 'Width metadata: not an integer' }),
      img(13, { warning: 'Height metadata: not an integer' }),
      plain,
    ]);
    render(<Harness active />);
    openTab();
    await rowsShown();
    await waitFor(() => expect(sourceText()).toBe('warning:2 images have warnings'));
    const callout = screen.getByTestId('images-issues');
    expect(callout.textContent).toContain('2 images have warnings');
    expect(callout.className).toContain('text-warning');
  });
});

describe('content rows alone', () => {
  test('error rows and annotation rows mark nothing', async () => {
    mockGetImageIndex.mockReset().mockResolvedValue([withAnnotation, errorRow]);
    render(<Harness active />);
    openTab();
    await rowsShown();
    expect(sourceText()).toBe('');
    expect(screen.queryByTestId('images-issues')).toBeNull();
  });

  test('pages the walk did not finish mark nothing', async () => {
    mockGetImagePageGroups.mockReset().mockResolvedValue([
      { pageNum: 1, nodeId: pageNodeId(1), images: [{ objNum: 12, gen: 0, path: ['Im1'] }], incomplete: false },
      { pageNum: 2, nodeId: pageNodeId(2), images: [], incomplete: true },
    ]);
    const user = userEvent.setup();
    render(<Harness active />);
    openTab();
    await rowsShown();
    await user.click(screen.getByRole('button', { name: 'By page' }));
    await waitFor(() => expect(mockGetImagePageGroups).toHaveBeenCalledWith('tab-1'));
    await waitFor(() => expect(document.body.textContent).toContain('(walk incomplete)'));
    expect(sourceText()).toBe('');
  });
});

describe('images by page fetch', () => {
  test('a rejection marks the images source and shows the message in an error callout', async () => {
    mockGetImagePageGroups.mockReset().mockRejectedValue(envelope('group walk failed'));
    const user = userEvent.setup();
    render(<Harness active />);
    openTab();
    await rowsShown();
    await user.click(screen.getByRole('button', { name: 'By page' }));
    await waitFor(() => expect(sourceText()).toBe('error:Could not load the images by page: group walk failed'));
    const callout = await screen.findByTestId('images-by-page-error');
    expect(callout).toHaveTextContent('Could not load the images by page: group walk failed');
    expect(callout.className).toContain('border-error');
  });
});

describe('per-row page list fetch', () => {
  test('a failure marks the images source, and a successful re-expand clears it', async () => {
    mockGetImagePages.mockReset().mockRejectedValueOnce(envelope('walk gone')).mockResolvedValue(pageRefs(1, 20));
    const user = userEvent.setup();
    render(<Harness active />);
    openTab();
    await rowsShown();

    await user.click(imageRow('19 0 R'));
    await user.keyboard('{ArrowRight}');
    await waitFor(() => expect(sourceText()).toMatch(/^error:Could not load the pages of 1 image(\(s\))?: walk gone$/));

    await user.click(imageRow('19 0 R'));
    await user.keyboard('{ArrowLeft}');
    await user.keyboard('{ArrowRight}');
    await waitFor(() => expect(mockGetImagePages).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(within(document.body).queryAllByTestId('image-page-row').length).toBeGreaterThan(0));
    await waitFor(() => expect(sourceText()).toBe(''));
  });
});
