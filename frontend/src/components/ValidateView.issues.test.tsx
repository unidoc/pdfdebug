/**
 * Validate view problem reporting: a rejected Validate shows the extracted
 * message in an error callout and marks the Validate source; a result with a
 * rule that could not be evaluated shows a warning summary at the top and
 * marks the source as a warning; findings alone mark nothing; changing the
 * profile clears the mark; a run that finishes after the user switched
 * documents marks the tab it ran for.
 *
 * Run: cd frontend && npx vitest run src/components/ValidateView.issues.test.tsx
 */
import { render, screen, fireEvent, waitFor, act, within } from '@testing-library/react';
import { describe, test, expect, vi, beforeEach } from 'vitest';
import { ValidateView } from './ValidateView';
import { SourceIssueMarker } from './SourceIssueMarker';
import { resetDocumentIssuesStore } from '../lib/documentIssues';

const mockValidate = vi.fn();
vi.mock('../../bindings/unidoc-pdf-debugger/internal/pdfservice/pdfservice.js', () => ({
  Validate: (...a: unknown[]) => mockValidate(...a),
}));

const envelope = (message: string) => new Error(JSON.stringify({ message, cause: null, kind: 'RuntimeError' }));

const finding = {
  ruleId: 'font-embedding',
  profile: 'pdfa-1b',
  severity: 'error',
  message: 'font /F1 is not embedded',
  objRef: '4 0 R',
  objNodeId: 'obj:0:4',
  specRef: 'ISO 19005-1:2005, 6.3.4',
};

const rule = (ruleId: string, evaluated: boolean, findings = 0) => ({
  ruleId,
  specRef: 'ISO 19005-1:2005',
  severity: 'error',
  checks: 'a check',
  evaluated,
  findings,
});

const findingsAllEvaluated = {
  profile: 'pdfa-1b',
  summary: { errors: 1, warnings: 0 },
  problems: [finding],
  scope: 'subset',
  rules: [rule('font-embedding', true, 1), rule('lang', true)],
};

const oneNotEvaluated = {
  profile: 'pdfa-1b',
  summary: { errors: 0, warnings: 0 },
  problems: [],
  scope: 'subset',
  rules: [rule('font-embedding', false), rule('lang', true)],
};

function view(tabId: string, markerTabId = tabId) {
  return (
    <>
      <ValidateView tabId={tabId} active onNavigate={vi.fn()} />
      <SourceIssueMarker tabId={markerTabId} source="validate" />
    </>
  );
}

beforeEach(() => {
  vi.clearAllMocks();
  mockValidate.mockReset();
  resetDocumentIssuesStore();
});

describe('validate run failure', () => {
  test('shows the extracted message in an error callout and marks the tab', async () => {
    mockValidate.mockRejectedValueOnce(envelope('validator crashed'));
    render(view('tab-v'));
    fireEvent.click(screen.getByTestId('validate-run'));

    const callout = await screen.findByTestId('validate-error');
    expect(callout.textContent).toContain('validator crashed');
    expect(callout.textContent).not.toContain('"message"');
    expect(callout.className).toContain('text-error');
    expect(callout.className).toContain('border-error/60');

    const marker = await screen.findByTestId('tab-issue-validate');
    expect(marker.getAttribute('data-tone')).toBe('error');
    expect(marker.getAttribute('title')).toContain('validator crashed');
  });

  test('a later successful run clears the mark', async () => {
    mockValidate.mockRejectedValueOnce(new Error('validator crashed')).mockResolvedValueOnce(findingsAllEvaluated);
    render(view('tab-v'));
    fireEvent.click(screen.getByTestId('validate-run'));
    await screen.findByTestId('tab-issue-validate');

    fireEvent.click(screen.getByTestId('validate-run'));
    await waitFor(() => expect(screen.queryByTestId('tab-issue-validate')).toBeNull());
  });
});

describe('rules that could not be evaluated', () => {
  test('mark the tab as a warning and show the summary callout', async () => {
    mockValidate.mockResolvedValueOnce(oneNotEvaluated);
    render(view('tab-v'));
    fireEvent.click(screen.getByTestId('validate-run'));

    const summary = await screen.findByTestId('validate-issues');
    expect(summary.textContent).toMatch(/1 rules? could not be evaluated/);
    expect(summary.className).toContain('text-warning');

    const marker = await screen.findByTestId('tab-issue-validate');
    expect(marker.getAttribute('data-tone')).toBe('warning');
    expect(marker.getAttribute('title')).toMatch(/1 rules? could not be evaluated/);
  });

  test('findings with every rule evaluated mark nothing', async () => {
    mockValidate.mockResolvedValueOnce(findingsAllEvaluated);
    render(view('tab-v'));
    fireEvent.click(screen.getByTestId('validate-run'));

    await screen.findByTestId('validate-summary');
    expect(screen.queryByTestId('tab-issue-validate')).toBeNull();
    expect(screen.queryByTestId('validate-issues')).toBeNull();
  });

  test('changing the profile clears the mark', async () => {
    mockValidate.mockResolvedValueOnce(oneNotEvaluated);
    render(view('tab-v'));
    fireEvent.click(screen.getByTestId('validate-run'));
    await screen.findByTestId('tab-issue-validate');

    fireEvent.change(screen.getByTestId('validate-profile'), { target: { value: 'pdfua-1-structural' } });
    await waitFor(() => expect(screen.queryByTestId('tab-issue-validate')).toBeNull());
  });

  test('a run that finishes after a document switch marks the tab it ran for', async () => {
    let resolveRun: (v: unknown) => void = () => {};
    mockValidate.mockReturnValueOnce(new Promise((r) => { resolveRun = r; }));
    const { rerender } = render(view('tab-a'));
    fireEvent.click(screen.getByTestId('validate-run'));

    rerender(
      <>
        <ValidateView tabId="tab-b" active onNavigate={vi.fn()} />
        <span data-testid="marker-a"><SourceIssueMarker tabId="tab-a" source="validate" /></span>
        <span data-testid="marker-b"><SourceIssueMarker tabId="tab-b" source="validate" /></span>
      </>,
    );
    await act(async () => { resolveRun(oneNotEvaluated); });

    await waitFor(() => expect(within(screen.getByTestId('marker-a')).queryByTestId('tab-issue-validate')).not.toBeNull());
    expect(within(screen.getByTestId('marker-b')).queryByTestId('tab-issue-validate')).toBeNull();
    expect(screen.queryByTestId('validate-issues')).toBeNull();
  });
});
