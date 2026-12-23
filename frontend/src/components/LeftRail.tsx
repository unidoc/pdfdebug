/**
 * @file The left navigator rail: a vertical tablist of labelled destinations
 * that switches what fills the left panel, and collapses the panel when the
 * active item is clicked with a pointer.
 */
import { useEffect, useRef, type KeyboardEvent, type MouseEvent } from 'react';
import { selectActiveLeftView, useAppDispatch, useAppState } from '../hooks/useDocumentState';
import { useLatest } from '../hooks/useLatest';
import { getPlatformModifier } from '../lib/platform';
import { LEFT_RAIL_DESTINATIONS } from './leftRailDestinations';
import { markerFor, useIssues } from '../lib/documentIssues';

/** DOM id of a destination's rail item. */
export function leftRailTabId(id: string): string {
  return `left-rail-tab-${id}`;
}

/** DOM id of a destination's panel. */
export function leftRailPanelId(id: string): string {
  return `left-rail-panel-${id}`;
}

/**
 * Index of the destination to show for a view id; an unknown id resolves to
 * the first destination.
 */
export function resolveLeftViewIndex(view: string): number {
  const i = LEFT_RAIL_DESTINATIONS.findIndex((d) => d.id === view);
  return i < 0 ? 0 : i;
}

/**
 * Vertical tablist rendered from LEFT_RAIL_DESTINATIONS. The selected item is
 * the active tab's rail view, and selecting writes that tab only. Up/Down
 * (wrapping), Home and End move focus and select; a pointer click on the
 * active item toggles the left panel's collapse; keyboard activation and
 * Cmd/Ctrl+digit select and un-collapse, never collapse. A destination whose
 * source has issues for the active tab shows a dot over its icon and its
 * accessible name gains ", has problems".
 */
export function LeftRail() {
  const state = useAppState();
  const { leftPanelCollapsed, activeTabId } = state;
  // One subscription per rail source; the destination list is fixed.
  const markers: Record<string, ReturnType<typeof markerFor>> = {
    structure: markerFor(useIssues(activeTabId, 'structure')),
    pages: markerFor(useIssues(activeTabId, 'pages')),
    images: markerFor(useIssues(activeTabId, 'images')),
  };
  const dispatch = useAppDispatch();
  const activeIndex = resolveLeftViewIndex(selectActiveLeftView(state));
  const itemRefs = useRef<(HTMLButtonElement | null)[]>([]);
  const count = LEFT_RAIL_DESTINATIONS.length;

  function selectAndFocus(index: number) {
    dispatch({ type: 'SELECT_LEFT_VIEW', payload: { view: LEFT_RAIL_DESTINATIONS[index].id } });
    itemRefs.current[index]?.focus();
  }
  const selectAndFocusRef = useLatest(selectAndFocus);

  // Cmd/Ctrl+1..N selects destination N on the active tab. Fires from text
  // fields too (the chord has no editing meaning). With no document open there
  // is no tab to hold a view, so it only reopens a collapsed panel.
  useEffect(() => {
    const wantsMeta = getPlatformModifier() === 'Cmd';
    function handler(e: globalThis.KeyboardEvent) {
      const mod = wantsMeta ? e.metaKey : e.ctrlKey;
      if (!mod || e.shiftKey || e.altKey) return;
      if (!/^[1-9]$/.test(e.key)) return;
      const index = Number(e.key) - 1;
      if (index >= count) return;
      e.preventDefault();
      selectAndFocusRef.current(index);
    }
    window.addEventListener('keydown', handler);
    return () => window.removeEventListener('keydown', handler);
  }, [count, selectAndFocusRef]);

  function handleKeyDown(e: KeyboardEvent<HTMLButtonElement>, index: number) {
    let next: number;
    switch (e.key) {
      case 'ArrowDown': next = (index + 1) % count; break;
      case 'ArrowUp': next = (index - 1 + count) % count; break;
      case 'Home': next = 0; break;
      case 'End': next = count - 1; break;
      default: return;
    }
    e.preventDefault();
    selectAndFocus(next);
  }

  function handleClick(e: MouseEvent<HTMLButtonElement>, index: number) {
    // detail 0 is a keyboard activation (Enter/Space): select, never toggle.
    if (e.detail === 0) {
      selectAndFocus(index);
      return;
    }
    if (index === activeIndex) {
      dispatch({ type: 'TOGGLE_LEFT_PANEL' });
    } else {
      dispatch({ type: 'SELECT_LEFT_VIEW', payload: { view: LEFT_RAIL_DESTINATIONS[index].id } });
    }
  }

  return (
    <div className="w-[76px] flex-shrink-0 h-full bg-surface border-r border-border py-[8px]">
      <div role="tablist" aria-orientation="vertical" aria-label="Navigators" className="flex flex-col">
        {LEFT_RAIL_DESTINATIONS.map((dest, index) => {
          const active = index === activeIndex;
          const Icon = dest.icon;
          const fill = active ? (leftPanelCollapsed ? 'bg-border-focus/5' : 'bg-border-focus/15') : '';
          const bar = active ? (leftPanelCollapsed ? 'bg-border-focus/40' : 'bg-border-focus') : 'bg-transparent';
          const marker = markers[dest.id] ?? null;
          return (
            <button
              key={dest.id}
              ref={(el) => { itemRefs.current[index] = el; }}
              type="button"
              role="tab"
              id={leftRailTabId(dest.id)}
              aria-label={marker ? `${dest.label}, has problems` : dest.label}
              title={marker?.title}
              aria-selected={active}
              aria-controls={leftRailPanelId(dest.id)}
              aria-expanded={active ? !leftPanelCollapsed : undefined}
              tabIndex={active ? 0 : -1}
              onClick={(e) => handleClick(e, index)}
              onKeyDown={(e) => handleKeyDown(e, index)}
              className="relative flex flex-col items-center justify-center min-h-[54px] w-full px-[4px] cursor-pointer focus:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-border-focus"
            >
              <span aria-hidden="true" className={`absolute left-0 top-[8px] bottom-[8px] w-[3px] rounded-r ${bar}`} />
              <span aria-hidden="true" className={`relative flex items-center justify-center w-[32px] h-[28px] rounded-[6px] ${fill}`}>
                <Icon size={20} className={active ? 'text-text' : 'text-text-secondary'} />
                {marker && (
                  <span
                    aria-hidden="true"
                    data-testid={`rail-issue-${dest.id}`}
                    data-tone={marker.tone}
                    className={`disk-dot-in absolute top-0 right-0 h-1.5 w-1.5 rounded-full ring-1 ring-text-secondary ${marker.tone === 'error' ? 'bg-error' : 'bg-warning'}`}
                  />
                )}
              </span>
              <span className={`mt-[6px] text-[11px] leading-tight text-center break-words ${active ? 'text-text font-medium' : 'text-text/70'}`}>
                {dest.label}
              </span>
            </button>
          );
        })}
      </div>
    </div>
  );
}
