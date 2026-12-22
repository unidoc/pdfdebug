/**
 * @file Document Metadata view -- the Encryption section, then the catalog
 * /Metadata XMP packet and the trailer /Info dictionary fields. The XMP packet
 * is rendered as PLAIN TEXT only (never injected as HTML) in a read-only,
 * scrollable, bounded region; Info fields render as a key/value block.
 */
import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react';
import { GetDocumentMetadata, GetEncryptionSummary } from '../../bindings/unidoc-pdf-debugger/internal/pdfservice/pdfservice.js';
import { extractErrorMessage } from '../lib/extractErrorMessage';
import { EncryptionSection, type EncryptionSummaryData } from './EncryptionSection';
import { ProblemCallout } from './ProblemCallout';
import { setIssues, type Issue } from '../lib/documentIssues';

/** Document metadata payload, mirroring `pdfcore.DocumentMetadata`. */
interface DocumentMetadataData {
  info: Record<string, string>;
  xmp: string;
  warning?: string;
}

/** Result of the encryption summary call for one tab id. */
interface EncryptionResult {
  tabId: string;
  summary: EncryptionSummaryData | null;
  error: string | null;
}

/** Props for {@link DocumentMetadataView}. */
export interface DocumentMetadataViewProps {
  /** Active document tab ID. Empty string renders the no-document empty state. */
  tabId: string;
  /**
   * True when the Metadata tab is active. The metadata fetch is eager
   * regardless; the encryption summary is fetched the first time the tab is
   * active for a tab id.
   */
  active: boolean;
}

/** Ordered /Info keys, mirroring the backend's stable plain-text ordering. */
const INFO_ORDER = ['Title', 'Author', 'Subject', 'Keywords', 'Creator', 'Producer', 'CreationDate', 'ModDate'];

/**
 * Document-level metadata view. Eager-fetches the metadata on tabId change and
 * the encryption summary when the tab is active and the tabId differs from the
 * last one fetched, so returning to a tab fetches it again; both are kept in
 * component state until the tabId changes.
 */
export function DocumentMetadataView({ tabId, active }: DocumentMetadataViewProps) {
  const [data, setData] = useState<DocumentMetadataData | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [encryption, setEncryption] = useState<EncryptionResult | null>(null);
  const encryptionRequested = useRef('');
  // The last issues each fetch reported, per tab id; the metadata source
  // gets their union for that tab.
  const parts = useRef(new Map<string, Record<'metadata' | 'encryption', Issue[]>>());

  const report = useCallback((forTab: string, part: 'metadata' | 'encryption', issues: Issue[]) => {
    const tabParts = { ...(parts.current.get(forTab) ?? { metadata: [], encryption: [] }), [part]: issues };
    parts.current.set(forTab, tabParts);
    setIssues(forTab, 'metadata', [...tabParts.metadata, ...tabParts.encryption]);
  }, []);

  useEffect(() => {
    setData(null);
    setError(null);
  }, [tabId]);

  useEffect(() => {
    if (!tabId) return;
    let cancelled = false;
    GetDocumentMetadata(tabId)
      .then((result: unknown) => {
        if (cancelled) return;
        const md = result as DocumentMetadataData;
        report(tabId, 'metadata', md?.warning ? [{ severity: 'warning', message: md.warning }] : []);
        setData({ info: md?.info ?? {}, xmp: md?.xmp ?? '', warning: md?.warning ?? '' });
      })
      .catch((err: unknown) => {
        if (cancelled) return;
        const msg = extractErrorMessage(err);
        report(tabId, 'metadata', [{ severity: 'error', message: `Could not load the metadata: ${msg}` }]);
        setError(msg);
      });
    return () => { cancelled = true; };
  }, [tabId, report]);

  // Not cancelled when the tab goes inactive, so a fetch in flight still
  // lands. A response for a tab id other than the last one requested is
  // dropped. A failed fetch is retried the next time the tab becomes active.
  useEffect(() => {
    if (!tabId || !active || encryptionRequested.current === tabId) return;
    encryptionRequested.current = tabId;
    const forTab = tabId;
    GetEncryptionSummary(forTab)
      .then((result: unknown) => {
        if (encryptionRequested.current !== forTab) return;
        const summary = (result as EncryptionSummaryData | null) ?? null;
        report(forTab, 'encryption', summary?.warning ? [{ severity: 'warning', message: summary.warning }] : []);
        setEncryption({ tabId: forTab, summary, error: null });
      })
      .catch((err: unknown) => {
        if (encryptionRequested.current !== forTab) return;
        encryptionRequested.current = '';
        const msg = extractErrorMessage(err);
        report(forTab, 'encryption', [{ severity: 'error', message: `Could not read the encryption dictionary: ${msg}` }]);
        setEncryption({ tabId: forTab, summary: null, error: msg });
      });
  }, [tabId, active, report]);

  if (!tabId) {
    return (
      <div className="h-full flex items-center justify-center text-text-muted text-sm" data-testid="metadata-empty-nodoc">
        No document open
      </div>
    );
  }
  const section = encryption && encryption.tabId === tabId && (
    <div className="shrink-0 px-3 pt-3">
      <EncryptionSection summary={encryption.summary} error={encryption.error} />
    </div>
  );
  const withSection = (body: ReactNode) => (
    <div className="h-full overflow-auto flex flex-col">
      {section}
      {body}
    </div>
  );

  if (error) {
    return withSection(
      <div className="p-3">
        <ProblemCallout tone="error" testid="metadata-error">{error}</ProblemCallout>
      </div>
    );
  }
  if (data === null) {
    return withSection(<div className="flex-1" data-testid="metadata-empty-initial" />);
  }

  const infoKeys = Object.keys(data.info);
  // Render known keys first in their canonical order, then any extras.
  const orderedKeys = [
    ...INFO_ORDER.filter((k) => k in data.info),
    ...infoKeys.filter((k) => !INFO_ORDER.includes(k)),
  ];
  const hasInfo = orderedKeys.length > 0;
  const hasXMP = data.xmp !== '';

  if (!hasInfo && !hasXMP && !data.warning) {
    return withSection(
      <div className="flex-1 flex items-center justify-center text-text-muted text-sm" data-testid="metadata-empty">
        No document metadata
      </div>
    );
  }

  return withSection(
    <div className="flex-1 p-3" data-testid="metadata-view">
      {data.warning && (
        <ProblemCallout tone="warning" testid="metadata-warning" className="mb-3">{data.warning}</ProblemCallout>
      )}

      {hasInfo && (
        <div className="mb-4" data-testid="metadata-info">
          <h3 className="text-xs font-medium text-text-secondary mb-1">Info</h3>
          <dl className="text-xs font-mono grid grid-cols-[auto_1fr] gap-x-3 gap-y-0.5">
            {orderedKeys.map((k) => (
              <div key={k} className="contents">
                <dt className="text-text-muted">{k}</dt>
                <dd className="text-text break-all">{data.info[k]}</dd>
              </div>
            ))}
          </dl>
        </div>
      )}

      <div data-testid="metadata-xmp-section">
        <h3 className="text-xs font-medium text-text-secondary mb-1">XMP</h3>
        {/* The XMP packet is rendered as PLAIN TEXT inside <pre>. React escapes
            the string content, so embedded markup (e.g. <script>) is shown
            verbatim and never parsed into the DOM. */}
        <pre
          className="p-2 text-xs font-mono bg-surface border border-border rounded overflow-auto max-h-96 whitespace-pre-wrap break-all"
          data-testid="metadata-xmp"
        >
          {hasXMP ? data.xmp : '(no XMP metadata)'}
        </pre>
      </div>
    </div>
  );
}

export default DocumentMetadataView;
