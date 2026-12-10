import { useDevice } from '@/shared/context'
import { DeviceClient } from '@/shared/lib/device'
import { useIsDesktop } from '@/shared/hooks/use-is-desktop'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { FilesPane, FilesSidebar, TransfersPanel } from '../components'
import { FilesPaneProvider, FilesSplitContext, type PaneRegistration } from '../context'
import { useFileOpsSync } from '../hooks/useFileOps'
import { usePinnedFolders } from '../hooks/usePinnedFolders'
import { lastFolderFor, resolveInitialPath } from '../lib/last-folder'
import { useFilesStore, type PaneId } from '../stores/files'

/**
 * The files page shell: owns the two panes' folders and devices in the URL
 * (`?path=`, plus `?path2=`/`?device2=` for the split pane), which pane is
 * active, and the sidebar, which follows the active pane. Each pane is a
 * full explorer (`FilesPane` inside `FilesPaneProvider`); the main pane
 * shows the device from the route, the second shows its picked device.
 *
 * A folder is remembered per pane and device in memory
 * (`lib/last-folder.ts`), so switching device tabs or devices restores it
 * even though the tab links carry no `?path=`.
 */
export function FilesPage() {
  const { device } = useDevice()
  const [searchParams, setSearchParams] = useSearchParams()
  const splitOpen = useFilesStore((s) => s.splitOpen)
  const setSplitOpen = useFilesStore((s) => s.setSplitOpen)
  const sidebarOpen = useFilesStore((s) => s.sidebarOpen)
  const setSidebarOpen = useFilesStore((s) => s.setSidebarOpen)
  const isDesktop = useIsDesktop()
  const showSplit = splitOpen && isDesktop

  const [activePane, setActivePane] = useState<PaneId>('main')
  const activePaneRef = useRef(activePane)
  useEffect(() => {
    activePaneRef.current = activePane
  }, [activePane])
  // Without a split pane (closed, or a phone) the main pane is the active one.
  const effectiveActivePane: PaneId = showSplit ? activePane : 'main'

  // On a phone the sidebar is a full-height drawer; never open it over the file list on arrival.
  useEffect(() => {
    if (window.matchMedia('(max-width: 767px)').matches) setSidebarOpen(false)
  }, [setSidebarOpen])

  // Cross-device operations feed the transfers panel (once for the page).
  useFileOpsSync()

  // Updates only the given URL parameters, keeping the other pane's in place.
  const updateParams = useCallback(
    (patch: Record<string, string>) => {
      setSearchParams((prev) => {
        const next = new URLSearchParams(prev)
        for (const [key, value] of Object.entries(patch)) next.set(key, value)
        return next
      })
    },
    [setSearchParams]
  )
  const setMainPath = useCallback((path: string) => updateParams({ path }), [updateParams])
  const setSecondPath = useCallback((path: string) => updateParams({ path2: path }), [updateParams])

  const mainPath = resolveInitialPath('main', device.id, searchParams.get('path'))
  const secondDeviceId = searchParams.get('device2') || device.id
  const secondPath = resolveInitialPath('split', secondDeviceId, searchParams.get('path2'))
  const setSecondDevice = useCallback(
    (nextDeviceId: string) =>
      updateParams({ device2: nextDeviceId, path2: lastFolderFor('split', nextDeviceId) ?? '~' }),
    [updateParams]
  )

  const secondClient = useMemo(
    () =>
      new DeviceClient({
        id: secondDeviceId,
        name: secondDeviceId,
        url: window.location.origin,
        status: 'offline',
        apiPrefix: `/api/devices/${encodeURIComponent(secondDeviceId)}/api`,
      }),
    [secondDeviceId]
  )
  useEffect(() => () => secondClient.getClient().dispose(), [secondClient])

  const mainPinned = usePinnedFolders(device.id)
  const secondPinned = usePinnedFolders(secondDeviceId)

  const registrations = useRef(new Map<PaneId, PaneRegistration>())
  const registerPane = useCallback((registration: PaneRegistration) => {
    registrations.current.set(registration.paneId, registration)
  }, [])
  const unregisterPane = useCallback((paneId: PaneId) => {
    registrations.current.delete(paneId)
  }, [])
  const getPane = useCallback((paneId: PaneId) => registrations.current.get(paneId) ?? null, [])
  const getOtherPane = useCallback(
    (paneId: PaneId) => registrations.current.get(paneId === 'main' ? 'split' : 'main') ?? null,
    []
  )
  const activatePane = useCallback((paneId: PaneId) => setActivePane(paneId), [])
  const switchPane = useCallback(() => {
    const next: PaneId = activePaneRef.current === 'main' ? 'split' : 'main'
    setActivePane(next)
    // Move keyboard focus into the newly active pane so its shortcuts apply.
    requestAnimationFrame(() => {
      const pane = document.querySelector<HTMLElement>(`[data-files-pane="${next}"]`)
      if (!pane) return
      const row = pane.querySelector<HTMLElement>('[data-file-entry][tabindex="0"]')
      if (row) row.focus()
      else pane.focus({ preventScroll: true })
    })
  }, [])

  const splitValue = useMemo(
    () => ({
      splitOpen: showSplit,
      activePane: effectiveActivePane,
      activatePane,
      switchPane,
      registerPane,
      unregisterPane,
      getPane,
      getOtherPane,
    }),
    [showSplit, effectiveActivePane, activatePane, switchPane, registerPane, unregisterPane, getPane, getOtherPane]
  )

  const sidebarOnSplit = effectiveActivePane === 'split'
  const sidebarPinned = sidebarOnSplit ? secondPinned : mainPinned

  return (
    <FilesSplitContext.Provider value={splitValue}>
      <div className="h-full flex">
        <FilesSidebar
          currentPath={sidebarOnSplit ? secondPath : mainPath}
          pinnedFolders={sidebarPinned.pinnedFolders}
          onNavigate={sidebarOnSplit ? setSecondPath : setMainPath}
          onUnpin={sidebarPinned.unpinFolder}
          open={sidebarOpen}
          onClose={() => setSidebarOpen(false)}
        />

        <FilesPaneProvider
          paneId="main"
          device={device}
          path={mainPath}
          setPath={setMainPath}
          pinnedFolders={mainPinned.pinnedFolders}
          pinFolder={mainPinned.pinFolder}
          unpinFolder={mainPinned.unpinFolder}
        >
          <FilesPane />
        </FilesPaneProvider>

        {showSplit && (
          <FilesPaneProvider
            key={secondDeviceId}
            paneId="split"
            device={secondClient}
            path={secondPath}
            setPath={setSecondPath}
            pinnedFolders={secondPinned.pinnedFolders}
            pinFolder={secondPinned.pinFolder}
            unpinFolder={secondPinned.unpinFolder}
          >
            <FilesPane onDeviceChange={setSecondDevice} onCloseSplit={() => setSplitOpen(false)} />
          </FilesPaneProvider>
        )}
      </div>

      <TransfersPanel />
    </FilesSplitContext.Provider>
  )
}
