import { unwrap, type FileEntry, type PinnedFolder } from '@/shared/api'
import type { DeviceClient } from '@/shared/lib/device'
import { useCallback, useRef, useState, type ChangeEvent } from 'react'
import { toast } from 'sonner'
import { getParentPath, joinPath } from '../lib/file-utils'
import { useFilesStore } from '../stores/files'

interface UseFileOperationsOptions {
  device: DeviceClient
  currentPath: string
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

function errorMessage(err: unknown, fallback: string): string {
  return err instanceof Error && err.message ? err.message : fallback
}

/** Groups file mutations, upload state and their dialogs behind one feature hook. */
export function useFileOperations({
  device,
  currentPath,
  entries,
  pinnedFolders,
  pinFolder,
  unpinFolder,
  confirmDiscard,
  closePaths,
  loadDirectory,
}: UseFileOperationsOptions) {
  const selectedPaths = useFilesStore((s) => s.selectedPaths)
  const clearSelection = useFilesStore((s) => s.clearSelection)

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
    } catch (err) {
      toast.error(errorMessage(err, 'Failed to create folder'))
    }
  }, [device, newName, currentPath, loadDirectory])

  const handleCreateFile = useCallback(async () => {
    if (!newName.trim()) return
    try {
      unwrap(await device.getClient().files.write(joinPath(currentPath, newName), ''))
      toast.success('File created')
      setNewFileDialog(false)
      setNewName('')
      void loadDirectory(currentPath)
    } catch (err) {
      toast.error(errorMessage(err, 'Failed to create file'))
    }
  }, [device, newName, currentPath, loadDirectory])

  const handleDelete = useCallback(async () => {
    if (!deleteDialog || !confirmDiscard([deleteDialog.path])) return
    try {
      unwrap(await device.getClient().files.delete(deleteDialog.path))
      toast.success(`${deleteDialog.type === 'directory' ? 'Folder' : 'File'} deleted`)
      setDeleteDialog(null)
      closePaths([deleteDialog.path])
      void loadDirectory(currentPath)
    } catch (err) {
      toast.error(errorMessage(err, 'Failed to delete'))
    }
  }, [device, deleteDialog, currentPath, loadDirectory, confirmDiscard, closePaths])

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
    } catch (err) {
      toast.error(errorMessage(err, 'Failed to rename'))
    }
  }, [device, renameDialog, newName, currentPath, loadDirectory, confirmDiscard, closePaths])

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
    }
    if (failures.length > 0) {
      const preview = failures.slice(0, 2).join(', ')
      const extra = failures.length > 2 ? ` and ${failures.length - 2} more` : ''
      toast.error(`Failed to delete ${failures.length} item(s): ${preview}${extra}`)
    }
  }, [device, selectedPaths, currentPath, loadDirectory, clearSelection, confirmDiscard, closePaths])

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
      }
      if (failures.length > 0) {
        toast.error(`Failed to upload ${failures.length} file(s): ${failures[0]}`)
      }
    },
    [device, currentPath, loadDirectory]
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

  const handleSidebarUnpin = useCallback(
    (id: string) => {
      if (unpinFolder(id)) toast.success('Folder unpinned')
      else toast.error('Could not update Quick Access in this browser')
    },
    [unpinFolder]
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
    handleSidebarUnpin,
    handleRenameEntry,
    isDialogOpen: !!newFolderDialog || !!newFileDialog || !!deleteDialog || !!renameDialog || bulkDeleteDialog,
  }
}
