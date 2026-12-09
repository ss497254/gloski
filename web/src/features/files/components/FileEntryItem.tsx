import { cn } from '@/shared/lib/utils'
import {
  ContextMenu,
  ContextMenuContent,
  ContextMenuItem,
  ContextMenuSeparator,
  ContextMenuTrigger,
} from '@/ui/context-menu'
import type { FileEntry } from '@/shared/api'
import { useEffect, useRef } from 'react'
import {
  CheckSquare,
  ClipboardPaste,
  Copy,
  Download,
  Eye,
  FileText,
  Pencil,
  Pin,
  PinOff,
  Scissors,
  Square,
  Terminal,
  Trash2,
} from 'lucide-react'
import { getFileColor, getFileIcon } from '../lib/file-icons'
import { useFolderDrop, useItemDrag } from '../hooks/useFileDrag'
import { itemsForEntry } from '../lib/clipboard'
import { formatDate, formatSize, getParentPath } from '../lib/file-utils'
import type { ViewMode } from '../lib/types'
import { useFilesStore } from '../stores/files'
import { useFilesDirectory } from '../context'

// Kept as a re-export: other features import this type through components/index.
export type { ViewMode }

interface FileEntryItemProps {
  entry: FileEntry
  viewMode: ViewMode
  isSelected: boolean
  isChecked: boolean
  isFocused: boolean
  showCheckbox: boolean
  isPinned?: boolean
  onSelect: (entry: FileEntry) => void
  onNavigate: (path: string) => void
  onDownload: (entry: FileEntry) => void
  onDelete: (entry: FileEntry) => void
  onRename: (entry: FileEntry) => void
  onCopyPath: (path: string) => void
  onEdit: (entry: FileEntry) => void
  onToggleCheck: (entry: FileEntry, shiftKey: boolean) => void
  onOpenTerminal: (entry: FileEntry) => void
  onTogglePin?: (entry: FileEntry) => void
  /** Clipboard actions take the selection when entry is part of it, else entry alone. */
  onCopy: (paths: string[]) => void
  onCut: (paths: string[]) => void
  /** Pastes the clipboard into destination. */
  onPaste: (destination: string) => void
  /** Why the clipboard cannot be pasted into destination; null when it can. */
  pasteDisabledReason: (destination: string) => string | null
  hasClipboard: boolean
  /** Rows can be dragged onto folders (pointer devices only). */
  draggable: boolean
}

export function FileEntryItem({
  entry,
  viewMode,
  isSelected,
  isChecked,
  isFocused,
  showCheckbox,
  isPinned,
  onSelect,
  onNavigate,
  onDownload,
  onDelete,
  onRename,
  onCopyPath,
  onEdit,
  onToggleCheck,
  onOpenTerminal,
  onTogglePin,
  onCopy,
  onCut,
  onPaste,
  pasteDisabledReason,
  hasClipboard,
  draggable,
}: FileEntryItemProps) {
  const Icon = getFileIcon(entry.name, entry.type)
  const color = getFileColor(entry.name, entry.type)
  const itemRef = useRef<HTMLDivElement>(null)
  const isFolder = entry.type === 'directory'
  const { deviceId } = useFilesDirectory()
  const { onDragStart, onDragEnd } = useItemDrag({ deviceId, pane: 'main' })
  const { dropMode, dropProps } = useFolderDrop(entry.path)
  // Read at event time so rows do not re-render on every selection change.
  const actionItems = () => itemsForEntry(entry.path, useFilesStore.getState().selectedPaths)
  const pasteTarget = isFolder ? entry.path : getParentPath(entry.path)
  const pasteReason = hasClipboard ? pasteDisabledReason(pasteTarget) : null

  useEffect(() => {
    if (
      isFocused &&
      document.activeElement instanceof HTMLElement &&
      document.activeElement.closest('[data-file-entry]')
    ) {
      itemRef.current?.focus()
    }
  }, [isFocused])

  const handleClick = (e: React.MouseEvent) => {
    if ((e.target as HTMLElement).closest('[data-checkbox]')) {
      onToggleCheck(entry, e.shiftKey)
      return
    }
    if (e.ctrlKey || e.metaKey) {
      onToggleCheck(entry, false)
    } else if (e.shiftKey) {
      onToggleCheck(entry, true)
    } else {
      onSelect(entry)
    }
  }

  const handleDoubleClick = () => {
    if (entry.type === 'directory') {
      onNavigate(entry.path)
    }
  }

  const handleKeyDown = (e: React.KeyboardEvent<HTMLDivElement>) => {
    if (e.key === 'Enter') {
      e.preventDefault()
      e.stopPropagation()
      if (entry.type === 'directory') onNavigate(entry.path)
      else onSelect(entry)
    } else if (e.key === ' ') {
      e.preventDefault()
      e.stopPropagation()
      onToggleCheck(entry, e.shiftKey)
    }
  }

  return (
    <ContextMenu>
      <ContextMenuTrigger>
        <div
          ref={itemRef}
          role="button"
          tabIndex={isFocused ? 0 : -1}
          aria-label={`${entry.name}, ${entry.type}`}
          aria-pressed={isSelected}
          data-file-entry
          className={cn(
            'group flex items-center gap-3 px-3 py-2.5 rounded-lg cursor-pointer transition-all',
            'hover:bg-accent/50',
            isSelected && 'bg-accent',
            isChecked && 'bg-primary/10',
            isFocused && 'ring-2 ring-primary ring-inset',
            dropMode && 'bg-primary/15 ring-2 ring-primary ring-inset',
            viewMode === 'grid' && 'flex-col p-4 text-center hover:bg-accent/50'
          )}
          onClick={handleClick}
          onDoubleClick={handleDoubleClick}
          onKeyDown={handleKeyDown}
          draggable={draggable}
          onDragStart={draggable ? (e) => onDragStart(e, actionItems()) : undefined}
          onDragEnd={draggable ? onDragEnd : undefined}
          {...(isFolder ? dropProps : {})}
        >
          {/* Checkbox - increased touch target with padding */}
          {viewMode === 'list' && (
            <span
              aria-hidden="true"
              data-checkbox
              className={cn(
                'shrink-0 transition-opacity p-1.5 -m-1.5 rounded-md hover:bg-accent/50',
                showCheckbox || isChecked
                  ? 'opacity-100'
                  : 'opacity-60 sm:opacity-0 sm:group-hover:opacity-100 group-focus-within:opacity-100'
              )}
            >
              {isChecked ? (
                <CheckSquare className="h-4 w-4 text-primary" />
              ) : (
                <Square className="h-4 w-4 text-muted-foreground" />
              )}
            </span>
          )}

          {/* eslint-disable-next-line react-hooks/static-components */}
          <Icon
            className={cn(
              'shrink-0 transition-transform group-hover:scale-110',
              color,
              viewMode === 'grid' ? 'h-12 w-12' : 'h-5 w-5'
            )}
          />
          <div className={cn('min-w-0 flex-1', viewMode === 'grid' && 'text-center')}>
            <p className="truncate text-sm font-medium">{entry.name}</p>
            {dropMode && (
              <p className="text-xs font-medium text-primary" role="status">
                {dropMode === 'copy' ? 'Copy here' : 'Move here'}
              </p>
            )}
            {viewMode === 'grid' && entry.type === 'file' && (
              <p className="text-xs text-muted-foreground mt-1">{formatSize(entry.size)}</p>
            )}
          </div>
          {viewMode === 'list' && (
            <>
              <span className="text-xs text-muted-foreground w-20 text-right shrink-0 hidden sm:block">
                {entry.type === 'file' ? formatSize(entry.size) : '--'}
              </span>
              <span className="text-xs text-muted-foreground w-24 text-right shrink-0 hidden md:block">
                {formatDate(entry.modified)}
              </span>
            </>
          )}
        </div>
      </ContextMenuTrigger>
      <ContextMenuContent>
        {entry.type === 'file' && (
          <>
            <ContextMenuItem onClick={() => onSelect(entry)}>
              <Eye className="h-4 w-4 mr-2" />
              View
            </ContextMenuItem>
            <ContextMenuItem onClick={() => onEdit(entry)}>
              <Pencil className="h-4 w-4 mr-2" />
              Edit
            </ContextMenuItem>
            <ContextMenuItem onClick={() => onDownload(entry)}>
              <Download className="h-4 w-4 mr-2" />
              Download
            </ContextMenuItem>
            <ContextMenuSeparator />
          </>
        )}
        {entry.type === 'directory' && (
          <>
            <ContextMenuItem onClick={() => onOpenTerminal(entry)}>
              <Terminal className="h-4 w-4 mr-2" />
              Open in Terminal
            </ContextMenuItem>
            <ContextMenuSeparator />
            {onTogglePin && (
              <ContextMenuItem onClick={() => onTogglePin(entry)}>
                {isPinned ? (
                  <>
                    <PinOff className="h-4 w-4 mr-2" />
                    Unpin Folder
                  </>
                ) : (
                  <>
                    <Pin className="h-4 w-4 mr-2" />
                    Pin Folder
                  </>
                )}
              </ContextMenuItem>
            )}
            <ContextMenuSeparator />
          </>
        )}
        <ContextMenuItem onClick={() => onCopy(actionItems())}>
          <Copy className="h-4 w-4 mr-2" />
          Copy
        </ContextMenuItem>
        <ContextMenuItem onClick={() => onCut(actionItems())}>
          <Scissors className="h-4 w-4 mr-2" />
          Cut
        </ContextMenuItem>
        {hasClipboard && (
          <ContextMenuItem
            disabled={!!pasteReason}
            title={pasteReason ?? undefined}
            onClick={() => onPaste(pasteTarget)}
          >
            <ClipboardPaste className="h-4 w-4 mr-2" />
            {isFolder ? 'Paste into Folder' : 'Paste Here'}
          </ContextMenuItem>
        )}
        <ContextMenuSeparator />
        <ContextMenuItem onClick={() => onRename(entry)}>
          <Pencil className="h-4 w-4 mr-2" />
          Rename
        </ContextMenuItem>
        <ContextMenuSeparator />
        <ContextMenuItem onClick={() => onCopyPath(entry.path)}>
          <FileText className="h-4 w-4 mr-2" />
          Copy Path
        </ContextMenuItem>
        <ContextMenuSeparator />
        <ContextMenuItem className="text-destructive focus:text-destructive" onClick={() => onDelete(entry)}>
          <Trash2 className="h-4 w-4 mr-2" />
          Delete
        </ContextMenuItem>
      </ContextMenuContent>
    </ContextMenu>
  )
}
