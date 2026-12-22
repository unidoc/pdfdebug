/**
 * Re-opening an open file: backend cleanup.
 *
 * When a document:opened event arrives with the same filePath as an existing
 * tab, the reducer replaces that tab in place with the new parse, so the
 * component layer frees the replaced tab id's backend document via
 * CloseDocument and keeps the new one.
 *
 * Annotation: The OS file association path in main.go calls openFileAndEmit,
 * which emits the same document:opened event tested here. The frontend event
 * listener dispatches OPEN_DOCUMENT regardless of the originating open path
 * (menu, drag-and-drop, or file association). No separate test is needed for
 * the file association event flow.
 *
 * Run: cd frontend && npx vitest run src/App.test.tsx
 */
import { render, screen, act, waitFor } from '@testing-library/react';
import { describe, test, expect, vi, beforeEach } from 'vitest';

// Capture event handlers registered via Events.On so we can simulate events
type EventHandler = (event: { data: Record<string, unknown> }) => void;
const eventHandlers: Record<string, EventHandler[]> = {};

vi.mock('@wailsio/runtime', () => ({
  Events: {
    On: (name: string, handler: EventHandler) => {
      if (!eventHandlers[name]) eventHandlers[name] = [];
      eventHandlers[name].push(handler);
      // Return unsubscribe function
      return () => {
        const idx = eventHandlers[name]?.indexOf(handler) ?? -1;
        if (idx >= 0) eventHandlers[name].splice(idx, 1);
      };
    },
    Emit: vi.fn(),
  },
}));

// Mock CloseDocument so we can assert which tab id is freed
const mockCloseDocument = vi.fn().mockResolvedValue(undefined);

vi.mock(
  '../bindings/unidoc-pdf-debugger/internal/pdfservice/pdfservice.js',
  () => ({
    OpenFile: vi.fn(),
    Validate: vi.fn().mockResolvedValue({ profile: 'pdfcpu', summary: { errors: 0, warnings: 0, info: 0 }, problems: [], disclaimer: '', scope: '', rules: [] }),
    GetDocumentProblems: vi.fn().mockResolvedValue([]),
    SetWatchedTabs: vi.fn().mockResolvedValue(undefined),
    GetTreeRoot: vi.fn(),
    GetChildren: vi.fn(),
    CloseDocument: (...args: unknown[]) => mockCloseDocument(...args),
    OpenFileDialog: vi.fn(),
    GetObjectDetail: vi.fn(),
    GetContentStream: vi.fn(),
    GetAncestorPath: vi.fn(),
    // Harness gap: ConsumePendingOpenFiles was missing from this mock,
    // emitting 10 unhandled errors per run. Stubbed here so the cold-start drain
    // resolves cleanly (closes the pre-existing gap).
    ConsumePendingOpenFiles: vi.fn().mockResolvedValue([]),
    // New bound methods: mocked so DetailPanel's new tabs never widen
    // the gap.
    GetEmbeddedFiles: vi.fn().mockResolvedValue({ files: [] }),
    GetEmbeddedFileBytes: vi.fn().mockResolvedValue(''),
    GetDocumentMetadata: vi.fn().mockResolvedValue({ info: {}, xmp: '', warning: '' }),
    SaveEmbeddedFileToFile: vi.fn().mockResolvedValue(''),
    // The Diff tab imports DiffDocuments; stubbed so the factory
    // never throws on the new export (the picker only calls it after a second
    // file is chosen).
    DiffDocuments: vi.fn().mockResolvedValue({ root: null, summary: {} }),
    GetPageIndex: vi.fn(),
    GetImageIndex: vi.fn(),
    GetImagePages: vi.fn(),
    GetImagePageGroups: vi.fn(),
  })
);

// Mock child components to avoid pulling in the full tree
vi.mock('./components/EmptyState', () => ({
  EmptyState: () => <div data-testid="empty-state">Empty</div>,
}));
vi.mock('./components/MainLayout', () => ({
  MainLayout: () => <div data-testid="main-layout">Layout</div>,
}));
vi.mock('./components/ErrorBanner', () => ({
  ErrorBanner: ({ message }: { message: string }) => (
    <div data-testid="error-banner">{message}</div>
  ),
}));
vi.mock('./components/TabBar', () => ({
  TabBar: () => <div data-testid="tab-bar">Tabs</div>,
}));
vi.mock('./components/UpdateNotifier', () => ({
  UpdateNotifier: () => null,
}));

// Helper: emit a simulated Wails event
function emitEvent(name: string, data: Record<string, unknown>) {
  const handlers = eventHandlers[name] ?? [];
  for (const handler of handlers) {
    handler({ data });
  }
}

const catalogNode = {
  id: 'root',
  label: 'Catalog',
  rawKey: '',
  nodeType: 'dict',
  valueType: '',
  hasChildren: true,
  childCount: 2,
  iconHint: 'catalog',
  error: '',
};

describe('re-opening an open file frees the replaced document', () => {
  beforeEach(() => {
    // Clear event handlers between tests
    for (const key of Object.keys(eventHandlers)) {
      delete eventHandlers[key];
    }
    mockCloseDocument.mockClear();
  });

  test('opening the same file twice closes the old tab id, not the new one', async () => {
    // Dynamic import to ensure mocks are in place
    const { default: App } = await import('./App');

    render(<App />);

    // First open: creates tab-1 for /path/to/test.pdf
    act(() => {
      emitEvent('document:opened', {
        tabId: 'tab-1',
        fileName: 'test.pdf',
        filePath: '/path/to/test.pdf',
        rootNode: catalogNode,
        rootChildren: [],
      });
    });

    // Verify tab was created (main layout should render)
    await waitFor(() => {
      expect(screen.getByTestId('main-layout')).toBeInTheDocument();
    });

    // Second open: same filePath but new tabId
    act(() => {
      emitEvent('document:opened', {
        tabId: 'tab-duplicate',
        fileName: 'test.pdf',
        filePath: '/path/to/test.pdf',
        rootNode: catalogNode,
        rootChildren: [],
      });
    });

    // The reducer replaces tab-1 with tab-duplicate in place, so tab-1's
    // backend document is the stale one.
    await waitFor(() => {
      expect(mockCloseDocument).toHaveBeenCalledWith('tab-1');
    });
    expect(mockCloseDocument).not.toHaveBeenCalledWith('tab-duplicate');
  });

  test('two opens of the same file before a re-render still close the first', async () => {
    const { default: App } = await import('./App');
    render(<App />);

    act(() => {
      for (const tabId of ['tab-a1', 'tab-a2']) {
        emitEvent('document:opened', {
          tabId,
          fileName: 'same.pdf',
          filePath: '/path/to/same.pdf',
          rootNode: catalogNode,
          rootChildren: [],
        });
      }
    });

    await waitFor(() => {
      expect(mockCloseDocument).toHaveBeenCalledWith('tab-a1');
    });
    expect(mockCloseDocument).not.toHaveBeenCalledWith('tab-a2');
  });
});
