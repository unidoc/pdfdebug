/**
 * @file Validate view -- document-level panel for a named subset of structural
 * checks. A "Run checks" action with a profile selector runs the bounded
 * PDF/A-1b, PDF/UA-1 or PDF/UA-2 structural rule set, pdfcpu's own validator on a
 * separate parse, or the object syntax check (every object re-read with
 * pdfcpu's strict parser on a separate parse). A Validate run request for the shown tab (the pdfcpu
 * banner's Details) selects its profile and runs it. Each result shows either a clean
 * sentence naming the rule count or the problems grouped by severity, then a
 * collapsible section with the profile's scope sentence and the rules checked
 * (id, spec ref, outcome, what each rule checks). Each document tab keeps its
 * own profile, result and section state. Clicking an object-scoped problem jumps TreePanel to the offending
 * object via the existing NAVIGATE_TO_REF wiring; a problem with no object node
 * id is shown but not clickable, while a non-empty-but-unresolvable id degrades
 * gracefully through the reducer's navigation-error path (never a broken jump).
 * The not-authoritative disclaimer is ALWAYS visible and the panel NEVER states
 * an authoritative conformance verdict.
 */
import { useEffect, useRef, useState } from 'react';
import { Validate } from '../../bindings/unidoc-pdf-debugger/internal/pdfservice/pdfservice.js';
import { extractErrorMessage } from '../lib/extractErrorMessage';
import { clearValidateRequest, useValidateRequest } from '../lib/pdfcpuCheck';
import { SMALL_BUTTON } from './buttonStyles';
import { ProblemCallout } from './ProblemCallout';
import { setIssues } from '../lib/documentIssues';

/** One structural problem, mirroring `pdfcore.Problem`. */
export interface ValidateProblem {
  ruleId: string;
  profile: string;
  severity: string;
  message: string;
  objRef: string;
  objNodeId: string;
  specRef: string;
}

/** One rule that ran and its outcome, mirroring `pdfcore.RuleInfo`. */
export interface ValidateRuleInfo {
  ruleId: string;
  specRef: string;
  severity: string;
  checks: string;
  /** False when the rule degraded to an info problem. */
  evaluated: boolean;
  /** Problems the rule emitted in this run (0 when not evaluated). */
  findings: number;
}

/** The validation outcome, mirroring `pdfcore.ValidationResult`. */
export interface ValidateResult {
  profile: string;
  summary: { errors: number; warnings: number; info?: number };
  problems: ValidateProblem[];
  disclaimer?: string;
  scope: string;
  rules: ValidateRuleInfo[];
}

/** Props for {@link ValidateView}. */
export interface ValidateViewProps {
  /** Active document tab ID. */
  tabId: string;
  /** True when the Validate tab is active (unused: results persist per document tab). */
  active: boolean;
  /** Dispatches NAVIGATE_TO_REF to jump TreePanel to an object-scoped problem. */
  onNavigate: (nodeId: string) => void;
  /** Open document tab IDs; saved panel state of any other tab is dropped. */
  openTabIds?: string[];
}

/** One document's Validate panel state, kept while another document is shown. */
interface SavedValidation {
  profile: string;
  result: ValidateResult | null;
  error: string | null;
  running: boolean;
  rulesExpanded: boolean;
}

/** The profile a document starts on before its selector is changed. */
const DEFAULT_PROFILE = 'pdfa-1b';

/** The bounded, explicit profiles. */
const PROFILES: { value: string; label: string }[] = [
  { value: 'pdfa-1b', label: 'PDF/A-1b (structural subset)' },
  { value: 'pdfua-1-structural', label: 'PDF/UA-1 (structural subset)' },
  { value: 'pdfua-2-structural', label: 'PDF/UA-2 (structural subset)' },
  { value: 'pdfcpu', label: 'pdfcpu validator' },
  { value: 'syntax', label: 'Object syntax (pdfcpu parser)' },
];

/** Profiles that are not a structural subset of a standard. */
const NON_SUBSET_PROFILES = ['pdfcpu', 'syntax'];

/** Severity groups in display order, each with its stable testid. */
const SEVERITY_GROUPS: { severity: string; testid: string; label: string }[] = [
  { severity: 'error', testid: 'validate-group-error', label: 'Errors' },
  { severity: 'warning', testid: 'validate-group-warning', label: 'Warnings' },
  { severity: 'info', testid: 'validate-group-info', label: 'Info' },
];

/**
 * The always-visible honesty disclaimer. Deliberately free of any
 * authoritative verdict language ("compliant" / "valid" / "passed").
 */
// Kept byte-identical to pdfcore.DisclaimerText so the CLI and GUI never ship
// two different honesty-guardrail wordings. (The banner is shown before a run
// too, so a client-side constant is required rather than result.disclaimer.)
const DISCLAIMER =
  'structural checks only - not full conformance; use veraPDF for authoritative PDF/A / PDF/UA validation';

/** One problem row. Object-scoped problems are clickable (jump to node);
 *  object-ref-less (document-level) problems are shown but not clickable. */
function ProblemRow({
  problem,
  onNavigate,
}: {
  problem: ValidateProblem;
  onNavigate: (nodeId: string) => void;
}) {
  const clickable = Boolean(problem.objNodeId);
  return (
    <div
      data-testid="validate-problem"
      role={clickable ? 'button' : undefined}
      tabIndex={clickable ? 0 : undefined}
      onClick={clickable ? () => onNavigate(problem.objNodeId) : undefined}
      onKeyDown={
        clickable
          ? (e) => {
              // Keyboard activation parity with mouse click (Enter/Space),
              // matching the role="button" idiom used elsewhere in the panel.
              if (e.key === 'Enter' || e.key === ' ') {
                e.preventDefault();
                onNavigate(problem.objNodeId);
              }
            }
          : undefined
      }
      className={
        'border border-border rounded px-2 py-1.5 mb-1.5 text-xs font-mono ' +
        (clickable
          ? 'cursor-pointer hover:bg-surface-hover'
          : 'cursor-default text-text-secondary')
      }
    >
      <div className="text-text break-all">{problem.message}</div>
      <div className="text-text-muted mt-0.5 flex gap-3 flex-wrap">
        {problem.objRef ? (
          <span>{problem.objRef}</span>
        ) : (
          // Document-level problem (no object ref): flagged as the "Document"
          // group so it is visually distinct from object-scoped rows.
          <span data-testid="validate-doc-label" className="uppercase tracking-wide">
            Document
          </span>
        )}
        <span>{problem.ruleId}</span>
        <span>{problem.specRef}</span>
      </div>
    </div>
  );
}

/** Outcome column text for one rule. */
function ruleOutcome(rule: ValidateRuleInfo): string {
  return rule.evaluated ? `${rule.findings} found` : 'not evaluated';
}

/**
 * The scope sentence and the rules that ran, in a section below the findings
 * that starts collapsed. Its toggle names the rule count and how many rules
 * could not be evaluated, so a collapsed section never hides a degraded rule.
 */
function RulesChecked({
  result,
  expanded,
  onToggle,
}: {
  result: ValidateResult;
  expanded: boolean;
  onToggle: () => void;
}) {
  const notEvaluated = result.rules.filter((r) => !r.evaluated).length;
  return (
    <div className="mt-3 border-t border-border pt-2">
      <button
        type="button"
        data-testid="validate-rules-toggle"
        aria-expanded={expanded}
        aria-controls={expanded ? 'validate-rules-body' : undefined}
        onClick={onToggle}
        className="text-xs font-medium text-text-secondary hover:text-text"
      >
        <span className="inline-block w-4 text-text-muted">{expanded ? 'v' : '>'}</span>
        Rules checked ({result.rules.length}
        {notEvaluated > 0 ? `, ${notEvaluated} not evaluated` : ''})
      </button>
      {expanded && (
        <div id="validate-rules-body" className="mt-2">
          <div className="text-xs text-text-muted mb-2" data-testid="validate-scope">
            {result.scope}
          </div>
          <div data-testid="validate-rules">
            {/* One grid for all rows so the columns line up; a long spec
            reference or description wraps inside its own column, so neither
            takes the other's width in a narrow window. */}
            <div className="grid grid-cols-[max-content_minmax(0,1fr)_max-content_minmax(0,2fr)] gap-x-3 gap-y-1 text-xs font-mono">
              {result.rules.map((rule) => (
                <div key={rule.ruleId} className="contents" data-testid="validate-rule">
                  <span className="text-text">{rule.ruleId}</span>
                  <span className="text-text-muted break-words">{rule.specRef}</span>
                  <span className="text-text">{ruleOutcome(rule)}</span>
                  <span className="text-text-muted break-words">{rule.checks}</span>
                </div>
              ))}
            </div>
          </div>
        </div>
      )}
    </div>
  );
}

/** Number of rules in result that could not be evaluated. */
function notEvaluatedCount(result: ValidateResult | null): number {
  return (result?.rules ?? []).filter((r) => !r.evaluated).length;
}

/** Summary text for n rules that could not be evaluated. */
function notEvaluatedText(n: number): string {
  return n === 1 ? '1 rule could not be evaluated' : `${n} rules could not be evaluated`;
}

/**
 * Document-level structural-validation panel. Self-contained: it runs the
 * chosen profile against `tabId` on demand and renders the grouped result.
 */
export function ValidateView({
  tabId,
  active: _active,
  onNavigate,
  openTabIds,
}: ValidateViewProps) {
  const [profile, setProfile] = useState<string>(DEFAULT_PROFILE);
  const [result, setResult] = useState<ValidateResult | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [running, setRunning] = useState(false);
  // The scope sentence and rule list sit in a section that starts collapsed;
  // the choice is kept per document and across runs.
  const [rulesExpanded, setRulesExpanded] = useState(false);

  // The panel is a single instance reused across document tabs, so each
  // document's profile, result, error, in-flight state and rules-section state
  // is kept here by tabId and restored when that document becomes active
  // again. A reload mints a new tabId, so a reloaded document starts with no
  // result.
  const savedRef = useRef(new Map<string, SavedValidation>());
  const save = (id: string, patch: Partial<SavedValidation>) => {
    const prev = savedRef.current.get(id) ?? {
      profile: profileRef.current,
      result: null,
      error: null,
      running: false,
      rulesExpanded: false,
    };
    savedRef.current.set(id, { ...prev, ...patch });
  };

  const openKey = openTabIds?.join('\n');
  useEffect(() => {
    if (openKey === undefined) return;
    const open = new Set(openKey.split('\n'));
    for (const id of savedRef.current.keys()) {
      if (!open.has(id)) savedRef.current.delete(id);
    }
  }, [openKey]);

  // Tracks the currently-active tab and selected profile so an in-flight run
  // only updates the screen when its document and profile are still shown.
  const tabIdRef = useRef(tabId);
  tabIdRef.current = tabId;
  const profileRef = useRef(profile);
  profileRef.current = profile;
  // Number of the latest run started per tab; only that run's handlers apply.
  const runSeqRef = useRef(new Map<string, number>());

  useEffect(() => {
    const saved = savedRef.current.get(tabId);
    setProfile(saved?.profile ?? DEFAULT_PROFILE);
    setResult(saved?.result ?? null);
    setError(saved?.error ?? null);
    setRunning(saved?.running ?? false);
    setRulesExpanded(saved?.rulesExpanded ?? false);
  }, [tabId]);

  const runChecks = (runProfile: string = profile) => {
    if (!tabId) return;
    const runTabId = tabId;
    // A run is applied to its document's saved entry only while it is that
    // document's latest run and the profile is unchanged; the screen follows
    // only while that document is still shown. Every handler below checks
    // current() first, and the shown document's profile is its saved profile,
    // so the tab check is enough.
    const seq = (runSeqRef.current.get(runTabId) ?? 0) + 1;
    runSeqRef.current.set(runTabId, seq);
    const current = () =>
      runSeqRef.current.get(runTabId) === seq && savedRef.current.get(runTabId)?.profile === runProfile;
    const shown = () => tabIdRef.current === runTabId;
    save(runTabId, { profile: runProfile, error: null, running: true });
    setRunning(true);
    setError(null);
    Validate(runTabId, runProfile)
      .then((res: unknown) => {
        if (!current()) return;
        const unevaluated = notEvaluatedCount(res as ValidateResult);
        setIssues(runTabId, 'validate', unevaluated > 0 ? [{ severity: 'warning', message: notEvaluatedText(unevaluated) }] : []);
        save(runTabId, { result: res as ValidateResult });
        if (shown()) setResult(res as ValidateResult);
      })
      .catch((err: unknown) => {
        if (!current()) return;
        const msg = extractErrorMessage(err);
        setIssues(runTabId, 'validate', [{ severity: 'error', message: `Could not run the checks: ${msg}` }]);
        save(runTabId, { error: msg });
        if (shown()) setError(msg);
      })
      .finally(() => {
        if (!current()) return;
        save(runTabId, { running: false });
        if (shown()) setRunning(false);
      });
  };

  // A run request for this tab selects its profile and runs it. A run still in
  // flight for the tab is superseded and dropped by its current() check.
  const runRequest = useValidateRequest();
  useEffect(() => {
    if (!runRequest || !tabId || runRequest.tabId !== tabId) return;
    clearValidateRequest();
    profileRef.current = runRequest.profile;
    setProfile(runRequest.profile);
    setResult(null);
    save(tabId, { profile: runRequest.profile, result: null });
    runChecks(runRequest.profile);
    // runChecks and save read refs and the current tab only.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [runRequest, tabId]);

  return (
    <div className="h-full flex flex-col" data-testid="validate-view">
      <div className="flex items-center gap-2 px-3 py-2 border-b border-border bg-surface flex-shrink-0">
        <label className="text-xs text-text-muted" htmlFor="validate-profile-select">
          Profile
        </label>
        <select
          id="validate-profile-select"
          data-testid="validate-profile"
          className="text-xs bg-surface border border-border rounded px-1.5 py-0.5 text-text"
          value={profile}
          // Locked while a run is in flight so the profile cannot change out
          // from under an unresolved Validate call (which would otherwise render
          // the old profile's findings under the newly-selected profile).
          disabled={running}
          onChange={(e) => {
            // Changing the profile invalidates the displayed result (it was run
            // for the previous profile); clear it so the panel never shows
            // findings that do not match the selected profile.
            setProfile(e.target.value);
            setResult(null);
            setError(null);
            if (tabId) setIssues(tabId, 'validate', []);
            if (tabId)
              save(tabId, {
                profile: e.target.value,
                result: null,
                error: null,
              });
          }}
        >
          {PROFILES.map((p) => (
            <option key={p.value} value={p.value}>
              {p.label}
            </option>
          ))}
        </select>
        <button
          type="button"
          data-testid="validate-run"
          className={`px-2 py-1 ${SMALL_BUTTON} disabled:opacity-50 disabled:cursor-not-allowed`}
          onClick={() => runChecks()}
          disabled={running || !tabId}
        >
          {running ? 'Running...' : 'Run checks'}
        </button>
      </div>

      <div
        className="px-3 py-1.5 text-xs text-text-muted italic border-b border-border flex-shrink-0"
        data-testid="validate-disclaimer"
      >
        {DISCLAIMER}
      </div>

      <div className="flex-1 min-h-0 overflow-auto p-3">
        {error && (
          <ProblemCallout tone="error" testid="validate-error">
            {error}
          </ProblemCallout>
        )}

        {!error && result && notEvaluatedCount(result) > 0 && (
          <ProblemCallout tone="warning" testid="validate-issues" className="mb-2">
            {notEvaluatedText(notEvaluatedCount(result))}
          </ProblemCallout>
        )}

        {!error && result && result.problems.length === 0 && (
          <div className="text-text-muted text-sm" data-testid="validate-empty">
            None of the {result.rules.length} rule
            {result.rules.length === 1 ? '' : 's'} checked found a problem
            {NON_SUBSET_PROFILES.includes(result.profile) ? '' : ' (structural subset only)'}
          </div>
        )}

        {!error && result && result.problems.length > 0 && (
          <>
            <div className="text-xs text-text-muted mb-2" data-testid="validate-summary">
              {result.summary.errors} error
              {result.summary.errors === 1 ? '' : 's'}, {result.summary.warnings} warning
              {result.summary.warnings === 1 ? '' : 's'}
              {result.summary.info ? (
                <>
                  , {result.summary.info} info problem
                  {result.summary.info === 1 ? '' : 's'}
                </>
              ) : null}{' '}
              (structural checks only)
            </div>
            {SEVERITY_GROUPS.map((g) => {
              const group = result.problems.filter((p) => p.severity === g.severity);
              if (group.length === 0) return null;
              return (
                <div key={g.severity} className="mb-3" data-testid={g.testid}>
                  <h3 className="text-xs font-medium text-text-secondary mb-1">
                    {g.label} ({group.length})
                  </h3>
                  {group.map((p, i) => (
                    <ProblemRow key={`${p.ruleId}-${i}`} problem={p} onNavigate={onNavigate} />
                  ))}
                </div>
              );
            })}
          </>
        )}

        {!error && result && (
          <RulesChecked
            result={result}
            expanded={rulesExpanded}
            onToggle={() => {
              setRulesExpanded(!rulesExpanded);
              if (tabId) save(tabId, { rulesExpanded: !rulesExpanded });
            }}
          />
        )}
      </div>
    </div>
  );
}

export default ValidateView;
