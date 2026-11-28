import { useDevice } from '@/shared/context'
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
import { useEffect, useState } from 'react'
import { useFilesPreview } from '../context'
import { formatFileSize, getFileType, isTextFile, shouldWarnLargeFile } from '../lib/file-types'
import { formatDate, formatSize } from '../lib/file-utils'
import { AudioPreview, BinaryPreview, ImagePreview, PdfPreview, TextPreview, VideoPreview } from './previews'

export function FilePreview() {
  const { device } = useDevice()
  const {
    selectedFile,
    fileContent,
    fileError,
    editedContent,
    fileLoading,
    isEditing,
    saving,
    hasUnsavedChanges,
    setEditedContent,
    handleSave,
    closePreview,
    cancelEdit,
    startEdit,
    loadFileContent,
  } = useFilesPreview()

  const [dismissedWarning, setDismissedWarning] = useState(false)
  const [isFullScreen, setIsFullScreen] = useState(false)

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

  // Ctrl/Cmd + S to save while editing
  useEffect(() => {
    if (!isEditing) return
    const onKeyDown = (e: KeyboardEvent) => {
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
    fileContent === null &&
    !fileError &&
    isTextFile(selectedFile.name)
  const canEdit = isTextFile(selectedFile.name) && fileContent !== null && !fileError

  const handleClose = () => {
    closePreview()
  }

  const handleDownload = () => {
    window.open(downloadUrl, '_blank')
  }

  const toggleFullScreen = () => {
    setIsFullScreen(!isFullScreen)
  }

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
          <Button variant="outline" size="sm" onClick={() => void loadFileContent(selectedFile)}>
            Retry
          </Button>
        </div>
      )
    }

    // Large file warning for text files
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
                loadFileContent(selectedFile)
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
            readOnly={!isEditing}
            filename={selectedFile.name}
          />
        )

      case 'binary':
      default:
        return (
          <BinaryPreview
            key={selectedFile.path}
            filename={selectedFile.name}
            size={selectedFile.size}
            onDownload={handleDownload}
          />
        )
    }
  }

  const previewContent = (
    <div className={cn('flex flex-col bg-muted/20 h-full', isFullScreen && 'fixed inset-0 z-50 bg-background')}>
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
          </div>
          <p className="text-xs text-muted-foreground truncate">
            {formatSize(selectedFile.size)} &bull; {formatDate(selectedFile.modified)}
            {isEditing && <span className="hidden sm:inline"> · Ctrl/Cmd+S to save</span>}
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

      {/* Preview Content */}
      <div className="flex-1 overflow-hidden">{renderPreviewContent()}</div>
    </div>
  )

  return previewContent
}
