import { create } from 'zustand'
import { persist } from 'zustand/middleware'

type ViewMode = 'list' | 'grid'
type SortBy = 'name' | 'size' | 'modified'
type SortOrder = 'asc' | 'desc'

interface FilesState {
  // Selection state (not persisted)
  selectedPaths: Set<string>
  lastSelectedPath: string | null
  toggleSelection: (path: string) => void
  selectAll: (paths: string[]) => void
  clearSelection: () => void
  selectRange: (allPaths: string[], targetPath: string) => void
  isSelected: (path: string) => boolean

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
        set((state) => {
          const newSet = new Set(state.selectedPaths)
          if (newSet.has(path)) {
            newSet.delete(path)
          } else {
            newSet.add(path)
          }
          return { selectedPaths: newSet, lastSelectedPath: path }
        })
      },

      selectAll: (paths) => {
        set({ selectedPaths: new Set(paths), lastSelectedPath: paths[paths.length - 1] || null })
      },

      clearSelection: () => {
        set({ selectedPaths: new Set(), lastSelectedPath: null })
      },

      selectRange: (allPaths, targetPath) => {
        const { lastSelectedPath, selectedPaths } = get()
        if (!lastSelectedPath) {
          set({ selectedPaths: new Set([targetPath]), lastSelectedPath: targetPath })
          return
        }

        const startIdx = allPaths.indexOf(lastSelectedPath)
        const endIdx = allPaths.indexOf(targetPath)

        if (startIdx === -1 || endIdx === -1) {
          set({ selectedPaths: new Set([targetPath]), lastSelectedPath: targetPath })
          return
        }

        const [from, to] = startIdx < endIdx ? [startIdx, endIdx] : [endIdx, startIdx]
        const rangePaths = allPaths.slice(from, to + 1)

        const newSet = new Set(selectedPaths)
        rangePaths.forEach((p) => newSet.add(p))

        set({ selectedPaths: newSet, lastSelectedPath: targetPath })
      },

      isSelected: (path) => {
        return get().selectedPaths.has(path)
      },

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
      }),
    }
  )
)
