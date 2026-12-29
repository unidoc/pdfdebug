/**
 * DocumentIssueBanner: the banner for document-wide problems of one tab. One
 * problem reads "<file>: <message>"; two or three read "<file>: N problems:
 * m1; m2"; more than three list the first three and "and K more". Listed
 * messages lose one trailing period, a single message keeps it. The banner
 * is a polite status with the highest severity, renders nothing without
 * issues, and Dismiss hides it for that tab id only. A report for another
 * source or another tab does not re-render the banner (counted through its
 * useDocumentIssues calls), move focus or open a dialog.
 *
 * Run: cd frontend && npx vitest run src/components/DocumentIssueBanner.test.tsx
 */
import { render, screen, act, fireEvent, within } from '@testing-library/react';
import { describe, test, expect, vi, beforeEach } from 'vitest';
import { DocumentIssueBanner } from './DocumentIssueBanner';
import { resetDocumentIssuesStore, setIssues, type Issue } from '../lib/documentIssues';

const documentIssuesCalls = vi.hoisted(() => ({ count: 0 }));
vi.mock('../lib/documentIssues', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../lib/documentIssues')>();
  return {
    ...actual,
    useDocumentIssues: (tabId: string | null) => {
      documentIssuesCalls.count += 1;
      return actual.useDocumentIssues(tabId);
    },
  };
});

vi.mock('../../bindings/unidoc-pdf-debugger/internal/pdfservice/pdfservice.js', () => ({
  GetDocumentProblems: vi.fn().mockResolvedValue([]),
}));

const warn = (message: string): Issue => ({ severity: 'warning', message });
const err = (message: string): Issue => ({ severity: 'error', message });

function report(tabId: string, issues: Issue[]) {
  act(() => setIssues(tabId, 'document', issues));
}

function bannerText() {
  return within(screen.getByTestId('document-issue-banner')).getByTestId('error-banner-message').textContent;
}

beforeEach(() => {
  resetDocumentIssuesStore();
});

describe('message forms', () => {
  test('one problem reads "<file>: <message>"', () => {
    report('b-1', [warn('Page tree has 2 page leaves but /Count says 3')]);
    render(<DocumentIssueBanner tabId="b-1" fileName="a.pdf" />);
    expect(bannerText()).toBe('a.pdf: Page tree has 2 page leaves but /Count says 3');
  });

  test('two problems are counted and joined with "; "', () => {
    report('b-2', [warn('first problem'), warn('second problem')]);
    render(<DocumentIssueBanner tabId="b-2" fileName="a.pdf" />);
    expect(bannerText()).toBe('a.pdf: 2 problems: first problem; second problem');
  });

  test('three problems are all listed', () => {
    report('b-3', [warn('m1'), warn('m2'), warn('m3')]);
    render(<DocumentIssueBanner tabId="b-3" fileName="a.pdf" />);
    expect(bannerText()).toBe('a.pdf: 3 problems: m1; m2; m3');
  });

  test('five problems list the first three and how many more', () => {
    report('b-4', [warn('m1'), warn('m2'), warn('m3'), warn('m4'), warn('m5')]);
    render(<DocumentIssueBanner tabId="b-4" fileName="a.pdf" />);
    expect(bannerText()).toBe('a.pdf: 5 problems: m1; m2; m3; and 2 more');
  });

  test('a listed message loses its trailing period before the separator', () => {
    report('b-15', [
      warn('This PDF has structural errors. Some objects may display incorrectly.'),
      warn('1 entry in the page tree is not a page'),
    ]);
    render(<DocumentIssueBanner tabId="b-15" fileName="a.pdf" />);
    expect(bannerText()).toBe(
      'a.pdf: 2 problems: This PDF has structural errors. Some objects may display incorrectly; 1 entry in the page tree is not a page',
    );
  });

  test('the last listed message loses its trailing period too', () => {
    report('b-16', [warn('first problem'), warn('second problem.')]);
    render(<DocumentIssueBanner tabId="b-16" fileName="a.pdf" />);
    expect(bannerText()).toBe('a.pdf: 2 problems: first problem; second problem');
  });

  test('more than three problems lose their trailing periods and keep the count of the rest', () => {
    report('b-17', [warn('m1.'), warn('m2.'), warn('m3.'), warn('m4.')]);
    render(<DocumentIssueBanner tabId="b-17" fileName="a.pdf" />);
    expect(bannerText()).toBe('a.pdf: 4 problems: m1; m2; m3; and 1 more');
  });

  test('only one trailing period is removed', () => {
    report('b-18', [warn('still loading...'), warn('second problem')]);
    render(<DocumentIssueBanner tabId="b-18" fileName="a.pdf" />);
    expect(bannerText()).toBe('a.pdf: 2 problems: still loading..; second problem');
  });

  test('a single problem keeps its trailing period', () => {
    report('b-19', [warn('Some objects may display incorrectly.')]);
    render(<DocumentIssueBanner tabId="b-19" fileName="a.pdf" />);
    expect(bannerText()).toBe('a.pdf: Some objects may display incorrectly.');
  });
});

describe('banner shape', () => {
  test('is a polite status with its own test id', () => {
    report('b-5', [warn('one')]);
    render(<DocumentIssueBanner tabId="b-5" fileName="a.pdf" />);
    const banner = screen.getByTestId('document-issue-banner');
    expect(banner).toHaveAttribute('role', 'status');
    expect(screen.queryByTestId('warning-banner')).toBeNull();
    expect(screen.queryByTestId('error-banner')).toBeNull();
  });

  test('warnings only give a warning banner', () => {
    report('b-6', [warn('one'), warn('two')]);
    render(<DocumentIssueBanner tabId="b-6" fileName="a.pdf" />);
    expect(within(screen.getByTestId('document-issue-banner')).getByRole('button', { name: 'Dismiss warning' })).toBeInTheDocument();
  });

  test('any error gives an error banner', () => {
    report('b-7', [warn('one'), err('two')]);
    render(<DocumentIssueBanner tabId="b-7" fileName="a.pdf" />);
    expect(within(screen.getByTestId('document-issue-banner')).getByRole('button', { name: 'Dismiss error' })).toBeInTheDocument();
  });

  test('renders nothing without issues', () => {
    const { container } = render(<DocumentIssueBanner tabId="b-8" fileName="a.pdf" />);
    expect(container).toBeEmptyDOMElement();
  });

  test('appears when the issues arrive after it mounted', () => {
    render(<DocumentIssueBanner tabId="b-9" fileName="late.pdf" />);
    expect(screen.queryByTestId('document-issue-banner')).toBeNull();
    report('b-9', [warn('arrived later')]);
    expect(bannerText()).toBe('late.pdf: arrived later');
  });
});

describe('dismiss and tab switches', () => {
  test('dismiss hides the banner for that tab id only, and it stays dismissed on return', () => {
    report('b-10', [warn('problem of ten')]);
    report('b-11', [warn('problem of eleven')]);
    const { rerender } = render(<DocumentIssueBanner tabId="b-10" fileName="ten.pdf" />);

    fireEvent.click(within(screen.getByTestId('document-issue-banner')).getByTestId('error-banner-dismiss'));
    expect(screen.queryByTestId('document-issue-banner')).toBeNull();

    rerender(<DocumentIssueBanner tabId="b-11" fileName="eleven.pdf" />);
    expect(bannerText()).toBe('eleven.pdf: problem of eleven');

    rerender(<DocumentIssueBanner tabId="b-10" fileName="ten.pdf" />);
    expect(screen.queryByTestId('document-issue-banner')).toBeNull();
  });

  test('switching to a tab without issues shows no banner', () => {
    report('b-12', [warn('problem')]);
    const { rerender } = render(<DocumentIssueBanner tabId="b-12" fileName="bad.pdf" />);
    expect(screen.getByTestId('document-issue-banner')).toBeInTheDocument();
    rerender(<DocumentIssueBanner tabId="b-13" fileName="clean.pdf" />);
    expect(screen.queryByTestId('document-issue-banner')).toBeNull();
  });

  test('issues of other sources do not raise the banner', () => {
    act(() => setIssues('b-14', 'xref', [err('xref failed')]));
    render(<DocumentIssueBanner tabId="b-14" fileName="a.pdf" />);
    expect(screen.queryByTestId('document-issue-banner')).toBeNull();
  });
});

describe('reports from other views', () => {
  test('a report for another source or another tab does not re-render the banner, move focus or open a dialog', () => {
    report('r-1', [warn('count mismatch')]);
    render(<DocumentIssueBanner tabId="r-1" fileName="a.pdf" />);
    const dismiss = within(screen.getByTestId('document-issue-banner')).getByRole('button');
    act(() => dismiss.focus());
    const before = documentIssuesCalls.count;
    expect(before).toBeGreaterThan(0);

    act(() => setIssues('r-1', 'xref', [err('xref failed')]));
    act(() => setIssues('r-1', 'pages', [err('page index failed')]));
    report('r-2', [err('other tab')]);

    expect(documentIssuesCalls.count).toBe(before);
    expect(document.activeElement).toBe(dismiss);
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(screen.queryByRole('alertdialog')).toBeNull();
  });

  test('a document report for its tab re-renders the banner once and keeps focus', () => {
    report('r-3', [warn('first')]);
    render(<DocumentIssueBanner tabId="r-3" fileName="a.pdf" />);
    const dismiss = within(screen.getByTestId('document-issue-banner')).getByRole('button');
    act(() => dismiss.focus());
    const before = documentIssuesCalls.count;

    report('r-3', [warn('first'), err('second')]);

    expect(documentIssuesCalls.count).toBe(before + 1);
    expect(bannerText()).toBe('a.pdf: 2 problems: first; second');
    expect(document.activeElement).toBe(dismiss);
    expect(screen.queryByRole('dialog')).toBeNull();
  });
});
