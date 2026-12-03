import { useDevice } from '@/shared/context'
import type { FileEntry } from '@/shared/api'
import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { useSearchParams } from 'react-router-dom'
import { getParentPath } from '../lib/file-utils'
import { useFilesStore } from '../stores/files'
import { useFileDirectory } from '../hooks/useFileDirectory'
import { useFileOperations } from '../hooks/useFileOperations'
import { useFilePreview } from '../hooks/useFilePreview'
import { usePinnedFolders } from '../hooks/usePinnedFolders'
import {
  FilesActionsContext,
  FilesDirectoryContext,
  FilesPreviewContext,
  FilesSelectedFileContext,
  FilesUiContext,
  type FilesActionsValue,
  type FilesDirectoryValue,
  type FilesPreviewValue,
  type FilesUiValue,
} from './contexts'

const emptyEntries: FileEntry[] = []

interface FilesProviderProps {
  children: ReactNode
}

export function FilesProvider({ children }: FilesProviderProps) {
  const { device } = useDevice()
  const [searchParams, setSearchParams] = useSearchParams()
  const queryPath = searchParams.get('path') || '~'
  const setPath = useCallback((path: string) => setSearchParams({ path }), [setSearchParams])
  const { data, loading, firstLoad, error, errorCode, loadDirectory } = useFileDirectory(device, queryPath)
  const preview = useFilePreview(device, setPath)
  const { pinnedFolders, pinFolder, unpinFolder } = usePinnedFolders(device.id)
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
    confirmDiscard,
    selectTab,
    openAsText,
    cancelEdit,
    startEdit,
    loadFileContent,
  } = preview

  const toggleSelection = useFilesStore((s) => s.toggleSelection)
  const selectAll = useFilesStore((s) => s.selectAll)
  const clearSelection = useFilesStore((s) => s.clearSelection)
  const selectRange = useFilesStore((s) => s.selectRange)
  const sortBy = useFilesStore((s) => s.sortBy)
  const sortOrder = useFilesStore((s) => s.sortOrder)

  const currentPath = data?.path || queryPath
  const directoryEntries = data?.entries ?? emptyEntries

  const operations = useFileOperations({
    device,
    // Writes must land where the user navigated, even while a slower listing
    // is still showing the previous directory or has failed altogether.
    currentPath: queryPath,
    entries: directoryEntries,
    pinnedFolders,
    pinFolder,
    unpinFolder,
    confirmDiscard,
    closePaths: discardPaths,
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
    handleSidebarUnpin,
    handleRenameEntry,
    copyItems,
    cutItems,
    pasteClipboard,
    dropItems,
    resolveConflict,
    setConflictDialog,
    pasteDisabledReason,
    conflictDialog,
    pasting,
    isDialogOpen,
  } = operations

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
  }, [directoryEntries, searchQuery, sortBy, sortOrder])

  useEffect(() => {
    clearSelection()
  }, [queryPath, clearSelection])

  const navigateTo = useCallback(
    (path: string) => {
      setPath(path)
    },
    [setPath]
  )

  const goUp = useCallback(() => {
    navigateTo(getParentPath(currentPath))
  }, [currentPath, navigateTo])

  const refresh = useCallback(() => {
    void loadDirectory(queryPath)
  }, [loadDirectory, queryPath])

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
    }),
    [
      device.id,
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
      uploading,
      newFolderDialog,
      newFileDialog,
      deleteDialog,
      renameDialog,
      bulkDeleteDialog,
      newName,
      isDialogOpen,
      terminal,
      conflictDialog,
      pasting,
    }),
    [
      searchQuery,
      focusedIndex,
      uploading,
      newFolderDialog,
      newFileDialog,
      deleteDialog,
      renameDialog,
      bulkDeleteDialog,
      newName,
      isDialogOpen,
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
      handleSidebarUnpin,
      openTerminal,
      closeTerminal,
      copyItems,
      cutItems,
      pasteClipboard,
      dropItems,
      resolveConflict,
      setConflictDialog,
      pasteDisabledReason,
    }),
    [
      navigateTo,
      goUp,
      refresh,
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
      setFocusedIndex,
      handleToggleCheck,
      handleSelectAll,
      handleRenameEntry,
      handleSidebarUnpin,
      openTerminal,
      closeTerminal,
      copyItems,
      cutItems,
      pasteClipboard,
      dropItems,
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
