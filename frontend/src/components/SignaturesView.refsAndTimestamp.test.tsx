/**
 * SignaturesView field ref, repeated ref, /Contents length and timestamp rows.
 *
 * Every card shows "Field ref" (data-testid="signature-field-ref", "(direct)"
 * when the ref is empty or missing) and one warning-toned "Repeated ref" row
 * per repeatedRefs element (data-testid="signature-repeated-ref"), above the
 * unsigned note on unsigned cards. Signed cards label the digest row
 * "SignerInfo digest" on document timestamps, add the imprint, time and TSA
 * rows when a timestamp is present, and the /Contents and declared CMS length
 * rows when they are numbers. signaturesIssue adds a warning for repeated refs.
 *
 * Run: cd frontend && npx vitest run src/components/SignaturesView.refsAndTimestamp.test.tsx
 */
import { render, screen, waitFor } from '@testing-library/react';
import { describe, test, expect, vi, beforeEach } from 'vitest';
import { SignaturesView, signaturesIssue, type SignatureEntryData } from './SignaturesView';

const mockGetSignatures = vi.fn();
vi.mock(
  '../../bindings/unidoc-pdf-debugger/internal/pdfservice/pdfservice.js',
  () => ({
    GetSignatures: (...a: unknown[]) => mockGetSignatures(...a),
  })
);

const signer = {
  subject: 'CN=Fixture Signer,O=UniDoc Fixtures',
  issuer: 'CN=Fixture Root CA,O=UniDoc Fixtures',
  serial: '2026',
  notBefore: '2025-01-01T00:00:00Z',
  notAfter: '2099-01-01T00:00:00Z',
};

const baseEntry = {
  fieldName: 'Approval',
  signed: true,
  signatureRef: '5 0 R',
  signatureNodeId: 'obj:0:5',
  fieldNodeId: 'obj:0:7',
  fieldRef: '7 0 R',
  subFilter: 'adbe.pkcs7.detached',
  type: 'signature',
  digestAlgorithm: 'SHA-256',
  signatureAlgorithm: 'RSA',
  signer,
  signerIdentified: true,
  certificates: [signer],
  notes: ['trust not verified - structural decomposition only'],
  decomposeError: '',
  byteRange: [0, 501, 6647, 287],
  coversWholeFile: true,
  trailingGap: 0,
  holeMatchesContents: true,
  coverageError: '',
  holeCheckError: '',
};

const timestampEntry = {
  ...baseEntry,
  fieldName: 'DocTS',
  subFilter: 'ETSI.RFC3161',
  type: 'document-timestamp',
  digestAlgorithm: 'SHA-512',
  contentsLength: 8192,
  cmsDeclaredLength: 4562,
  timestamp: {
    messageImprintAlgorithm: 'SHA-256',
    genTimeRaw: '20261026081530.5Z',
    genTime: '2026-10-26T08:15:30.5Z',
    tsa: 'CN=pdfdebug Test TSA,O=UniDoc Test',
  },
};

const unsignedEntry = {
  fieldName: 'EmptySig',
  signed: false,
  signatureRef: '',
  signatureNodeId: '',
  fieldNodeId: 'obj:0:4',
  fieldRef: '4 0 R',
  repeatedRefs: [{ ref: '4 0 R', in: '/AcroForm /Fields', count: 2 }],
  subFilter: '',
  certificates: [],
  notes: [],
  decomposeError: '',
};

async function renderWith(entries: Record<string, unknown>[]) {
  mockGetSignatures.mockResolvedValue(entries);
  render(<SignaturesView tabId="tab-1" active onNavigate={vi.fn()} />);
  await waitFor(() => expect(screen.getAllByTestId('signature-card').length).toBe(entries.length));
}

/** The <dt> label rendered right before a row's <dd>. */
function labelOf(el: Element): string | null | undefined {
  return el.previousElementSibling?.textContent;
}

/** Text of every <dt> label in the document. */
function labels(): string[] {
  return Array.from(document.querySelectorAll('dt')).map((d) => d.textContent ?? '');
}

beforeEach(() => {
  vi.clearAllMocks();
});

describe('SignaturesView field ref row', () => {
  test('signed card shows the field ref', async () => {
    await renderWith([baseEntry]);
    const row = screen.getByTestId('signature-field-ref');
    expect(row.textContent).toBe('7 0 R');
    expect(labelOf(row)).toBe('Field ref');
  });

  test('empty field ref shows (direct)', async () => {
    await renderWith([{ ...baseEntry, fieldRef: '' }]);
    expect(screen.getByTestId('signature-field-ref').textContent).toBe('(direct)');
  });

  test('missing field ref shows (direct)', async () => {
    const { fieldRef: _omit, ...rest } = baseEntry;
    void _omit;
    await renderWith([rest]);
    expect(screen.getByTestId('signature-field-ref').textContent).toBe('(direct)');
  });

  test('unsigned card shows the field ref above the unsigned note', async () => {
    await renderWith([unsignedEntry]);
    const row = screen.getByTestId('signature-field-ref');
    expect(row.textContent).toBe('4 0 R');
    const note = screen.getByTestId('signature-unsigned-note');
    expect(row.compareDocumentPosition(note) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });
});

describe('SignaturesView repeated ref rows', () => {
  test('one warning row per repeated ref with the plain-text wording', async () => {
    await renderWith([
      {
        ...baseEntry,
        repeatedRefs: [
          { ref: '7 0 R', in: '/AcroForm /Fields', count: 2 },
          { ref: '7 0 R', in: '/Annots of page 1', count: 2 },
        ],
      },
    ]);
    const rows = screen.getAllByTestId('signature-repeated-ref');
    expect(rows.map((r) => r.textContent)).toEqual([
      '7 0 R appears 2 times in /AcroForm /Fields',
      '7 0 R appears 2 times in /Annots of page 1',
    ]);
    for (const r of rows) {
      expect(labelOf(r)).toBe('Repeated ref');
      expect(r.className).toContain('text-warning');
    }
  });

  test('unsigned card shows the repeated ref above the unsigned note', async () => {
    await renderWith([unsignedEntry]);
    const row = screen.getByTestId('signature-repeated-ref');
    expect(row.textContent).toBe('4 0 R appears 2 times in /AcroForm /Fields');
    const note = screen.getByTestId('signature-unsigned-note');
    expect(row.compareDocumentPosition(note) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  test('repeats past the cap show as one warning count row after the listed ones', async () => {
    await renderWith([
      {
        ...baseEntry,
        repeatedRefs: [{ ref: '10 0 R', in: '/Annots of page 1 (shared by 500 pages)', count: 2 }],
        repeatedRefsOmitted: 8,
      },
    ]);
    const listed = screen.getByTestId('signature-repeated-ref');
    const omitted = screen.getByTestId('signature-repeated-ref-omitted');
    expect(omitted.textContent).toBe('8 more not listed');
    expect(labelOf(omitted)).toBe('Repeated ref');
    expect(omitted.className).toContain('text-warning');
    expect(listed.compareDocumentPosition(omitted) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  test('no count row when repeatedRefsOmitted is missing or zero', async () => {
    await renderWith([baseEntry, { ...baseEntry, repeatedRefsOmitted: 0 }]);
    expect(screen.queryByTestId('signature-repeated-ref-omitted')).not.toBeInTheDocument();
  });

  test('no rows when repeatedRefs is missing, null or empty', async () => {
    await renderWith([baseEntry, { ...baseEntry, repeatedRefs: null }, { ...baseEntry, repeatedRefs: [] }]);
    expect(screen.queryByTestId('signature-repeated-ref')).not.toBeInTheDocument();
  });
});

describe('SignaturesView digest label', () => {
  test('document timestamp labels the digest row SignerInfo digest', async () => {
    await renderWith([timestampEntry]);
    expect(labels()).toContain('SignerInfo digest');
    expect(labels()).not.toContain('Digest algorithm');
    const dt = Array.from(document.querySelectorAll('dt')).find((d) => d.textContent === 'SignerInfo digest');
    expect(dt?.nextElementSibling?.textContent).toBe('SHA-512');
  });

  test('other signatures keep Digest algorithm', async () => {
    await renderWith([baseEntry]);
    expect(labels()).toContain('Digest algorithm');
    expect(labels()).not.toContain('SignerInfo digest');
  });
});

describe('SignaturesView timestamp rows', () => {
  test('imprint, time and TSA rows', async () => {
    await renderWith([timestampEntry]);
    const imprint = screen.getByTestId('signature-imprint-algorithm');
    expect(imprint.textContent).toBe('SHA-256');
    expect(labelOf(imprint)).toBe('Imprint algorithm');
    const gen = screen.getByTestId('signature-gen-time');
    expect(gen.textContent).toContain('2026-10-26T08:15:30.5Z');
    expect(labelOf(gen)).toBe('Timestamp time');
    const tsa = screen.getByTestId('signature-tsa');
    expect(tsa.textContent).toBe('CN=pdfdebug Test TSA,O=UniDoc Test');
    expect(labelOf(tsa)).toBe('TSA');
  });

  test('raw time alone when genTime is empty', async () => {
    await renderWith([{ ...timestampEntry, timestamp: { ...timestampEntry.timestamp, genTime: '', genTimeRaw: '2026XX26081530Z' } }]);
    expect(screen.getByTestId('signature-gen-time').textContent).toContain('2026XX26081530Z');
  });

  test('no TSA row when tsa is empty or missing', async () => {
    const { tsa: _omit, ...noTsa } = timestampEntry.timestamp;
    void _omit;
    await renderWith([
      { ...timestampEntry, timestamp: { ...timestampEntry.timestamp, tsa: '' } },
      { ...timestampEntry, timestamp: noTsa },
    ]);
    expect(screen.queryByTestId('signature-tsa')).not.toBeInTheDocument();
    expect(screen.getAllByTestId('signature-imprint-algorithm')).toHaveLength(2);
  });

  test('no timestamp rows without a timestamp', async () => {
    await renderWith([baseEntry, { ...baseEntry, timestamp: null }]);
    for (const id of ['signature-imprint-algorithm', 'signature-gen-time', 'signature-tsa']) {
      expect(screen.queryByTestId(id)).not.toBeInTheDocument();
    }
  });
});

describe('SignaturesView length rows', () => {
  test('both lengths shown, declared not larger is not a warning', async () => {
    await renderWith([timestampEntry]);
    const contents = screen.getByTestId('signature-contents-length');
    expect(contents.textContent).toBe('8192 bytes');
    expect(labelOf(contents)).toBe('/Contents length');
    const declared = screen.getByTestId('signature-cms-declared-length');
    expect(declared.textContent).toBe('4562 bytes');
    expect(labelOf(declared)).toBe('CMS declared length');
    expect(declared.className).not.toContain('text-warning');
  });

  test('declared length larger than /Contents is a warning', async () => {
    await renderWith([{ ...timestampEntry, contentsLength: 1024, cmsDeclaredLength: 4562 }]);
    expect(screen.getByTestId('signature-cms-declared-length').className).toContain('text-warning');
  });

  test('rows only for numbers', async () => {
    await renderWith([
      { ...baseEntry, contentsLength: null, cmsDeclaredLength: undefined },
      { ...baseEntry, subFilter: 'adbe.x509.rsa_sha1', contentsLength: 256 },
    ]);
    expect(screen.getAllByTestId('signature-contents-length')).toHaveLength(1);
    expect(screen.getByTestId('signature-contents-length').textContent).toBe('256 bytes');
    expect(screen.queryByTestId('signature-cms-declared-length')).not.toBeInTheDocument();
  });

  test('zero is a number and gets a row', async () => {
    await renderWith([{ ...baseEntry, contentsLength: 0 }]);
    expect(screen.getByTestId('signature-contents-length').textContent).toBe('0 bytes');
  });
});

describe('SignaturesView ref, length and timestamp rows carry no trust wording', () => {
  test('labels and values of the ref, length and timestamp rows', async () => {
    await renderWith([
      { ...timestampEntry, repeatedRefs: [{ ref: '7 0 R', in: '/AcroForm /Fields', count: 2 }] },
      unsignedEntry,
    ]);
    const ids = [
      'signature-field-ref',
      'signature-repeated-ref',
      'signature-imprint-algorithm',
      'signature-gen-time',
      'signature-tsa',
      'signature-contents-length',
      'signature-cms-declared-length',
    ];
    let seen = 0;
    for (const id of ids) {
      for (const el of screen.queryAllByTestId(id)) {
        seen++;
        const text = `${labelOf(el) ?? ''}: ${el.textContent ?? ''}`.toLowerCase();
        expect(text).not.toMatch(/valid|verified|trusted/);
      }
    }
    expect(seen).toBeGreaterThanOrEqual(ids.length);
    const dt = Array.from(document.querySelectorAll('dt')).find((d) => d.textContent === 'SignerInfo digest');
    expect(dt).toBeDefined();
  });
});

describe('signaturesIssue with repeated refs', () => {
  const clean = baseEntry as unknown as SignatureEntryData;
  const repeated = {
    ...baseEntry,
    repeatedRefs: [
      { ref: '7 0 R', in: '/AcroForm /Fields', count: 2 },
      { ref: '7 0 R', in: '/Annots of page 1', count: 2 },
    ],
  } as unknown as SignatureEntryData;
  const trailing = { ...baseEntry, cmsTrailingBytes: { offset: 10, count: 2 } } as unknown as SignatureEntryData;

  test('one entry with repeats, counted by entry not by ref', () => {
    expect(signaturesIssue([clean, repeated])).toEqual({ tone: 'warning', title: '1 signature field with a ref listed more than once' });
  });

  test('two entries with repeats', () => {
    expect(signaturesIssue([repeated, repeated])).toEqual({ tone: 'warning', title: '2 signature fields with a ref listed more than once' });
  });

  test('trailing bytes part first, then the repeat part', () => {
    expect(signaturesIssue([trailing, repeated])).toEqual({
      tone: 'warning',
      title: '1 signature has non-zero bytes after the CMS; 1 signature field with a ref listed more than once',
    });
  });

  test('error branch unchanged and silent about repeats', () => {
    const broken = { ...repeated, decomposeError: 'CMS parse failed' } as SignatureEntryData;
    const issue = signaturesIssue([broken]);
    expect(issue?.tone).toBe('error');
    expect(issue?.title).toBe('1 signature could not be decomposed');
  });

  test('empty or null repeatedRefs is clean', () => {
    const empty = { ...baseEntry, repeatedRefs: [] } as unknown as SignatureEntryData;
    const nul = { ...baseEntry, repeatedRefs: null } as unknown as SignatureEntryData;
    expect(signaturesIssue([clean, empty, nul])).toBeNull();
  });
});
