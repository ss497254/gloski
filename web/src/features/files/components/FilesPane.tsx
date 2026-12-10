import { EmptyState, FilesListSkeleton } from '@/shared/components'
import { cn } from '@/shared/lib/utils'
import { Button } from '@/ui/button'
import { Folder, Search, X } from 'lucide-react'
import { lazy, Suspense, useEffect, useRef, type MouseEvent } from 'react'
import {
  useFilesActions,
  useFilesDirectory,
  useFilesPreview,
  useFilesSplit,
  useFilesUi,
  useSelectedFile,
} from '../context'
import { useFolderDrop } from '../hooks/drag-and-drop'
import { useCleanupMovedTabs, useRefreshOnFileOp } from '../hooks/useFileOpSync'
import { useFilesKeyboard } from '../hooks/useFilesKeyboard'
import { describeItems } from '../lib/clipboard'
import { rememberScroll, scrollFor } from '../lib/scroll-memory'
import type { SortBy } from '../lib/types'
import { useFilesStore } from '../stores/files'
import {
  BulkDeleteDialog,
  ConflictDialog,
  DeleteDialog,
  NewFileDialog,
  NewFolderDialog,
  RenameDialog,
} from './FileDialogs'
import { ListErrorState, ListHeaders, SplitPaneHeader } from './FilesPaneParts'
import { DropZone } from './DropZone'
import { FileEntryItem } from './FileEntryItem'
import { FilePreview } from './FilePreview'
import { FilesColumns } from './FilesColumns'
import { FilesToolbar } from './FilesToolbar'
import { ResizablePreview } from './ResizablePreview'
import { ShortcutsDialog } from './ShortcutsDialog'
// Lazy: the drawer (and xterm with it) is only needed after a context-menu
// action; a static import put xterm in the files chunk preload.
const TerminalDrawer = lazy(() => import('./TerminalDrawer').then((m) => ({ default: m.TerminalDrawer })))

interface FilesPaneProps {
  /** Second pane only: pick the device this pane shows. */
  onDeviceChange?: (deviceId: string) => void
  /** Second pane only: close the split view. */
  onCloseSplit?: () => void
}

/**
 * One complete file explorer: toolbar, list, preview, status bar, dialogs
 * and folder terminal. `FilesPage` renders one pane, or two side by side
 * (desktop split view); both panes are the same component, so every
 * action works identically in either.
 */
export function FilesPane({ onDeviceChange, onCloseSplit }: FilesPaneProps) {
  const containerRef = useRef<HTMLDivElement>(null)
  const {
    paneId,
    device,
    deviceId,
    currentPath,
    queryPath,
    firstLoad,
    error,
    errorCode,
    pinnedFolders,
    sortedAndFilteredEntries,
    viewMode,
    sortBy,
    sortOrder,
    data,
  } = useFilesDirectory()
  const selectedFile = useSelectedFile()
  const { discardPaths } = useFilesPreview()
  const split = useFilesSplit()
  const isActivePane = !split?.splitOpen || split.activePane === paneId
  const {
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
    terminal,
    conflictDialog,
    shortcutsOpen,
  } = useFilesUi()
  const {
    navigateTo,
    refresh,
    handleEntrySelect,
    handleEdit,
    handleDownload,
    setDeleteDialog,
    handleRenameEntry,
    copyPath,
    handleToggleCheck,
    handleTogglePinEntry,
    handleDropUpload,
    setNewFolderDialog,
    setNewFileDialog,
    setRenameDialog,
    setBulkDeleteDialog,
    setNewName,
    handleCreateFolder,
    handleCreateFile,
    handleDelete,
    handleRename,
    handleBulkDelete,
    openTerminal,
    closeTerminal,
    copyItems,
    cutItems,
    pasteClipboard,
    pasteDisabledReason,
    resolveConflict,
    setConflictDialog,
    setFocusedIndex,
    setSearchQuery,
    clearSelection,
    setSortBy,
    toggleSortOrder,
    setShortcutsOpen,
  } = useFilesActions()

  const clipboard = useFilesStore((s) => s.clipboard)
  const setClipboard = useFilesStore((s) => s.setClipboard)
  const listingsChanged = useFilesStore((s) => s.listingsChanged)
  const pinnedPaths = new Set(pinnedFolders.map((f) => f.path))

  // Keyboard navigation, scoped to this pane's container.
  useFilesKeyboard(containerRef)

  // Reload when a cross-device operation that changed this folder finishes,
  // or when either pane copied or moved something (listingsChanged).
  useRefreshOnFileOp(deviceId, queryPath, refresh)
  // Close tabs for items a finished cross-device move took from this device.
  useCleanupMovedTabs(deviceId, selectedPaths, discardPaths, clearSelection)
  const seenChange = useRef(listingsChanged)
  useEffect(() => {
    if (seenChange.current === listingsChanged) return
    seenChange.current = listingsChanged
    refresh()
  }, [listingsChanged, refresh])

  // The list's empty area takes drops from the other pane.
  const listDrop = useFolderDrop(currentPath, true)

  // Scroll memory: save on scroll, restore once when a folder's listing
  // first arrives (refreshes of the same folder keep the current position).
  const listRef = useRef<HTMLDivElement>(null)
  const restoredScrollFor = useRef<string | null>(null)
  useEffect(() => {
    // Outside list view the list div is unmounted (columns) or shows a
    // different layout (grid): forget the restore mark so returning to
    // list view restores the remembered position. Grid scroll is not
    // remembered (its clamped scrollTop would overwrite the list value).
    if (viewMode !== 'list') {
      restoredScrollFor.current = null
      return
    }
    if (firstLoad || !data) return
    const el = listRef.current
    if (!el) return
    const key = `${paneId}:${deviceId}:${currentPath}`
    if (restoredScrollFor.current === key) return
    restoredScrollFor.current = key
    const top = scrollFor(paneId, deviceId, currentPath)
    if (top !== undefined) el.scrollTo({ top })
  }, [data, firstLoad, currentPath, deviceId, paneId, viewMode])

  const handleSortHeader = (column: SortBy) => {
    if (sortBy === column) toggleSortOrder()
    else {
      setSortBy(column)
      if (sortOrder === 'desc') toggleSortOrder()
    }
  }

  const activate = () => split?.activatePane(paneId)
  const handleMouseDown = (event: MouseEvent<HTMLDivElement>) => {
    activate()
    const target = event.target as HTMLElement
    // Clicking the pane background gives the container keyboard focus;
    // clicks on controls, rows and handles keep their own focus.
    if (
      !target.closest(
        'button, a, input, select, textarea, [data-file-entry], [role="separator"], [contenteditable="true"]'
      )
    ) {
      containerRef.current?.focus({ preventScroll: true })
    }
  }

  return (
    <div
      ref={containerRef}
      data-files-pane={paneId}
      aria-label={paneId === 'split' ? 'Second file explorer pane' : 'File explorer'}
      tabIndex={-1}
      onMouseDown={handleMouseDown}
      onFocus={activate}
      className={cn(
        'flex min-w-0 flex-1 flex-col outline-none',
        paneId === 'split' && 'border-l',
        split?.splitOpen && isActivePane && 'ring-2 ring-inset ring-primary/60'
      )}
    >
      {paneId === 'split' && (
        <SplitPaneHeader deviceId={deviceId} onDeviceChange={onDeviceChange} onCloseSplit={onCloseSplit} />
      )}

      <DropZone onDrop={handleDropUpload} disabled={uploading} className="flex min-h-0 flex-1 flex-col overflow-hidden">
        <FilesToolbar />

        <div className="flex min-h-0 flex-1 overflow-hidden">
          {viewMode === 'columns' ? (
            <FilesColumns />
          ) : (
            <div
              ref={listRef}
              onScroll={(event) => {
                // While the next folder loads, currentPath still names the
                // old one; saving its resetting scroll would erase the memory.
                // Only list view saves (grid's clamped scroll would too).
                if (!firstLoad && viewMode === 'list')
                  rememberScroll(paneId, deviceId, currentPath, event.currentTarget.scrollTop)
              }}
              {...listDrop.dropProps}
              className={cn(
                'overflow-auto flex-1',
                selectedFile && 'hidden md:block md:border-r',
                listDrop.dropMode && 'bg-primary/10 ring-2 ring-inset ring-primary'
              )}
              title={listDrop.dropMode ? (listDrop.dropMode === 'copy' ? 'Copy here' : 'Move here') : undefined}
            >
              {viewMode === 'list' && !error && !firstLoad && sortedAndFilteredEntries.length > 0 && (
                <ListHeaders sortBy={sortBy} sortOrder={sortOrder} onSort={handleSortHeader} />
              )}
              {error ? (
                <ListErrorState
                  code={errorCode}
                  message={error}
                  path={queryPath}
                  onRetry={refresh}
                  onNavigate={navigateTo}
                />
              ) : firstLoad ? (
                <FilesListSkeleton />
              ) : sortedAndFilteredEntries.length === 0 ? (
                <EmptyState
                  icon={searchQuery ? Search : Folder}
                  title={searchQuery ? 'No files match the filter' : 'Empty directory'}
                  description={
                    searchQuery
                      ? `Nothing in this folder has "${searchQuery}" in its name.`
                      : 'Create a new file or folder, or drop files here to upload'
                  }
                  action={searchQuery ? <Button onClick={() => setSearchQuery('')}>Clear filter</Button> : undefined}
                  className="h-full"
                />
              ) : (
                <div
                  className={cn(
                    'p-3',
                    viewMode === 'grid' && 'grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-4 xl:grid-cols-5 gap-2'
                  )}
                >
                  {sortedAndFilteredEntries.map((entry, index) => (
                    <FileEntryItem
                      key={entry.path}
                      entry={entry}
                      viewMode={viewMode}
                      isSelected={selectedFile?.path === entry.path}
                      isChecked={selectedPaths.has(entry.path)}
                      isFocused={index === focusedIndex}
                      showCheckbox={selectedPaths.size > 0}
                      isPinned={entry.type === 'directory' ? pinnedPaths.has(entry.path) : undefined}
                      onSelect={(picked) => {
                        // Keyboard actions (copy, delete, rename) act on the cursor
                        // row, so a click must move the cursor to what was clicked.
                        setFocusedIndex(index)
                        handleEntrySelect(picked)
                      }}
                      onNavigate={navigateTo}
                      onDownload={handleDownload}
                      onDelete={setDeleteDialog}
                      onRename={handleRenameEntry}
                      onCopyPath={copyPath}
                      onEdit={handleEdit}
                      onToggleCheck={(picked, shiftKey) => {
                        setFocusedIndex(index)
                        handleToggleCheck(picked, shiftKey)
                      }}
                      onOpenTerminal={openTerminal}
                      onTogglePin={entry.type === 'directory' ? handleTogglePinEntry : undefined}
                      onCopy={copyItems}
                      onCut={cutItems}
                      onPaste={pasteClipboard}
                      pasteDisabledReason={pasteDisabledReason}
                      hasClipboard={!!clipboard}
                      draggable
                    />
                  ))}
                </div>
              )}
            </div>
          )}

          {/* File preview/editor with resize handle */}
          {selectedFile && (
            <ResizablePreview defaultWidth={40} minWidth={30} maxWidth={70}>
              <FilePreview />
            </ResizablePreview>
          )}
        </div>

        {/* Temporary terminal from the folder context menu */}
        {terminal && (
          <Suspense fallback={null}>
            <TerminalDrawer
              key={terminal.sessionId}
              cwd={terminal.cwd}
              sessionId={terminal.sessionId}
              onClose={closeTerminal}
              device={device}
            />
          </Suspense>
        )}

        {/* Status bar */}
        <div className="border-t px-4 py-2 text-xs text-muted-foreground flex items-center gap-4 bg-muted/30">
          <span>{sortedAndFilteredEntries.length} items</span>
          {selectedPaths.size > 0 && <span className="text-primary">{selectedPaths.size} selected</span>}
          {clipboard && (
            <span className="flex items-center gap-1 min-w-0">
              <span className="truncate">
                {clipboard.mode === 'cut' ? 'Cut' : 'Copied'} {describeItems(clipboard.items)}
                {clipboard.deviceId !== deviceId && ' from another device'}
              </span>
              <Button
                variant="ghost"
                size="icon-xs"
                onClick={() => setClipboard(null)}
                aria-label="Clear clipboard"
                title="Clear clipboard"
              >
                <X />
              </Button>
            </span>
          )}
          <span className="flex-1" />
          <span className="truncate max-w-md hidden sm:block">{currentPath}</span>
        </div>
      </DropZone>

      {/* Dialogs */}
      <NewFolderDialog
        open={newFolderDialog}
        name={newName}
        onOpenChange={setNewFolderDialog}
        onNameChange={setNewName}
        onCreate={handleCreateFolder}
      />

      <NewFileDialog
        open={newFileDialog}
        name={newName}
        onOpenChange={setNewFileDialog}
        onNameChange={setNewName}
        onCreate={handleCreateFile}
      />

      <DeleteDialog entry={deleteDialog} onClose={() => setDeleteDialog(null)} onDelete={handleDelete} />

      <RenameDialog
        entry={renameDialog}
        name={newName}
        onClose={() => {
          setRenameDialog(null)
          setNewName('')
        }}
        onNameChange={setNewName}
        onRename={handleRename}
      />

      <ConflictDialog pending={conflictDialog} onClose={() => setConflictDialog(null)} onChoose={resolveConflict} />

      <BulkDeleteDialog
        count={selectedPaths.size}
        open={bulkDeleteDialog}
        onClose={() => setBulkDeleteDialog(false)}
        onDelete={handleBulkDelete}
      />

      <ShortcutsDialog open={shortcutsOpen} onOpenChange={setShortcutsOpen} />
    </div>
  )
}
