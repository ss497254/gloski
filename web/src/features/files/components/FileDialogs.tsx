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

interface NameDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  title: string
  description: string
  label: string
  inputId: string
  placeholder: string
  name: string
  onNameChange: (name: string) => void
  submitLabel: string
  onSubmit: () => void
  submitDisabled?: boolean
}

/** One text field and Cancel/Submit, shared by create-folder, create-file and rename. Enter submits. */
function NameDialog({
  open,
  onOpenChange,
  title,
  description,
  label,
  inputId,
  placeholder,
  name,
  onNameChange,
  submitLabel,
  onSubmit,
  submitDisabled = false,
}: NameDialogProps) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>{description}</DialogDescription>
        </DialogHeader>
        <Label htmlFor={inputId} className="sr-only">
          {label}
        </Label>
        <Input
          id={inputId}
          placeholder={placeholder}
          value={name}
          onChange={(e) => onNameChange(e.target.value)}
          onKeyDown={(e) => e.key === 'Enter' && onSubmit()}
          autoFocus
        />
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            Cancel
          </Button>
          <Button onClick={onSubmit} disabled={submitDisabled}>
            {submitLabel}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

interface NewFolderDialogProps {
  open: boolean
  name: string
  onOpenChange: (open: boolean) => void
  onNameChange: (name: string) => void
  onCreate: () => void
}

export function NewFolderDialog({ open, name, onOpenChange, onNameChange, onCreate }: NewFolderDialogProps) {
  return (
    <NameDialog
      open={open}
      onOpenChange={onOpenChange}
      title="Create New Folder"
      description="Enter a name for the new folder"
      label="Folder name"
      inputId="new-folder-name"
      placeholder="Folder name"
      name={name}
      onNameChange={onNameChange}
      submitLabel="Create"
      onSubmit={onCreate}
    />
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
    <NameDialog
      open={open}
      onOpenChange={onOpenChange}
      title="Create New File"
      description="Enter a name for the new file"
      label="File name"
      inputId="new-file-name"
      placeholder="File name (e.g., index.ts)"
      name={name}
      onNameChange={onNameChange}
      submitLabel="Create"
      onSubmit={onCreate}
    />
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
    <NameDialog
      open={!!entry}
      onOpenChange={() => onClose()}
      title={`Rename ${entry?.type === 'directory' ? 'Folder' : 'File'}`}
      description={`Enter a new name for "${entry?.name}"`}
      label="New name"
      inputId="rename-name"
      placeholder="New name"
      name={name}
      onNameChange={onNameChange}
      submitLabel="Rename"
      onSubmit={handleRename}
      submitDisabled={!name.trim() || name === entry?.name}
    />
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
