/**
 * @file Banner for the document-wide problems of the active tab, shown in the
 * app banner column. Dismiss hides it for that tab id only.
 */
import { ErrorBanner } from './ErrorBanner';
import { dismissDocumentIssues, markerFor, useDocumentIssues } from '../lib/documentIssues';

/** Props for {@link DocumentIssueBanner}. */
export interface DocumentIssueBannerProps {
  tabId: string | null;
  fileName: string;
}

/**
 * Renders "<file>: <message>" for one problem, or "<file>: N problems: m1; m2"
 * listing at most three and "and K more"; nothing without problems or once
 * dismissed. Listed messages lose one trailing period, a single one keeps it.
 */
export function DocumentIssueBanner({ tabId, fileName }: DocumentIssueBannerProps) {
  const { issues, dismissed } = useDocumentIssues(tabId);
  const marker = markerFor(issues);
  if (!tabId || !marker || dismissed) return null;
  let text: string;
  if (issues.length === 1) {
    text = issues[0].message;
  } else {
    const shown = issues.slice(0, 3).map((i) => i.message.replace(/\.$/, ''));
    if (issues.length > 3) shown.push(`and ${issues.length - 3} more`);
    text = `${issues.length} problems: ${shown.join('; ')}`;
  }
  return (
    <ErrorBanner
      message={`${fileName}: ${text}`}
      severity={marker.tone}
      testId="document-issue-banner"
      role="status"
      onDismiss={() => dismissDocumentIssues(tabId)}
    />
  );
}

export default DocumentIssueBanner;
