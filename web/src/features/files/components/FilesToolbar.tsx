import { SearchInput } from '@/shared/components'
import { cn } from '@/shared/lib/utils'
import {
  Breadcrumb,
  BreadcrumbItem,
  BreadcrumbLink,
  BreadcrumbList,
  BreadcrumbPage,
  BreadcrumbSeparator,
} from '@/ui/breadcrumb'
import { Button } from '@/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/ui/dropdown-menu'
import {
  ArrowLeft,
  CheckSquare,
  ChevronDown,
  ClipboardPaste,
  Clock,
  Columns2,
  Columns3,
  Copy,
  Download,
  Eye,
  EyeOff,
  FilePlus,
  FileType,
  FolderPlus,
  HardDrive,
  Home,
  LayoutGrid,
  List,
  Loader2,
  Menu,
  Plus,
  RefreshCw,
  Scissors,
  SortAsc,
  SortDesc,
  Trash2,
  Upload,
  X,
} from 'lucide-react'
import { Fragment, type ReactNode } from 'react'
import { useFilesActions, useFilesDirectory, useFilesUi } from '../context'
import { useFolderDrop } from '../hooks/useFileDrag'
import { getPathParts, pathUpTo } from '../lib/file-utils'
import type { SortBy, SortOrder, ViewMode } from '../lib/types'
import { useFilesStore } from '../stores/files'
import { TransfersButton } from './TransfersPanel'

// Kept as re-exports: other features import these types through components/index.
export type { SortBy, SortOrder, ViewMode }

/** A breadcrumb that accepts dragged items: drop moves, Ctrl/Alt+drop copies. */
function FolderDropTarget({ folder, children }: { folder: string; children: ReactNode }) {
  const { dropMode, dropProps } = useFolderDrop(folder)
  return (
    <span
      {...dropProps}
      className={cn('rounded-md', dropMode && 'bg-primary/15 ring-2 ring-primary')}
      title={dropMode ? (dropMode === 'copy' ? 'Copy here' : 'Move here') : undefined}
    >
      {children}
    </span>
  )
}

export function FilesToolbar() {
  const { currentPath, loading, sortedAndFilteredEntries, paneId, viewMode, sortBy, sortOrder, showHidden } =
    useFilesDirectory()
  const { searchQuery, uploading, pasting, selectedPaths } = useFilesUi()
  const {
    fileInputRef,
    navigateTo,
    goUp,
    refresh,
    setSearchQuery,
    setNewFolderDialog,
    setNewFileDialog,
    handleUpload,
    handleSelectAll,
    setBulkDeleteDialog,
    handleDownloadSelected,
    copyItems,
    cutItems,
    pasteClipboard,
    pasteDisabledReason,
    setViewMode,
    setSortBy,
    toggleSortOrder,
    setShowHidden,
    clearSelection,
  } = useFilesActions()

  const toggleSidebar = useFilesStore((s) => s.toggleSidebar)
  const clipboard = useFilesStore((s) => s.clipboard)
  const dragItems = useFilesStore((s) => s.dragItems)
  const splitOpen = useFilesStore((s) => s.splitOpen)
  const setSplitOpen = useFilesStore((s) => s.setSplitOpen)

  const pathParts = getPathParts(currentPath)
  const selectedCount = selectedPaths.size
  const totalCount = sortedAndFilteredEntries.length
  const hasSelection = selectedCount > 0
  const pasteReason = clipboard ? pasteDisabledReason() : null
  const pasteButton = clipboard && (
    <Button
      variant="outline"
      size="sm"
      onClick={() => pasteClipboard()}
      disabled={!!pasteReason || pasting}
      title={pasteReason ?? `Paste ${clipboard.items.length} item${clipboard.items.length === 1 ? '' : 's'} here`}
      aria-label="Paste"
      className="gap-1.5 shrink-0"
    >
      {pasting ? <Loader2 className="h-4 w-4 animate-spin" /> : <ClipboardPaste className="h-4 w-4" />}
      <span className="hidden sm:inline">Paste</span>
    </Button>
  )

  return (
    <div className="sticky top-0 z-10 bg-background border-b">
      {/* Bulk Action Bar - shown when items are selected; a drag shows the
          breadcrumb instead so items can be dropped on a parent folder. */}
      {hasSelection && !dragItems ? (
        <div className="flex flex-wrap items-center gap-2 px-3 sm:px-4 py-2.5 bg-accent/50">
          <Button variant="ghost" size="sm" onClick={clearSelection} className="gap-1.5">
            <X className="h-4 w-4" />
            Clear
          </Button>

          <span className="text-sm font-medium">{selectedCount} selected</span>

          <div className="flex-1" />

          <Button
            variant="outline"
            size="sm"
            onClick={selectedCount === totalCount ? clearSelection : handleSelectAll}
            className="gap-1.5"
          >
            <CheckSquare className="h-4 w-4" />
            <span className="hidden sm:inline">{selectedCount === totalCount ? 'Deselect All' : 'Select All'}</span>
            <span className="sm:hidden">{selectedCount === totalCount ? 'None' : 'All'}</span>
          </Button>

          <Button
            variant="outline"
            size="sm"
            onClick={() => copyItems(Array.from(selectedPaths))}
            className="gap-1.5"
            aria-label="Copy selected"
          >
            <Copy className="h-4 w-4" />
            <span className="hidden sm:inline">Copy</span>
          </Button>

          <Button
            variant="outline"
            size="sm"
            onClick={() => cutItems(Array.from(selectedPaths))}
            className="gap-1.5"
            aria-label="Cut selected"
          >
            <Scissors className="h-4 w-4" />
            <span className="hidden sm:inline">Cut</span>
          </Button>

          {pasteButton}

          <Button variant="outline" size="sm" onClick={handleDownloadSelected} className="gap-1.5">
            <Download className="h-4 w-4" />
            <span className="hidden sm:inline">Download</span>
          </Button>

          <Button variant="destructive" size="sm" onClick={() => setBulkDeleteDialog(true)} className="gap-1.5">
            <Trash2 className="h-4 w-4" />
            <span className="hidden sm:inline">Delete</span>
          </Button>
        </div>
      ) : (
        <>
          {/* Navigation Bar */}
          <div className="flex items-center gap-1.5 sm:gap-2 px-3 sm:px-4 py-2.5 sm:py-3">
            {/* Sidebar toggle (the sidebar is page-level and follows the active pane) */}
            {paneId === 'main' && (
              <Button
                variant="ghost"
                size="icon"
                onClick={toggleSidebar}
                className="shrink-0"
                aria-label="Toggle file navigation"
              >
                <Menu className="h-4 w-4" />
              </Button>
            )}

            {/* Back button */}
            <Button
              variant="ghost"
              size="icon"
              onClick={goUp}
              disabled={currentPath === '/'}
              className="shrink-0"
              aria-label="Go to parent folder"
            >
              <ArrowLeft className="h-4 w-4" />
            </Button>

            {/* Breadcrumb */}
            <Breadcrumb className="min-w-0 flex-1 overflow-x-auto scrollbar-none">
              <BreadcrumbList className="flex-nowrap">
                <BreadcrumbItem>
                  <FolderDropTarget folder="/">
                    <BreadcrumbLink asChild>
                      <Button variant="ghost" size="sm" className="shrink-0" onClick={() => navigateTo('/')}>
                        <Home className="h-4 w-4" />
                        <span className="sr-only">Root</span>
                      </Button>
                    </BreadcrumbLink>
                  </FolderDropTarget>
                </BreadcrumbItem>
                {pathParts.map((part, index) => (
                  <Fragment key={index}>
                    <BreadcrumbSeparator />
                    <BreadcrumbItem className="shrink-0">
                      {index === pathParts.length - 1 ? (
                        <BreadcrumbPage className="max-w-40 truncate">{part}</BreadcrumbPage>
                      ) : (
                        <FolderDropTarget folder={pathUpTo(currentPath, index)}>
                          <BreadcrumbLink asChild>
                            <Button
                              variant="ghost"
                              size="sm"
                              onClick={() => navigateTo(pathUpTo(currentPath, index))}
                              className="max-w-40 truncate"
                            >
                              {part}
                            </Button>
                          </BreadcrumbLink>
                        </FolderDropTarget>
                      )}
                    </BreadcrumbItem>
                  </Fragment>
                ))}
              </BreadcrumbList>
            </Breadcrumb>

            {/* Actions */}
            <div className="flex items-center gap-1 shrink-0">
              {pasteButton}
              {paneId === 'main' && <TransfersButton />}
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <Button variant="ghost" size="icon" className="sm:hidden" aria-label="Create new file or folder">
                    <Plus className="h-4 w-4" />
                  </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end">
                  <DropdownMenuItem onClick={() => setNewFolderDialog(true)}>
                    <FolderPlus className="h-4 w-4 mr-2" />
                    New Folder
                  </DropdownMenuItem>
                  <DropdownMenuItem onClick={() => setNewFileDialog(true)}>
                    <FilePlus className="h-4 w-4 mr-2" />
                    New File
                  </DropdownMenuItem>
                </DropdownMenuContent>
              </DropdownMenu>
              <Button
                variant="ghost"
                size="icon"
                onClick={() => setNewFolderDialog(true)}
                title="New Folder"
                aria-label="New folder"
                className="hidden sm:flex"
              >
                <FolderPlus className="h-4 w-4" />
              </Button>
              <Button
                variant="ghost"
                size="icon"
                onClick={() => setNewFileDialog(true)}
                title="New File"
                aria-label="New file"
                className="hidden sm:flex"
              >
                <FilePlus className="h-4 w-4" />
              </Button>
              <Button
                variant="ghost"
                size="icon"
                onClick={() => fileInputRef.current?.click()}
                title="Upload Files"
                aria-label="Upload files"
                disabled={uploading}
              >
                {uploading ? <Loader2 className="h-4 w-4 animate-spin" /> : <Upload className="h-4 w-4" />}
              </Button>
              <input ref={fileInputRef} type="file" multiple className="hidden" onChange={handleUpload} />
              <div className="w-px h-6 bg-border mx-1 hidden sm:block" />
              <Button
                variant="ghost"
                size="icon"
                onClick={() => setViewMode(viewMode === 'list' ? 'grid' : viewMode === 'grid' ? 'columns' : 'list')}
                title={viewMode === 'list' ? 'Grid view' : viewMode === 'grid' ? 'Columns view' : 'List view'}
                aria-label={
                  viewMode === 'list'
                    ? 'Switch to grid view'
                    : viewMode === 'grid'
                      ? 'Switch to columns view'
                      : 'Switch to list view'
                }
              >
                {viewMode === 'list' ? (
                  <LayoutGrid className="h-4 w-4" />
                ) : viewMode === 'grid' ? (
                  <Columns3 className="h-4 w-4" />
                ) : (
                  <List className="h-4 w-4" />
                )}
              </Button>
              <Button
                variant="ghost"
                size="icon"
                onClick={() => setShowHidden(!showHidden)}
                title={showHidden ? 'Hide hidden files' : 'Show hidden files'}
                aria-label={showHidden ? 'Hide hidden files' : 'Show hidden files'}
                aria-pressed={showHidden}
              >
                {showHidden ? <Eye className="h-4 w-4" /> : <EyeOff className="h-4 w-4" />}
              </Button>
              <Button
                variant={splitOpen ? 'secondary' : 'ghost'}
                size="icon"
                onClick={() => setSplitOpen(!splitOpen)}
                title={paneId === 'split' || splitOpen ? 'Close split view' : 'Split view: a second explorer pane'}
                aria-label={paneId === 'split' || splitOpen ? 'Close split view' : 'Open split view'}
                aria-pressed={splitOpen}
                className="hidden md:flex"
              >
                <Columns2 className="h-4 w-4" />
              </Button>
              <Button variant="ghost" size="icon" onClick={refresh} title="Refresh" aria-label="Refresh files">
                <RefreshCw className={cn('h-4 w-4', loading && 'animate-spin')} />
              </Button>
            </div>
          </div>

          {/* Search and Sort bar (columns are always name-sorted and unfiltered) */}
          {viewMode !== 'columns' && (
            <div className="flex items-center gap-2 sm:gap-3 px-3 sm:px-4 pb-3">
              <SearchInput
                value={searchQuery}
                onChange={setSearchQuery}
                placeholder="Filter files..."
                className="min-w-0 flex-1"
              />

              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <Button variant="outline" size="sm" className="gap-2">
                    {sortOrder === 'asc' ? <SortAsc className="h-4 w-4" /> : <SortDesc className="h-4 w-4" />}
                    <span className="hidden sm:inline">Sort by</span> {sortBy}
                    <ChevronDown className="h-3 w-3" />
                  </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end">
                  <DropdownMenuItem onClick={() => setSortBy('name')}>
                    <FileType className="h-4 w-4 mr-2" />
                    Name
                    {sortBy === 'name' && <span className="ml-auto">✓</span>}
                  </DropdownMenuItem>
                  <DropdownMenuItem onClick={() => setSortBy('size')}>
                    <HardDrive className="h-4 w-4 mr-2" />
                    Size
                    {sortBy === 'size' && <span className="ml-auto">✓</span>}
                  </DropdownMenuItem>
                  <DropdownMenuItem onClick={() => setSortBy('modified')}>
                    <Clock className="h-4 w-4 mr-2" />
                    Modified
                    {sortBy === 'modified' && <span className="ml-auto">✓</span>}
                  </DropdownMenuItem>
                  <DropdownMenuSeparator />
                  <DropdownMenuItem onClick={toggleSortOrder}>
                    {sortOrder === 'asc' ? (
                      <>
                        <SortDesc className="h-4 w-4 mr-2" />
                        Descending
                      </>
                    ) : (
                      <>
                        <SortAsc className="h-4 w-4 mr-2" />
                        Ascending
                      </>
                    )}
                  </DropdownMenuItem>
                </DropdownMenuContent>
              </DropdownMenu>
            </div>
          )}
        </>
      )}
    </div>
  )
}
