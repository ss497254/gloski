import type { CopyConflict, CopyMode, FileEntry, ListResponse, PinnedFolder } from '@/shared/api'
import type { DeviceClient } from '@/shared/lib/device-client'
import { createContext, useContext, type ChangeEvent, type RefObject } from 'react'
import type { FileTab } from '../hooks/useFilePreview'
import type { PendingPaste } from '../hooks/useFileOperations'
import type { PaneId } from '../stores/files'
import type { SortBy, SortOrder, ViewMode } from '../lib/types'

export interface FilesDirectoryValue {
  /** Which pane this is: the main list or the second split list. */
  paneId: PaneId
  /** The device this pane shows. */
  device: DeviceClient
  /** The device this pane shows. */
  deviceId: string
  currentPath: string
  queryPath: string
  data: ListResponse | null
  entries: FileEntry[]
  sortedAndFilteredEntries: FileEntry[]
  loading: boolean
  /** Loading a folder not shown yet (a refresh keeps the old rows). */
  firstLoad: boolean
  error: string
  errorCode?: string
  pinnedFolders: PinnedFolder[]
  viewMode: ViewMode
  sortBy: SortBy
  sortOrder: SortOrder
  showHidden: boolean
}

export interface FilesPreviewValue {
  selectedFile: FileEntry | null
  fileContent: string | null
  fileError: string | null
  isEditing: boolean
  editedContent: string
  fileLoading: boolean
  saving: boolean
  hasUnsavedChanges: boolean
  forceText: boolean
  tabs: FileTab[]
  activePath: string | null
  setEditedContent: (content: string) => void
  handleSave: () => Promise<void>
  closePreview: () => void
  closeTab: (path: string) => void
  discardTab: (path: string) => void
  discardPaths: (paths: string[]) => void
  selectTab: (path: string) => void
  openAsText: (entry: FileEntry) => void
  cancelEdit: () => void
  startEdit: () => void
  loadFileContent: (entry: FileEntry, forceText?: boolean) => Promise<boolean>
}

export interface FilesUiValue {
  searchQuery: string
  focusedIndex: number
  /** Checked items in this pane (the preview's open file is separate). */
  selectedPaths: Set<string>
  uploading: boolean
  newFolderDialog: boolean
  newFileDialog: boolean
  deleteDialog: FileEntry | null
  renameDialog: FileEntry | null
  bulkDeleteDialog: boolean
  newName: string
  isDialogOpen: boolean
  shortcutsOpen: boolean
  /** Temporary terminal opened by the folder context menu, not persisted anywhere. */
  terminal: { cwd: string; sessionId: string } | null
  /** A paste waiting for the overwrite / skip / keep both choice. */
  conflictDialog: PendingPaste | null
  /** A copy or move request is running. */
  pasting: boolean
}

export interface FilesActionsValue {
  navigateTo: (path: string) => void
  goUp: () => void
  refresh: () => void
  setViewMode: (mode: ViewMode) => void
  setSortBy: (by: SortBy) => void
  toggleSortOrder: () => void
  setShowHidden: (show: boolean) => void
  setShortcutsOpen: (open: boolean) => void
  toggleSelection: (path: string) => void
  clearSelection: () => void
  selectRange: (allPaths: string[], targetPath: string) => void
  /** Keyboard range selection: replaces the selection with anchor..target (can shrink). */
  selectRangeReplace: (allPaths: string[], targetPath: string, anchorFallback: string) => void
  handleEntrySelect: (entry: FileEntry) => void
  handleEdit: (entry: FileEntry) => void
  closePreview: () => void
  handleCreateFolder: () => Promise<void>
  handleCreateFile: () => Promise<void>
  handleDelete: () => Promise<void>
  handleRename: () => Promise<void>
  handleBulkDelete: () => Promise<void>
  handleDownload: (entry: FileEntry) => void
  handleDownloadSelected: () => void
  copyPath: (path: string) => void
  handleTogglePinEntry: (entry: FileEntry) => void
  handleDropUpload: (files: File[]) => Promise<void>
  handleUpload: (e: ChangeEvent<HTMLInputElement>) => void
  fileInputRef: RefObject<HTMLInputElement | null>
  setNewFolderDialog: (open: boolean) => void
  setNewFileDialog: (open: boolean) => void
  setDeleteDialog: (entry: FileEntry | null) => void
  setRenameDialog: (entry: FileEntry | null) => void
  setBulkDeleteDialog: (open: boolean) => void
  setNewName: (name: string) => void
  setSearchQuery: (query: string) => void
  setFocusedIndex: (index: number) => void
  handleToggleCheck: (entry: FileEntry, shiftKey: boolean) => void
  handleSelectAll: () => void
  handleRenameEntry: (entry: FileEntry) => void
  openTerminal: (entry: FileEntry) => void
  closeTerminal: () => void
  copyItems: (paths: string[]) => void
  cutItems: (paths: string[]) => void
  /** Pastes the clipboard into destination (default: the current folder). */
  pasteClipboard: (destination?: string) => void
  /** Drops dragged items on a folder; sourceDeviceId defaults to this device. */
  dropItems: (
    paths: string[],
    destination: string,
    mode: CopyMode,
    sourceDeviceId?: string,
    sourcePane?: PaneId
  ) => void
  /** Ask once before a mutation throws away edits in open files of this pane. */
  confirmDiscard: (paths: string[]) => boolean
  resolveConflict: (choice: Exclude<CopyConflict, ''>) => void
  setConflictDialog: (pending: PendingPaste | null) => void
  /** Why the clipboard cannot be pasted into destination, or null when it can. */
  pasteDisabledReason: (destination?: string) => string | null
}

/** What a pane offers the other pane (Tab, F5/F6, drags) and the page shell. */
export interface PaneRegistration {
  paneId: PaneId
  deviceId: string
  currentPath: string
  dropItems: FilesActionsValue['dropItems']
  navigateTo: (path: string) => void
  /** Ask before moving this pane's open, edited files away. */
  confirmDiscardPaths: (paths: string[]) => boolean
  /** This pane's items were moved to the other pane: close their tabs and selection. */
  handleItemsMovedAway: (paths: string[]) => void
}

export interface FilesSplitValue {
  splitOpen: boolean
  activePane: PaneId
  activatePane: (paneId: PaneId) => void
  switchPane: () => void
  registerPane: (registration: PaneRegistration) => void
  unregisterPane: (paneId: PaneId) => void
  getPane: (paneId: PaneId) => PaneRegistration | null
  getOtherPane: (paneId: PaneId) => PaneRegistration | null
}

export const FilesDirectoryContext = createContext<FilesDirectoryValue | null>(null)
export const FilesSelectedFileContext = createContext<FileEntry | null | undefined>(undefined)
export const FilesPreviewContext = createContext<FilesPreviewValue | null>(null)
export const FilesUiContext = createContext<FilesUiValue | null>(null)
export const FilesActionsContext = createContext<FilesActionsValue | null>(null)
export const FilesSplitContext = createContext<FilesSplitValue | null>(null)

export function useFilesDirectory(): FilesDirectoryValue {
  const context = useContext(FilesDirectoryContext)
  if (!context) throw new Error('useFilesDirectory must be used within a FilesPaneProvider.')
  return context
}

export function useSelectedFile(): FileEntry | null {
  const context = useContext(FilesSelectedFileContext)
  if (context === undefined) throw new Error('useSelectedFile must be used within a FilesPaneProvider.')
  return context
}

export function useFilesPreview(): FilesPreviewValue {
  const context = useContext(FilesPreviewContext)
  if (!context) throw new Error('useFilesPreview must be used within a FilesPaneProvider.')
  return context
}

export function useFilesUi(): FilesUiValue {
  const context = useContext(FilesUiContext)
  if (!context) throw new Error('useFilesUi must be used within a FilesPaneProvider.')
  return context
}

export function useFilesActions(): FilesActionsValue {
  const context = useContext(FilesActionsContext)
  if (!context) throw new Error('useFilesActions must be used within a FilesPaneProvider.')
  return context
}

/** Split-view coordination, or null outside a split page (main pane alone still provides it). */
export function useFilesSplit(): FilesSplitValue | null {
  return useContext(FilesSplitContext)
}
