/**
 * @file Tab-label marker subscribed to one issue source of one tab, so a
 * report re-renders only the marker and not the panel that holds the label.
 */
import { markerFor, useIssues, type IssueSource } from '../lib/documentIssues';
import { TabIssueMarker } from './TabIssueMarker';

/** Props for {@link SourceIssueMarker}. */
export interface SourceIssueMarkerProps {
  tabId: string | null;
  source: IssueSource;
}

/** Renders the issue dot for source of tabId, or nothing when it has no issues. */
export function SourceIssueMarker({ tabId, source }: SourceIssueMarkerProps) {
  const marker = markerFor(useIssues(tabId, source));
  if (!marker) return null;
  return <TabIssueMarker tone={marker.tone} title={marker.title} testid={`tab-issue-${source}`} />;
}

export default SourceIssueMarker;
