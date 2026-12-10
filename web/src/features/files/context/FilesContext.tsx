import type { FileEntry, PinnedFolder } from '@/shared/api'
import type { DeviceClient } from '@/shared/lib/device-client'
import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { getParentPath } from '../lib/paths'
import { rememberLastFolder } from '../lib/last-folder'
import { rangeBetween, selectRangeFrom, toggleIn } from '../lib/selection'
import { useFilesStore, type PaneId } from '../stores/files'
import type { SortBy, SortOrder, ViewMode } from '../lib/types'
import { useFileDirectory } from '../hooks/useFileDirectory'
import { useFileOperations } from '../hooks/useFileOperations'
import { useFilePreview } from '../hooks/useFilePreview'
import {
  FilesActionsContext,
  FilesDirectoryContext,
  FilesPreviewContext,
  FilesSelectedFileContext,
  FilesUiContext,
  useFilesSplit,
  type FilesActionsValue,
  type FilesDirectoryValue,
  type FilesPreviewValue,
  type FilesUiValue,
} from './contexts'

const emptyEntries: FileEntry[] = []
const EMPTY_SELECTION: Set<string> = new Set()

const VIEW_MODES: ViewMode[] = ['list', 'grid', 'columns']
const SORT_BYS: SortBy[] = ['name', 'size', 'modified']
const SORT_ORDERS: SortOrder[] = ['asc', 'desc']

interface PaneViewPrefs {
  viewMode: ViewMode
  sortBy: SortBy
  sortOrder: SortOrder
  /** Dotfiles shown (default true, as before this toggle existed). */
  showHidden: boolean
}

const prefsKey = (paneId: PaneId) => `gloski-files-pane:${paneId}`

/** Sort and view mode for one pane, remembered per pane in localStorage. */
function readPaneViewPrefs(paneId: PaneId): PaneViewPrefs {
  const fallback: PaneViewPrefs = { viewMode: 'list', sortBy: 'name', sortOrder: 'asc', showHidden: true }
  try {
    const raw = localStorage.getItem(prefsKey(paneId))
    if (raw) {
      const parsed = JSON.parse(raw) as Partial<PaneViewPrefs>
      return {
        viewMode: VIEW_MODES.includes(parsed.viewMode as ViewMode) ? (parsed.viewMode as ViewMode) : fallback.viewMode,
        sortBy: SORT_BYS.includes(parsed.sortBy as SortBy) ? (parsed.sortBy as SortBy) : fallback.sortBy,
        sortOrder: SORT_ORDERS.includes(parsed.sortOrder as SortOrder)
          ? (parsed.sortOrder as SortOrder)
          : fallback.sortOrder,
        showHidden: typeof parsed.showHidden === 'boolean' ? parsed.showHidden : fallback.showHidden,
      }
    }
    // One-time carry-over for the main pane from the old shared store,
    // written to the per-pane key now: the shared store's next write drops
    // these fields, so reading them without persisting would lose them.
    if (paneId === 'main') {
      const old = JSON.parse(localStorage.getItem('gloski-files') ?? 'null') as Partial<PaneViewPrefs> | null
      if (old) {
        const migrated: PaneViewPrefs = {
          viewMode: VIEW_MODES.includes(old.viewMode as ViewMode) ? (old.viewMode as ViewMode) : fallback.viewMode,
          sortBy: SORT_BYS.includes(old.sortBy as SortBy) ? (old.sortBy as SortBy) : fallback.sortBy,
          sortOrder: SORT_ORDERS.includes(old.sortOrder as SortOrder)
            ? (old.sortOrder as SortOrder)
            : fallback.sortOrder,
          showHidden: typeof old.showHidden === 'boolean' ? old.showHidden : fallback.showHidden,
        }
        writePaneViewPrefs(paneId, migrated)
        return migrated
      }
    }
  } catch {
    // Corrupt or unavailable storage: keep the defaults.
  }
  return fallback
}

function writePaneViewPrefs(paneId: PaneId, prefs: PaneViewPrefs): void {
  try {
    localStorage.setItem(prefsKey(paneId), JSON.stringify(prefs))
  } catch {
    // Storage full or blocked: the pane still works for this session.
  }
}

function usePaneViewPrefs(paneId: PaneId) {
  const [prefs, setPrefs] = useState<PaneViewPrefs>(() => readPaneViewPrefs(paneId))

  const update = useCallback(
    (patch: Partial<PaneViewPrefs>) => {
      setPrefs((prev) => {
        const next = { ...prev, ...patch }
        writePaneViewPrefs(paneId, next)
        return next
      })
    },
    [paneId]
  )
  const setViewMode = useCallback((viewMode: ViewMode) => update({ viewMode }), [update])
  const setSortBy = useCallback((sortBy: SortBy) => update({ sortBy }), [update])
  const setShowHidden = useCallback((showHidden: boolean) => update({ showHidden }), [update])
  const toggleSortOrder = useCallback(() => setPrefs((prev) => updateSortOrder(paneId, prev)), [paneId])

  return { ...prefs, setViewMode, setSortBy, setShowHidden, toggleSortOrder }
}

function updateSortOrder(paneId: PaneId, prev: PaneViewPrefs): PaneViewPrefs {
  const next = { ...prev, sortOrder: prev.sortOrder === 'asc' ? ('desc' as SortOrder) : ('asc' as SortOrder) }
  writePaneViewPrefs(paneId, next)
  return next
}

interface FilesPaneProviderProps {
  paneId: PaneId
  device: DeviceClient
  /** Folder this pane shows (already resolved: URL, last folder, or home). */
  path: string
  setPath: (path: string) => void
  pinnedFolders: PinnedFolder[]
  pinFolder: (path: string, name: string) => boolean
  unpinFolder: (id: string) => boolean
  children: ReactNode
}

/**
 * Everything one file pane needs: its directory, preview tabs, selection,
 * operations and dialogs. `FilesPage` renders one for the main list and,
 * with the split view open on desktop, a second one for the other device.
 */
export function FilesPaneProvider({
  paneId,
  device,
  path: queryPath,
  setPath,
  pinnedFolders,
  pinFolder,
  unpinFolder,
  children,
}: FilesPaneProviderProps) {
  const { data, loading, firstLoad, error, errorCode, loadDirectory } = useFileDirectory(device, queryPath)
  const preview = useFilePreview(device, setPath)
  const { viewMode, sortBy, sortOrder, showHidden, setViewMode, setSortBy, setShowHidden, toggleSortOrder } =
    usePaneViewPrefs(paneId)
  const split = useFilesSplit()

  const {
    tabs,
    activePath,
    selectedFile,
    fileContent,
    fileError,
    fileLoading,
    isEditing,
    editedContent,
    saving,
    hasUnsavedChanges,
    forceText,
    setEditedContent,
    handleEntrySelect,
    handleEdit,
    handleSave,
    closePreview,
    closeTab,
    discardTab,
    discardPaths,
    selectTab,
    openAsText,
    cancelEdit,
    startEdit,
    loadFileContent,
  } = preview

  // Per-pane selection: checked items plus the anchor Shift-clicks extend
  // from, scoped to the folder they were made in so navigating (or switching
  // device) starts with nothing checked without an effect clearing it.
  const folderKey = `${device.id}\0${queryPath}`
  const [selection, setSelection] = useState<{ folderKey: string; paths: Set<string>; anchor: string | null }>(() => ({
    folderKey,
    paths: new Set(),
    anchor: null,
  }))
  const scoped = selection.folderKey === folderKey ? selection : null
  const selectedPaths = scoped?.paths ?? EMPTY_SELECTION
  const toggleSelection = useCallback(
    (path: string) => {
      setSelection((prev) => {
        const base = prev.folderKey === folderKey ? prev.paths : EMPTY_SELECTION
        return { folderKey, paths: toggleIn(base, path), anchor: path }
      })
    },
    [folderKey]
  )
  const selectAll = useCallback(
    (paths: string[]) => {
      setSelection({ folderKey, paths: new Set(paths), anchor: paths[paths.length - 1] ?? null })
    },
    [folderKey]
  )
  const clearSelection = useCallback(() => {
    setSelection({ folderKey, paths: new Set(), anchor: null })
  }, [folderKey])
  const selectRange = useCallback(
    (allPaths: string[], targetPath: string) => {
      setSelection((prev) => {
        const sameFolder = prev.folderKey === folderKey
        return {
          folderKey,
          paths: selectRangeFrom(
            allPaths,
            sameFolder ? prev.anchor : null,
            targetPath,
            sameFolder ? prev.paths : EMPTY_SELECTION
          ),
          anchor: targetPath,
        }
      })
    },
    [folderKey]
  )
  // Keyboard range: replaces the selection with anchor..target (so it can
  // shrink) and keeps the anchor fixed for the whole shift movement.
  const selectRangeReplace = useCallback(
    (allPaths: string[], targetPath: string, anchorFallback: string) => {
      setSelection((prev) => {
        const sameFolder = prev.folderKey === folderKey
        const anchor = sameFolder && prev.anchor && allPaths.includes(prev.anchor) ? prev.anchor : anchorFallback
        return { folderKey, paths: new Set(rangeBetween(allPaths, anchor, targetPath)), anchor }
      })
    },
    [folderKey]
  )

  const currentPath = data?.path || queryPath
  const directoryEntries = data?.entries ?? emptyEntries

  // Items moved away from the other pane: tell that pane so it can close
  // their tabs and clear its selection (only on success, via its paste).
  const onMovedAway = useCallback(
    (sourcePane: PaneId, items: string[]) => {
      if (sourcePane === paneId) return
      const other = split?.getOtherPane(paneId)
      if (other?.paneId === sourcePane) other.handleItemsMovedAway(items)
    },
    [split, paneId]
  )

  // Ask the other pane before a clipboard move paste takes its edited files.
  const onConfirmMoveAway = useCallback(
    (sourcePane: PaneId, items: string[]) => {
      if (sourcePane === paneId) return true
      const other = split?.getPane(sourcePane)
      return other ? other.confirmDiscardPaths(items) : true
    },
    [split, paneId]
  )

  const operations = useFileOperations({
    paneId,
    device,
    // Writes must land where the user navigated, even while a slower listing
    // is still showing the previous directory or has failed altogether.
    currentPath: queryPath,
    onMovedAway,
    onConfirmMoveAway,
    selectedPaths,
    clearSelection,
    entries: directoryEntries,
    pinnedFolders,
    pinFolder,
    unpinFolder,
    confirmDiscard: preview.confirmDiscard,
    closePaths: preview.discardPaths,
    loadDirectory,
  })
  const {
    newFolderDialog,
    setNewFolderDialog,
    newFileDialog,
    setNewFileDialog,
    deleteDialog,
    setDeleteDialog,
    renameDialog,
    setRenameDialog,
    bulkDeleteDialog,
    setBulkDeleteDialog,
    newName,
    setNewName,
    uploading,
    fileInputRef,
    handleCreateFolder,
    handleCreateFile,
    handleDelete,
    handleRename,
    handleBulkDelete,
    handleDropUpload,
    handleUpload,
    handleDownload,
    handleDownloadSelected,
    copyPath,
    handleTogglePinEntry,
    handleRenameEntry,
    copyItems,
    cutItems,
    pasteClipboard,
    dropItems,
    confirmDiscard,
    resolveConflict,
    setConflictDialog,
    pasteDisabledReason,
    conflictDialog,
    pasting,
    isDialogOpen: isOperationsDialogOpen,
  } = operations

  const [shortcutsOpen, setShortcutsOpen] = useState(false)
  const isDialogOpen = isOperationsDialogOpen || shortcutsOpen
  const [searchQuery, setSearchQuery] = useState('')
  const [terminal, setTerminal] = useState<{ cwd: string; sessionId: string } | null>(null)
  const openTerminal = useCallback((entry: FileEntry) => {
    setTerminal({ cwd: entry.path, sessionId: crypto.randomUUID() })
  }, [])
  const closeTerminal = useCallback(() => setTerminal(null), [])
  const [focusState, setFocusState] = useState({ path: queryPath, index: 0 })
  const focusedIndex = focusState.path === queryPath ? focusState.index : 0
  const setFocusedIndex = useCallback((index: number) => setFocusState({ path: queryPath, index }), [queryPath])

  const closePreviewRef = useRef(closePreview)
  useEffect(() => {
    closePreviewRef.current = closePreview
  }, [closePreview])
  const stableClosePreview = useCallback(() => closePreviewRef.current(), [])

  const sortedAndFilteredEntries = useMemo(() => {
    let entries = [...directoryEntries]
    if (!showHidden) {
      entries = entries.filter((entry) => !entry.name.startsWith('.'))
    }
    if (searchQuery) {
      const needle = searchQuery.toLowerCase()
      entries = entries.filter((entry) => entry.name.toLowerCase().includes(needle))
    }

    entries.sort((a, b) => {
      if (a.type !== b.type) {
        return a.type === 'directory' ? -1 : 1
      }

      let comparison = 0
      switch (sortBy) {
        case 'name':
          comparison = a.name.localeCompare(b.name)
          break
        case 'size':
          comparison = a.size - b.size
          break
        case 'modified':
          comparison = new Date(a.modified).getTime() - new Date(b.modified).getTime()
          break
      }

      return sortOrder === 'asc' ? comparison : -comparison
    })

    return entries
  }, [directoryEntries, searchQuery, sortBy, sortOrder, showHidden])

  // This pane's folder becomes the one remembered for the next tab visit.
  useEffect(() => {
    rememberLastFolder(paneId, device.id, queryPath)
  }, [paneId, device.id, queryPath])

  const navigateTo = useCallback((path: string) => setPath(path), [setPath])

  const goUp = useCallback(() => {
    navigateTo(getParentPath(currentPath))
  }, [currentPath, navigateTo])

  const bumpRefreshTick = useFilesStore((s) => s.bumpRefreshTick)
  const refresh = useCallback(() => {
    // Column listings subscribe to the tick; the pane listing reloads here.
    bumpRefreshTick()
    void loadDirectory(queryPath)
  }, [loadDirectory, queryPath, bumpRefreshTick])

  const handleItemsMovedAway = useCallback(
    (items: string[]) => {
      discardPaths(items)
      clearSelection()
    },
    [discardPaths, clearSelection]
  )

  // Offer this pane to the page shell (Tab / F5 / F6 in the split view).
  useEffect(() => {
    if (!split) return
    split.registerPane({
      paneId,
      deviceId: device.id,
      currentPath: queryPath,
      dropItems,
      navigateTo,
      confirmDiscardPaths: preview.confirmDiscard,
      handleItemsMovedAway,
    })
    return () => split.unregisterPane(paneId)
  }, [split, paneId, device.id, queryPath, dropItems, navigateTo, preview.confirmDiscard, handleItemsMovedAway])

  const handleToggleCheck = useCallback(
    (entry: FileEntry, shiftKey: boolean) => {
      if (shiftKey) {
        selectRange(
          sortedAndFilteredEntries.map((e) => e.path),
          entry.path
        )
      } else {
        toggleSelection(entry.path)
      }
    },
    [toggleSelection, selectRange, sortedAndFilteredEntries]
  )

  const handleSelectAll = useCallback(() => {
    selectAll(sortedAndFilteredEntries.map((e) => e.path))
  }, [selectAll, sortedAndFilteredEntries])

  const directoryValue = useMemo<FilesDirectoryValue>(
    () => ({
      paneId,
      device,
      deviceId: device.id,
      currentPath,
      queryPath,
      data,
      entries: directoryEntries,
      sortedAndFilteredEntries,
      loading,
      firstLoad,
      error,
      errorCode,
      pinnedFolders,
      viewMode,
      sortBy,
      sortOrder,
      showHidden,
    }),
    [
      paneId,
      device,
      currentPath,
      queryPath,
      data,
      directoryEntries,
      sortedAndFilteredEntries,
      loading,
      firstLoad,
      error,
      errorCode,
      pinnedFolders,
      viewMode,
      sortBy,
      sortOrder,
      showHidden,
    ]
  )

  const previewValue = useMemo<FilesPreviewValue>(
    () => ({
      selectedFile,
      fileContent,
      fileError,
      isEditing,
      editedContent,
      fileLoading,
      saving,
      hasUnsavedChanges,
      forceText,
      tabs,
      activePath,
      setEditedContent,
      handleSave,
      closePreview,
      closeTab,
      discardTab,
      discardPaths,
      selectTab,
      openAsText,
      cancelEdit,
      startEdit,
      loadFileContent,
    }),
    [
      selectedFile,
      fileContent,
      fileError,
      isEditing,
      editedContent,
      fileLoading,
      saving,
      hasUnsavedChanges,
      forceText,
      tabs,
      activePath,
      setEditedContent,
      handleSave,
      closePreview,
      closeTab,
      discardTab,
      discardPaths,
      selectTab,
      openAsText,
      cancelEdit,
      startEdit,
      loadFileContent,
    ]
  )

  const uiValue = useMemo<FilesUiValue>(
    () => ({
      searchQuery,
      focusedIndex,
      selectedPaths,
      uploading,
      newFolderDialog,
      newFileDialog,
      deleteDialog,
      renameDialog,
      bulkDeleteDialog,
      newName,
      isDialogOpen,
      shortcutsOpen,
      terminal,
      conflictDialog,
      pasting,
    }),
    [
      searchQuery,
      focusedIndex,
      selectedPaths,
      uploading,
      newFolderDialog,
      newFileDialog,
      deleteDialog,
      renameDialog,
      bulkDeleteDialog,
      newName,
      isDialogOpen,
      shortcutsOpen,
      terminal,
      conflictDialog,
      pasting,
    ]
  )

  const actionsValue = useMemo<FilesActionsValue>(
    () => ({
      navigateTo,
      goUp,
      refresh,
      setViewMode,
      setSortBy,
      toggleSortOrder,
      setShowHidden,
      setShortcutsOpen,
      toggleSelection,
      clearSelection,
      selectRange,
      selectRangeReplace,
      handleEntrySelect,
      handleEdit,
      closePreview: stableClosePreview,
      handleCreateFolder,
      handleCreateFile,
      handleDelete,
      handleRename,
      handleBulkDelete,
      handleDownload,
      handleDownloadSelected,
      copyPath,
      handleTogglePinEntry,
      handleDropUpload,
      handleUpload,
      fileInputRef,
      setNewFolderDialog,
      setNewFileDialog,
      setDeleteDialog,
      setRenameDialog,
      setBulkDeleteDialog,
      setNewName,
      setSearchQuery,
      setFocusedIndex,
      handleToggleCheck,
      handleSelectAll,
      handleRenameEntry,
      openTerminal,
      closeTerminal,
      copyItems,
      cutItems,
      pasteClipboard,
      dropItems,
      confirmDiscard,
      resolveConflict,
      setConflictDialog,
      pasteDisabledReason,
    }),
    [
      navigateTo,
      goUp,
      refresh,
      setViewMode,
      setSortBy,
      toggleSortOrder,
      setShowHidden,
      setShortcutsOpen,
      toggleSelection,
      clearSelection,
      selectRange,
      selectRangeReplace,
      handleEntrySelect,
      handleEdit,
      stableClosePreview,
      handleCreateFolder,
      handleCreateFile,
      handleDelete,
      handleRename,
      handleBulkDelete,
      handleDownload,
      handleDownloadSelected,
      copyPath,
      handleTogglePinEntry,
      handleDropUpload,
      handleUpload,
      fileInputRef,
      setNewFolderDialog,
      setNewFileDialog,
      setDeleteDialog,
      setRenameDialog,
      setBulkDeleteDialog,
      setNewName,
      setSearchQuery,
      setFocusedIndex,
      handleToggleCheck,
      handleSelectAll,
      handleRenameEntry,
      openTerminal,
      closeTerminal,
      copyItems,
      cutItems,
      pasteClipboard,
      dropItems,
      confirmDiscard,
      resolveConflict,
      setConflictDialog,
      pasteDisabledReason,
    ]
  )

  return (
    <FilesActionsContext.Provider value={actionsValue}>
      <FilesDirectoryContext.Provider value={directoryValue}>
        <FilesSelectedFileContext.Provider value={selectedFile}>
          <FilesUiContext.Provider value={uiValue}>
            <FilesPreviewContext.Provider value={previewValue}>{children}</FilesPreviewContext.Provider>
          </FilesUiContext.Provider>
        </FilesSelectedFileContext.Provider>
      </FilesDirectoryContext.Provider>
    </FilesActionsContext.Provider>
  )
}
