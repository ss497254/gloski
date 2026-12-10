import type { FileEntry } from '@/shared/api'
import { EmptyState, FilesListSkeleton } from '@/shared/components'
import { cn } from '@/shared/lib/utils'
import { Button } from '@/ui/button'
import { AlertCircle, Folder } from 'lucide-react'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useFilesActions, useFilesDirectory, useSelectedFile } from '../context'
import { useFileDirectory } from '../hooks/useFileDirectory'
import { useFolderDrop } from '../hooks/useFileDrag'
import { useRefreshOnFileOp } from '../hooks/useFileOps'
import { describeListError } from '../lib/errors'
import { columnPaths, getParentPath } from '../lib/file-utils'
import { useFilesStore } from '../stores/files'
import { FileEntryItem } from './FileEntryItem'

/**
 * Miller columns (Finder's Column view): one column per ancestor folder of
 * the current path. Opening a folder truncates the columns after it and
 * appends its own; opening a file shows it in the preview. When the columns
 * no longer fit the pane width, the earliest ones hide (ancestors stay
 * reachable from the breadcrumb). One device at a time — cross-device
 * copies go through the clipboard (copy, switch device, paste).
 */
export function FilesColumns() {
  const { currentPath, queryPath, error, pinnedFolders } = useFilesDirectory()
  const selectedFile = useSelectedFile()
  const clipboard = useFilesStore((s) => s.clipboard)
  const {
    navigateTo,
    handleEntrySelect,
    handleDownload,
    setDeleteDialog,
    handleRenameEntry,
    copyPath,
    handleEdit,
    handleTogglePinEntry,
    copyItems,
    cutItems,
    pasteClipboard,
    pasteDisabledReason,
    openTerminal,
  } = useFilesActions()

  // On a load error currentPath still holds the last good folder; derive
  // the columns from the attempted path so the bad folder shows its error.
  const basePath = error ? queryPath : currentPath
  const columns = useMemo(() => columnPaths(basePath), [basePath])
  const pinnedPaths = useMemo(() => new Set(pinnedFolders.map((f) => f.path)), [pinnedFolders])
  const containerRef = useRef<HTMLDivElement>(null)

  // Hide the earliest columns when they no longer fit (narrow pane, split
  // view or preview open, phone): only the trailing columns that fit the
  // measured width render, so the deepest is always fully visible.
  const [containerWidth, setContainerWidth] = useState<number | null>(null)
  useEffect(() => {
    const el = containerRef.current
    if (!el) return
    const observer = new ResizeObserver((entries) => {
      const width = entries[0]?.contentRect.width
      if (width !== undefined) setContainerWidth((prev) => (prev === width ? prev : width))
    })
    observer.observe(el)
    return () => observer.disconnect()
  }, [])
  // Matches the column widths below (w-52 under the sm breakpoint, sm:w-60 above).
  const columnWidth = window.matchMedia('(min-width: 640px)').matches ? 240 : 208
  const visibleCount = containerWidth == null ? columns.length : Math.max(1, Math.floor(containerWidth / columnWidth))
  const visibleColumns = columns.slice(-visibleCount)

  const openFile = (entry: FileEntry) => {
    // A file in an earlier column becomes the deepest folder's child first.
    if (getParentPath(entry.path) !== basePath) navigateTo(getParentPath(entry.path))
    handleEntrySelect(entry)
  }

  return (
    <div
      ref={containerRef}
      className={cn('flex min-w-0 flex-1 overflow-x-auto', selectedFile && 'hidden md:flex')}
      aria-label="Folder columns"
    >
      {visibleColumns.map((path, index) => (
        <FilesColumn
          key={path}
          path={path}
          isDeepest={index === visibleColumns.length - 1}
          selectedFilePath={selectedFile?.path ?? null}
          pinnedPaths={pinnedPaths}
          hasClipboard={!!clipboard}
          onFolderOpen={navigateTo}
          onFileOpen={openFile}
          onDownload={handleDownload}
          onDelete={setDeleteDialog}
          onRename={handleRenameEntry}
          onCopyPath={copyPath}
          onEdit={handleEdit}
          onTogglePin={handleTogglePinEntry}
          onCopy={copyItems}
          onCut={cutItems}
          onPaste={pasteClipboard}
          pasteDisabledReason={pasteDisabledReason}
          onOpenTerminal={openTerminal}
        />
      ))}
    </div>
  )
}

interface FilesColumnProps {
  path: string
  isDeepest: boolean
  selectedFilePath: string | null
  pinnedPaths: Set<string>
  hasClipboard: boolean
  onFolderOpen: (path: string) => void
  onFileOpen: (entry: FileEntry) => void
  onDownload: (entry: FileEntry) => void
  onDelete: (entry: FileEntry) => void
  onRename: (entry: FileEntry) => void
  onCopyPath: (path: string) => void
  onEdit: (entry: FileEntry) => void
  onTogglePin: (entry: FileEntry) => void
  onCopy: (paths: string[]) => void
  onCut: (paths: string[]) => void
  onPaste: (destination: string) => void
  pasteDisabledReason: (destination: string) => string | null
  onOpenTerminal: (entry: FileEntry) => void
}

function FilesColumn({
  path,
  isDeepest,
  selectedFilePath,
  pinnedPaths,
  hasClipboard,
  onFolderOpen,
  onFileOpen,
  onDownload,
  onDelete,
  onRename,
  onCopyPath,
  onEdit,
  onTogglePin,
  onCopy,
  onCut,
  onPaste,
  pasteDisabledReason,
  onOpenTerminal,
}: FilesColumnProps) {
  const { device } = useFilesDirectory()
  const { data, loading, error, errorCode, loadDirectory } = useFileDirectory(device, path)
  const [checked, setChecked] = useState<Set<string>>(new Set())

  // Reload when the pane refreshes (toolbar Refresh, a mutation in either
  // pane, or a finished cross-device operation): columns fetch once on
  // mount and would otherwise go stale.
  const refreshTick = useFilesStore((s) => s.refreshTick)
  const seenTick = useRef(refreshTick)
  useEffect(() => {
    if (seenTick.current === refreshTick) return
    seenTick.current = refreshTick
    void loadDirectory(path)
  }, [refreshTick, loadDirectory, path])
  // Dropping items on this column's background moves/copies into this folder.
  const columnDrop = useFolderDrop(path)

  const { showHidden } = useFilesDirectory()
  const entries = useMemo(() => {
    let list = [...(data?.entries ?? [])]
    if (!showHidden) list = list.filter((entry) => !entry.name.startsWith('.'))
    list.sort((a, b) => (a.type !== b.type ? (a.type === 'directory' ? -1 : 1) : a.name.localeCompare(b.name)))
    return list
  }, [data, showHidden])

  // A reload may have removed checked items (deleted, renamed, moved):
  // only paths still in this listing count as checked.
  const entryPaths = useMemo(() => new Set(entries.map((e) => e.path)), [entries])
  const checkedPresent = useMemo(() => new Set([...checked].filter((p) => entryPaths.has(p))), [checked, entryPaths])

  // A finished cross-device operation that changed this column's folder
  // reloads just this column (the pane tick only follows its deepest folder).
  const reloadColumn = useCallback(() => void loadDirectory(path), [loadDirectory, path])
  useRefreshOnFileOp(device.id, path, reloadColumn)

  const name = path === '/' ? '/' : (path.split('/').filter(Boolean).at(-1) ?? path)
  const toggleChecked = (entry: FileEntry) =>
    setChecked((prev) => {
      const next = new Set(prev)
      if (next.has(entry.path)) next.delete(entry.path)
      else next.add(entry.path)
      return next
    })

  return (
    <section
      aria-label={`Folder ${path}`}
      className={cn(
        'flex w-52 shrink-0 flex-col border-r last:border-r-0 sm:w-60',
        columnDrop.dropMode && 'bg-primary/10 ring-2 ring-inset ring-primary'
      )}
      {...columnDrop.dropProps}
    >
      <div className="truncate border-b bg-muted/30 px-3 py-2 text-xs font-medium" title={path}>
        {name}
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto">
        {error ? (
          <EmptyState
            icon={AlertCircle}
            title={describeListError(errorCode, error).title}
            description={describeListError(errorCode, error).description}
            action={
              <div className="flex flex-wrap justify-center gap-2">
                <Button size="sm" onClick={() => void loadDirectory(path)}>
                  Try again
                </Button>
                {describeListError(errorCode, error).showParent && getParentPath(path) !== path && (
                  <Button size="sm" variant="outline" onClick={() => onFolderOpen(getParentPath(path))}>
                    Go to parent
                  </Button>
                )}
              </div>
            }
            className="h-full px-2"
          />
        ) : loading && !data ? (
          <FilesListSkeleton />
        ) : entries.length === 0 ? (
          <div className="flex h-full flex-col items-center justify-center gap-2 px-3 py-8 text-center text-sm text-muted-foreground">
            <Folder className="h-6 w-6" />
            Empty folder
          </div>
        ) : (
          <div className="p-1.5">
            {entries.map((entry) => (
              <FileEntryItem
                key={entry.path}
                entry={entry}
                viewMode="list"
                isSelected={selectedFilePath === entry.path}
                isChecked={checkedPresent.has(entry.path)}
                isFocused={false}
                showCheckbox={checkedPresent.size > 0}
                isPinned={entry.type === 'directory' ? pinnedPaths.has(entry.path) : undefined}
                onSelect={(picked) => (picked.type === 'directory' ? onFolderOpen(picked.path) : onFileOpen(picked))}
                onNavigate={onFolderOpen}
                onDownload={onDownload}
                onDelete={onDelete}
                onRename={onRename}
                onCopyPath={onCopyPath}
                onEdit={onEdit}
                onToggleCheck={(picked) => toggleChecked(picked)}
                onOpenTerminal={onOpenTerminal}
                onTogglePin={entry.type === 'directory' ? onTogglePin : undefined}
                onCopy={onCopy}
                onCut={onCut}
                onPaste={onPaste}
                pasteDisabledReason={pasteDisabledReason}
                hasClipboard={hasClipboard}
                draggable
                compact
                actionSelection={checkedPresent}
              />
            ))}
          </div>
        )}
      </div>
      {isDeepest && data && (
        <div className="border-t px-3 py-1.5 text-xs text-muted-foreground">{entries.length} items</div>
      )}
    </section>
  )
}
