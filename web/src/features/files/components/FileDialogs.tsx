import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/ui/alert-dialog'
import { Button } from '@/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/ui/dialog'
import { Input } from '@/ui/input'
import { Label } from '@/ui/label'
import type { FileEntry } from '@/shared/api'
import type { PendingPaste } from '../hooks/useFileOperations'

interface NewFolderDialogProps {
  open: boolean
  name: string
  onOpenChange: (open: boolean) => void
  onNameChange: (name: string) => void
  onCreate: () => void
}

export function NewFolderDialog({ open, name, onOpenChange, onNameChange, onCreate }: NewFolderDialogProps) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Create New Folder</DialogTitle>
          <DialogDescription>Enter a name for the new folder</DialogDescription>
        </DialogHeader>
        <Label htmlFor="new-folder-name" className="sr-only">
          Folder name
        </Label>
        <Input
          id="new-folder-name"
          placeholder="Folder name"
          value={name}
          onChange={(e) => onNameChange(e.target.value)}
          onKeyDown={(e) => e.key === 'Enter' && onCreate()}
          autoFocus
        />
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            Cancel
          </Button>
          <Button onClick={onCreate}>Create</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

interface NewFileDialogProps {
  open: boolean
  name: string
  onOpenChange: (open: boolean) => void
  onNameChange: (name: string) => void
  onCreate: () => void
}

export function NewFileDialog({ open, name, onOpenChange, onNameChange, onCreate }: NewFileDialogProps) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Create New File</DialogTitle>
          <DialogDescription>Enter a name for the new file</DialogDescription>
        </DialogHeader>
        <Label htmlFor="new-file-name" className="sr-only">
          File name
        </Label>
        <Input
          id="new-file-name"
          placeholder="File name (e.g., index.ts)"
          value={name}
          onChange={(e) => onNameChange(e.target.value)}
          onKeyDown={(e) => e.key === 'Enter' && onCreate()}
          autoFocus
        />
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            Cancel
          </Button>
          <Button onClick={onCreate}>Create</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

interface DeleteDialogProps {
  entry: FileEntry | null
  onClose: () => void
  onDelete: () => void
}

export function DeleteDialog({ entry, onClose, onDelete }: DeleteDialogProps) {
  return (
    <AlertDialog open={!!entry} onOpenChange={() => onClose()}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>Delete {entry?.type === 'directory' ? 'Folder' : 'File'}</AlertDialogTitle>
          <AlertDialogDescription>
            Are you sure you want to delete "{entry?.name}"? This action cannot be undone.
          </AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel onClick={onClose}>Cancel</AlertDialogCancel>
          <AlertDialogAction variant="destructive" onClick={onDelete}>
            Delete
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}

interface RenameDialogProps {
  entry: FileEntry | null
  name: string
  onClose: () => void
  onNameChange: (name: string) => void
  onRename: () => void
}

export function RenameDialog({ entry, name, onClose, onNameChange, onRename }: RenameDialogProps) {
  const handleRename = () => {
    if (!name.trim()) return
    if (name.includes('/') || name.includes('\\')) return
    onRename()
  }

  return (
    <Dialog open={!!entry} onOpenChange={() => onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Rename {entry?.type === 'directory' ? 'Folder' : 'File'}</DialogTitle>
          <DialogDescription>Enter a new name for "{entry?.name}"</DialogDescription>
        </DialogHeader>
        <Label htmlFor="rename-name" className="sr-only">
          New name
        </Label>
        <Input
          id="rename-name"
          placeholder="New name"
          value={name}
          onChange={(e) => onNameChange(e.target.value)}
          onKeyDown={(e) => e.key === 'Enter' && handleRename()}
          autoFocus
        />
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            Cancel
          </Button>
          <Button onClick={handleRename} disabled={!name.trim() || name === entry?.name}>
            Rename
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

interface BulkDeleteDialogProps {
  count: number
  open: boolean
  onClose: () => void
  onDelete: () => void
}

export function BulkDeleteDialog({ count, open, onClose, onDelete }: BulkDeleteDialogProps) {
  return (
    <AlertDialog open={open} onOpenChange={() => onClose()}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>Delete {count} Items</AlertDialogTitle>
          <AlertDialogDescription>
            Are you sure you want to delete {count} selected item{count !== 1 ? 's' : ''}? This action cannot be undone.
          </AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel onClick={onClose}>Cancel</AlertDialogCancel>
          <AlertDialogAction variant="destructive" onClick={onDelete}>
            Delete {count} Item{count !== 1 ? 's' : ''}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}

interface ConflictDialogProps {
  pending: PendingPaste | null
  onClose: () => void
  onChoose: (choice: 'overwrite' | 'skip' | 'rename') => void
}

const CONFLICTS_SHOWN = 8

/**
 * Asks what to do when pasted items already exist in the destination
 * (filebrowser pattern: the master answers 409 with the names). One choice
 * applies to every item in the paste.
 */
export function ConflictDialog({ pending, onClose, onChoose }: ConflictDialogProps) {
  const conflicts = pending?.conflicts ?? []
  const shown = conflicts.slice(0, CONFLICTS_SHOWN)
  const verb = pending?.mode === 'move' ? 'moving' : 'copying'
  return (
    <AlertDialog open={!!pending} onOpenChange={(open) => !open && onClose()}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>
            {conflicts.length === 1 ? 'An item already exists' : `${conflicts.length} items already exist`}
          </AlertDialogTitle>
          <AlertDialogDescription>
            The destination already has {conflicts.length === 1 ? 'this name' : 'these names'}. Your choice applies to
            all of them while {verb} {pending?.items.length ?? 0} item{pending?.items.length === 1 ? '' : 's'}.
          </AlertDialogDescription>
        </AlertDialogHeader>
        <ul className="max-h-48 overflow-auto rounded-md border bg-muted/30 px-3 py-2 text-sm font-mono">
          {shown.map((name) => (
            <li key={name} className="truncate">
              {name}
            </li>
          ))}
          {conflicts.length > shown.length && (
            <li className="text-muted-foreground">and {conflicts.length - shown.length} more</li>
          )}
        </ul>
        <p className="text-xs text-muted-foreground">
          Overwrite replaces files and merges folders. Keep both adds a number, like "name (1).txt".
        </p>
        <AlertDialogFooter className="gap-2">
          <AlertDialogCancel onClick={onClose}>Cancel</AlertDialogCancel>
          <Button variant="outline" onClick={() => onChoose('skip')}>
            Skip
          </Button>
          <Button variant="outline" onClick={() => onChoose('rename')}>
            Keep both
          </Button>
          <Button variant="destructive" onClick={() => onChoose('overwrite')}>
            Overwrite
          </Button>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}
