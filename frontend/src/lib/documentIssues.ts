/**
 * @file The problem store shared by every view: per tab id and source, the
 * list of issues that view last reported, and per tab id whether the
 * document banner was dismissed. A source always reports its full current
 * state; an equal report changes nothing. Tab ids are never reused, so a
 * released id ignores every later report. Lives outside AppState, like the
 * pdfcpu check store.
 */
import { useSyncExternalStore } from 'react';
import { GetDocumentProblems } from '../../bindings/unidoc-pdf-debugger/internal/pdfservice/pdfservice.js';
import { extractErrorMessage } from './extractErrorMessage';

/** Severity of an issue; the same values as ProblemTone. */
export type IssueSeverity = 'error' | 'warning';

/**
 * The surface an issue marks: a detail tab, a rail destination, or the
 * document banner.
 */
export type IssueSource =
  | 'document'
  | 'xref'
  | 'plaintext'
  | 'embedded'
  | 'metadata'
  | 'validate'
  | 'diff'
  | 'signatures'
  | 'structure'
  | 'pages'
  | 'images';

/** One problem a view or the backend reported. */
export interface Issue {
  severity: IssueSeverity;
  message: string;
}

/** The document banner state of a tab. */
export interface DocumentIssuesState {
  issues: readonly Issue[];
  dismissed: boolean;
}

const EMPTY: readonly Issue[] = Object.freeze([]);
const EMPTY_DOCUMENT: DocumentIssuesState = Object.freeze({ issues: EMPTY, dismissed: false });

type Listener = () => void;
const listeners = new Set<Listener>();
let entries = new Map<string, readonly Issue[]>();
const dismissed = new Set<string>();
const documentSnapshots = new Map<string, DocumentIssuesState>();
const started = new Set<string>();
const released = new Set<string>();

const keyOf = (tabId: string, source: IssueSource) => `${tabId}\u0000${source}`;

function notify() {
  for (const l of listeners) l();
}

function subscribe(l: Listener): () => void {
  listeners.add(l);
  return () => {
    listeners.delete(l);
  };
}

function sameIssues(a: readonly Issue[], b: readonly Issue[]): boolean {
  return a.length === b.length && a.every((x, i) => x.severity === b[i].severity && x.message === b[i].message);
}

/**
 * Replaces the issues of source for tabId; an empty list removes them. An
 * equal list, an empty tab id or a released tab id changes nothing.
 */
export function setIssues(tabId: string, source: IssueSource, issues: readonly Issue[]): void {
  if (!tabId || released.has(tabId)) return;
  const key = keyOf(tabId, source);
  if (sameIssues(entries.get(key) ?? EMPTY, issues)) return;
  const next = new Map(entries);
  if (issues.length === 0) next.delete(key);
  else next.set(key, Object.freeze(issues.map((i) => ({ severity: i.severity, message: i.message }))));
  entries = next;
  if (source === 'document') documentSnapshots.delete(tabId);
  notify();
}

/** Drops every issue and the dismissed flag of tabId; later reports for it are ignored. */
export function releaseIssues(tabId: string): void {
  released.add(tabId);
  const prefix = `${tabId}\u0000`;
  let changed = dismissed.delete(tabId);
  const next = new Map(entries);
  for (const key of entries.keys()) {
    if (key.startsWith(prefix)) {
      next.delete(key);
      changed = true;
    }
  }
  documentSnapshots.delete(tabId);
  if (!changed) return;
  entries = next;
  notify();
}

/** Hides the document banner of tabId until its tab is released. */
export function dismissDocumentIssues(tabId: string): void {
  if (!tabId || released.has(tabId) || dismissed.has(tabId)) return;
  dismissed.add(tabId);
  documentSnapshots.delete(tabId);
  notify();
}

/** Returns the issues of source for tabId; a stable empty array when there are none. */
export function useIssues(tabId: string | null, source: IssueSource): readonly Issue[] {
  const snapshot = () => (tabId ? entries.get(keyOf(tabId, source)) ?? EMPTY : EMPTY);
  return useSyncExternalStore(subscribe, snapshot, snapshot);
}

function documentSnapshot(tabId: string | null): DocumentIssuesState {
  if (!tabId) return EMPTY_DOCUMENT;
  const issues = entries.get(keyOf(tabId, 'document')) ?? EMPTY;
  const isDismissed = dismissed.has(tabId);
  if (issues === EMPTY && !isDismissed) return EMPTY_DOCUMENT;
  const cached = documentSnapshots.get(tabId);
  if (cached && cached.issues === issues && cached.dismissed === isDismissed) return cached;
  const fresh = { issues, dismissed: isDismissed };
  documentSnapshots.set(tabId, fresh);
  return fresh;
}

/** Returns the document problems of tabId and whether their banner was dismissed. */
export function useDocumentIssues(tabId: string | null): DocumentIssuesState {
  const snapshot = () => documentSnapshot(tabId);
  return useSyncExternalStore(subscribe, snapshot, snapshot);
}

/** Summarises issues for a marker: the highest severity and the messages joined with "; ". */
export function markerFor(issues: readonly Issue[]): { tone: IssueSeverity; title: string } | null {
  if (issues.length === 0) return null;
  return {
    tone: issues.some((i) => i.severity === 'error') ? 'error' : 'warning',
    title: issues.map((i) => i.message).join('; '),
  };
}

interface DocumentProblemResult {
  code: string;
  severity: string;
  message: string;
}

/**
 * Asks the backend for the document-wide problems of tabId, once per tab id
 * and never for a released one, and reports them as its document issues. A
 * rejection is reported as one warning.
 */
export function startDocumentProblemsCheck(tabId: string): void {
  if (!tabId || started.has(tabId) || released.has(tabId)) return;
  started.add(tabId);
  Promise.resolve(GetDocumentProblems(tabId))
    .then((res: unknown) => {
      const problems = (res ?? []) as DocumentProblemResult[];
      setIssues(
        tabId,
        'document',
        problems.map((p) => ({ severity: p.severity === 'error' ? 'error' : 'warning', message: p.message })),
      );
    })
    .catch((err: unknown) => {
      setIssues(tabId, 'document', [
        { severity: 'warning', message: `Could not check the document for problems: ${extractErrorMessage(err)}` },
      ]);
    });
}

/** Clears the whole store, including the started and released tab ids. For tests. */
export function resetDocumentIssuesStore(): void {
  entries = new Map();
  dismissed.clear();
  documentSnapshots.clear();
  started.clear();
  released.clear();
  notify();
}
