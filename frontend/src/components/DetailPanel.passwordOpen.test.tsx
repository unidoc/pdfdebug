/**
 * Pick file and Compare with File on Disk in the Diff tab open through the
 * same password prompt as every other open. A cancelled prompt leaves the
 * Diff view as it was; the right password opens the file as the Diff right
 * side. requestPassword is stubbed here: the dialog itself is mounted by App.
 *
 * Run: cd frontend && npx vitest run src/components/DetailPanel.passwordOpen.test.tsx
 */
import { render, screen, act, waitFor, within, fireEvent } from '@testing-library/react';
import { describe, test, expect, vi, beforeEach, afterEach, type MockInstance } from 'vitest';
import type { Dispatch } from 'react';
import { AppProvider, useAppState, useAppDispatch, type AppAction, type AppState } from '../hooks/useDocumentState';
import { applyDiskStatusEvent, resetDiskStatusStore } from '../lib/diskStatusStore';
import { DetailPanel } from './DetailPanel';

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

type EventHandler = (event: { data: Record<string, unknown> }) => void;
const handlers = vi.hoisted(() => ({} as Record<string, ((e: { data: Record<string, unknown> }) => void)[]>));

vi.mock('@wailsio/runtime', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@wailsio/runtime')>()),
  Events: {
    On: (name: string, handler: EventHandler) => {
      (handlers[name] ??= []).push(handler);
      return () => {
        const i = handlers[name]?.indexOf(handler) ?? -1;
        if (i >= 0) handlers[name].splice(i, 1);
      };
    },
    Emit: vi.fn(),
  },
}));

const prompt = vi.hoisted(() => ({ requestPassword: vi.fn() }));
vi.mock('../lib/passwordPrompt', () => ({
  requestPassword: (...a: unknown[]) => prompt.requestPassword(...a),
}));

const b = vi.hoisted(() => ({
  OpenFile: vi.fn(),
  OpenFileWithPassword: vi.fn(),
  GetTreeRoot: vi.fn(),
  GetChildren: vi.fn(),
  CloseDocument: vi.fn(),
  GetSignatures: vi.fn(),
  GetDiskStatus: vi.fn(),
  DiffDocuments: vi.fn(),
  OpenFileDialog: vi.fn(),
}));

vi.mock('../../bindings/unidoc-pdf-debugger/internal/pdfservice/pdfservice.js', () => ({
  OpenFile: (...a: unknown[]) => b.OpenFile(...a),
  OpenFileWithPassword: (...a: unknown[]) => b.OpenFileWithPassword(...a),
  GetTreeRoot: (...a: unknown[]) => b.GetTreeRoot(...a),
  GetChildren: (...a: unknown[]) => b.GetChildren(...a),
  CloseDocument: (...a: unknown[]) => b.CloseDocument(...a),
  GetSignatures: (...a: unknown[]) => b.GetSignatures(...a),
  GetDiskStatus: (...a: unknown[]) => b.GetDiskStatus(...a),
  DiffDocuments: (...a: unknown[]) => b.DiffDocuments(...a),
  OpenFileDialog: (...a: unknown[]) => b.OpenFileDialog(...a),
  RecordRecentFile: vi.fn().mockResolvedValue(undefined),
  GetObjectDetail: vi.fn().mockResolvedValue(null),
  GetContentStream: vi.fn(),
  GetImageData: vi.fn(),
  DescribeImage: vi.fn().mockResolvedValue({ width: 0, height: 0, colorSpace: '', estimatedBytes: 0 }),
  SaveImageToFile: vi.fn().mockResolvedValue(''),
  GetReverseRefs: vi.fn().mockResolvedValue([]),
  GetFontView: vi.fn(),
  GetXRefTable: vi.fn().mockResolvedValue({ tabId: 'x', entries: [] }),
  GetPlainText: vi.fn().mockResolvedValue({ tabId: 'x', content: '', totalBytes: 0 }),
  GetPlainTextSize: vi.fn().mockResolvedValue(0),
  GetEmbeddedFiles: vi.fn().mockResolvedValue({ files: [] }),
  GetEmbeddedFileBytes: vi.fn(),
  GetDocumentMetadata: vi.fn().mockResolvedValue({ info: {}, xmp: '' }),
  SaveEmbeddedFileToFile: vi.fn(),
  Validate: vi.fn().mockResolvedValue({ problems: [], rules: [], scope: '' }),
}));

const SECRET = 'Zq7-compare-secret-2m';

// Submits SECRET to the requester's attempt, as the dialog does.
async function submitSecret(_fileName: string, attempt: (pw: string) => Promise<string | undefined>) {
  await attempt(SECRET);
  return SECRET;
}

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

const identicalDiff = {
  summary: {
    added: 0,
    removed: 0,
    changed: 0,
    pageCountLeft: 1,
    pageCountRight: 1,
    versionChanged: false,
    encryptionChanged: false,
    infoChanged: false,
    xmpChanged: false,
  },
  root: { path: '/Root', status: 'unchanged', kind: 'dict', changedKeys: [], leftSummary: '', rightSummary: '', children: [] },
};

let state: AppState;
let dispatch: Dispatch<AppAction>;
function Probe() {
  state = useAppState();
  dispatch = useAppDispatch();
  return null;
}

function mount() {
  render(
    <AppProvider>
      <Probe />
      <DetailPanel />
    </AppProvider>,
  );
}

let n = 0;
function ids() {
  n += 1;
  return { a: `a${n}`, other: `other${n}`, disk: `disk${n}`, pathA: `/docs/${n}/a.pdf`, lockedPath: `/docs/${n}/locked.pdf` };
}

function open(tabId: string, filePath: string) {
  act(() =>
    dispatch({
      type: 'OPEN_DOCUMENT',
      payload: { tabId, fileName: filePath.split('/').pop() ?? '', filePath, pageCount: 1, rootNode: catalogNode, rootChildren: [] },
    }),
  );
}

function backendError(message: string) {
  return new Error(JSON.stringify({ message, cause: {}, kind: 'RuntimeError' }));
}

function doc(tabId: string, filePath: string) {
  return { tabId, fileName: filePath.split('/').pop(), filePath, pageCount: 1, fileSize: 4096, error: '', authenticatedAs: 'user' };
}

function changedStatus() {
  const at = (h: number, m: number) => new Date(2026, 0, 12, h, m).getTime();
  return { state: 'changed', loadedModTime: at(14, 0), diskModTime: at(14, 5), diskSize: 4096 };
}

function clickCompare() {
  fireEvent.click(within(screen.getByTestId('stale-note')).getByRole('button', { name: 'Compare' }));
}

const consoleMethods = ['log', 'info', 'warn', 'error', 'debug', 'trace'] as const;
let spies: MockInstance[] = [];

beforeEach(() => {
  for (const key of Object.keys(handlers)) delete handlers[key];
  for (const fn of Object.values(b)) fn.mockReset();
  prompt.requestPassword.mockReset();
  b.CloseDocument.mockResolvedValue(undefined);
  b.GetSignatures.mockResolvedValue([]);
  b.GetTreeRoot.mockResolvedValue(catalogNode);
  b.GetChildren.mockResolvedValue([]);
  b.DiffDocuments.mockResolvedValue(identicalDiff);
  resetDiskStatusStore();
  spies = [vi.spyOn(window.localStorage, 'setItem'), ...consoleMethods.map((m) => vi.spyOn(console, m))];
});

function text(arg: unknown): string {
  if (typeof arg === 'string') return arg;
  if (arg instanceof Error) return `${arg.message}\n${arg.stack ?? ''}`;
  try {
    return JSON.stringify(arg) ?? String(arg);
  } catch {
    return String(arg);
  }
}

afterEach(() => {
  for (const spy of spies) {
    for (const call of spy.mock.calls) {
      expect(call.map(text).join(' ')).not.toContain(SECRET);
    }
    spy.mockRestore();
  }
  expect(JSON.stringify(state)).not.toContain(SECRET);
});

describe('Pick file in the Diff tab', () => {
  test('a file that needs a password asks for it; Cancel leaves the Diff view as it was', async () => {
    const t = ids();
    mount();
    open(t.a, t.pathA);
    b.OpenFileDialog.mockResolvedValue([t.lockedPath]);
    b.OpenFile.mockRejectedValue(backendError('encrypted PDF: password required'));
    prompt.requestPassword.mockResolvedValue(null);

    fireEvent.click(screen.getByTestId('detail-tab-diff'));
    fireEvent.click(await screen.findByTestId('diff-pick-file'));

    await waitFor(() => expect(prompt.requestPassword).toHaveBeenCalledTimes(1));
    expect(prompt.requestPassword.mock.calls[0][0]).toBe('locked.pdf');
    await act(async () => {});
    expect(screen.getByTestId('diff-pick')).toBeInTheDocument();
    expect(screen.queryByTestId('diff-pick-error')).not.toBeInTheDocument();
    expect(b.OpenFileWithPassword).not.toHaveBeenCalled();
    expect(b.DiffDocuments).not.toHaveBeenCalled();
    expect(state.tabs.map((x) => x.tabId)).toEqual([t.a]);
  });

  test('the right password opens the picked file as the Diff right side', async () => {
    const t = ids();
    mount();
    open(t.a, t.pathA);
    b.OpenFileDialog.mockResolvedValue([t.lockedPath]);
    b.OpenFile.mockRejectedValue(backendError('encrypted PDF: password required'));
    b.OpenFileWithPassword.mockResolvedValue(doc(t.other, t.lockedPath));
    prompt.requestPassword.mockImplementation(submitSecret);

    fireEvent.click(screen.getByTestId('detail-tab-diff'));
    fireEvent.click(await screen.findByTestId('diff-pick-file'));

    await waitFor(() => expect(b.DiffDocuments).toHaveBeenCalledWith(t.a, t.other));
    expect(b.OpenFileWithPassword).toHaveBeenCalledTimes(1);
    expect(b.OpenFileWithPassword).toHaveBeenCalledWith(t.lockedPath, SECRET);
    const label = await screen.findByTestId('diff-right-label');
    expect(label.textContent).toBe('Right: locked.pdf');
    expect(label.getAttribute('title')).toBe(t.lockedPath);
  });
});

describe('Compare with File on Disk', () => {
  test('a file that now needs a password asks for it; Cancel leaves the Diff view as it was', async () => {
    const t = ids();
    mount();
    open(t.a, t.pathA);
    act(() => applyDiskStatusEvent({ tabId: t.a, seq: 1, ...changedStatus() }));
    b.GetDiskStatus.mockResolvedValue(changedStatus());
    b.OpenFile.mockRejectedValue(backendError('encrypted PDF: password required'));
    prompt.requestPassword.mockResolvedValue(null);
    const diffSelectedBefore = screen.getByTestId('detail-tab-diff').getAttribute('aria-selected');

    clickCompare();

    await waitFor(() => expect(prompt.requestPassword).toHaveBeenCalledTimes(1));
    expect(prompt.requestPassword.mock.calls[0][0]).toBe('a.pdf');
    await act(async () => {});
    expect(screen.getByTestId('detail-tab-diff').getAttribute('aria-selected')).toBe(diffSelectedBefore);
    expect(screen.getByTestId('diff-pick')).toBeInTheDocument();
    expect(screen.queryByTestId('diff-pick-error')).not.toBeInTheDocument();
    expect(b.OpenFileWithPassword).not.toHaveBeenCalled();
    expect(b.DiffDocuments).not.toHaveBeenCalled();
    expect(b.CloseDocument).not.toHaveBeenCalledWith(t.a);
  });

  test('the right password compares against the disk copy', async () => {
    const t = ids();
    mount();
    open(t.a, t.pathA);
    act(() => applyDiskStatusEvent({ tabId: t.a, seq: 1, ...changedStatus() }));
    b.GetDiskStatus.mockResolvedValue(changedStatus());
    b.OpenFile.mockRejectedValue(backendError('encrypted PDF: password required'));
    b.OpenFileWithPassword.mockResolvedValue(doc(t.disk, t.pathA));
    prompt.requestPassword.mockImplementation(submitSecret);

    clickCompare();

    await waitFor(() => expect(b.DiffDocuments).toHaveBeenCalledWith(t.a, t.disk));
    expect(b.OpenFileWithPassword).toHaveBeenCalledWith(t.pathA, SECRET);
    expect(screen.getByTestId('detail-tab-diff')).toHaveAttribute('aria-selected', 'true');
  });
});
