import { create } from 'zustand'
import { persist } from 'zustand/middleware'
import type { FilesClipboard } from '../lib/clipboard'

/** The main file list, or the second list of the desktop split view. */
export type PaneId = 'main' | 'split'

/** Where a drag inside the files page started. */
export interface DragSource {
  deviceId: string
  pane: PaneId
}

/**
 * State shared by both panes. Per-pane state (selection, sort, view mode,
 * filter, focus) lives in the pane provider instead; the last folder per
 * pane and device lives in `lib/last-folder.ts`.
 */
interface FilesState {
  // Clipboard (not persisted, kept across folders and after a copy-paste)
  clipboard: FilesClipboard | null
  setClipboard: (clipboard: FilesClipboard | null) => void

  // Items being dragged inside the list (not persisted). dataTransfer cannot
  // be read during dragover, so drop targets read this instead.
  dragItems: string[] | null
  dragSource: DragSource | null
  setDragItems: (items: string[] | null, source?: DragSource | null) => void

  // Desktop split view: a second list with its own device and folder.
  splitOpen: boolean
  setSplitOpen: (open: boolean) => void
  // Bumped after a copy or move so both panes reload their listing.
  listingsChanged: number
  notifyListingsChanged: () => void
  // Bumped by a pane refresh (toolbar button, listingsChanged watcher,
  // cross-device completion) so column listings reload too.
  refreshTick: number
  bumpRefreshTick: () => void

  // Sidebar state
  sidebarOpen: boolean
  setSidebarOpen: (open: boolean) => void
  toggleSidebar: () => void
}

export const useFilesStore = create<FilesState>()(
  persist(
    (set) => ({
      clipboard: null,
      setClipboard: (clipboard) => set({ clipboard }),

      dragItems: null,
      dragSource: null,
      setDragItems: (dragItems, source = null) => set({ dragItems, dragSource: dragItems ? source : null }),

      splitOpen: false,
      setSplitOpen: (splitOpen) => set({ splitOpen }),
      listingsChanged: 0,
      notifyListingsChanged: () => set((state) => ({ listingsChanged: state.listingsChanged + 1 })),
      refreshTick: 0,
      bumpRefreshTick: () => set((state) => ({ refreshTick: state.refreshTick + 1 })),

      sidebarOpen: true,
      setSidebarOpen: (open) => set({ sidebarOpen: open }),
      toggleSidebar: () => set((state) => ({ sidebarOpen: !state.sidebarOpen })),
    }),
    {
      name: 'gloski-files',
      // Only the split toggle and sidebar are remembered across reloads;
      // the clipboard and drag state are session-only.
      partialize: (state) => ({
        sidebarOpen: state.sidebarOpen,
        splitOpen: state.splitOpen,
      }),
    }
  )
)
