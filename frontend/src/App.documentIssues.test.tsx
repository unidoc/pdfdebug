/**
 * The document issue banner in the app: every opened tab id asks
 * GetDocumentProblems once and the active tab's problems show in
 * document-issue-banner above the tab strip, prefixed with the file name. The
 * structural-errors parse warning reaches the user only through that banner,
 * on the open button, a batch open, the Go-side open event, the password
 * path, the cold-start drain and a reload, and never through warning-banner; app-level advisories still use
 * warning-banner. The banner follows the active tab, Dismiss is per tab id,
 * and a reload asks again for its new tab id.
 *
 * The real MainLayout, DetailPanel, TabBar, EmptyState and ErrorBanner
 * render; the pdfservice bindings are mocked.
 *
 * Run: cd frontend && npx vitest run src/App.documentIssues.test.tsx
 */
import { render, screen, act, fireEvent, within, waitFor } from '@testing-library/react';
import { describe, test, expect, vi, beforeEach, afterEach } from 'vitest';
import type { ReactNode } from 'react';
import { resetDocumentIssuesStore } from './lib/documentIssues';

type EventHandler = (event: { data: Record<string, unknown> }) => void;
const eventHandlers: Record<string, EventHandler[]> = {};

vi.mock('@wailsio/runtime', async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  Events: {
    On: (name: string, handler: EventHandler) => {
      if (!eventHandlers[name]) eventHandlers[name] = [];
      eventHandlers[name].push(handler);
      return () => {
        const idx = eventHandlers[name]?.indexOf(handler) ?? -1;
        if (idx >= 0) eventHandlers[name].splice(idx, 1);
      };
    },
    Emit: vi.fn(),
  },
  Window: {
    SetSize: vi.fn().mockResolvedValue(undefined),
    SetPosition: vi.fn().mockResolvedValue(undefined),
    Position: vi.fn().mockResolvedValue({ x: 0, y: 0 }),
    Size: vi.fn().mockResolvedValue({ width: 1200, height: 800 }),
  },
  Screens: {
    GetAll: vi.fn().mockResolvedValue([]),
  },
}));

vi.mock('allotment', () => {
  function Pane({ children, visible }: { children: ReactNode; visible?: boolean }) {
    return <div data-testid="allotment-pane" data-visible={visible === false ? 'false' : 'true'}>{children}</div>;
  }
  function Allotment({ children, vertical }: { children: ReactNode; vertical?: boolean }) {
    return <div data-testid={vertical ? 'allotment-vertical' : 'allotment-horizontal'}>{children}</div>;
  }
  Allotment.Pane = Pane;
  return { Allotment };
});

vi.mock('allotment/dist/style.css', () => ({}));

const bindings = vi.hoisted(() => ({
  GetDocumentProblems: vi.fn(),
  OpenFile: vi.fn(),
  OpenFileWithPassword: vi.fn(),
  OpenFileDialog: vi.fn(),
  ConsumePendingOpenFiles: vi.fn(),
  GetTreeRoot: vi.fn(),
  GetChildren: vi.fn(),
}));

vi.mock('../bindings/unidoc-pdf-debugger/internal/pdfservice/pdfservice.js', () => ({
  GetDocumentProblems: (...a: unknown[]) => bindings.GetDocumentProblems(...a),
  OpenFile: (...a: unknown[]) => bindings.OpenFile(...a),
  OpenFileWithPassword: (...a: unknown[]) => bindings.OpenFileWithPassword(...a),
  OpenFileDialog: (...a: unknown[]) => bindings.OpenFileDialog(...a),
  ConsumePendingOpenFiles: (...a: unknown[]) => bindings.ConsumePendingOpenFiles(...a),
  GetTreeRoot: (...a: unknown[]) => bindings.GetTreeRoot(...a),
  GetChildren: (...a: unknown[]) => bindings.GetChildren(...a),
  Validate: vi.fn().mockResolvedValue({ profile: 'pdfcpu', summary: { errors: 0, warnings: 0, info: 0 }, problems: [], disclaimer: '', scope: '', rules: [] }),
  RecordRecentFile: vi.fn().mockResolvedValue(undefined),
  SetWatchedTabs: vi.fn().mockResolvedValue(undefined),
  CloseDocument: vi.fn().mockResolvedValue(undefined),
  GetDiskStatus: vi.fn().mockResolvedValue({ state: 'current' }),
  GetObjectDetail: vi.fn().mockResolvedValue(null),
  GetObjectSource: vi.fn().mockResolvedValue(''),
  GetReverseRefs: vi.fn().mockResolvedValue([]),
  GetAncestorPath: vi.fn().mockResolvedValue([]),
  GetXRefTable: vi.fn().mockResolvedValue({ tabId: '', entries: [] }),
  GetEmbeddedFiles: vi.fn().mockResolvedValue({ files: [] }),
  GetSignatures: vi.fn().mockResolvedValue([]),
  GetEmbeddedFileBytes: vi.fn().mockResolvedValue(''),
  GetDocumentMetadata: vi.fn().mockResolvedValue({ info: {}, xmp: '', warning: '' }),
  GetEncryptionSummary: vi.fn().mockResolvedValue(null),
  SaveEmbeddedFileToFile: vi.fn().mockResolvedValue(''),
  DiffDocuments: vi.fn().mockResolvedValue({ root: null, summary: {} }),
  GetPageIndex: vi.fn().mockResolvedValue([]),
  GetImageIndex: vi.fn().mockResolvedValue([]),
  GetImagePages: vi.fn().mockResolvedValue([]),
  GetImagePageGroups: vi.fn().mockResolvedValue([]),
  GetContentStream: vi.fn().mockResolvedValue(null),
}));

vi.mock('./components/UpdateNotifier', () => ({
  UpdateNotifier: () => null,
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

function emitEvent(name: string, data: Record<string, unknown> = {}) {
  for (const handler of [...(eventHandlers[name] ?? [])]) handler({ data });
}

const catalogNode = {
  id: 'root',
  label: 'Catalog',
  rawKey: '',
  nodeType: 'dict',
  valueType: '',
  hasChildren: true,
  childCount: 0,
  iconHint: 'catalog',
  error: '',
};

const STRUCTURAL = 'This PDF has structural errors. Some objects may display incorrectly.';
const MISMATCH = 'Page tree has 2 page leaves but /Count says 3';
const structuralProblem = { code: 'parse-structural', severity: 'warning', message: STRUCTURAL };
const mismatchProblem = { code: 'page-count-mismatch', severity: 'warning', message: MISMATCH };

// openedDocuments.ts keeps module-level maps of released ids and paths, so
// every test uses its own ids and paths.
let n = 0;
function ids() {
  n += 1;
  return { a: `di-a${n}`, b: `di-b${n}`, fresh: `di-fresh${n}`, pathA: `/di/${n}/a.pdf`, pathB: `/di/${n}/b.pdf` };
}

/** GetDocumentProblems results keyed by tab id; a tab without an entry gets []. */
let problems: Record<string, unknown> = {};

function deliverOpen(tabId: string, filePath: string, extra: Record<string, unknown> = {}) {
  act(() => {
    emitEvent('document:opened', {
      tabId,
      fileName: filePath.split('/').pop(),
      filePath,
      pageCount: 1,
      rootNode: catalogNode,
      rootChildren: [],
      ...extra,
    });
  });
}

function docInfo(tabId: string, filePath: string, error = '') {
  return { tabId, fileName: filePath.split('/').pop(), filePath, pageCount: 0, fileSize: 10, error };
}

async function flush() {
  await act(async () => {
    await new Promise((r) => setTimeout(r, 0));
  });
}

function problemCallsFor(tabId: string) {
  return bindings.GetDocumentProblems.mock.calls.filter((c) => c[0] === tabId);
}

function issueBannerText() {
  return within(screen.getByTestId('document-issue-banner')).getByTestId('error-banner-message').textContent;
}

function warningBannerText() {
  const banner = screen.queryByTestId('warning-banner');
  return banner ? within(banner).getByTestId('error-banner-message').textContent ?? '' : '';
}

async function renderApp() {
  const { default: App } = await import('./App');
  render(<App />);
}

beforeEach(() => {
  for (const key of Object.keys(eventHandlers)) delete eventHandlers[key];
  (globalThis as Record<string, unknown>).ResizeObserver = MockResizeObserver;
  resetDocumentIssuesStore();
  problems = {};
  bindings.GetDocumentProblems.mockReset().mockImplementation((tabId: string) => {
    const r = problems[tabId];
    if (r instanceof Error) return Promise.reject(r);
    return Promise.resolve(r ?? []);
  });
  bindings.OpenFile.mockReset();
  bindings.OpenFileWithPassword.mockReset();
  bindings.OpenFileDialog.mockReset().mockResolvedValue([]);
  bindings.ConsumePendingOpenFiles.mockReset().mockResolvedValue([]);
  bindings.GetTreeRoot.mockReset().mockResolvedValue(catalogNode);
  bindings.GetChildren.mockReset().mockResolvedValue([]);
});

afterEach(() => {
  delete (globalThis as Record<string, unknown>).ResizeObserver;
});

describe('document problems check', () => {
  test('an opened tab id asks once; a repeated delivery does not ask again', async () => {
    const t = ids();
    await renderApp();
    deliverOpen(t.a, t.pathA);
    await waitFor(() => expect(problemCallsFor(t.a)).toHaveLength(1));
    deliverOpen(t.a, t.pathA);
    await flush();
    expect(problemCallsFor(t.a)).toHaveLength(1);
  });

  test('a background tab is asked too', async () => {
    const t = ids();
    await renderApp();
    deliverOpen(t.a, t.pathA);
    deliverOpen(t.b, t.pathB);
    await waitFor(() => {
      expect(problemCallsFor(t.a)).toHaveLength(1);
      expect(problemCallsFor(t.b)).toHaveLength(1);
    });
  });
});

describe('document issue banner', () => {
  test('a problem of the active tab shows the banner with the file name', async () => {
    const t = ids();
    problems[t.a] = [mismatchProblem];
    await renderApp();
    deliverOpen(t.a, t.pathA);
    await screen.findByTestId('document-issue-banner');
    expect(issueBannerText()).toBe(`a.pdf: ${MISMATCH}`);
    expect(screen.getByTestId('document-issue-banner')).toHaveAttribute('role', 'status');
  });

  test('the banner sits in the banner column above the tab strip', async () => {
    const t = ids();
    problems[t.a] = [mismatchProblem];
    await renderApp();
    deliverOpen(t.a, t.pathA);
    const banner = await screen.findByTestId('document-issue-banner');
    const column = document.querySelector('[data-file-drop-target]') as HTMLElement;
    const children = Array.from(column.children);
    expect(children).toContain(banner);
    const tabBar = children.find((c) => c.contains(screen.getByTestId(`tab-${t.a}`)));
    expect(tabBar).toBeDefined();
    expect(children.indexOf(banner)).toBeLessThan(children.indexOf(tabBar!));
  });

  test('a result that resolves before the tab first renders still shows the banner', async () => {
    const t = ids();
    bindings.GetDocumentProblems.mockImplementation(() => Promise.resolve([mismatchProblem]));
    await renderApp();
    deliverOpen(t.a, t.pathA);
    await screen.findByTestId('document-issue-banner');
    expect(issueBannerText()).toBe(`a.pdf: ${MISMATCH}`);
  });

  test('an empty result shows nothing', async () => {
    const t = ids();
    await renderApp();
    deliverOpen(t.a, t.pathA);
    await waitFor(() => expect(problemCallsFor(t.a)).toHaveLength(1));
    await flush();
    expect(screen.queryByTestId('document-issue-banner')).toBeNull();
  });

  test('a rejected check shows a warning naming the failure', async () => {
    const t = ids();
    problems[t.a] = new Error('document not found');
    await renderApp();
    deliverOpen(t.a, t.pathA);
    await screen.findByTestId('document-issue-banner');
    expect(issueBannerText()).toBe('a.pdf: Could not check the document for problems: document not found');
    expect(within(screen.getByTestId('document-issue-banner')).getByRole('button', { name: 'Dismiss warning' })).toBeInTheDocument();
  });

  test('the banner follows the active tab and leaves on a clean tab', async () => {
    const t = ids();
    problems[t.a] = [mismatchProblem];
    await renderApp();
    deliverOpen(t.a, t.pathA);
    await screen.findByTestId('document-issue-banner');

    deliverOpen(t.b, t.pathB);
    await waitFor(() => expect(problemCallsFor(t.b)).toHaveLength(1));
    await flush();
    expect(screen.queryByTestId('document-issue-banner')).toBeNull();

    fireEvent.mouseDown(screen.getByTestId(`tab-${t.a}`));
    await screen.findByTestId('document-issue-banner');
    expect(issueBannerText()).toBe(`a.pdf: ${MISMATCH}`);
  });

  test('dismiss hides the banner for that tab only and it stays dismissed on return', async () => {
    const t = ids();
    problems[t.a] = [mismatchProblem];
    problems[t.b] = [structuralProblem];
    await renderApp();
    deliverOpen(t.a, t.pathA);
    deliverOpen(t.b, t.pathB);
    await screen.findByTestId('document-issue-banner');
    expect(issueBannerText()).toBe(`b.pdf: ${STRUCTURAL}`);

    fireEvent.click(within(screen.getByTestId('document-issue-banner')).getByTestId('error-banner-dismiss'));
    expect(screen.queryByTestId('document-issue-banner')).toBeNull();

    fireEvent.mouseDown(screen.getByTestId(`tab-${t.a}`));
    await screen.findByTestId('document-issue-banner');
    expect(issueBannerText()).toBe(`a.pdf: ${MISMATCH}`);

    fireEvent.mouseDown(screen.getByTestId(`tab-${t.b}`));
    await flush();
    expect(screen.queryByTestId('document-issue-banner')).toBeNull();
  });

  test('a reload asks once for the new tab id and shows a dismissed banner again', async () => {
    const t = ids();
    problems[t.a] = [mismatchProblem];
    problems[t.fresh] = [mismatchProblem];
    await renderApp();
    deliverOpen(t.a, t.pathA);
    await screen.findByTestId('document-issue-banner');
    fireEvent.click(within(screen.getByTestId('document-issue-banner')).getByTestId('error-banner-dismiss'));
    expect(screen.queryByTestId('document-issue-banner')).toBeNull();

    bindings.OpenFile.mockResolvedValue(docInfo(t.fresh, t.pathA));
    act(() => emitEvent('document:reload-active'));
    await waitFor(() => expect(problemCallsFor(t.fresh)).toHaveLength(1));
    await screen.findByTestId('document-issue-banner');
    expect(issueBannerText()).toBe(`a.pdf: ${MISMATCH}`);
    expect(problemCallsFor(t.a)).toHaveLength(1);
  });

  test('a result that lands after its tab closed shows nothing', async () => {
    const t = ids();
    let resolveLate!: (v: unknown) => void;
    await renderApp();
    deliverOpen(t.a, t.pathA);
    bindings.GetDocumentProblems.mockImplementation((tabId: string) =>
      tabId === t.b ? new Promise((r) => { resolveLate = r; }) : Promise.resolve([]),
    );
    deliverOpen(t.b, t.pathB);
    await waitFor(() => expect(problemCallsFor(t.b)).toHaveLength(1));

    fireEvent.click(screen.getByTestId(`tab-close-${t.b}`));
    await waitFor(() => expect(screen.queryByTestId(`tab-${t.b}`)).toBeNull());

    resolveLate([mismatchProblem]);
    await flush();
    expect(screen.queryByTestId('document-issue-banner')).toBeNull();
  });
});

describe('the structural-errors warning is shown once, in the document issue banner', () => {
  test('open button: the open result error is not shown in warning-banner', async () => {
    const t = ids();
    problems[t.a] = [structuralProblem];
    bindings.OpenFileDialog.mockResolvedValue([t.pathA]);
    bindings.OpenFile.mockResolvedValue(docInfo(t.a, t.pathA, STRUCTURAL));
    await renderApp();

    fireEvent.click(screen.getByTestId('open-file-button'));
    await screen.findByTestId('document-issue-banner');
    expect(issueBannerText()).toBe(`a.pdf: ${STRUCTURAL}`);
    expect(warningBannerText()).not.toContain(STRUCTURAL);
  });

  test('Go-side open: the structural warning comes from the problems check and the advisory keeps warning-banner', async () => {
    const t = ids();
    const ADVISORY = 'Skipped 1 file that is not a PDF: notes.txt';
    problems[t.a] = [structuralProblem];
    await renderApp();
    deliverOpen(t.a, t.pathA, { warning: ADVISORY });

    await screen.findByTestId('document-issue-banner');
    expect(issueBannerText()).toBe(`a.pdf: ${STRUCTURAL}`);
    expect(warningBannerText()).toBe(ADVISORY);
  });

  test('batch open: every file with the structural warning gets its own banner and warning-banner never shows it', async () => {
    const t = ids();
    problems[t.a] = [structuralProblem];
    problems[t.b] = [structuralProblem];
    bindings.OpenFileDialog.mockResolvedValue([t.pathA, t.pathB]);
    bindings.OpenFile.mockImplementation((path: string) =>
      Promise.resolve(path === t.pathA ? docInfo(t.a, t.pathA, STRUCTURAL) : docInfo(t.b, t.pathB, STRUCTURAL)),
    );
    await renderApp();

    fireEvent.click(screen.getByTestId('open-file-button'));
    await waitFor(() => expect(problemCallsFor(t.b)).toHaveLength(1));
    await waitFor(() => expect(issueBannerText()).toBe(`b.pdf: ${STRUCTURAL}`));
    expect(warningBannerText()).not.toContain(STRUCTURAL);

    fireEvent.mouseDown(screen.getByTestId(`tab-${t.a}`));
    await waitFor(() => expect(issueBannerText()).toBe(`a.pdf: ${STRUCTURAL}`));
    expect(warningBannerText()).not.toContain(STRUCTURAL);
  });

  test('password path: the structural warning shows in the banner and the Go-side advisory keeps warning-banner', async () => {
    const t = ids();
    const ADVISORY = 'Skipped 1 file that is not a PDF: notes.txt';
    problems[t.a] = [structuralProblem];
    bindings.OpenFileWithPassword.mockResolvedValue(docInfo(t.a, t.pathA, STRUCTURAL));
    await renderApp();

    act(() => {
      emitEvent('document:error', { message: 'encrypted PDF: password required', passwordRequired: true, filePath: t.pathA, warning: ADVISORY });
    });
    const dialog = await screen.findByRole('dialog');
    fireEvent.change(dialog.querySelector('input') as HTMLInputElement, { target: { value: 'secret' } });
    fireEvent.click(within(dialog).getByRole('button', { name: 'Open' }));

    await screen.findByTestId('document-issue-banner');
    expect(issueBannerText()).toBe(`a.pdf: ${STRUCTURAL}`);
    expect(warningBannerText()).toBe(ADVISORY);
  });

  test('cold-start drain: a file with the structural warning shows the banner', async () => {
    const t = ids();
    problems[t.a] = [structuralProblem];
    bindings.ConsumePendingOpenFiles.mockResolvedValue([t.pathA]);
    bindings.OpenFile.mockResolvedValue(docInfo(t.a, t.pathA, STRUCTURAL));
    await renderApp();

    await screen.findByTestId('document-issue-banner');
    expect(issueBannerText()).toBe(`a.pdf: ${STRUCTURAL}`);
    expect(warningBannerText()).not.toContain(STRUCTURAL);
  });

  test('reload: the reloaded file structural warning is not shown in warning-banner', async () => {
    const t = ids();
    problems[t.fresh] = [structuralProblem];
    await renderApp();
    deliverOpen(t.a, t.pathA);
    await waitFor(() => expect(problemCallsFor(t.a)).toHaveLength(1));

    bindings.OpenFile.mockResolvedValue(docInfo(t.fresh, t.pathA, STRUCTURAL));
    act(() => emitEvent('document:reload-active'));
    await screen.findByTestId('document-issue-banner');
    expect(issueBannerText()).toBe(`a.pdf: ${STRUCTURAL}`);
    expect(warningBannerText()).not.toContain(STRUCTURAL);
  });

  test('switching to a clean tab removes the structural-errors banner', async () => {
    const t = ids();
    problems[t.a] = [structuralProblem];
    bindings.OpenFileDialog.mockResolvedValue([t.pathA]);
    bindings.OpenFile.mockResolvedValue(docInfo(t.a, t.pathA, STRUCTURAL));
    await renderApp();
    fireEvent.click(screen.getByTestId('open-file-button'));
    await screen.findByTestId('document-issue-banner');

    deliverOpen(t.b, t.pathB);
    await waitFor(() => expect(problemCallsFor(t.b)).toHaveLength(1));
    await flush();
    expect(screen.queryByTestId('document-issue-banner')).toBeNull();
    expect(warningBannerText()).not.toContain(STRUCTURAL);
  });
});
