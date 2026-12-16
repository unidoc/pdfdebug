/**
 * ValidateView with the object syntax profile: the selector offers it after
 * the pdfcpu validator, Run checks calls Validate(tabId, 'syntax'), findings
 * group under Errors and Warnings and jump to their object, and a clean run
 * has no structural-subset note.
 *
 * Run: cd frontend && npx vitest run src/components/ValidateView.syntax.test.tsx
 */
import { render, screen, fireEvent, waitFor, within } from '@testing-library/react';
import { describe, test, expect, vi, beforeEach } from 'vitest';
import { ValidateView } from './ValidateView';

const mockValidate = vi.fn();
vi.mock('../../bindings/unidoc-pdf-debugger/internal/pdfservice/pdfservice.js', () => ({
  Validate: (...a: unknown[]) => mockValidate(...a),
}));

const RULES = [
  { ruleId: 'object-unreadable', specRef: 'ISO 32000-1:2008, 7.3, 7.3.10', severity: 'error', checks: 'objects pdfcpu cannot parse', evaluated: true, findings: 1 },
  { ruleId: 'object-syntax', specRef: 'ISO 32000-1:2008, 7.3.7', severity: 'error', checks: 'objects pdfcpu reads by skipping part of them', evaluated: true, findings: 1 },
  { ruleId: 'object-header', specRef: 'ISO 32000-1:2008, 7.3.10, 7.5.4', severity: 'error', checks: 'object headers', evaluated: true, findings: 0 },
  { ruleId: 'object-null', specRef: 'ISO 32000-1:2008, 7.3.9, 7.3.10', severity: 'warning', checks: 'objects that read as null', evaluated: true, findings: 1 },
  { ruleId: 'xref-entry', specRef: 'ISO 32000-1:2008, 7.5.4', severity: 'warning', checks: 'cross-reference data pdfcpu reads around', evaluated: true, findings: 0 },
];

function problem(ruleId: string, severity: string, message: string, objNum: number, specRef: string) {
  return { ruleId, profile: 'syntax', severity, message, objRef: `${objNum} 0 R`, objNodeId: `obj:0:${objNum}`, specRef };
}

const syntaxResult = {
  profile: 'syntax',
  summary: { errors: 2, warnings: 1, info: 0 },
  problems: [
    problem('object-unreadable', 'error', 'object 7 0 at offset 456: pdfcpu cannot parse it (parse: unterminated dictionary) and shows it as null', 7, 'ISO 32000-1:2008, 7.3, 7.3.10'),
    problem('object-syntax', 'error', "object 5 0 at offset 296: pdfcpu's strict parser rejects it (parse: corrupt dictionary key); the relaxed reading pdfdebug shows skips or replaces part of it", 5, 'ISO 32000-1:2008, 7.3.7'),
    problem('object-null', 'warning', 'object 8 0 at offset 520 reads as null: it is empty, written as null, or holds tokens pdfcpu reads as null', 8, 'ISO 32000-1:2008, 7.3.9, 7.3.10'),
  ],
  disclaimer: 'structural checks only - not full conformance; use veraPDF for authoritative PDF/A / PDF/UA validation',
  scope: 'A subset of syntax checks. This is not a conformance check.',
  rules: RULES,
};

beforeEach(() => {
  vi.clearAllMocks();
  mockValidate.mockResolvedValue(syntaxResult);
});

describe('ValidateView object syntax profile', () => {
  test('the selector offers Object syntax (pdfcpu parser) right after pdfcpu validator', () => {
    render(<ValidateView tabId="tab-1" active onNavigate={vi.fn()} />);
    const select = screen.getByTestId('validate-profile') as HTMLSelectElement;
    const labels = Array.from(select.options).map((o) => o.textContent);
    const pdfcpu = labels.indexOf('pdfcpu validator');
    expect(pdfcpu).toBeGreaterThanOrEqual(0);
    expect(labels[pdfcpu + 1]).toBe('Object syntax (pdfcpu parser)');
    expect(select.options[pdfcpu + 1].value).toBe('syntax');
  });

  test('Run checks on the syntax profile calls Validate with syntax', async () => {
    render(<ValidateView tabId="tab-1" active onNavigate={vi.fn()} />);
    fireEvent.change(screen.getByTestId('validate-profile'), { target: { value: 'syntax' } });
    expect((screen.getByTestId('validate-profile') as HTMLSelectElement).value).toBe('syntax');
    fireEvent.click(screen.getByTestId('validate-run'));
    await waitFor(() => expect(mockValidate).toHaveBeenCalledWith('tab-1', 'syntax'));
  });

  test('findings group under Errors and Warnings and each jumps to its object', async () => {
    const onNavigate = vi.fn();
    render(<ValidateView tabId="tab-1" active onNavigate={onNavigate} />);
    fireEvent.change(screen.getByTestId('validate-profile'), { target: { value: 'syntax' } });
    fireEvent.click(screen.getByTestId('validate-run'));
    await waitFor(() => expect(screen.getAllByTestId('validate-problem')).toHaveLength(3));

    expect(within(screen.getByTestId('validate-group-error')).getAllByTestId('validate-problem')).toHaveLength(2);
    expect(within(screen.getByTestId('validate-group-warning')).getAllByTestId('validate-problem')).toHaveLength(1);

    for (const row of screen.getAllByTestId('validate-problem')) fireEvent.click(row);
    expect(onNavigate.mock.calls.map((c) => c[0])).toEqual(['obj:0:7', 'obj:0:5', 'obj:0:8']);
  });

  test('a clean syntax run names the rule count without the structural-subset note', async () => {
    mockValidate.mockResolvedValue({
      ...syntaxResult,
      summary: { errors: 0, warnings: 0, info: 0 },
      problems: [],
      rules: RULES.map((r) => ({ ...r, findings: 0 })),
    });
    render(<ValidateView tabId="tab-1" active onNavigate={vi.fn()} />);
    fireEvent.change(screen.getByTestId('validate-profile'), { target: { value: 'syntax' } });
    fireEvent.click(screen.getByTestId('validate-run'));
    const empty = await screen.findByTestId('validate-empty');
    expect(empty.textContent).toBe('None of the 5 rules checked found a problem');
  });

  test('the syntax check does not run until Run checks is pressed', async () => {
    render(<ValidateView tabId="tab-1" active onNavigate={vi.fn()} />);
    fireEvent.change(screen.getByTestId('validate-profile'), { target: { value: 'syntax' } });
    await new Promise((r) => setTimeout(r, 0));
    expect(mockValidate).not.toHaveBeenCalledWith('tab-1', 'syntax');
  });
});
