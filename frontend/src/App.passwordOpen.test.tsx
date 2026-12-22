/**
 * Opening a PDF that needs a password from every app-level path: the empty
 * state's Open button, the cold-start pending-open drain, a Go-side open that
 * reports document:error with passwordRequired (alone or in a Go-side batch),
 * and Reload from Disk. Each
 * path shows the password dialog App mounts; the right password opens the
 * file, Cancel leaves the app as it was with no error and no opening
 * indicator.
 *
 * The typed password must never reach localStorage, any console method or
 * the app state.
 *
 * The real EmptyState, ReloadToast and PasswordDialog render; MainLayout,
 * TabBar and ErrorBanner are stubs, and UpdateNotifier is replaced by a probe
 * that records the app state.
 *
 * Run: cd frontend && npx vitest run src/App.passwordOpen.test.tsx
 */
import { render, screen, act, waitFor, fireEvent, within } from '@testing-library/react';
import { describe, test, expect, vi, beforeEach, afterEach, type MockInstance } from 'vitest';
import type { AppState } from './hooks/useDocumentState';
import { resetDiskStatusStore } from './lib/diskStatusStore';
import App from './App';

type EventHandler = (event: { data: Record<string, unknown> }) => void;
const eventHandlers: Record<string, EventHandler[]> = {};

vi.mock('@wailsio/runtime', () => ({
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
  Screens: { GetAll: vi.fn().mockResolvedValue(null) },
  Window: {
    SetSize: vi.fn().mockResolvedValue(undefined),
    SetPosition: vi.fn().mockResolvedValue(undefined),
    Position: vi.fn().mockResolvedValue({ x: 0, y: 0 }),
    Size: vi.fn().mockResolvedValue({ width: 800, height: 600 }),
  },
}));

const bindings = vi.hoisted(() => ({
  OpenFile: vi.fn(),
  OpenFileWithPassword: vi.fn(),
  OpenFileDialog: vi.fn(),
  ConsumePendingOpenFiles: vi.fn(),
  RecordRecentFile: vi.fn(),
  GetTreeRoot: vi.fn(),
  GetChildren: vi.fn(),
  CloseDocument: vi.fn(),
  GetDiskStatus: vi.fn(),
}));

vi.mock('../bindings/unidoc-pdf-debugger/internal/pdfservice/pdfservice.js', () => ({
  OpenFile: (...a: unknown[]) => bindings.OpenFile(...a),
  OpenFileWithPassword: (...a: unknown[]) => bindings.OpenFileWithPassword(...a),
  OpenFileDialog: (...a: unknown[]) => bindings.OpenFileDialog(...a),
  ConsumePendingOpenFiles: (...a: unknown[]) => bindings.ConsumePendingOpenFiles(...a),
  RecordRecentFile: (...a: unknown[]) => bindings.RecordRecentFile(...a),
  GetTreeRoot: (...a: unknown[]) => bindings.GetTreeRoot(...a),
  GetChildren: (...a: unknown[]) => bindings.GetChildren(...a),
  CloseDocument: (...a: unknown[]) => bindings.CloseDocument(...a),
  GetDiskStatus: (...a: unknown[]) => bindings.GetDiskStatus(...a),
  Validate: vi.fn().mockResolvedValue({ profile: 'pdfcpu', summary: { errors: 0, warnings: 0, info: 0 }, problems: [], disclaimer: '', scope: '', rules: [] }),
  GetDocumentProblems: vi.fn().mockResolvedValue([]),
  SetWatchedTabs: vi.fn().mockResolvedValue(undefined),
  GetObjectDetail: vi.fn(),
  GetContentStream: vi.fn(),
  GetAncestorPath: vi.fn(),
}));

const probe = vi.hoisted(() => ({ state: null as AppState | null }));

vi.mock('./components/UpdateNotifier', async () => {
  const { useAppState } = await import('./hooks/useDocumentState');
  return {
    UpdateNotifier: () => {
      probe.state = useAppState();
      return null;
    },
  };
});
vi.mock('./components/MainLayout', () => ({
  MainLayout: () => <div data-testid="main-layout">Layout</div>,
}));
vi.mock('./components/TabBar', () => ({
  TabBar: () => <div data-testid="tab-bar">Tabs</div>,
}));
vi.mock('./components/ErrorBanner', () => ({
  ErrorBanner: ({ message }: { message: string }) => <div data-testid="error-banner">{message}</div>,
}));

const SECRET = 'Zq7-dialog-secret-4u';
const WRONG = 'Wq2-typed-wrong-8k';

const catalogNode = {
  id: 'root',
  label: 'Catalog',
  rawKey: '',
  nodeType: 'dict',
  valueType: '',
  hasChildren: true,
  childCount: 1,
  iconHint: 'catalog',
  error: '',
};

// openedDocuments.ts keeps module-level maps of released ids and paths, so
// every test uses its own ids and paths.
let n = 0;
function ids() {
  n += 1;
  return { a: `a${n}`, locked: `locked${n}`, fresh: `fresh${n}`, pathA: `/docs/${n}/a.pdf`, lockedPath: `/docs/${n}/locked.pdf` };
}

function docInfo(tabId: string, filePath: string) {
  return { tabId, fileName: filePath.split('/').pop(), filePath, pageCount: 1, fileSize: 2048, error: '', authenticatedAs: 'user' };
}

function backendError(message: string) {
  return new Error(JSON.stringify({ message, cause: {}, kind: 'RuntimeError' }));
}

function emitEvent(name: string, data: Record<string, unknown> = {}) {
  act(() => {
    for (const handler of [...(eventHandlers[name] ?? [])]) handler({ data });
  });
}

function deliverOpen(tabId: string, filePath: string) {
  emitEvent('document:opened', { tabId, fileName: filePath.split('/').pop(), filePath, pageCount: 1, rootNode: catalogNode, rootChildren: [] });
}

async function passwordDialog(fileName: string) {
  const d = await screen.findByRole('dialog');
  expect(d).toHaveTextContent(fileName);
  return d;
}

function typeAndOpen(d: HTMLElement, value: string) {
  fireEvent.change(d.querySelector('input') as HTMLInputElement, { target: { value } });
  fireEvent.click(within(d).getByRole('button', { name: 'Open' }));
}

function cancel(d: HTMLElement) {
  fireEvent.click(within(d).getByRole('button', { name: 'Cancel' }));
}

function tabIds(): string[] {
  return (probe.state?.tabs ?? []).map((t) => t.tabId);
}

/** Expects the app to look untouched after a cancelled password prompt. */
async function expectNothingHappened(expectedTabs: string[]) {
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
  await waitFor(() => expect(probe.state?.isOpening).toBe(false));
  expect(tabIds()).toEqual(expectedTabs);
  expect(probe.state?.documentError ?? null).toBeNull();
  expect(screen.queryByTestId('error-banner')).not.toBeInTheDocument();
  expect(screen.queryByTestId('empty-state-loading')).not.toBeInTheDocument();
}

const consoleMethods = ['log', 'info', 'warn', 'error', 'debug', 'trace'] as const;
let spies: MockInstance[] = [];

function text(arg: unknown): string {
  if (typeof arg === 'string') return arg;
  if (arg instanceof Error) return `${arg.message}\n${arg.stack ?? ''}`;
  try {
    return JSON.stringify(arg) ?? String(arg);
  } catch {
    return String(arg);
  }
}

beforeEach(() => {
  for (const key of Object.keys(eventHandlers)) delete eventHandlers[key];
  for (const fn of Object.values(bindings)) fn.mockReset();
  bindings.ConsumePendingOpenFiles.mockResolvedValue([]);
  bindings.RecordRecentFile.mockResolvedValue(undefined);
  bindings.CloseDocument.mockResolvedValue(undefined);
  bindings.GetTreeRoot.mockResolvedValue(catalogNode);
  bindings.GetChildren.mockResolvedValue([]);
  resetDiskStatusStore();
  probe.state = null;
  spies = [vi.spyOn(window.localStorage, 'setItem'), ...consoleMethods.map((m) => vi.spyOn(console, m))];
});

afterEach(() => {
  for (const spy of spies) {
    for (const call of spy.mock.calls) {
      const joined = call.map(text).join(' ');
      expect(joined).not.toContain(SECRET);
      expect(joined).not.toContain(WRONG);
    }
  }
  const state = JSON.stringify(probe.state);
  expect(state).not.toContain(SECRET);
  expect(state).not.toContain(WRONG);
  for (const spy of spies) spy.mockRestore();
});

describe('empty state Open', () => {
  test('a file that needs a password asks for it, opens the tab with the right one and records it in Open Recent', async () => {
    const t = ids();
    bindings.OpenFileDialog.mockResolvedValue([t.lockedPath]);
    bindings.OpenFile.mockRejectedValue(backendError('encrypted PDF: password required'));
    bindings.OpenFileWithPassword
      .mockRejectedValueOnce(backendError('encrypted PDF: wrong password'))
      .mockResolvedValueOnce(docInfo(t.locked, t.lockedPath));
    render(<App />);

    fireEvent.click(screen.getByTestId('open-file-button'));
    const d = await passwordDialog('locked.pdf');
    typeAndOpen(d, WRONG);
    await waitFor(() => expect(screen.getByRole('dialog')).toHaveTextContent('Wrong password'));
    typeAndOpen(screen.getByRole('dialog'), SECRET);

    await waitFor(() => expect(tabIds()).toEqual([t.locked]));
    expect(bindings.OpenFileWithPassword).toHaveBeenLastCalledWith(t.lockedPath, SECRET);
    expect(bindings.RecordRecentFile).toHaveBeenCalledTimes(1);
    expect(bindings.RecordRecentFile).toHaveBeenCalledWith(t.lockedPath);
    expect(probe.state?.documentError ?? null).toBeNull();
  });

  test('Cancel opens no tab, shows no error and clears the opening indicator', async () => {
    const t = ids();
    bindings.OpenFileDialog.mockResolvedValue([t.lockedPath]);
    bindings.OpenFile.mockRejectedValue(backendError('encrypted PDF: password required'));
    render(<App />);

    fireEvent.click(screen.getByTestId('open-file-button'));
    cancel(await passwordDialog('locked.pdf'));

    await expectNothingHappened([]);
    expect(screen.getByTestId('open-file-button')).toBeInTheDocument();
    expect(bindings.OpenFileWithPassword).not.toHaveBeenCalled();
    expect(bindings.RecordRecentFile).not.toHaveBeenCalled();
  });
});

describe('cold-start pending opens', () => {
  test('a pending file that needs a password asks for it and opens with the right one', async () => {
    const t = ids();
    bindings.ConsumePendingOpenFiles.mockResolvedValue([t.lockedPath]);
    bindings.OpenFile.mockRejectedValue(backendError('encrypted PDF: password required'));
    bindings.OpenFileWithPassword.mockResolvedValue(docInfo(t.locked, t.lockedPath));
    render(<App />);

    typeAndOpen(await passwordDialog('locked.pdf'), SECRET);

    await waitFor(() => expect(tabIds()).toEqual([t.locked]));
    expect(bindings.OpenFileWithPassword).toHaveBeenCalledWith(t.lockedPath, SECRET);
    expect(bindings.RecordRecentFile).toHaveBeenCalledTimes(1);
    expect(bindings.RecordRecentFile).toHaveBeenCalledWith(t.lockedPath);
  });

  test('Cancel opens no tab, shows no error and clears the opening indicator', async () => {
    const t = ids();
    bindings.ConsumePendingOpenFiles.mockResolvedValue([t.lockedPath]);
    bindings.OpenFile.mockRejectedValue(backendError('encrypted PDF: password required'));
    render(<App />);

    cancel(await passwordDialog('locked.pdf'));

    await expectNothingHappened([]);
    expect(bindings.RecordRecentFile).not.toHaveBeenCalled();
  });
});

describe('Go-side open reporting password required', () => {
  test('document:error with passwordRequired asks, opens the document, fetches its tree and records it once', async () => {
    const t = ids();
    bindings.OpenFileWithPassword.mockResolvedValue(docInfo(t.locked, t.lockedPath));
    render(<App />);

    emitEvent('document:load-start', { fileName: 'locked.pdf' });
    emitEvent('document:error', { message: 'encrypted PDF: password required', passwordRequired: true, filePath: t.lockedPath });
    typeAndOpen(await passwordDialog('locked.pdf'), SECRET);

    await waitFor(() => expect(tabIds()).toEqual([t.locked]));
    expect(bindings.OpenFile).not.toHaveBeenCalled();
    expect(bindings.OpenFileWithPassword).toHaveBeenCalledWith(t.lockedPath, SECRET);
    expect(bindings.GetTreeRoot).toHaveBeenCalledWith(t.locked);
    expect(bindings.GetChildren).toHaveBeenCalledWith(t.locked, 'root');
    expect(bindings.RecordRecentFile).toHaveBeenCalledTimes(1);
    expect(bindings.RecordRecentFile).toHaveBeenCalledWith(t.lockedPath);
    expect(probe.state?.isOpening).toBe(false);
    expect(screen.queryByTestId('error-banner')).not.toBeInTheDocument();
  });

  test('Cancel clears the opening indicator and changes nothing else', async () => {
    const t = ids();
    render(<App />);

    emitEvent('document:load-start', { fileName: 'locked.pdf' });
    emitEvent('document:error', { message: 'encrypted PDF: password required', passwordRequired: true, filePath: t.lockedPath });
    cancel(await passwordDialog('locked.pdf'));

    await expectNothingHappened([]);
    expect(bindings.RecordRecentFile).not.toHaveBeenCalled();
  });

  test('document:error without passwordRequired still shows the mapped error and no dialog', async () => {
    render(<App />);

    emitEvent('document:error', { message: 'encrypted PDF: wrong password' });

    await waitFor(() =>
      expect(screen.getByTestId('error-banner')).toHaveTextContent('This PDF could not be opened. The password is wrong.'),
    );
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  test('an unsupported security handler shows its message', async () => {
    render(<App />);

    emitEvent('document:error', { message: 'encrypted PDF: unsupported security handler' });

    await waitFor(() =>
      expect(screen.getByTestId('error-banner')).toHaveTextContent(
        'This PDF could not be opened. It uses an encryption method pdfdebug does not support.',
      ),
    );
  });

  test('a batch advisory on a failed open is shown after the error message', async () => {
    render(<App />);

    emitEvent('document:error', {
      message: 'encrypted PDF: wrong password',
      warning: '1 unsupported file could not be opened',
    });

    await waitFor(() =>
      expect(screen.getByTestId('error-banner')).toHaveTextContent(
        'This PDF could not be opened. The password is wrong. 1 unsupported file could not be opened',
      ),
    );
  });
});

describe('Go-side batch with a file that needs a password', () => {
  test('the dialog waits for document:batch-complete, then opens the file and shows the batch advisory', async () => {
    const t = ids();
    const advisory = '1 unsupported file could not be opened';
    bindings.OpenFileWithPassword.mockResolvedValue(docInfo(t.locked, t.lockedPath));
    render(<App />);

    emitEvent('document:batch-start', { total: 2 });
    emitEvent('document:error', {
      message: 'encrypted PDF: password required',
      passwordRequired: true,
      filePath: t.lockedPath,
      warning: advisory,
      inBatch: true,
    });
    await act(async () => {});
    expect(screen.queryByTestId('password-dialog')).not.toBeInTheDocument();

    emitEvent('document:batch-complete');
    typeAndOpen(await passwordDialog('locked.pdf'), SECRET);

    await waitFor(() => expect(tabIds()).toEqual([t.locked]));
    expect(bindings.OpenFileWithPassword).toHaveBeenCalledWith(t.lockedPath, SECRET);
    expect(bindings.RecordRecentFile).toHaveBeenCalledWith(t.lockedPath);
    expect(JSON.stringify(probe.state?.documentWarning)).toContain(advisory);
  });

  test('a cancelled batch drops the file without asking', async () => {
    const t = ids();
    render(<App />);

    emitEvent('document:batch-start', { total: 2 });
    emitEvent('document:error', { message: 'encrypted PDF: password required', passwordRequired: true, filePath: t.lockedPath, inBatch: true });
    fireEvent.click(await screen.findByTestId('batch-open-cancel'));
    emitEvent('document:batch-complete');
    await act(async () => {});

    expect(screen.queryByTestId('password-dialog')).not.toBeInTheDocument();
    expect(bindings.OpenFileWithPassword).not.toHaveBeenCalled();
    expect(tabIds()).toEqual([]);
  });

  test('a single open that needs a password during a batch asks at once and survives a batch cancel', async () => {
    const t = ids();
    render(<App />);

    emitEvent('document:batch-start', { total: 3 });
    emitEvent('document:error', { message: 'encrypted PDF: password required', passwordRequired: true, filePath: t.lockedPath });
    const dialog = await passwordDialog('locked.pdf');
    fireEvent.click(await screen.findByTestId('batch-open-cancel'));
    emitEvent('document:batch-complete');
    await act(async () => {});

    expect(dialog).toBeInTheDocument();
  });

  test('the batch advisory stays when the password dialog is cancelled', async () => {
    const t = ids();
    const advisory = '2 unsupported files could not be opened';
    render(<App />);

    emitEvent('document:batch-start', { total: 2 });
    emitEvent('document:error', {
      message: 'encrypted PDF: password required',
      passwordRequired: true,
      filePath: t.lockedPath,
      warning: advisory,
      inBatch: true,
    });
    emitEvent('document:batch-complete');
    cancel(await passwordDialog('locked.pdf'));

    await waitFor(() => expect(JSON.stringify(probe.state?.documentWarning)).toContain(advisory));
    expect(tabIds()).toEqual([]);
  });

  test('the batch advisory stays when the open fails', async () => {
    const t = ids();
    const advisory = '2 unsupported files could not be opened';
    bindings.OpenFileWithPassword.mockRejectedValue(backendError('malformed PDF: bad xref'));
    render(<App />);

    emitEvent('document:batch-start', { total: 2 });
    emitEvent('document:error', {
      message: 'encrypted PDF: password required',
      passwordRequired: true,
      filePath: t.lockedPath,
      warning: advisory,
      inBatch: true,
    });
    emitEvent('document:batch-complete');
    typeAndOpen(await passwordDialog('locked.pdf'), SECRET);

    await waitFor(() => expect(screen.getByTestId('error-banner')).toHaveTextContent(advisory));
  });
});

describe('reload of a file that needs a password', () => {
  test('asks again; Cancel keeps the old tab and sets no error', async () => {
    const t = ids();
    render(<App />);
    deliverOpen(t.a, t.pathA);
    bindings.OpenFile.mockRejectedValue(backendError('encrypted PDF: password required'));

    emitEvent('document:reload-active');
    cancel(await passwordDialog('a.pdf'));

    await expectNothingHappened([t.a]);
    expect(probe.state?.activeTabId).toBe(t.a);
    expect(bindings.CloseDocument).not.toHaveBeenCalledWith(t.a);
    expect(bindings.OpenFileWithPassword).not.toHaveBeenCalled();
  });

  test('the right password replaces the tab', async () => {
    const t = ids();
    render(<App />);
    deliverOpen(t.a, t.pathA);
    bindings.OpenFile.mockRejectedValue(backendError('encrypted PDF: password required'));
    bindings.OpenFileWithPassword.mockResolvedValue(docInfo(t.fresh, t.pathA));

    emitEvent('document:reload-active');
    typeAndOpen(await passwordDialog('a.pdf'), SECRET);

    await waitFor(() => expect(tabIds()).toEqual([t.fresh]));
    expect(bindings.OpenFileWithPassword).toHaveBeenCalledWith(t.pathA, SECRET);
    expect(bindings.CloseDocument).toHaveBeenCalledWith(t.a);
    expect(bindings.RecordRecentFile).not.toHaveBeenCalled();
  });

  test('a file the empty password opens reloads with no dialog', async () => {
    const t = ids();
    render(<App />);
    deliverOpen(t.a, t.pathA);
    bindings.OpenFile.mockResolvedValue(docInfo(t.fresh, t.pathA));

    emitEvent('document:reload-active');

    await waitFor(() => expect(tabIds()).toEqual([t.fresh]));
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(bindings.OpenFileWithPassword).not.toHaveBeenCalled();
  });
});
