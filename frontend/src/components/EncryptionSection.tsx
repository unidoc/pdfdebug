/**
 * @file Encryption section of the Metadata tab: the /Encrypt dictionary, the
 * decoded /P permissions and the role the open authenticated as, rendered
 * from a `pdfcore.EncryptionSummary`. The payload carries no password.
 */
import { ProblemCallout } from './ProblemCallout';

/** One /CF entry, mirroring `pdfcore.CryptFilter`. */
interface CryptFilterData {
  name: string;
  cfm?: string;
  authEvent?: string;
  length?: number | null;
}

/** Decoded /P permissions, mirroring `pdfcore.Permissions`. */
interface PermissionsData {
  print: boolean;
  modify: boolean;
  copy: boolean;
  annotate: boolean;
  fillForms: boolean;
  extractForAccessibility: boolean;
  assemble: boolean;
  printHighQuality: boolean;
}

/** Encryption summary payload, mirroring `pdfcore.EncryptionSummary`. */
export interface EncryptionSummaryData {
  encrypted: boolean;
  object?: string;
  filter?: string;
  subFilter?: string;
  v?: number;
  r?: number;
  length?: number | null;
  cryptFilters?: CryptFilterData[] | null;
  stmF?: string;
  strF?: string;
  eff?: string;
  streamMethod?: string;
  stringMethod?: string;
  fileMethod?: string;
  encryptMetadata?: boolean | null;
  p?: number | null;
  permissions?: PermissionsData | null;
  authenticatedAs?: string;
  emptyPassword?: boolean | null;
  warning?: string;
}

/** Props for {@link EncryptionSection}. */
export interface EncryptionSectionProps {
  /** The summary, or null when the call failed. */
  summary: EncryptionSummaryData | null;
  /** The rejected call's message, shown in place of the rows. */
  error: string | null;
}

type Row = [label: string, value: string] | { heading: string };

/** Formats /P as its signed value and its 32-bit hex form. */
function formatP(p: number): string {
  return `${p} (0x${(p >>> 0).toString(16).toUpperCase().padStart(8, '0')})`;
}

/** Renders the entries of one crypt filter that are present. */
function cryptFilterText(cf: CryptFilterData): string {
  const parts: string[] = [];
  if (cf.cfm) parts.push(`CFM ${cf.cfm}`);
  if (cf.authEvent) parts.push(`AuthEvent ${cf.authEvent}`);
  if (cf.length != null) parts.push(`Length ${cf.length}`);
  return parts.length > 0 ? parts.join(', ') : '(empty)';
}

/** Builds the rows in the CLI's plain-text order, leaving out absent entries. */
function summaryRows(s: EncryptionSummaryData): Row[] {
  const rows: Row[] = [
    ['Encrypted', 'yes'],
    ['Object', s.object ?? ''],
    ['Filter', s.filter ?? ''],
  ];
  if (s.subFilter) rows.push(['SubFilter', s.subFilter]);
  rows.push(['V', String(s.v ?? '')], ['R', String(s.r ?? '')]);
  if (s.length != null) rows.push(['Length', String(s.length)]);
  if (s.cryptFilters && s.cryptFilters.length > 0) {
    rows.push({ heading: 'Crypt filters' });
    for (const cf of s.cryptFilters) rows.push([cf.name, cryptFilterText(cf)]);
  }
  if (s.stmF) rows.push(['StmF', s.stmF]);
  if (s.strF) rows.push(['StrF', s.strF]);
  if (s.eff) rows.push(['EFF', s.eff]);
  rows.push(
    ['Stream method', s.streamMethod ?? ''],
    ['String method', s.stringMethod ?? ''],
    ['File method', s.fileMethod ?? ''],
  );
  if (s.encryptMetadata != null) rows.push(['EncryptMetadata', String(s.encryptMetadata)]);
  if (s.p != null && s.permissions) {
    const p = s.permissions;
    // R2 reads fill forms, accessibility, assembly and high-quality print from other bits.
    const r2 = s.r === 2;
    const allowed = (v: boolean) => (v ? 'allowed' : 'denied');
    rows.push(
      ['P', formatP(s.p)],
      { heading: 'Permissions' },
      ['print (bit 3)', allowed(p.print)],
      ['modify (bit 4)', allowed(p.modify)],
      ['copy (bit 5)', allowed(p.copy)],
      ['annotate (bit 6)', allowed(p.annotate)],
      [`fill forms (${r2 ? 'bit 6' : 'bit 9'})`, allowed(p.fillForms)],
      [`extract for accessibility (${r2 ? 'bit 5' : 'bit 10'})`, allowed(p.extractForAccessibility)],
      [`assemble (${r2 ? 'bit 4' : 'bit 11'})`, allowed(p.assemble)],
      [`high-quality print (${r2 ? 'bit 3' : 'bits 3, 12'})`, allowed(p.printHighQuality)],
    );
  }
  rows.push(['Authenticated as', `${s.authenticatedAs ?? ''} password${s.emptyPassword ? ' (empty)' : ''}`]);
  if (s.warning) rows.push(['Warning', s.warning]);
  return rows;
}

/**
 * Encryption key/value block for the Metadata tab: the summary rows for an
 * encrypted file, "Not encrypted" for a plain one, or the call's error.
 */
export function EncryptionSection({ summary, error }: EncryptionSectionProps) {
  let body;
  if (error) {
    body = <ProblemCallout tone="error" testid="metadata-encryption-error">{error}</ProblemCallout>;
  } else if (!summary?.encrypted) {
    body = <div className="text-text-muted text-xs">Not encrypted</div>;
  } else {
    body = (
      <dl className="text-xs font-mono grid grid-cols-[auto_1fr] gap-x-3 gap-y-0.5">
        {summaryRows(summary).map((row, i) =>
          Array.isArray(row) ? (
            <div key={i} className="contents">
              <dt className="text-text-muted">{row[0]}</dt>
              <dd className="text-text break-all">{row[1]}</dd>
            </div>
          ) : (
            <div key={i} className="col-span-2 text-text-secondary mt-1">{row.heading}</div>
          ),
        )}
      </dl>
    );
  }
  return (
    <div className="mb-4" data-testid="metadata-encryption">
      <h3 className="text-xs font-medium text-text-secondary mb-1">Encryption</h3>
      {body}
    </div>
  );
}

export default EncryptionSection;
