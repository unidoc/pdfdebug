/**
 * DocumentMetadataView component tests.
 *
 * Component contract:
 *  - Fed by GetDocumentMetadata(tabId) -> { info: {...}, xmp: "...", warning }.
 *  - /Info fields rendered as a key/value block.
 *  - XMP packet rendered in a read-only, scrollable, bounded region.
 *  - XMP is rendered as PLAIN TEXT only -- NEVER injected as HTML.
 *
 *  - Encryption section fed by GetEncryptionSummary(tabId), fetched once per
 *    tab id while the tab is active, shown above every metadata state.
 *
 * Run: cd frontend && npx vitest run src/components/DocumentMetadataView.test.tsx
 */
import { act, render, screen, waitFor, within } from '@testing-library/react';
import { describe, test, expect, vi, beforeEach } from 'vitest';
import { DocumentMetadataView } from './DocumentMetadataView';

const mockGetDocumentMetadata = vi.fn();
const mockGetEncryptionSummary = vi.fn();
vi.mock(
  '../../bindings/unidoc-pdf-debugger/internal/pdfservice/pdfservice.js',
  () => ({
    GetDocumentMetadata: (...a: unknown[]) => mockGetDocumentMetadata(...a),
    GetEncryptionSummary: (...a: unknown[]) => mockGetEncryptionSummary(...a),
  })
);

beforeEach(() => {
  vi.clearAllMocks();
  mockGetEncryptionSummary.mockResolvedValue({ encrypted: false });
});

describe('DocumentMetadataView', () => {
  // /Info fields render as a key/value block.
  test('renders Info key/value block', async () => {
    mockGetDocumentMetadata.mockResolvedValue({
      info: { Title: 'Invoice 2024-001', Author: 'ACME GmbH' },
      xmp: '<x:xmpmeta>ok</x:xmpmeta>',
      warning: '',
    });
    render(<DocumentMetadataView tabId="t1" active />);

    await waitFor(() => expect(screen.getByText('Invoice 2024-001')).toBeInTheDocument());
    expect(screen.getByText('ACME GmbH')).toBeInTheDocument();
    // The keys are surfaced too.
    expect(screen.getByText(/Title/)).toBeInTheDocument();
  });

  // The XMP packet renders in a read-only scrollable region AS PLAIN TEXT --
  // the markup is shown as text, never parsed into DOM.
  test('XMP rendered as plain text, never HTML-injected', async () => {
    const xmp = '<x:xmpmeta><script>window.__pwned=1</script>marker</x:xmpmeta>';
    mockGetDocumentMetadata.mockResolvedValue({ info: {}, xmp, warning: '' });
    render(<DocumentMetadataView tabId="t1" active />);

    const region = await screen.findByTestId('metadata-xmp');
    // The packet text is present verbatim as text content...
    expect(region).toHaveTextContent('marker');
    expect(region).toHaveTextContent('<script>');
    // ...and the script tag was NOT parsed into a real element.
    expect(region.querySelector('script')).toBeNull();
    // No side effect from any injected script.
    expect((window as unknown as { __pwned?: number }).__pwned).toBeUndefined();
  });

  // Missing metadata renders an empty state, not an error.
  test('empty metadata shows empty state', async () => {
    mockGetDocumentMetadata.mockResolvedValue({ info: {}, xmp: '', warning: '' });
    render(<DocumentMetadataView tabId="t1" active />);

    expect(await screen.findByTestId('metadata-empty')).toBeInTheDocument();
  });

  // An undecodable-/Metadata warning is surfaced.
  test('surfaces the XMP decode warning', async () => {
    mockGetDocumentMetadata.mockResolvedValue({
      info: { Title: 'X' },
      xmp: '',
      warning: 'metadata stream could not be decoded',
    });
    render(<DocumentMetadataView tabId="t1" active />);

    expect(await screen.findByTestId('metadata-warning')).toBeInTheDocument();
  });
});

/** Summary of an R6 file with restricted permissions opened with the empty owner password. */
const restrictedSummary = {
  encrypted: true,
  object: '5 0 R',
  filter: 'Standard',
  v: 5,
  r: 6,
  length: 256,
  cryptFilters: [{ name: 'StdCF', cfm: 'AESV3', authEvent: 'DocOpen', length: 32 }],
  stmF: 'StdCF',
  strF: 'StdCF',
  streamMethod: 'AESV3',
  stringMethod: 'AESV3',
  fileMethod: 'AESV3',
  encryptMetadata: false,
  p: -2108,
  permissions: {
    print: true,
    modify: false,
    copy: false,
    annotate: false,
    fillForms: true,
    extractForAccessibility: true,
    assemble: true,
    printHighQuality: false,
  },
  authenticatedAs: 'owner',
  emptyPassword: true,
};

const populatedMetadata = { info: { Title: 'Doc' }, xmp: '<x:xmpmeta>ok</x:xmpmeta>', warning: '' };

/** Returns the text of the value next to the row label in the section. */
function rowValue(section: HTMLElement, label: string): string | null {
  const term = within(section)
    .getAllByText(label, { exact: true })
    .find((el) => el.tagName === 'DT');
  return term?.nextElementSibling?.textContent ?? null;
}

/** True when a comes before b in document order. */
function precedes(a: HTMLElement, b: HTMLElement): boolean {
  return Boolean(a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING);
}

describe('DocumentMetadataView encryption section', () => {
  test('shows the encrypted summary rows with denied permissions and the empty owner password', async () => {
    mockGetDocumentMetadata.mockResolvedValue(populatedMetadata);
    mockGetEncryptionSummary.mockResolvedValue(restrictedSummary);
    render(<DocumentMetadataView tabId="t1" active />);

    const section = await screen.findByTestId('metadata-encryption');
    expect(within(section).getByText('Encryption')).toBeInTheDocument();
    expect(rowValue(section, 'Encrypted')).toBe('yes');
    expect(rowValue(section, 'Object')).toBe('5 0 R');
    expect(rowValue(section, 'Filter')).toBe('Standard');
    expect(rowValue(section, 'V')).toBe('5');
    expect(rowValue(section, 'R')).toBe('6');
    expect(rowValue(section, 'Length')).toBe('256');
    expect(rowValue(section, 'StdCF')).toBe('CFM AESV3, AuthEvent DocOpen, Length 32');
    expect(rowValue(section, 'StmF')).toBe('StdCF');
    expect(rowValue(section, 'StrF')).toBe('StdCF');
    expect(rowValue(section, 'Stream method')).toBe('AESV3');
    expect(rowValue(section, 'String method')).toBe('AESV3');
    expect(rowValue(section, 'File method')).toBe('AESV3');
    expect(rowValue(section, 'EncryptMetadata')).toBe('false');
    expect(rowValue(section, 'P')).toBe('-2108 (0xFFFFF7C4)');
    expect(rowValue(section, 'print (bit 3)')).toBe('allowed');
    expect(rowValue(section, 'modify (bit 4)')).toBe('denied');
    expect(rowValue(section, 'copy (bit 5)')).toBe('denied');
    expect(rowValue(section, 'annotate (bit 6)')).toBe('denied');
    expect(rowValue(section, 'fill forms (bit 9)')).toBe('allowed');
    expect(rowValue(section, 'extract for accessibility (bit 10)')).toBe('allowed');
    expect(rowValue(section, 'assemble (bit 11)')).toBe('allowed');
    expect(rowValue(section, 'high-quality print (bits 3, 12)')).toBe('denied');
    expect(rowValue(section, 'Authenticated as')).toBe('owner password (empty)');
    expect(screen.getByTestId('metadata-info')).toBeInTheDocument();
    expect(precedes(section, screen.getByTestId('metadata-info'))).toBe(true);
  });

  test('uses the R2 bit labels for an R2 file', async () => {
    mockGetDocumentMetadata.mockResolvedValue(populatedMetadata);
    mockGetEncryptionSummary.mockResolvedValue({
      ...restrictedSummary,
      v: 1,
      r: 2,
      length: undefined,
      cryptFilters: undefined,
      stmF: undefined,
      strF: undefined,
      streamMethod: 'RC4',
      stringMethod: 'RC4',
      fileMethod: 'RC4',
      // -2108 decoded with the R2 rules.
      permissions: {
        print: true,
        modify: false,
        copy: false,
        annotate: false,
        fillForms: false,
        extractForAccessibility: false,
        assemble: false,
        printHighQuality: true,
      },
      authenticatedAs: 'user',
      emptyPassword: false,
    });
    render(<DocumentMetadataView tabId="t1" active />);

    const section = await screen.findByTestId('metadata-encryption');
    expect(rowValue(section, 'fill forms (bit 6)')).toBe('denied');
    expect(rowValue(section, 'extract for accessibility (bit 5)')).toBe('denied');
    expect(rowValue(section, 'assemble (bit 4)')).toBe('denied');
    expect(rowValue(section, 'high-quality print (bit 3)')).toBe('allowed');
    expect(rowValue(section, 'Authenticated as')).toBe('user password');
    expect(within(section).queryByText('Length')).toBeNull();
    expect(within(section).queryByText('StmF')).toBeNull();
  });

  test('an unencrypted file shows Not encrypted', async () => {
    mockGetDocumentMetadata.mockResolvedValue(populatedMetadata);
    mockGetEncryptionSummary.mockResolvedValue({ encrypted: false });
    render(<DocumentMetadataView tabId="t1" active />);

    const section = await screen.findByTestId('metadata-encryption');
    expect(within(section).getByText('Not encrypted')).toBeInTheDocument();
    expect(within(section).queryByText('Authenticated as')).toBeNull();
  });

  test('a rejected call shows its message and leaves Info and XMP in place', async () => {
    mockGetDocumentMetadata.mockResolvedValue(populatedMetadata);
    mockGetEncryptionSummary.mockRejectedValue(new Error('encryption summary failed'));
    render(<DocumentMetadataView tabId="t1" active />);

    const err = await screen.findByTestId('metadata-encryption-error');
    expect(err).toHaveTextContent('encryption summary failed');
    expect(screen.getByTestId('metadata-encryption')).toContainElement(err);
    expect(await screen.findByTestId('metadata-info')).toBeInTheDocument();
    expect(screen.getByTestId('metadata-xmp')).toHaveTextContent('ok');
  });

  test('does not fetch while the tab is inactive, then fetches once on activation', async () => {
    mockGetDocumentMetadata.mockResolvedValue(populatedMetadata);
    const { rerender } = render(<DocumentMetadataView tabId="t1" active={false} />);

    await waitFor(() => expect(mockGetDocumentMetadata).toHaveBeenCalledWith('t1'));
    expect(mockGetEncryptionSummary).not.toHaveBeenCalled();
    expect(screen.queryByTestId('metadata-encryption')).toBeNull();

    rerender(<DocumentMetadataView tabId="t1" active />);
    await waitFor(() => expect(mockGetEncryptionSummary).toHaveBeenCalledTimes(1));
    expect(mockGetEncryptionSummary).toHaveBeenCalledWith('t1');
    expect(await screen.findByTestId('metadata-encryption')).toBeInTheDocument();
  });

  test('fetches once per tab id', async () => {
    mockGetDocumentMetadata.mockResolvedValue(populatedMetadata);
    const { rerender } = render(<DocumentMetadataView tabId="t1" active />);
    await screen.findByTestId('metadata-encryption');
    expect(mockGetEncryptionSummary).toHaveBeenCalledTimes(1);

    rerender(<DocumentMetadataView tabId="t1" active={false} />);
    rerender(<DocumentMetadataView tabId="t1" active />);
    await screen.findByTestId('metadata-encryption');
    expect(mockGetEncryptionSummary).toHaveBeenCalledTimes(1);

    rerender(<DocumentMetadataView tabId="t2" active />);
    await waitFor(() => expect(mockGetEncryptionSummary).toHaveBeenCalledTimes(2));
    expect(mockGetEncryptionSummary).toHaveBeenLastCalledWith('t2');
  });

  test('drops a late response for a tab id that is no longer shown', async () => {
    mockGetDocumentMetadata.mockResolvedValue(populatedMetadata);
    let resolveB: (v: unknown) => void = () => {};
    mockGetEncryptionSummary.mockImplementation((tab: string) =>
      tab === 't2' ? new Promise((r) => { resolveB = r; }) : Promise.resolve({ encrypted: false }),
    );
    const { rerender } = render(<DocumentMetadataView tabId="t1" active />);
    await screen.findByTestId('metadata-encryption');

    rerender(<DocumentMetadataView tabId="t2" active />);
    rerender(<DocumentMetadataView tabId="t1" active />);
    const section = await screen.findByTestId('metadata-encryption');
    expect(within(section).getByText('Not encrypted')).toBeInTheDocument();

    expect(mockGetEncryptionSummary).toHaveBeenCalledTimes(3);
    await act(async () => { resolveB(restrictedSummary); });
    expect(within(screen.getByTestId('metadata-encryption')).getByText('Not encrypted')).toBeInTheDocument();
  });

  test('hides the previous tab id summary while the new one loads', async () => {
    mockGetDocumentMetadata.mockResolvedValue(populatedMetadata);
    mockGetEncryptionSummary.mockImplementation((tab: string) =>
      tab === 't2' ? new Promise(() => {}) : Promise.resolve(restrictedSummary),
    );
    const { rerender } = render(<DocumentMetadataView tabId="t1" active />);
    const section = await screen.findByTestId('metadata-encryption');
    expect(rowValue(section, 'Object')).toBe('5 0 R');

    rerender(<DocumentMetadataView tabId="t2" active />);
    await waitFor(() => expect(mockGetEncryptionSummary).toHaveBeenLastCalledWith('t2'));
    expect(screen.queryByTestId('metadata-encryption')).toBeNull();
  });

  test('retries a failed fetch when the tab becomes active again', async () => {
    mockGetDocumentMetadata.mockResolvedValue(populatedMetadata);
    mockGetEncryptionSummary.mockRejectedValueOnce(new Error('busy'));
    const { rerender } = render(<DocumentMetadataView tabId="t1" active />);
    expect(await screen.findByTestId('metadata-encryption-error')).toHaveTextContent('busy');

    rerender(<DocumentMetadataView tabId="t1" active={false} />);
    rerender(<DocumentMetadataView tabId="t1" active />);
    const section = await screen.findByTestId('metadata-encryption');
    await waitFor(() => expect(within(section).getByText('Not encrypted')).toBeInTheDocument());
    expect(mockGetEncryptionSummary).toHaveBeenCalledTimes(2);
  });

  test('shows above the No document metadata empty state', async () => {
    mockGetDocumentMetadata.mockResolvedValue({ info: {}, xmp: '', warning: '' });
    render(<DocumentMetadataView tabId="t1" active />);

    const section = await screen.findByTestId('metadata-encryption');
    const empty = await screen.findByTestId('metadata-empty');
    expect(empty).toHaveTextContent('No document metadata');
    expect(precedes(section, empty)).toBe(true);
  });

  test('shows above the metadata error', async () => {
    mockGetDocumentMetadata.mockRejectedValue(new Error('metadata failed'));
    mockGetEncryptionSummary.mockResolvedValue(restrictedSummary);
    render(<DocumentMetadataView tabId="t1" active />);

    const section = await screen.findByTestId('metadata-encryption');
    const err = await screen.findByTestId('metadata-error');
    expect(err).toHaveTextContent('metadata failed');
    expect(precedes(section, err)).toBe(true);
  });

  test('shows while the metadata is still loading', async () => {
    mockGetDocumentMetadata.mockReturnValue(new Promise(() => {}));
    render(<DocumentMetadataView tabId="t1" active />);

    const section = await screen.findByTestId('metadata-encryption');
    expect(within(section).getByText('Not encrypted')).toBeInTheDocument();
  });

  test('no document open shows no section and makes no call', async () => {
    render(<DocumentMetadataView tabId="" active />);

    expect(screen.getByTestId('metadata-empty-nodoc')).toBeInTheDocument();
    expect(screen.queryByTestId('metadata-encryption')).toBeNull();
    expect(mockGetEncryptionSummary).not.toHaveBeenCalled();
  });
});
