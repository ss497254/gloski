import { create } from 'zustand'
import { persist } from 'zustand/middleware'
import type { FilesClipboard } from '../lib/clipboard'
import { selectRangeFrom, toggleIn } from '../lib/selection'

type ViewMode = 'list' | 'grid'
type SortBy = 'name' | 'size' | 'modified'
type SortOrder = 'asc' | 'desc'

/** The main file list, or the second list of the desktop split view. */
export type PaneId = 'main' | 'split'

/** Where a drag inside the files page started. */
export interface DragSource {
  deviceId: string
  pane: PaneId
}

interface FilesState {
  // Selection state (not persisted)
  selectedPaths: Set<string>
  lastSelectedPath: string | null
  toggleSelection: (path: string) => void
  selectAll: (paths: string[]) => void
  clearSelection: () => void
  selectRange: (allPaths: string[], targetPath: string) => void
  isSelected: (path: string) => boolean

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

  // View preferences (persisted locally)
  viewMode: ViewMode
  sortBy: SortBy
  sortOrder: SortOrder
  setViewMode: (mode: ViewMode) => void
  setSortBy: (by: SortBy) => void
  setSortOrder: (order: SortOrder) => void
  toggleSortOrder: () => void

  // Sidebar state
  sidebarOpen: boolean
  setSidebarOpen: (open: boolean) => void
  toggleSidebar: () => void
}

export const useFilesStore = create<FilesState>()(
  persist(
    (set, get) => ({
      // Selection state
      selectedPaths: new Set(),
      lastSelectedPath: null,

      toggleSelection: (path) => {
        set((state) => ({ selectedPaths: toggleIn(state.selectedPaths, path), lastSelectedPath: path }))
      },

      selectAll: (paths) => {
        set({ selectedPaths: new Set(paths), lastSelectedPath: paths[paths.length - 1] || null })
      },

      clearSelection: () => {
        set({ selectedPaths: new Set(), lastSelectedPath: null })
      },

      selectRange: (allPaths, targetPath) => {
        const { lastSelectedPath, selectedPaths } = get()
        set({
          selectedPaths: selectRangeFrom(allPaths, lastSelectedPath, targetPath, selectedPaths),
          lastSelectedPath: targetPath,
        })
      },

      isSelected: (path) => {
        return get().selectedPaths.has(path)
      },

      clipboard: null,
      setClipboard: (clipboard) => set({ clipboard }),

      dragItems: null,
      dragSource: null,
      setDragItems: (dragItems, source = null) => set({ dragItems, dragSource: dragItems ? source : null }),

      splitOpen: false,
      setSplitOpen: (splitOpen) => set({ splitOpen }),
      listingsChanged: 0,
      notifyListingsChanged: () => set((state) => ({ listingsChanged: state.listingsChanged + 1 })),

      // View preferences
      viewMode: 'list',
      sortBy: 'name',
      sortOrder: 'asc',

      setViewMode: (mode) => set({ viewMode: mode }),
      setSortBy: (by) => set({ sortBy: by }),
      setSortOrder: (order) => set({ sortOrder: order }),
      toggleSortOrder: () => set((state) => ({ sortOrder: state.sortOrder === 'asc' ? 'desc' : 'asc' })),

      // Sidebar state
      sidebarOpen: true,
      setSidebarOpen: (open) => set({ sidebarOpen: open }),
      toggleSidebar: () => set((state) => ({ sidebarOpen: !state.sidebarOpen })),
    }),
    {
      name: 'gloski-files',
      // Only persist view preferences locally, not pinned folders (those come from device)
      partialize: (state) => ({
        viewMode: state.viewMode,
        sortBy: state.sortBy,
        sortOrder: state.sortOrder,
        sidebarOpen: state.sidebarOpen,
        splitOpen: state.splitOpen,
      }),
    }
  )
)
