import { cn } from '@/shared/lib/utils'
import { Badge } from '@/ui/badge'
import { Button } from '@/ui/button'
import {
  AlertCircle,
  AlertTriangle,
  Download,
  FileText,
  Loader2,
  Maximize2,
  Minimize2,
  Pencil,
  Save,
  X,
} from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { useFilesDirectory, useFilesPreview } from '../context'
import { formatFileSize, getFileType, shouldWarnLargeFile } from '../lib/file-types'
import { formatDate, formatSize } from '../lib/file-utils'
import { AudioPreview, BinaryPreview, ImagePreview, PdfPreview, TextPreview, VideoPreview } from './previews'

export function FilePreview() {
  const { device } = useFilesDirectory()
  const {
    selectedFile,
    fileContent,
    fileError,
    editedContent,
    fileLoading,
    isEditing,
    saving,
    hasUnsavedChanges,
    forceText,
    tabs,
    activePath,
    setEditedContent,
    handleSave,
    closePreview,
    closeTab,
    selectTab,
    openAsText,
    cancelEdit,
    startEdit,
    loadFileContent,
  } = useFilesPreview()

  const [dismissedWarning, setDismissedWarning] = useState(false)
  const [isFullScreen, setIsFullScreen] = useState(false)
  const previewRef = useRef<HTMLDivElement>(null)

  // A warning accepted for one file should not silence it for the next one.
  useEffect(() => {
    setDismissedWarning(false)
  }, [activePath])

  // Handle escape key to exit full screen
  useEffect(() => {
    const handleEscape = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && isFullScreen) {
        setIsFullScreen(false)
      }
    }

    if (isFullScreen) {
      document.addEventListener('keydown', handleEscape)
      return () => document.removeEventListener('keydown', handleEscape)
    }
  }, [isFullScreen])

  // Ctrl/Cmd + S to save while editing, only for keystrokes inside this
  // preview: with both panes open, the other pane's editor must not save too.
  useEffect(() => {
    if (!isEditing) return
    const onKeyDown = (e: KeyboardEvent) => {
      if (!previewRef.current?.contains(e.target as Node)) return
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 's') {
        e.preventDefault()
        if (!saving && fileContent !== null && !fileError) void handleSave()
      }
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [isEditing, saving, fileContent, fileError, handleSave])

  // Don't render if no file is selected
  if (!selectedFile) return null

  const downloadUrl = device.getClient().files.getDownloadUrl(selectedFile.path)
  const fileType = getFileType(selectedFile.name)
  const showLargeFileWarning =
    shouldWarnLargeFile(selectedFile.size) &&
    !dismissedWarning &&
    !fileLoading &&
    !fileError &&
    fileType !== 'image' &&
    fileType !== 'video' &&
    fileType !== 'audio' &&
    fileType !== 'pdf'
  const canEdit = fileContent !== null && !fileError

  const handleClose = () => {
    closePreview()
  }

  const handleDownload = () => {
    window.open(downloadUrl, '_blank')
  }

  const toggleFullScreen = () => {
    setIsFullScreen(!isFullScreen)
  }

  const tabIsDirty = (path: string) => {
    const tab = tabs.find((candidate) => candidate.path === path)
    return !!tab && tab.isEditing && tab.content !== null && !tab.error && tab.editedContent !== tab.content
  }

  const renderTabBar = () => (
    <div className="flex items-stretch overflow-x-auto border-b bg-muted/40 text-xs">
      {tabs.map((tab) => (
        <div
          key={tab.path}
          className={cn(
            'group flex min-w-0 shrink-0 items-center gap-1 border-r px-2 py-1.5',
            tab.path === activePath ? 'bg-background font-medium' : 'text-muted-foreground hover:bg-background/60'
          )}
        >
          <button
            type="button"
            className="flex min-w-0 items-center gap-1.5"
            onClick={() => selectTab(tab.path)}
            title={tab.path}
          >
            {tabIsDirty(tab.path) && <span className="h-1.5 w-1.5 shrink-0 rounded-full bg-warning" />}
            <span className="max-w-40 truncate">{tab.name}</span>
          </button>
          <button
            type="button"
            className="rounded p-0.5 opacity-60 hover:bg-muted hover:opacity-100"
            onClick={(e) => {
              e.stopPropagation()
              closeTab(tab.path)
            }}
            aria-label={`Close ${tab.name}`}
          >
            <X className="h-3 w-3" />
          </button>
        </div>
      ))}
    </div>
  )

  const renderPreviewContent = () => {
    // Loading state
    if (fileLoading) {
      return (
        <div className="h-full flex items-center justify-center">
          <Loader2 className="h-8 w-8 animate-spin text-muted-foreground" />
        </div>
      )
    }

    // Error state
    if (fileError) {
      return (
        <div className="h-full flex flex-col items-center justify-center gap-4 p-8 text-center">
          <AlertCircle className="h-10 w-10 text-destructive" />
          <div className="space-y-1 max-w-md">
            <h3 className="font-medium">Could not load file</h3>
            <p className="text-sm text-muted-foreground break-words">{fileError}</p>
          </div>
          <div className="flex flex-wrap justify-center gap-2">
            <Button variant="outline" size="sm" onClick={() => void loadFileContent(selectedFile)}>
              Retry
            </Button>
            <Button variant="outline" size="sm" onClick={() => openAsText(selectedFile)}>
              Open as text
            </Button>
          </div>
        </div>
      )
    }

    // Large file warning
    if (showLargeFileWarning) {
      return (
        <div className="h-full flex flex-col items-center justify-center gap-4 p-8 text-center">
          <AlertTriangle className="h-12 w-12 text-warning" />
          <div className="space-y-1">
            <h3 className="font-medium">Large File Warning</h3>
            <p className="text-sm text-muted-foreground">
              This file is {formatFileSize(selectedFile.size)}. Opening large files may slow down your browser.
            </p>
          </div>
          <div className="flex gap-2">
            <Button variant="outline" onClick={handleDownload}>
              <Download className="h-4 w-4 mr-2" />
              Download Instead
            </Button>
            <Button
              onClick={() => {
                setDismissedWarning(true)
                void loadFileContent(selectedFile, forceText)
              }}
            >
              Open Anyway
            </Button>
          </div>
        </div>
      )
    }

    // Route to appropriate preview based on file type
    switch (fileType) {
      case 'image':
        return <ImagePreview key={selectedFile.path} src={downloadUrl} alt={selectedFile.name} />

      case 'video':
        return <VideoPreview key={selectedFile.path} src={downloadUrl} filename={selectedFile.name} />

      case 'audio':
        return <AudioPreview key={selectedFile.path} src={downloadUrl} filename={selectedFile.name} />

      case 'pdf':
        return <PdfPreview key={selectedFile.path} src={downloadUrl} filename={selectedFile.name} />

      case 'code':
      case 'text':
        if (fileContent === null) {
          return (
            <div className="h-full flex items-center justify-center">
              <Loader2 className="h-8 w-8 animate-spin text-muted-foreground" />
            </div>
          )
        }
        return (
          <TextPreview
            key={selectedFile.path}
            content={isEditing ? editedContent : fileContent}
            onChange={setEditedContent}
            onSave={() => void handleSave()}
            readOnly={!isEditing}
            filename={selectedFile.name}
          />
        )

      case 'binary':
      default:
        // A binary-looking file may still have been opened as text.
        if (fileContent !== null) {
          return (
            <TextPreview
              key={selectedFile.path}
              content={isEditing ? editedContent : fileContent}
              onChange={setEditedContent}
              readOnly={!isEditing}
              filename={selectedFile.name}
            />
          )
        }
        return (
          <BinaryPreview
            key={selectedFile.path}
            filename={selectedFile.name}
            size={selectedFile.size}
            onDownload={handleDownload}
            onOpenAsText={() => openAsText(selectedFile)}
          />
        )
    }
  }

  const previewContent = (
    <div
      ref={previewRef}
      data-files-fullscreen={isFullScreen ? '' : undefined}
      className={cn('flex flex-col bg-muted/20 h-full', isFullScreen && 'fixed inset-0 z-50 bg-background')}
    >
      {/* Open file tabs */}
      {renderTabBar()}

      {/* Header */}
      <div className="p-3 border-b flex flex-wrap items-center gap-2 sm:gap-3 bg-background">
        <FileText className="h-5 w-5 shrink-0 text-muted-foreground" />
        <div className="flex-1 min-w-0">
          <div className="flex items-center gap-2 min-w-0">
            <p className="font-medium truncate">{selectedFile.name}</p>
            {isEditing && (
              <Badge variant={hasUnsavedChanges ? 'warning' : 'secondary'} className="text-[10px] shrink-0">
                {hasUnsavedChanges ? 'Unsaved' : 'Editing'}
              </Badge>
            )}
            {forceText && (
              <Badge variant="outline" className="text-[10px] shrink-0">
                Text mode
              </Badge>
            )}
          </div>
          <p className="text-xs text-muted-foreground truncate">
            {formatSize(selectedFile.size)} &bull; {formatDate(selectedFile.modified)}
            {isEditing && <span className="hidden sm:inline"> · Ctrl/Cmd+S to save · Ctrl/Cmd+F to find</span>}
          </p>
        </div>

        {/* Actions */}
        <div className="flex items-center gap-1 shrink-0">
          {canEdit && !isEditing && (
            <Button variant="outline" size="sm" onClick={startEdit}>
              <Pencil className="h-4 w-4 mr-1.5" />
              Edit
            </Button>
          )}

          {isEditing && (
            <>
              <Button variant="ghost" size="sm" onClick={cancelEdit}>
                Cancel
              </Button>
              <Button size="sm" onClick={handleSave} disabled={saving}>
                {saving ? <Loader2 className="h-4 w-4 mr-1.5 animate-spin" /> : <Save className="h-4 w-4 mr-1.5" />}
                Save
              </Button>
            </>
          )}

          {!isEditing && fileType !== 'binary' && (
            <Button variant="ghost" size="icon" onClick={handleDownload} title="Download" aria-label="Download file">
              <Download className="h-4 w-4" />
            </Button>
          )}

          {/* Full Screen Toggle */}
          <Button
            variant="ghost"
            size="icon"
            onClick={toggleFullScreen}
            title={isFullScreen ? 'Exit full screen' : 'Full screen'}
            aria-label={isFullScreen ? 'Exit full screen' : 'Enter full screen'}
            className="hidden md:inline-flex"
          >
            {isFullScreen ? <Minimize2 className="h-4 w-4" /> : <Maximize2 className="h-4 w-4" />}
          </Button>

          <Button variant="ghost" size="icon" onClick={handleClose} aria-label="Close preview">
            <X className="h-4 w-4" />
          </Button>
        </div>
      </div>

      {forceText && fileContent !== null && (
        <div className="flex items-center gap-2 border-b bg-warning/10 px-3 py-1.5 text-xs text-muted-foreground">
          <AlertTriangle className="h-3.5 w-3.5 shrink-0 text-warning" />
          Opened as text because the file type is unknown. Saving may alter binary data.
        </div>
      )}

      {/* Preview Content */}
      <div className="flex-1 overflow-hidden">{renderPreviewContent()}</div>
    </div>
  )

  return previewContent
}
