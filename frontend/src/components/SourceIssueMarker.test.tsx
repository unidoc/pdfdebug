/**
 * SourceIssueMarker: the subscribed tab-label marker for one issue source of
 * one tab. It renders the issue dot with the source's highest severity, the
 * messages joined with "; " as title and accessible name, and the
 * tab-issue-<source> test id, or nothing when the source has no issues.
 *
 * Run: cd frontend && npx vitest run src/components/SourceIssueMarker.test.tsx
 */
import { render, screen, act } from '@testing-library/react';
import { describe, test, expect, vi, beforeEach } from 'vitest';
import { SourceIssueMarker } from './SourceIssueMarker';
import { resetDocumentIssuesStore, setIssues } from '../lib/documentIssues';

vi.mock('../../bindings/unidoc-pdf-debugger/internal/pdfservice/pdfservice.js', () => ({
  GetDocumentProblems: vi.fn().mockResolvedValue([]),
}));

beforeEach(() => {
  resetDocumentIssuesStore();
});

describe('SourceIssueMarker', () => {
  test('renders nothing while the source has no issues', () => {
    const { container } = render(<SourceIssueMarker tabId="m-1" source="xref" />);
    expect(container).toBeEmptyDOMElement();
    expect(screen.queryByTestId('tab-issue-xref')).toBeNull();
  });

  test('an error issue renders an error-tone marker titled with its message', () => {
    render(<SourceIssueMarker tabId="m-2" source="xref" />);
    act(() => setIssues('m-2', 'xref', [{ severity: 'error', message: 'xref table could not be read' }]));

    const marker = screen.getByTestId('tab-issue-xref');
    expect(marker).toHaveAttribute('data-tone', 'error');
    expect(marker).toHaveAttribute('title', 'xref table could not be read');
    expect(marker).toHaveAttribute('aria-label', 'xref table could not be read');
    expect(screen.getByRole('img', { name: 'xref table could not be read' })).toBe(marker);
  });

  test('mixed severities give the highest tone and a joined title', () => {
    render(<SourceIssueMarker tabId="m-3" source="metadata" />);
    act(() =>
      setIssues('m-3', 'metadata', [
        { severity: 'warning', message: 'info dictionary is damaged' },
        { severity: 'error', message: 'Could not read the encryption dictionary: boom' },
      ]),
    );

    const marker = screen.getByTestId('tab-issue-metadata');
    const title = 'info dictionary is damaged; Could not read the encryption dictionary: boom';
    expect(marker).toHaveAttribute('data-tone', 'error');
    expect(marker).toHaveAttribute('title', title);
    expect(marker).toHaveAttribute('aria-label', title);
  });

  test('a warning-only source renders a warning-tone marker', () => {
    render(<SourceIssueMarker tabId="m-4" source="embedded" />);
    act(() => setIssues('m-4', 'embedded', [{ severity: 'warning', message: '1 embedded file could not be read completely' }]));
    expect(screen.getByTestId('tab-issue-embedded')).toHaveAttribute('data-tone', 'warning');
  });

  test('the marker goes away when the source reports an empty list', () => {
    render(<SourceIssueMarker tabId="m-5" source="validate" />);
    act(() => setIssues('m-5', 'validate', [{ severity: 'warning', message: '1 rule could not be evaluated' }]));
    expect(screen.getByTestId('tab-issue-validate')).toBeInTheDocument();
    act(() => setIssues('m-5', 'validate', []));
    expect(screen.queryByTestId('tab-issue-validate')).toBeNull();
  });

  test('issues of another tab or another source do not show', () => {
    render(<SourceIssueMarker tabId="m-6" source="diff" />);
    act(() => {
      setIssues('m-7', 'diff', [{ severity: 'error', message: 'other tab' }]);
      setIssues('m-6', 'signatures', [{ severity: 'error', message: 'other source' }]);
    });
    expect(screen.queryByTestId('tab-issue-diff')).toBeNull();
  });

  test('follows the tab id it is given', () => {
    act(() => setIssues('m-9', 'plaintext', [{ severity: 'error', message: 'plain text failed' }]));
    const { rerender } = render(<SourceIssueMarker tabId="m-8" source="plaintext" />);
    expect(screen.queryByTestId('tab-issue-plaintext')).toBeNull();
    rerender(<SourceIssueMarker tabId="m-9" source="plaintext" />);
    expect(screen.getByTestId('tab-issue-plaintext')).toHaveAttribute('title', 'plain text failed');
  });
});
