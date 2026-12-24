/**
 * @file Root application component. Wires Wails runtime events to app state
 * and renders either the empty state or the main three-panel layout.
 */
import { useEffect, useMemo, useRef } from 'react'
import { Events, Screens, Window } from '@wailsio/runtime'
import { DocumentBatchComplete, DocumentBatchStart, DocumentDiskStatus, DocumentError, DocumentLoadStart, DocumentOpened, DocumentReloadActive, NavigateBack, NavigateForward, NavigateGoToPage, NavigateStateChanged, PaletteOpen } from '../bindings/events/index.js'
import { ConsumePendingOpenFiles, SetWatchedTabs } from '../bindings/unidoc-pdf-debugger/internal/pdfservice/pdfservice.js'
import { AppProvider, useAppState, useAppDispatch } from './hooks/useDocumentState'
import { mapErrorMessage, openPDFFile, openPDFFileWithPassword, recordRecentFile } from './hooks/usePDFService'
import { useWindowPersistence } from './hooks/useWindowPersistence'
import { isInTextField } from './hooks/useFindBar'
import { computeRestorePlan } from './lib/windowGeometryGuard'
import { dispatchOpenedDocument } from './lib/openedDocuments'
import { getPlatformModifier, isLinux } from './lib/platform'
import { EmptyState } from './components/EmptyState'
import { MainLayout } from './components/MainLayout'
import { ErrorBanner } from './components/ErrorBanner'
import { PdfcpuBanner } from './components/PdfcpuBanner'
import { DocumentIssueBanner } from './components/DocumentIssueBanner'
import { TabBar } from './components/TabBar'
import { BatchOpenDialog } from './components/BatchOpenDialog'
import { AboutDialog } from './components/AboutDialog'
import { PasswordDialog } from './components/PasswordDialog'
import { CommandPalette } from './components/CommandPalette/CommandPalette'
import { UpdateNotifier } from './components/UpdateNotifier'
import { openPalette, useCommandPalette } from './hooks/useCommandPalette'
import { ReloadToast } from './components/ReloadToast'
import { DiskChangeAnnouncer, announceDiskChange } from './components/DiskChangeAnnouncer'
import { applyDiskStatusEvent, readDiskStatus, retainDiskStatus } from './lib/diskStatusStore'
import { reloadActiveTab } from './lib/reloadDocument'

/** Window in which a Cmd/Ctrl+R keydown and the menu event count as one press. */
const SHORTCUT_ECHO_MS = 1000

/**
 * Inner shell that subscribes to Wails backend events and delegates
 * document open/error handling to the app reducer.
 */
function AppContent() {
  const { tabs, activeTabId, documentError, documentWarning, batchOpenCancelled } = useAppState()
  const dispatch = useAppDispatch()
  // Mount the Cmd+K global keyboard listener exactly once at App level.
  useCommandPalette()
  const hasDocument = activeTabId !== null
  const activeTab = tabs.find((t) => t.tabId === activeTabId)
  const navHistory = activeTab?.navHistory ?? []
  const navHistoryIndex = activeTab?.navHistoryIndex ?? -1
  const canGoBack = navHistoryIndex > 0
  const canGoForward = navHistoryIndex < navHistory.length - 1

  // Window geometry persistence: load on mount, save on move/resize.
  const { windowGeometry, saveWindowGeometry } = useWindowPersistence()
  // Suppresses the restore-feedback loop: SetSize/SetPosition trigger the same
  // events we listen for, which would re-save the just-restored values.
  const restoreInProgressRef = useRef(false)
  const windowGeometryOnMountRef = useRef(windowGeometry)

  // Ref mirrors tabs for use inside event handler closures without stale captures
  const tabsRef = useRef(tabs)
  useEffect(() => { tabsRef.current = tabs }, [tabs])
  const batchCancelledRef = useRef(batchOpenCancelled)
  useEffect(() => { batchCancelledRef.current = batchOpenCancelled }, [batchOpenCancelled])
  const activeTabIdRef = useRef(activeTabId)
  useEffect(() => { activeTabIdRef.current = activeTabId }, [activeTabId])

  // On-disk status entries live only as long as their tab: a closed or
  // replaced tab id drops its entry, which clears its marker. The backend
  // watcher polls only the tab ids in the strip, never a backend-only Diff
  // right side. Keyed on the ids so per-tab state changes (selection,
  // history) do not call the backend.
  const tabIdsKey = useMemo(() => tabs.map((t) => t.tabId).join('\n'), [tabs])
  useEffect(() => {
    const ids = tabIdsKey === '' ? [] : tabIdsKey.split('\n')
    retainDiskStatus(ids)
    Promise.resolve(SetWatchedTabs(ids)).catch(() => {})
  }, [tabIdsKey])

  // Reload from disk (File > Reload from Disk, its Cmd/Ctrl+R accelerator, and
  // F5) always acts on the active tab, stale or not. Cmd/Ctrl+R is also
  // handled here so it works before the native menu is live and never reaches
  // the webview's own page reload. One press can arrive both as the keydown
  // and as the menu event, in either order: a trigger from the other source
  // within SHORTCUT_ECHO_MS of the last one is that echo and is ignored.
  useEffect(() => {
    const reloadActive = () => reloadActiveTab(dispatch, () => tabsRef.current, activeTabIdRef.current)
    let lastShortcut = { source: '', at: -Infinity }
    /**
     * Records a press and reports whether it is new rather than the echo of
     * one from the other source.
     * @param {'key' | 'menu'} source
     */
    const notePress = (source) => {
      const now = performance.now()
      if (lastShortcut.source !== source && now - lastShortcut.at < SHORTCUT_ECHO_MS) return false
      lastShortcut = { source, at: now }
      return true
    }
    const wantsMeta = getPlatformModifier() === 'Cmd'
    /** @param {KeyboardEvent} e */
    function onKeyDown(e) {
      const mod = wantsMeta ? e.metaKey : e.ctrlKey
      const isModR = mod && !e.shiftKey && !e.altKey && (e.key === 'r' || e.key === 'R')
      if (e.key !== 'F5' && !isModR) return
      // Cmd/Ctrl+R never reaches the webview reload, even in a text field.
      e.preventDefault()
      const swallowed = e.repeat || isInTextField(e.target)
      if (isModR) {
        // A swallowed press is still recorded, so its menu echo is dropped too.
        if (notePress('key') && !swallowed) reloadActive()
        return
      }
      if (!swallowed) reloadActive()
    }
    const offReload = Events.On(DocumentReloadActive, () => {
      if (notePress('menu')) reloadActive()
    })
    window.addEventListener('keydown', onKeyDown)
    return () => {
      offReload()
      window.removeEventListener('keydown', onKeyDown)
    }
  }, [dispatch])

  // Watcher events go to the disk-status store, never to AppState, so a status
  // update re-renders only the subscribed tab item, note and announcer.
  // Events for tab ids not in the tab list yet (a reload still fetching its
  // tree) are ignored; reloadTab checks the new id once its tab exists.
  useEffect(() => {
    return Events.On(DocumentDiskStatus, (event) => {
      const data = event?.data
      if (!data || typeof data.tabId !== 'string') return
      const tab = tabsRef.current.find((t) => t.tabId === data.tabId)
      if (!tab) return
      const wasChanged = readDiskStatus(data.tabId)?.state === 'changed'
      const applied = applyDiskStatusEvent({
        tabId: data.tabId,
        seq: Number(data.seq) || 0,
        state: String(data.state ?? ''),
        loadedModTime: Number(data.loadedModTime) || 0,
        diskModTime: Number(data.diskModTime) || 0,
        diskSize: Number(data.diskSize) || 0,
      })
      // A refresh of an already changed tab (new times) is not announced again.
      if (applied && data.state === 'changed' && !wasChanged) announceDiskChange(`${tab.fileName} changed on disk`)
    })
  }, [])

  // Sync navigation and document menu enabled state with backend. The first
  // run always reports, so a reloaded page resets a menu left enabled for
  // documents the page no longer has.
  const documentCount = tabs.length
  const prevNavState = useRef(/** @type {{ canGoBack: boolean, canGoForward: boolean, documentCount: number } | null} */ (null))
  useEffect(() => {
    const prev = prevNavState.current
    if (!prev || prev.canGoBack !== canGoBack || prev.canGoForward !== canGoForward || prev.documentCount !== documentCount) {
      prevNavState.current = { canGoBack, canGoForward, documentCount }
      Events.Emit(NavigateStateChanged, { canGoBack, canGoForward, documentCount })
    }
  }, [canGoBack, canGoForward, documentCount])

  // Subscribe to Wails runtime events for backend-initiated document opens
  // and errors. Returns cleanup functions to unsubscribe on unmount.
  useEffect(() => {
    const offOpened = Events.On(DocumentOpened, (event) => {
      const data = event?.data
      if (!data || !data.tabId || !data.fileName) return

      dispatchOpenedDocument(dispatch, tabsRef.current, {
        tabId: data.tabId,
        fileName: data.fileName,
        filePath: data.filePath ?? '',
        pageCount: data.pageCount ?? 0,
        rootNode: data.rootNode ?? null,
        rootChildren: data.rootChildren ?? null,
      })
      if (data.warning) {
        dispatch({ type: 'SET_DOCUMENT_WARNING', payload: { message: data.warning } })
      }
    })

    // A Go-side open of a file that needs a password asks for it here and
    // opens the file through OpenFileWithPassword. The Go side recorded only
    // successes in Open Recent, so a success here records the file.
    /**
     * @param {string} path
     * @param {string | null} extraWarning the Go side's advisory that rode on this file's open
     */
    async function openAfterPasswordRequired(path, extraWarning) {
      try {
        const result = await openPDFFileWithPassword(path)
        if (result === null) {
          dispatch({ type: 'OPENING_END' })
          if (extraWarning) dispatch({ type: 'SET_DOCUMENT_WARNING', payload: { message: extraWarning } })
          return
        }
        dispatchOpenedDocument(dispatch, tabsRef.current, {
          tabId: result.tabId,
          fileName: result.fileName,
          filePath: result.filePath,
          pageCount: result.pageCount,
          rootNode: result.rootNode,
          rootChildren: result.rootChildren,
        })
        if (extraWarning) {
          dispatch({ type: 'SET_DOCUMENT_WARNING', payload: { message: extraWarning } })
        }
        await recordRecentFile(path)
      } catch (err) {
        const msg = err instanceof Error ? err.message : String(err)
        const message = [mapErrorMessage(msg), extraWarning].filter(Boolean).join(' ')
        dispatch({ type: 'SET_DOCUMENT_ERROR', payload: { message } })
      }
    }

    // While a Go-side batch runs, its files that need a password (inBatch)
    // wait for document:batch-complete, so documents opened through the
    // dialog are single opens and leave the batch counts alone. A cancelled
    // batch drops them. A single open that lands during a batch asks at once.
    let goBatchActive = false
    /** @type {{ path: string, warning: string | null }[]} */
    let passwordPaths = []

    const offError = Events.On(DocumentError, (event) => {
      const data = event?.data
      if (data && data.passwordRequired && typeof data.filePath === 'string' && data.filePath) {
        const warning = typeof data.warning === 'string' && data.warning ? data.warning : null
        if (goBatchActive && data.inBatch) passwordPaths.push({ path: data.filePath, warning })
        else void openAfterPasswordRequired(data.filePath, warning)
        return
      }
      const msg = (data && data.message) || 'An unknown error occurred.'
      const warning = data && typeof data.warning === 'string' && data.warning ? data.warning : null
      const message = [mapErrorMessage(msg), warning].filter(Boolean).join(' ')
      dispatch({ type: 'SET_DOCUMENT_ERROR', payload: { message } })
    })

    const offNavBack = Events.On(NavigateBack, () => {
      dispatch({ type: 'NAVIGATE_BACK' })
    })

    const offNavForward = Events.On(NavigateForward, () => {
      dispatch({ type: 'NAVIGATE_FORWARD' })
    })

    // The Navigate > Go to Page menu item opens the Pages navigator's jump
    // field. The reducer ignores it when no document is open.
    const offGoToPage = Events.On(NavigateGoToPage, () => {
      dispatch({ type: 'FOCUS_PAGES_JUMP' })
    })

    const offPaletteOpen = Events.On(PaletteOpen, () => {
      openPalette()
    })

    const offLoadStart = Events.On(DocumentLoadStart, (event) => {
      const data = event?.data
      const fileName = (data && data.fileName) || ''
      if (fileName) {
        dispatch({ type: 'OPENING_START', payload: { fileName } })
      }
    })

    const offBatchStart = Events.On(DocumentBatchStart, (event) => {
      const total = Number(event?.data?.total) || 0
      if (total > 0) {
        goBatchActive = true
        dispatch({ type: 'BATCH_OPEN_START', payload: { total } })
      }
    })

    const offBatchComplete = Events.On(DocumentBatchComplete, () => {
      const cancelled = batchCancelledRef.current
      dispatch({ type: 'BATCH_OPEN_COMPLETE' })
      goBatchActive = false
      const pending = passwordPaths
      passwordPaths = []
      if (cancelled) return
      for (const { path, warning } of pending) void openAfterPasswordRequired(path, warning)
    })

    // cold-start drain. STRICTLY AFTER the document:opened listener
    // above is registered, drain any file-association paths the backend
    // buffered before the frontend was ready (cold start). Ordering is
    // load-bearing: a path delivered between drain and subscribe would be lost,
    // so this MUST run after Events.On(DocumentOpened, ...). Drain-on-read
    // (the backend queue stays empty after the first drain) makes StrictMode
    // double-effects and dev reloads safe -- a second drain returns [].
    async function drainPendingOpens() {
      // The binding can resolve to null (Go nil slice -> JSON null when the
      // queue is unwired or empty); treat that as an empty list. Filter to
      // non-empty strings as well: the same marshalling-boundary defense as the
      // null guard, so a null/empty/non-string element cannot make the
      // paths[0].replace basename derivation below throw outside the per-path
      // try block (which would abandon the whole drain as an unhandled
      // rejection). openPDFFile already rejects empty paths inside the loop.
      const raw = (await ConsumePendingOpenFiles()) ?? []
      const paths = raw.filter((p) => typeof p === 'string' && p.length > 0)
      if (paths.length === 0) return
      // Mirror the single-file open UX: surface the loading state for the
      // first path's basename before the openPDFFile awaits block.
      dispatch({ type: 'OPENING_START', payload: { fileName: paths[0].replace(/^.*[/\\]/, '') } })
      // Defer the error to after the loop: OPEN_DOCUMENT clears documentError,
      // so dispatching a per-path error inline would be wiped by a later
      // successful open in the same drain. Surfacing the last error after all
      // opens keeps a failed path visible without blocking the others.
      let lastError = null
      let openedAny = false
      const openAll = async () => {
        for (const path of paths) {
          try {
            const result = await openPDFFile(path)
            // A cancelled password prompt opens nothing and shows no error.
            if (result === null) continue
            openedAny = true
            // A path already open, here or in a still-live previous session
            // after a dev-mode reload, keeps the new parse and frees the old one.
            dispatchOpenedDocument(dispatch, tabsRef.current, {
              tabId: result.tabId,
              fileName: result.fileName,
              filePath: result.filePath,
              pageCount: result.pageCount,
              rootNode: result.rootNode,
              rootChildren: result.rootChildren,
            })
            // Awaited so Open Recent keeps the order the files opened in.
            await recordRecentFile(path)
          } catch (err) {
            // Keep iterating so one bad file does not block the rest; defer the
            // error dispatch until after the loop (see lastError above).
            const msg = err instanceof Error ? err.message : String(err)
            lastError = mapErrorMessage(msg)
          }
        }
      }
      await openAll()
      if (lastError !== null) {
        dispatch({ type: 'SET_DOCUMENT_ERROR', payload: { message: lastError } })
      } else if (!openedAny) {
        dispatch({ type: 'OPENING_END' })
      }
    }
    void drainPendingOpens()

    return () => {
      offOpened()
      offError()
      offNavBack()
      offNavForward()
      offGoToPage()
      offPaletteOpen()
      offLoadStart()
      offBatchStart()
      offBatchComplete()
    }
  }, [dispatch])

  // Restore window geometry on startup. Apply size first, then position --
  // on Windows, the reverse order can transiently push the window off-screen.
  // Off-screen guard skips position restore (but not size) when the persisted
  // rectangle does not intersect any currently-connected display's WorkArea.
  // On Linux only the size is restored: Wails reports 0,0 on Wayland, and on
  // X11 it reports the content's origin but moves the frame, and sends no
  // event when the window is dragged.
  useEffect(() => {
    const stored = windowGeometryOnMountRef.current
    if (!stored) return
    /** @type {{ x: number, y: number, width: number, height: number }} */
    const geometry = stored

    // Set the flag synchronously here (not inside the async restore body) to
    // close the microtask-sized gap between this effect and the listener
    // effect that registers the move/resize handlers. Otherwise an echo
    // event arriving before the first await could slip through with the
    // flag still false.
    restoreInProgressRef.current = true

    let cancelled = false
    /** @type {ReturnType<typeof setTimeout> | null} */
    let restoreFlagTimer = null

    async function restore() {
      try {
        // Optional clamp + off-screen guard: query screens for WorkArea info.
        let screens = null
        try {
          screens = await Screens.GetAll()
        } catch {
          screens = null
        }
        if (cancelled) return

        const fallback =
          typeof window !== 'undefined' && window.screen
            ? { availWidth: window.screen.availWidth, availHeight: window.screen.availHeight }
            : null
        const { width, height, positionAllowed } = computeRestorePlan(geometry, screens, fallback)

        await Window.SetSize(width, height)
        if (cancelled) return
        if (positionAllowed && !isLinux()) {
          await Window.SetPosition(geometry.x, geometry.y)
        }
      } catch {
        // Wails runtime not ready or platform error -- fall back to defaults.
      } finally {
        // If unmounted mid-restore, the cleanup function has already cleared
        // the flag and is no longer tracking timers. Skip scheduling a new
        // timeout (would leak past unmount). Otherwise schedule a 750ms
        // delay so echo events from SetSize/SetPosition do not re-save.
        if (!cancelled) {
          restoreFlagTimer = setTimeout(() => {
            restoreFlagTimer = null
            restoreInProgressRef.current = false
          }, 750)
        }
      }
    }

    restore()

    return () => {
      cancelled = true
      if (restoreFlagTimer != null) {
        clearTimeout(restoreFlagTimer)
        restoreFlagTimer = null
      }
      // If unmount happens before the flag-clear timer was scheduled (i.e.
      // mid-await), force the flag off so a remount sees a clean slate.
      restoreInProgressRef.current = false
    }
  }, [])

  // Subscribe to OS window-move / window-resize events. Each event reads
  // the current geometry via the JS runtime and forwards to the debounced
  // saver. Echoes from the startup restore are suppressed via the flag.
  useEffect(() => {
    let unmounted = false

    async function captureAndSave() {
      if (restoreInProgressRef.current) return
      try {
        const [pos, size] = await Promise.all([Window.Position(), Window.Size()])
        // The promise above may resolve after unmount; if so, drop the
        // result so we don't schedule a write through a torn-down hook.
        if (unmounted) return
        if (
          pos &&
          size &&
          Number.isFinite(pos.x) &&
          Number.isFinite(pos.y) &&
          Number.isFinite(size.width) &&
          Number.isFinite(size.height) &&
          size.width > 0 &&
          size.height > 0
        ) {
          saveWindowGeometry({ x: pos.x, y: pos.y, width: size.width, height: size.height })
        }
      } catch {
        // Runtime unavailable -- skip this event.
      }
    }

    const offMove = Events.On('common:WindowDidMove', captureAndSave)
    const offResize = Events.On('common:WindowDidResize', captureAndSave)

    return () => {
      unmounted = true
      offMove()
      offResize()
    }
  }, [saveWindowGeometry])

  // Cmd+G (macOS) / Ctrl+G (Win/Linux) switches the left rail to Pages,
  // un-collapses the left panel and focuses the Pages jump field. Skip when
  // focus is in a text input/area so the shortcut never steals typing, and
  // skip when no document is loaded (the reducer is also a no-op). The
  // native menu item in main.go also emits navigate:goToPage; this listener
  // exists so the shortcut works even before the menu is opened.
  useEffect(() => {
    const wantsMeta = getPlatformModifier() === 'Cmd'
    /** @param {KeyboardEvent} e */
    function handler(e) {
      const mod = wantsMeta ? e.metaKey : e.ctrlKey
      if (!mod) return
      if (e.key !== 'g' && e.key !== 'G') return
      if (isInTextField(e.target)) return
      if (!hasDocument) return
      e.preventDefault()
      dispatch({ type: 'FOCUS_PAGES_JUMP' })
    }
    window.addEventListener('keydown', handler)
    return () => window.removeEventListener('keydown', handler)
  }, [hasDocument, dispatch])

  return (
    <div className="flex flex-col h-full" data-file-drop-target>
      {documentError && (
        <ErrorBanner
          message={documentError}
          severity="error"
          onDismiss={() => dispatch({ type: 'DISMISS_ERROR' })}
        />
      )}
      {documentWarning && (
        <ErrorBanner
          message={documentWarning}
          severity="warning"
          onDismiss={() => dispatch({ type: 'DISMISS_WARNING' })}
        />
      )}
      {activeTab && <DocumentIssueBanner tabId={activeTab.tabId} fileName={activeTab.fileName} />}
      {tabs.length > 0 && <TabBar />}
      {/* relative: the pdfcpu banner overlays this container's corner and
          takes no layout space. */}
      <div className="flex-1 min-h-0 relative">
        {hasDocument ? <MainLayout /> : <EmptyState />}
        {hasDocument && <PdfcpuBanner tabId={activeTabId} />}
      </div>
      <BatchOpenDialog />
      <AboutDialog />
      <PasswordDialog />
      <CommandPalette />
      <UpdateNotifier />
      <ReloadToast />
      <DiskChangeAnnouncer />
    </div>
  )
}

/**
 * Top-level App component. Wraps the content in AppProvider for global state.
 * @returns {JSX.Element}
 */
function App() {
  return (
    <AppProvider>
      <AppContent />
    </AppProvider>
  )
}

export default App
