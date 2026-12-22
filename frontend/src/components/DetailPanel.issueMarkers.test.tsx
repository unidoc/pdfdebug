/**
 * DetailPanel tab issue markers: each detail tab trigger except Object shows a
 * marker fed by the document issues store for the active tab, and nothing for
 * another tab's issues. The Signatures tab reports its fetch result to the
 * store: a rejection is one error titled "Could not load signatures: <msg>"
 * and its body shows the message in an error callout; a list reports the
 * signatures summary; a hole check refused because the file changed adds
 * nothing. A report landing for the active tab does not re-render DetailPanel
 * itself, counted through its useAppState calls.
 *
 * Run: cd frontend && npx vitest run src/components/DetailPanel.issueMarkers.test.tsx
 */
import { render, screen, fireEvent, waitFor, act, within } from '@testing-library/react';
import { describe, test, expect, vi, beforeEach } from 'vitest';
import { AppProvider, useAppDispatch, type AppAction } from '../hooks/useDocumentState';
import { DetailPanel } from './DetailPanel';
import { SourceIssueMarker } from './SourceIssueMarker';
import { resetDocumentIssuesStore, setIssues, type IssueSource } from '../lib/documentIssues';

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

const mockGetSignatures = vi.fn();
vi.mock('../../bindings/unidoc-pdf-debugger/internal/pdfservice/pdfservice.js', () => ({
  OpenFile: vi.fn(),
  GetTreeRoot: vi.fn(),
  GetChildren: vi.fn(),
  CloseDocument: vi.fn(),
  OpenFileDialog: vi.fn(),
  GetObjectDetail: vi.fn().mockResolvedValue(null),
  GetContentStream: vi.fn(),
  GetImageData: vi.fn(),
  DescribeImage: vi.fn().mockResolvedValue({ width: 0, height: 0, colorSpace: '', estimatedBytes: 0 }),
  SaveImageToFile: vi.fn().mockResolvedValue(''),
  GetReverseRefs: vi.fn().mockResolvedValue([]),
  GetFontView: vi.fn(),
  GetXRefTable: vi.fn().mockResolvedValue({ tabId: 'tab-1', entries: [] }),
  GetPlainText: vi.fn().mockResolvedValue({ tabId: 'tab-1', content: '', totalBytes: 0 }),
  GetPlainTextSize: vi.fn().mockResolvedValue(0),
  GetEmbeddedFiles: vi.fn().mockResolvedValue({ files: [] }),
  GetEmbeddedFileBytes: vi.fn(),
  GetDocumentMetadata: vi.fn().mockResolvedValue({ info: {}, xmp: '' }),
  GetEncryptionSummary: vi.fn().mockResolvedValue({ encrypted: false }),
  SaveEmbeddedFileToFile: vi.fn(),
  Validate: vi.fn().mockResolvedValue({ profile: 'pdfa-1b', summary: { errors: 0, warnings: 0 }, problems: [], scope: '', rules: [] }),
  DiffDocuments: vi.fn().mockReturnValue(new Promise(() => {})),
  GetDiskStatus: vi.fn().mockResolvedValue({ state: 'current' }),
  GetSignatures: (...a: unknown[]) => mockGetSignatures(...a),
}));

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

const openAction: AppAction = {
  type: 'OPEN_DOCUMENT',
  payload: {
    tabId: 'tab-1',
    fileName: 'signed.pdf',
    filePath: '/path/to/signed.pdf',
    rootNode: catalogNode,
    rootChildren: [],
  },
};

function DispatchHelper({ action }: { action: AppAction }) {
  const dispatch = useAppDispatch();
  dispatch(action);
  return null;
}

function renderPanel() {
  return render(
    <AppProvider>
      <DispatchHelper action={openAction} />
      <DetailPanel />
      <span data-testid="store-probe">
        <SourceIssueMarker tabId="tab-1" source="signatures" />
      </span>
    </AppProvider>,
  );
}

const cleanSignature = {
  fieldName: 'Sig1',
  signed: true,
  signatureRef: '5 0 R',
  signatureNodeId: 'obj:0:5',
  fieldNodeId: 'obj:0:4',
  subFilter: 'adbe.pkcs7.detached',
  notes: [],
  certificates: [],
  decomposeError: '',
  coversWholeFile: true,
  trailingGap: 0,
  holeMatchesContents: true,
  coverageError: '',
  holeCheckError: '',
};

const probeMarker = () => screen.getByTestId('store-probe').querySelector('[data-testid="tab-issue-signatures"]');

beforeEach(() => {
  vi.clearAllMocks();
  mockGetSignatures.mockReset();
  resetDocumentIssuesStore();
  appStateCalls.count = 0;
  mockGetSignatures.mockResolvedValue([]);
});

describe('detail tab triggers', () => {
  const sources: IssueSource[] = ['xref', 'plaintext', 'embedded', 'metadata', 'validate', 'diff'];

  test.each(sources)('the %s trigger shows a marker for an issue of the active tab', async (source) => {
    renderPanel();
    await waitFor(() => expect(mockGetSignatures).toHaveBeenCalledWith('tab-1'));

    act(() => setIssues('tab-1', source, [{ severity: 'warning', message: `${source} is degraded` }]));

    const trigger = screen.getByTestId(`detail-tab-${source}`);
    const marker = within(trigger).getByTestId(`tab-issue-${source}`);
    expect(marker.getAttribute('data-tone')).toBe('warning');
    expect(marker.getAttribute('title')).toBe(`${source} is degraded`);
    expect(marker.getAttribute('aria-label')).toBe(`${source} is degraded`);

    act(() => setIssues('tab-1', source, []));
    expect(within(trigger).queryByTestId(`tab-issue-${source}`)).toBeNull();
  });

  test('issues of another tab mark no trigger', async () => {
    renderPanel();
    await waitFor(() => expect(mockGetSignatures).toHaveBeenCalled());

    act(() => setIssues('tab-other', 'xref', [{ severity: 'error', message: 'elsewhere' }]));
    expect(within(screen.getByTestId('detail-tab-xref')).queryByTestId('tab-issue-xref')).toBeNull();
  });

  test('the Object trigger carries no marker', async () => {
    renderPanel();
    await waitFor(() => expect(mockGetSignatures).toHaveBeenCalled());
    act(() => {
      for (const s of sources) setIssues('tab-1', s, [{ severity: 'error', message: 'x' }]);
    });
    expect(screen.getByTestId('detail-tab-object').querySelector('[data-testid^="tab-issue-"]')).toBeNull();
  });

  test('a report for the active tab does not re-render the panel', async () => {
    renderPanel();
    await waitFor(() => expect(mockGetSignatures).toHaveBeenCalled());
    await act(async () => {});
    const before = appStateCalls.count;

    act(() => setIssues('tab-1', 'xref', [{ severity: 'error', message: 'xref failed' }]));

    expect(within(screen.getByTestId('detail-tab-xref')).getByTestId('tab-issue-xref')).toBeInTheDocument();
    expect(appStateCalls.count).toBe(before);
    expect(document.activeElement).toBe(document.body);
  });
});

describe('signatures reported through the store', () => {
  test('a fetch failure is one error with the load message and an error callout', async () => {
    mockGetSignatures.mockRejectedValue(new Error(JSON.stringify({ message: 'signatures: parse failed', cause: null, kind: 'RuntimeError' })));
    renderPanel();

    await waitFor(() => expect(probeMarker()).not.toBeNull());
    expect(probeMarker()!.getAttribute('data-tone')).toBe('error');
    expect(probeMarker()!.getAttribute('title')).toBe('Could not load signatures: signatures: parse failed');

    const trigger = await screen.findByTestId('detail-tab-signatures');
    expect(within(trigger).getByTestId('tab-issue-signatures').getAttribute('title')).toBe(
      'Could not load signatures: signatures: parse failed',
    );
    fireEvent.click(trigger);
    const callout = screen.getByTestId('signatures-error');
    expect(callout.textContent).toBe('signatures: parse failed');
    expect(callout.className).toContain('text-error');
    expect(callout.className).toContain('border-error/60');
  });

  test('a decompose error is reported with the signatures summary', async () => {
    mockGetSignatures.mockResolvedValue([{ ...cleanSignature, decomposeError: 'asn1: indefinite length' }]);
    renderPanel();

    await waitFor(() => expect(probeMarker()).not.toBeNull());
    expect(probeMarker()!.getAttribute('data-tone')).toBe('error');
    expect(probeMarker()!.getAttribute('title')).toBe('1 signature could not be decomposed');
  });

  test('trailing CMS bytes are reported as a warning', async () => {
    mockGetSignatures.mockResolvedValue([{ ...cleanSignature, cmsTrailingBytes: { offset: 100, count: 8 } }]);
    renderPanel();

    await waitFor(() => expect(probeMarker()).not.toBeNull());
    expect(probeMarker()!.getAttribute('data-tone')).toBe('warning');
    expect(probeMarker()!.getAttribute('title')).toBe('1 signature has non-zero bytes after the CMS');
  });

  test('a hole check refused because the file changed reports nothing', async () => {
    mockGetSignatures.mockResolvedValue([
      { ...cleanSignature, holeCheckError: 'file changed on disk since it was opened' },
    ]);
    renderPanel();

    await screen.findByTestId('detail-tab-signatures');
    await act(async () => {});
    expect(probeMarker()).toBeNull();
    expect(within(screen.getByTestId('detail-tab-signatures')).queryByTestId('tab-issue-signatures')).toBeNull();
  });
});
