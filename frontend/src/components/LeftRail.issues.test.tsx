/**
 * Left rail problem markers. A destination whose source has issues for the
 * active tab shows an aria-hidden dot over its icon and its accessible name
 * gains ", has problems"; the marker title becomes the button title. The
 * rail container and each label keep the same markup with and without a
 * marker, and the markers follow the active tab. A report for a source the
 * rail does not show, or for another tab, does not re-render the rail
 * (counted through its useAppState calls), move focus or open a dialog.
 *
 * Run: cd frontend && npx vitest run src/components/LeftRail.issues.test.tsx
 */
import { render, screen, act } from '@testing-library/react';
import { describe, test, expect, vi, beforeEach } from 'vitest';
import type { Dispatch } from 'react';
import { AppProvider, useAppDispatch, type AppAction } from '../hooks/useDocumentState';
import { LeftRail, leftRailTabId } from './LeftRail';
import { resetDocumentIssuesStore, setIssues } from '../lib/documentIssues';

const appStateCalls = vi.hoisted(() => ({ count: 0 }));
vi.mock('../hooks/useDocumentState', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../hooks/useDocumentState')>();
  return {
    ...actual,
    useAppState: () => {
      appStateCalls.count += 1;
      return actual.useAppState();
    },
  };
});

vi.mock('./leftRailDestinations', async () => {
  const { ListTree, Files, Image } = await import('lucide-react');
  const panel = () => () => null;
  return {
    LEFT_RAIL_DESTINATIONS: [
      { id: 'structure', label: 'Structure', icon: ListTree, panel: panel() },
      { id: 'pages', label: 'Pages', icon: Files, panel: panel() },
      { id: 'images', label: 'Images', icon: Image, panel: panel() },
    ],
  };
});

vi.mock('../../bindings/unidoc-pdf-debugger/internal/pdfservice/pdfservice.js', () => ({
  GetDocumentProblems: vi.fn().mockResolvedValue([]),
  CloseDocument: vi.fn().mockResolvedValue(undefined),
  Validate: vi.fn().mockResolvedValue({ problems: [] }),
}));

let dispatch: Dispatch<AppAction>;

function Probe() {
  dispatch = useAppDispatch();
  return null;
}

function openTab(tabId: string) {
  act(() =>
    dispatch({
      type: 'OPEN_DOCUMENT',
      payload: { tabId, fileName: `${tabId}.pdf`, filePath: `/tmp/${tabId}.pdf`, pageCount: 1, rootNode: null, rootChildren: [] },
    }),
  );
}

function renderRail() {
  return render(
    <AppProvider>
      <Probe />
      <LeftRail />
    </AppProvider>,
  );
}

function railButton(id: string): HTMLElement {
  return document.getElementById(leftRailTabId(id)) as HTMLElement;
}

beforeEach(() => {
  resetDocumentIssuesStore();
});

describe('rail destination markers', () => {
  test('an unmarked destination keeps its plain label as accessible name and shows no dot', () => {
    renderRail();
    openTab('tab-a');
    expect(screen.getByRole('tab', { name: 'Pages' })).toBeTruthy();
    expect(screen.queryByTestId('rail-issue-pages')).toBeNull();
  });

  test('a source with issues marks its destination with an aria-hidden dot and a changed accessible name', () => {
    renderRail();
    openTab('tab-a');
    act(() => setIssues('tab-a', 'pages', [{ severity: 'error', message: 'Could not load the page index: boom' }]));

    const dot = screen.getByTestId('rail-issue-pages');
    expect(dot.getAttribute('aria-hidden')).toBe('true');
    expect(dot.getAttribute('data-tone')).toBe('error');
    const button = screen.getByRole('tab', { name: 'Pages, has problems' });
    expect(button).toBe(railButton('pages'));
    expect(button.getAttribute('title')).toBe('Could not load the page index: boom');
    expect(screen.getByRole('tab', { name: 'Structure' })).toBeTruthy();
    expect(screen.getByRole('tab', { name: 'Images' })).toBeTruthy();
  });

  test('the marker tone is the highest severity and the title joins the messages', () => {
    renderRail();
    openTab('tab-a');
    act(() =>
      setIssues('tab-a', 'images', [
        { severity: 'warning', message: '2 images have warnings' },
        { severity: 'error', message: 'Could not load the images by page: x' },
      ]),
    );
    expect(screen.getByTestId('rail-issue-images').getAttribute('data-tone')).toBe('error');
    expect(railButton('images').getAttribute('title')).toBe('2 images have warnings; Could not load the images by page: x');
  });

  test('the marker is positioned over the icon and leaves the rail width and label markup unchanged', () => {
    renderRail();
    openTab('tab-a');
    const rail = railButton('structure').closest('[role="tablist"]')!.parentElement!;
    const widthBefore = rail.className;
    const labelBefore = railButton('structure').lastElementChild!.outerHTML;
    const buttonClassBefore = railButton('structure').className;

    act(() => setIssues('tab-a', 'structure', [{ severity: 'error', message: 'Could not expand 1 row: x' }]));

    const dot = screen.getByTestId('rail-issue-structure');
    expect(dot.className).toContain('absolute');
    expect(rail.className).toBe(widthBefore);
    expect(railButton('structure').className).toBe(buttonClassBefore);
    const label = Array.from(railButton('structure').children).find((el) => el.textContent === 'Structure')!;
    expect(label.outerHTML).toBe(labelBefore);
  });

  test('markers follow the active tab', () => {
    renderRail();
    openTab('tab-a');
    act(() => setIssues('tab-a', 'pages', [{ severity: 'error', message: 'boom' }]));
    openTab('tab-b');
    expect(screen.queryByTestId('rail-issue-pages')).toBeNull();
    expect(screen.getByRole('tab', { name: 'Pages' })).toBeTruthy();

    act(() => dispatch({ type: 'ACTIVATE_TAB', payload: { tabId: 'tab-a' } }));
    expect(screen.getByTestId('rail-issue-pages')).toBeTruthy();
  });

  test('clearing the source removes the marker and restores the accessible name', () => {
    renderRail();
    openTab('tab-a');
    act(() => setIssues('tab-a', 'pages', [{ severity: 'error', message: 'boom' }]));
    act(() => setIssues('tab-a', 'pages', []));
    expect(screen.queryByTestId('rail-issue-pages')).toBeNull();
    expect(screen.getByRole('tab', { name: 'Pages' })).toBeTruthy();
    expect(railButton('pages').getAttribute('title')).toBeNull();
  });
});

describe('reports from other views', () => {
  test('a report for a non-rail source or another tab does not re-render the rail, move focus or open a dialog', () => {
    renderRail();
    openTab('tab-a');
    act(() => railButton('pages').focus());
    const before = appStateCalls.count;
    expect(before).toBeGreaterThan(0);

    act(() => setIssues('tab-a', 'xref', [{ severity: 'error', message: 'xref failed' }]));
    act(() => setIssues('tab-a', 'document', [{ severity: 'warning', message: 'count mismatch' }]));
    act(() => setIssues('tab-b', 'pages', [{ severity: 'error', message: 'other tab' }]));

    expect(appStateCalls.count).toBe(before);
    expect(document.activeElement).toBe(railButton('pages'));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(screen.queryByRole('alertdialog')).toBeNull();
  });

  test('a rail source report for the active tab re-renders the rail once and keeps focus', () => {
    renderRail();
    openTab('tab-a');
    act(() => railButton('structure').focus());
    const before = appStateCalls.count;

    act(() => setIssues('tab-a', 'images', [{ severity: 'warning', message: 'image walk incomplete' }]));

    expect(appStateCalls.count).toBe(before + 1);
    expect(screen.getByTestId('rail-issue-images')).toBeTruthy();
    expect(document.activeElement).toBe(railButton('structure'));
    expect(screen.queryByRole('dialog')).toBeNull();
  });
});
