import { unwrap, type CopyMode, type CopyResult, type FileEntry, type PinnedFolder } from '@/shared/api'
import type { DeviceClient } from '@/shared/lib/device-client'
import { errorMessage } from '@/shared/lib/errors'
import { useCallback, useRef, useState, type ChangeEvent } from 'react'
import { toast } from 'sonner'
import { clipboardAfterPaste, describeItems, pasteBlockReason, pasteMode } from '../lib/clipboard'
import { getParentPath, joinPath } from '../lib/paths'
import { useFilesStore, type PaneId } from '../stores/files'
import { usePaste, type PasteRequest, type PendingPaste } from './usePaste'

export type { PendingPaste }

interface UseFileOperationsOptions {
  paneId: PaneId
  device: DeviceClient
  currentPath: string
  /** Tell the other pane its moved items are gone (close tabs, clear its selection). */
  onMovedAway?: (sourcePane: PaneId, items: string[]) => void
  /** Ask the other pane before moving its edited files away (clipboard paste). */
  onConfirmMoveAway?: (sourcePane: PaneId, items: string[]) => boolean
  /** Checked items in this pane. */
  selectedPaths: Set<string>
  clearSelection: () => void
  entries: FileEntry[]
  pinnedFolders: PinnedFolder[]
  pinFolder: (path: string, name: string) => boolean
  unpinFolder: (id: string) => boolean
  /** Returns false when the user refuses to discard edits in affected open files. */
  confirmDiscard: (paths: string[]) => boolean
  /** Closes tabs for a path and everything below it (folder operations). */
  closePaths: (paths: string[]) => void
  loadDirectory: (path: string) => Promise<void>
}

const BULK_DELETE_CONCURRENCY = 4

/** Groups file mutations, upload state and their dialogs behind one feature hook. */
export function useFileOperations({
  paneId,
  device,
  currentPath,
  onMovedAway,
  onConfirmMoveAway,
  selectedPaths,
  clearSelection,
  entries,
  pinnedFolders,
  pinFolder,
  unpinFolder,
  confirmDiscard,
  closePaths,
  loadDirectory,
}: UseFileOperationsOptions) {
  const clipboard = useFilesStore((s) => s.clipboard)
  const setClipboard = useFilesStore((s) => s.setClipboard)
  const notifyListingsChanged = useFilesStore((s) => s.notifyListingsChanged)

  const [newFolderDialog, setNewFolderDialog] = useState(false)
  const [newFileDialog, setNewFileDialog] = useState(false)
  const [deleteDialog, setDeleteDialog] = useState<FileEntry | null>(null)
  const [renameDialog, setRenameDialog] = useState<FileEntry | null>(null)
  const [bulkDeleteDialog, setBulkDeleteDialog] = useState(false)
  const [newName, setNewName] = useState('')
  const [uploading, setUploading] = useState(false)
  const fileInputRef = useRef<HTMLInputElement>(null)

  const handleCreateFolder = useCallback(async () => {
    if (!newName.trim()) return
    try {
      unwrap(await device.getClient().files.mkdir(joinPath(currentPath, newName)))
      toast.success('Folder created')
      setNewFolderDialog(false)
      setNewName('')
      void loadDirectory(currentPath)
      notifyListingsChanged()
    } catch (err) {
      toast.error(errorMessage(err, 'Failed to create folder'))
    }
  }, [device, newName, currentPath, loadDirectory, notifyListingsChanged])

  const handleCreateFile = useCallback(async () => {
    if (!newName.trim()) return
    try {
      unwrap(await device.getClient().files.write(joinPath(currentPath, newName), ''))
      toast.success('File created')
      setNewFileDialog(false)
      setNewName('')
      void loadDirectory(currentPath)
      notifyListingsChanged()
    } catch (err) {
      toast.error(errorMessage(err, 'Failed to create file'))
    }
  }, [device, newName, currentPath, loadDirectory, notifyListingsChanged])

  const handleDelete = useCallback(async () => {
    if (!deleteDialog || !confirmDiscard([deleteDialog.path])) return
    try {
      unwrap(await device.getClient().files.delete(deleteDialog.path))
      toast.success(`${deleteDialog.type === 'directory' ? 'Folder' : 'File'} deleted`)
      setDeleteDialog(null)
      closePaths([deleteDialog.path])
      void loadDirectory(currentPath)
      notifyListingsChanged()
    } catch (err) {
      toast.error(errorMessage(err, 'Failed to delete'))
    }
  }, [device, deleteDialog, currentPath, loadDirectory, confirmDiscard, closePaths, notifyListingsChanged])

  const handleRename = useCallback(async () => {
    if (!renameDialog || !newName.trim()) return
    const newPath = joinPath(getParentPath(renameDialog.path), newName)
    // The old tab is stale after a rename; a folder also takes its child tabs.
    if (!confirmDiscard([renameDialog.path, newPath])) return
    try {
      unwrap(await device.getClient().files.rename(renameDialog.path, newPath))
      toast.success('Renamed successfully')
      setRenameDialog(null)
      setNewName('')
      closePaths([renameDialog.path, newPath])
      void loadDirectory(currentPath)
      notifyListingsChanged()
    } catch (err) {
      toast.error(errorMessage(err, 'Failed to rename'))
    }
  }, [device, renameDialog, newName, currentPath, loadDirectory, confirmDiscard, closePaths, notifyListingsChanged])

  const handleBulkDelete = useCallback(async () => {
    if (selectedPaths.size === 0) return
    const paths = Array.from(selectedPaths)
    if (!confirmDiscard(paths)) return
    let successCount = 0
    const failures: string[] = []

    for (let i = 0; i < paths.length; i += BULK_DELETE_CONCURRENCY) {
      const batch = paths.slice(i, i + BULK_DELETE_CONCURRENCY)
      const results = await Promise.allSettled(
        batch.map(async (path) => {
          unwrap(await device.getClient().files.delete(path))
          return path
        })
      )
      results.forEach((result, index) => {
        if (result.status === 'fulfilled') {
          successCount++
          closePaths([result.value])
        } else {
          const reason = errorMessage(result.reason, 'Failed')
          failures.push(`${batch[index]} (${reason})`)
        }
      })
    }

    setBulkDeleteDialog(false)
    clearSelection()
    if (successCount > 0) {
      toast.success(`Deleted ${successCount} item(s)`)
      void loadDirectory(currentPath)
      notifyListingsChanged()
    }
    if (failures.length > 0) {
      const preview = failures.slice(0, 2).join(', ')
      const extra = failures.length > 2 ? ` and ${failures.length - 2} more` : ''
      toast.error(`Failed to delete ${failures.length} item(s): ${preview}${extra}`)
    }
  }, [
    device,
    selectedPaths,
    currentPath,
    loadDirectory,
    clearSelection,
    confirmDiscard,
    closePaths,
    notifyListingsChanged,
  ])

  const handleDropUpload = useCallback(
    async (files: File[]) => {
      if (files.length === 0) return
      setUploading(true)
      let successCount = 0
      const failures: string[] = []
      try {
        for (const file of files) {
          try {
            unwrap(await device.getClient().files.upload(currentPath, file))
            successCount++
          } catch (err) {
            failures.push(`${file.name} (${errorMessage(err, 'upload failed')})`)
          }
        }
      } finally {
        setUploading(false)
      }

      if (successCount > 0) {
        toast.success(`Uploaded ${successCount} file(s)`)
        void loadDirectory(currentPath)
        notifyListingsChanged()
      }
      if (failures.length > 0) {
        toast.error(`Failed to upload ${failures.length} file(s): ${failures[0]}`)
      }
    },
    [device, currentPath, loadDirectory, notifyListingsChanged]
  )

  const handleUpload = useCallback(
    (event: ChangeEvent<HTMLInputElement>) => {
      const files = event.target.files
      if (!files?.length) return
      void handleDropUpload(Array.from(files))
      if (fileInputRef.current) fileInputRef.current.value = ''
    },
    [handleDropUpload]
  )

  const handleDownload = useCallback(
    (entry: FileEntry) => {
      const link = document.createElement('a')
      link.href = device.getClient().files.getDownloadUrl(entry.path)
      link.download = entry.name
      document.body.appendChild(link)
      link.click()
      document.body.removeChild(link)
    },
    [device]
  )

  const handleDownloadSelected = useCallback(() => {
    entries.filter((entry) => selectedPaths.has(entry.path) && entry.type === 'file').forEach(handleDownload)
  }, [entries, selectedPaths, handleDownload])

  const copyPath = useCallback((path: string) => {
    void navigator.clipboard.writeText(path).then(
      () => toast.success('Path copied to clipboard'),
      () => toast.error('Could not copy path')
    )
  }, [])

  const handleTogglePinEntry = useCallback(
    (entry: FileEntry) => {
      if (entry.type !== 'directory') return
      const existing = pinnedFolders.find((f) => f.path === entry.path)
      if (existing) {
        if (unpinFolder(existing.id)) toast.success('Folder unpinned')
        else toast.error('Could not update Quick Access in this browser')
      } else {
        if (pinFolder(entry.path, entry.name)) toast.success('Folder pinned to Quick Access')
        else toast.error('Could not update Quick Access in this browser')
      }
    },
    [pinnedFolders, pinFolder, unpinFolder]
  )

  const copyItems = useCallback(
    (items: string[]) => {
      if (items.length === 0) return
      setClipboard({ mode: 'copy', items, deviceId: device.id, paneId })
      toast.success(`Copied ${describeItems(items)}. Paste with Ctrl+V or the Paste button.`)
    },
    [device.id, setClipboard, paneId]
  )

  const cutItems = useCallback(
    (items: string[]) => {
      if (items.length === 0) return
      setClipboard({ mode: 'cut', items, deviceId: device.id, paneId })
      toast.success(`Cut ${describeItems(items)}. Paste to move.`)
    },
    [device.id, setClipboard, paneId]
  )

  const onCopied = useCallback(
    (request: PasteRequest, result: CopyResult) => {
      if (request.mode === 'move') {
        // Only items that actually moved lose their tabs.
        const moved = result.results.filter((item) => item.status === 'ok').map((item) => item.path)
        closePaths(moved)
        clearSelection()
        // Items dragged from the other pane lose their tabs and selection there too.
        if (request.sourcePane && request.sourcePane !== paneId) onMovedAway?.(request.sourcePane, moved)
      }
      if (request.fromClipboard) setClipboard(clipboardAfterPaste(useFilesStore.getState().clipboard, result))
      // The split view's second list may show the source or the destination too.
      notifyListingsChanged()
      void loadDirectory(currentPath)
    },
    [currentPath, loadDirectory, closePaths, clearSelection, setClipboard, notifyListingsChanged, onMovedAway, paneId]
  )

  // A cross-device operation runs on the master; the listing refreshes when it
  // finishes (useRefreshOnFileOp). A cut is used up once the move has started:
  // the master deletes each source item only after it copied completely.
  const onStarted = useCallback(
    (request: PasteRequest) => {
      if (request.fromClipboard && useFilesStore.getState().clipboard?.mode === 'cut') setClipboard(null)
      if (request.mode === 'move') clearSelection()
      // Source-pane tab cleanup is deferred to operation completion
      // (useCleanupMovedTabs): a failed item keeps its tab and edits.
    },
    [clearSelection, setClipboard]
  )

  // The single discard ask for a move: the source pane first (clipboard,
  // drags and F6 all arrive here), then this pane's own tabs for same-device
  // items. Open tabs belong to this device, so only a move of its own items
  // can lose edits here.
  const confirmMove = useCallback(
    (request: PasteRequest) => {
      if (
        request.sourcePane &&
        request.sourcePane !== paneId &&
        onConfirmMoveAway &&
        !onConfirmMoveAway(request.sourcePane, request.items)
      ) {
        return false
      }
      return request.sourceDeviceId !== device.id || confirmDiscard(request.items)
    },
    [device.id, confirmDiscard, onConfirmMoveAway, paneId]
  )

  const { paste, conflictDialog, setConflictDialog, resolveConflict, pasting } = usePaste({
    device,
    confirmMove,
    onCopied,
    onStarted,
  })
  const pasteClipboard = useCallback(
    (destination?: string) => {
      if (!clipboard) return
      void paste({
        items: clipboard.items,
        destination: destination ?? currentPath,
        mode: pasteMode(clipboard),
        sourceDeviceId: clipboard.deviceId,
        sourcePane: clipboard.paneId ?? paneId,
        fromClipboard: true,
      })
    },
    [clipboard, currentPath, paste, paneId]
  )

  const dropItems = useCallback(
    (items: string[], destination: string, mode: CopyMode, sourceDeviceId: string = device.id, sourcePane?: PaneId) => {
      void paste({ items, destination, mode, sourceDeviceId, sourcePane, fromClipboard: false })
    },
    [device.id, paste]
  )

  const pasteDisabledReason = useCallback(
    (destination?: string): string | null => {
      if (!clipboard) return 'Nothing to paste'
      return pasteBlockReason(
        clipboard.items,
        pasteMode(clipboard),
        destination ?? currentPath,
        clipboard.deviceId,
        device.id
      )
    },
    [clipboard, currentPath, device.id]
  )

  const handleRenameEntry = useCallback((entry: FileEntry) => {
    setRenameDialog(entry)
    setNewName(entry.name)
  }, [])

  return {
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
    pasteDisabledReason,
    conflictDialog,
    setConflictDialog,
    pasting,
    isDialogOpen:
      !!newFolderDialog || !!newFileDialog || !!deleteDialog || !!renameDialog || bulkDeleteDialog || !!conflictDialog,
  }
}
