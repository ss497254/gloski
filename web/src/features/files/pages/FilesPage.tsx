import { EmptyState, FilesListSkeleton } from '@/shared/components'
import { useIsDesktop } from '@/shared/hooks/use-is-desktop'
import { cn } from '@/shared/lib/utils'
import { Button } from '@/ui/button'
import { AlertCircle, Folder, Search, X } from 'lucide-react'
import { useEffect, useMemo, useRef } from 'react'
import {
  BulkDeleteDialog,
  ConflictDialog,
  DeleteDialog,
  DropZone,
  FileEntryItem,
  FilePreview,
  FilesSidebar,
  FilesToolbar,
  NewFileDialog,
  NewFolderDialog,
  RenameDialog,
  ResizablePreview,
  SplitPane,
  TerminalDrawer,
  TransfersPanel,
} from '../components'
import { FilesProvider, useFilesActions, useFilesDirectory, useFilesUi, useSelectedFile } from '../context'
import { useFolderDrop } from '../hooks/useFileDrag'
import { useFileOpsSync, useRefreshOnFileOp } from '../hooks/useFileOps'
import { useFilesKeyboard } from '../hooks/useFilesKeyboard'
import { describeItems } from '../lib/clipboard'
import { describeListError } from '../lib/errors'
import { getParentPath } from '../lib/file-utils'
import { useFilesStore } from '../stores/files'

/**
 * Inner component that consumes the split files contexts.
 * Handles the layout and rendering of the files feature.
 */
function FilesPageContent() {
  const { deviceId, currentPath, queryPath, firstLoad, error, errorCode, pinnedFolders, sortedAndFilteredEntries } =
    useFilesDirectory()
  const selectedFile = useSelectedFile()
  const {
    searchQuery,
    focusedIndex,
    uploading,
    newFolderDialog,
    newFileDialog,
    deleteDialog,
    renameDialog,
    bulkDeleteDialog,
    newName,
    terminal,
    conflictDialog,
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
    handleSidebarUnpin,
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
  } = useFilesActions()

  const selectedPaths = useFilesStore((s) => s.selectedPaths)
  const viewMode = useFilesStore((s) => s.viewMode)
  const sidebarOpen = useFilesStore((s) => s.sidebarOpen)
  const setSidebarOpen = useFilesStore((s) => s.setSidebarOpen)
  const isSelected = useFilesStore((s) => s.isSelected)
  const clipboard = useFilesStore((s) => s.clipboard)
  const setClipboard = useFilesStore((s) => s.setClipboard)
  const canDrag = useIsDesktop()
  const splitOpen = useFilesStore((s) => s.splitOpen)
  const listingsChanged = useFilesStore((s) => s.listingsChanged)
  const showSplit = splitOpen && canDrag
  const pinnedPaths = useMemo(() => new Set(pinnedFolders.map((f) => f.path)), [pinnedFolders])

  // On a phone the sidebar is a full-height drawer; never open it over the file list on arrival.
  useEffect(() => {
    if (window.matchMedia('(max-width: 767px)').matches) setSidebarOpen(false)
  }, [setSidebarOpen])

  // Keyboard navigation
  useFilesKeyboard()

  // Cross-device operations: keep the transfers list current, and reload when
  // one that changed this folder finishes or the split view copied something.
  useFileOpsSync()
  useRefreshOnFileOp(deviceId, queryPath, refresh)
  const seenChange = useRef(listingsChanged)
  useEffect(() => {
    if (seenChange.current === listingsChanged) return
    seenChange.current = listingsChanged
    refresh()
  }, [listingsChanged, refresh])
  // The list's empty area takes drops from the split view's second list.
  const listDrop = useFolderDrop(currentPath, true)

  return (
    <div className="h-full flex">
      {/* Sidebar */}
      <FilesSidebar
        currentPath={currentPath}
        pinnedFolders={pinnedFolders}
        onNavigate={navigateTo}
        onUnpin={handleSidebarUnpin}
        open={sidebarOpen}
        onClose={() => setSidebarOpen(false)}
      />

      {/* Main Content */}
      <DropZone onDrop={handleDropUpload} disabled={uploading} className="flex-1 flex flex-col overflow-hidden">
        {/* Toolbar */}
        <FilesToolbar />

        {/* Content */}
        <div className="flex-1 flex overflow-hidden">
          {/* File list */}
          <div
            {...listDrop.dropProps}
            className={cn(
              'overflow-auto flex-1',
              selectedFile && 'hidden md:block md:border-r',
              listDrop.dropMode && 'bg-primary/10 ring-2 ring-inset ring-primary'
            )}
            title={listDrop.dropMode ? (listDrop.dropMode === 'copy' ? 'Copy here' : 'Move here') : undefined}
          >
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
                    isChecked={isSelected(entry.path)}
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
                    draggable={canDrag}
                  />
                ))}
              </div>
            )}
          </div>

          {/* Desktop split view: a second list with its own device */}
          {showSplit && <SplitPane initialDeviceId={deviceId} />}

          {/* File preview/editor with resize handle */}
          {selectedFile && (
            <ResizablePreview defaultWidth={40} minWidth={30} maxWidth={70}>
              <FilePreview />
            </ResizablePreview>
          )}
        </div>

        {/* Temporary terminal from the folder context menu */}
        {terminal && (
          <TerminalDrawer
            key={terminal.sessionId}
            cwd={terminal.cwd}
            sessionId={terminal.sessionId}
            onClose={closeTerminal}
          />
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

      <TransfersPanel />

      <ConflictDialog pending={conflictDialog} onClose={() => setConflictDialog(null)} onChoose={resolveConflict} />

      <BulkDeleteDialog
        count={selectedPaths.size}
        open={bulkDeleteDialog}
        onClose={() => setBulkDeleteDialog(false)}
        onDelete={handleBulkDelete}
      />
    </div>
  )
}

interface ListErrorStateProps {
  code?: string
  message: string
  path: string
  onRetry: () => void
  onNavigate: (path: string) => void
}

/** A folder that failed to load: plain words for the code, and ways out. */
function ListErrorState({ code, message, path, onRetry, onNavigate }: ListErrorStateProps) {
  const text = describeListError(code, message)
  const parent = getParentPath(path)
  return (
    <EmptyState
      icon={AlertCircle}
      title={text.title}
      description={text.description}
      action={
        <div className="flex flex-wrap justify-center gap-2">
          <Button onClick={onRetry}>Try again</Button>
          {text.showParent && parent !== path && (
            <Button variant="outline" onClick={() => onNavigate(parent)}>
              Go to parent
            </Button>
          )}
          {path !== '~' && (
            <Button variant="outline" onClick={() => onNavigate('~')}>
              Home
            </Button>
          )}
        </div>
      }
      className="h-full"
    />
  )
}

/**
 * FilesPage wraps the content with FilesProvider.
 * This ensures all state management is handled by context.
 */
export function FilesPage() {
  return (
    <FilesProvider>
      <FilesPageContent />
    </FilesProvider>
  )
}
