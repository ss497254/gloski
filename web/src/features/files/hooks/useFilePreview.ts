import { unwrap, type FileEntry } from '@/shared/api'
import type { DeviceClient } from '@/shared/lib/device'
import { useCallback, useEffect, useRef, useState } from 'react'
import { toast } from 'sonner'
import { getFileType } from '../lib/file-types'

/** Owns preview/editor state and ensures reads only apply to the latest file. */
export function useFilePreview(device: DeviceClient, navigateTo: (path: string) => void) {
  const [selectedFile, setSelectedFile] = useState<FileEntry | null>(null)
  const [fileContent, setFileContent] = useState<string | null>(null)
  const [fileError, setFileError] = useState<string | null>(null)
  const [fileLoading, setFileLoading] = useState(false)
  const [isEditing, setIsEditing] = useState(false)
  const [editedContent, setEditedContent] = useState('')
  const [saving, setSaving] = useState(false)
  const requestRef = useRef(0)
  const selectedPathRef = useRef<string | null>(null)
  const deviceIdRef = useRef(device.id)
  const hasUnsavedChanges = isEditing && fileContent !== null && !fileError && editedContent !== fileContent

  useEffect(() => {
    if (deviceIdRef.current === device.id) return
    deviceIdRef.current = device.id
    requestRef.current++
    selectedPathRef.current = null
    setSelectedFile(null)
    setFileContent(null)
    setFileError(null)
    setFileLoading(false)
    setIsEditing(false)
    setEditedContent('')
    setSaving(false)
  }, [device.id])

  const clearPreview = useCallback(() => {
    requestRef.current++
    selectedPathRef.current = null
    setSelectedFile(null)
    setFileContent(null)
    setFileError(null)
    setFileLoading(false)
    setIsEditing(false)
    setEditedContent('')
  }, [])

  const loadFileContent = useCallback(
    async (entry: FileEntry): Promise<boolean> => {
      const request = ++requestRef.current
      setFileLoading(true)
      setFileError(null)
      try {
        const result = unwrap(await device.getClient().files.read(entry.path))
        if (request !== requestRef.current || deviceIdRef.current !== device.id) return false
        setFileContent(result.content)
        setEditedContent(result.content)
        setFileError(null)
        return true
      } catch (err) {
        if (request === requestRef.current && deviceIdRef.current === device.id) {
          setFileContent(null)
          setEditedContent('')
          setIsEditing(false)
          setFileError(err instanceof Error ? err.message : 'Failed to load file')
        }
        return false
      } finally {
        if (request === requestRef.current && deviceIdRef.current === device.id) setFileLoading(false)
      }
    },
    [device]
  )

  const handleEntrySelect = useCallback(
    async (entry: FileEntry): Promise<boolean> => {
      if (entry.type === 'directory') {
        clearPreview()
        navigateTo(entry.path)
        return false
      }

      requestRef.current++
      selectedPathRef.current = entry.path
      setSelectedFile(entry)
      setFileContent(null)
      setFileError(null)
      setEditedContent('')
      setIsEditing(false)

      const fileType = getFileType(entry.name)
      if (fileType === 'code' || fileType === 'text') {
        return await loadFileContent(entry)
      } else {
        requestRef.current++
        setFileLoading(false)
        return true
      }
    },
    [clearPreview, loadFileContent, navigateTo]
  )

  const handleEdit = useCallback(
    async (entry: FileEntry) => {
      const loaded = await handleEntrySelect(entry)
      if (
        loaded &&
        entry.type === 'file' &&
        selectedPathRef.current === entry.path &&
        (getFileType(entry.name) === 'code' || getFileType(entry.name) === 'text')
      ) {
        setIsEditing(true)
      }
    },
    [handleEntrySelect]
  )

  const handleSave = useCallback(async () => {
    if (deviceIdRef.current !== device.id || !selectedFile || fileContent === null || fileError) return
    setSaving(true)
    try {
      unwrap(await device.getClient().files.write(selectedFile.path, editedContent))
      if (deviceIdRef.current !== device.id) return
      setFileContent(editedContent)
      setIsEditing(false)
      toast.success('File saved successfully')
    } catch (err) {
      if (deviceIdRef.current !== device.id) return
      toast.error(err instanceof Error ? err.message : 'Failed to save file')
    } finally {
      if (deviceIdRef.current === device.id) setSaving(false)
    }
  }, [device, editedContent, fileContent, fileError, selectedFile])

  const closePreview = useCallback(() => {
    if (hasUnsavedChanges && !window.confirm('You have unsaved changes. Are you sure you want to close?')) return
    clearPreview()
  }, [clearPreview, hasUnsavedChanges])

  const cancelEdit = useCallback(() => {
    setIsEditing(false)
    setEditedContent(fileContent ?? '')
  }, [fileContent])

  const startEdit = useCallback(() => {
    if (deviceIdRef.current !== device.id) return
    if (fileContent === null || fileError) return
    setIsEditing(true)
  }, [device.id, fileContent, fileError])

  const deviceIsCurrent = deviceIdRef.current === device.id

  return {
    selectedFile: deviceIsCurrent ? selectedFile : null,
    setSelectedFile,
    fileContent: deviceIsCurrent ? fileContent : null,
    setFileContent,
    fileError: deviceIsCurrent ? fileError : null,
    fileLoading: deviceIsCurrent && fileLoading,
    setFileLoading,
    isEditing: deviceIsCurrent && isEditing,
    setIsEditing,
    editedContent: deviceIsCurrent ? editedContent : '',
    setEditedContent,
    saving: deviceIsCurrent && saving,
    hasUnsavedChanges: deviceIsCurrent && hasUnsavedChanges,
    clearPreview,
    handleEntrySelect,
    handleEdit,
    handleSave,
    closePreview,
    cancelEdit,
    startEdit,
    loadFileContent,
  }
}
