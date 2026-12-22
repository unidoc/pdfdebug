/**
 * A reverse-reference fetch that fails for any reason other than the
 * unavailable-index marker keeps the Referenced by section on screen with an
 * error callout naming the extracted message, and logs nothing to the
 * console. The unavailable-index marker keeps its own banner.
 *
 * Run: cd frontend && npx vitest run src/components/DetailPanel.reverseRefsError.test.tsx
 */
import { render, screen, waitFor } from '@testing-library/react';
import { describe, test, expect, vi, beforeEach, afterEach } from 'vitest';
import { AppProvider, useAppDispatch, type AppAction } from '../hooks/useDocumentState';
import { DetailPanel } from './DetailPanel';
import { resetDocumentIssuesStore } from '../lib/documentIssues';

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

const mockGetObjectDetail = vi.fn();
const mockGetReverseRefs = vi.fn();
vi.mock('../../bindings/unidoc-pdf-debugger/internal/pdfservice/pdfservice.js', () => ({
  OpenFile: vi.fn(),
  GetTreeRoot: vi.fn(),
  GetChildren: vi.fn(),
  CloseDocument: vi.fn(),
  OpenFileDialog: vi.fn(),
  GetObjectDetail: (...args: unknown[]) => mockGetObjectDetail(...args),
  GetContentStream: vi.fn(),
  GetImageData: vi.fn(),
  DescribeImage: vi.fn().mockResolvedValue({ width: 0, height: 0, colorSpace: '', estimatedBytes: 0 }),
  SaveImageToFile: vi.fn().mockResolvedValue(''),
  GetReverseRefs: (...args: unknown[]) => mockGetReverseRefs(...args),
  GetXRefTable: vi.fn().mockResolvedValue({ tabId: '', entries: [] }),
  GetEmbeddedFiles: vi.fn().mockResolvedValue({ files: [] }),
  GetSignatures: vi.fn().mockResolvedValue([]),
  GetEmbeddedFileBytes: vi.fn().mockResolvedValue(''),
  GetDocumentMetadata: vi.fn().mockResolvedValue({ info: {}, xmp: '', warning: '' }),
  GetEncryptionSummary: vi.fn().mockResolvedValue(null),
  SaveEmbeddedFileToFile: vi.fn().mockResolvedValue(''),
  GetDocumentProblems: vi.fn().mockResolvedValue([]),
}));

const catalogNode = {
  id: 'root', label: 'Catalog', rawKey: '', nodeType: 'dict', valueType: '', hasChildren: true, childCount: 1, iconHint: 'catalog', error: '',
};

const pageDetail = {
  nodeId: 'obj:0:3',
  objectRef: '3 0 R',
  type: 'dict',
  properties: [{ key: '/Type', value: { type: 'name', display: '/Page', raw: '/Page', refTarget: '' } }],
  elements: [],
  scalarValue: null,
  streamInfo: null,
};

function DispatchHelper({ action }: { action: AppAction }) {
  const dispatch = useAppDispatch();
  dispatch(action);
  return null;
}

function renderSelected() {
  return render(
    <AppProvider>
      <DispatchHelper
        action={{
          type: 'OPEN_DOCUMENT',
          payload: { tabId: 'tab-1', fileName: 'test.pdf', filePath: '/path/to/test.pdf', rootNode: catalogNode, rootChildren: [] },
        }}
      />
      <DispatchHelper action={{ type: 'SELECT_NODE', payload: { nodeId: 'obj:0:3', iconHint: 'page' } }} />
      <DetailPanel />
    </AppProvider>,
  );
}

function envelope(message: string): Error {
  return new Error(JSON.stringify({ message, cause: {}, kind: 'RuntimeError' }));
}

let warn: ReturnType<typeof vi.spyOn>;

beforeEach(() => {
  vi.clearAllMocks();
  resetDocumentIssuesStore();
  mockGetObjectDetail.mockResolvedValue(pageDetail);
  warn = vi.spyOn(console, 'warn').mockImplementation(() => {});
});

afterEach(() => {
  warn.mockRestore();
});

describe('reverse references fetch failure', () => {
  test('a non-marker rejection shows an error callout with the extracted message', async () => {
    mockGetReverseRefs.mockRejectedValue(envelope('reference walk failed'));
    renderSelected();

    const callout = await screen.findByTestId('reverse-refs-error');
    expect(callout.textContent).toContain('Could not load references: reference walk failed');
    expect(callout.textContent).not.toContain('RuntimeError');
    expect(callout.className).toContain('text-error');
    expect(screen.queryByText(/possible orphan/i)).toBeNull();
    expect(screen.queryByTestId('reverse-refs-unavailable')).toBeNull();
  });

  test('a non-marker rejection logs nothing to the console', async () => {
    mockGetReverseRefs.mockRejectedValue(new Error('some other error'));
    renderSelected();

    await screen.findByTestId('reverse-refs-error');
    expect(warn).not.toHaveBeenCalled();
  });

  test('the unavailable-index marker keeps its own banner and shows no error callout', async () => {
    mockGetReverseRefs.mockRejectedValue(new Error('reverse-ref index unavailable: build failed'));
    renderSelected();

    await screen.findByTestId('reverse-refs-unavailable');
    expect(screen.queryByTestId('reverse-refs-error')).toBeNull();
  });
});
