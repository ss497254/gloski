import type { CopyConflict, CopyMode, FileEntry, ListResponse, PinnedFolder } from '@/shared/api'
import { createContext, useContext, type ChangeEvent, type RefObject } from 'react'
import type { FileTab } from '../hooks/useFilePreview'
import type { PendingPaste } from '../hooks/useFileOperations'

export interface FilesDirectoryValue {
  /** The device this page shows. */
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
  selectTab: (path: string) => void
  openAsText: (entry: FileEntry) => void
  cancelEdit: () => void
  startEdit: () => void
  loadFileContent: (entry: FileEntry, forceText?: boolean) => Promise<boolean>
}

export interface FilesUiValue {
  searchQuery: string
  focusedIndex: number
  uploading: boolean
  newFolderDialog: boolean
  newFileDialog: boolean
  deleteDialog: FileEntry | null
  renameDialog: FileEntry | null
  bulkDeleteDialog: boolean
  newName: string
  isDialogOpen: boolean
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
  handleSidebarUnpin: (id: string) => void
  openTerminal: (entry: FileEntry) => void
  closeTerminal: () => void
  copyItems: (paths: string[]) => void
  cutItems: (paths: string[]) => void
  /** Pastes the clipboard into destination (default: the current folder). */
  pasteClipboard: (destination?: string) => void
  /** Drops dragged items on a folder; sourceDeviceId defaults to this device. */
  dropItems: (paths: string[], destination: string, mode: CopyMode, sourceDeviceId?: string) => void
  resolveConflict: (choice: Exclude<CopyConflict, ''>) => void
  setConflictDialog: (pending: PendingPaste | null) => void
  /** Why the clipboard cannot be pasted into destination, or null when it can. */
  pasteDisabledReason: (destination?: string) => string | null
}

export const FilesDirectoryContext = createContext<FilesDirectoryValue | null>(null)
export const FilesSelectedFileContext = createContext<FileEntry | null | undefined>(undefined)
export const FilesPreviewContext = createContext<FilesPreviewValue | null>(null)
export const FilesUiContext = createContext<FilesUiValue | null>(null)
export const FilesActionsContext = createContext<FilesActionsValue | null>(null)

export function useFilesDirectory(): FilesDirectoryValue {
  const context = useContext(FilesDirectoryContext)
  if (!context) throw new Error('useFilesDirectory must be used within a FilesProvider.')
  return context
}

export function useSelectedFile(): FileEntry | null {
  const context = useContext(FilesSelectedFileContext)
  if (context === undefined) throw new Error('useSelectedFile must be used within a FilesProvider.')
  return context
}

export function useFilesPreview(): FilesPreviewValue {
  const context = useContext(FilesPreviewContext)
  if (!context) throw new Error('useFilesPreview must be used within a FilesProvider.')
  return context
}

export function useFilesUi(): FilesUiValue {
  const context = useContext(FilesUiContext)
  if (!context) throw new Error('useFilesUi must be used within a FilesProvider.')
  return context
}

export function useFilesActions(): FilesActionsValue {
  const context = useContext(FilesActionsContext)
  if (!context) throw new Error('useFilesActions must be used within a FilesProvider.')
  return context
}
