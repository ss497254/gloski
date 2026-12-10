import { unwrap, type FileEntry } from '@/shared/api'
import type { DeviceClient } from '@/shared/lib/device-client'
import { useCallback, useEffect, useRef, useState } from 'react'
import { toast } from 'sonner'
import { getFileType, shouldWarnLargeFile } from '../lib/file-types'

/** One open file in the editor. Tabs keep their own content so switching is instant. */
export interface FileTab {
  path: string
  name: string
  size: number
  modified: string
  content: string | null
  editedContent: string
  error: string | null
  loading: boolean
  isEditing: boolean
  forceText: boolean
}

function toTab(entry: FileEntry): FileTab {
  return {
    path: entry.path,
    name: entry.name,
    size: entry.size,
    modified: entry.modified,
    content: null,
    editedContent: '',
    error: null,
    loading: false,
    isEditing: false,
    forceText: false,
  }
}

function tabIsDirty(tab: FileTab): boolean {
  return tab.isEditing && tab.content !== null && !tab.error && tab.editedContent !== tab.content
}

/** True for a path itself or anything inside it, so folder operations cover child tabs. */
function isSameOrUnder(path: string, base: string): boolean {
  const root = base.replace(/\/+$/, '')
  return path === root || path.startsWith(`${root || '/'}/`)
}

/** Owns the editor tabs, their content and saves. Reads only apply to the latest request per path. */
export function useFilePreview(device: DeviceClient, navigateTo: (path: string) => void) {
  const [tabs, setTabs] = useState<FileTab[]>([])
  const [activePath, setActivePath] = useState<string | null>(null)
  const [saving, setSaving] = useState(false)
  const loadIds = useRef<Map<string, number>>(new Map())
  const nextLoadId = useRef(0)
  const deviceIdRef = useRef(device.id)

  useEffect(() => {
    if (deviceIdRef.current === device.id) return
    deviceIdRef.current = device.id
    loadIds.current.clear()
    setTabs([])
    setActivePath(null)
    setSaving(false)
  }, [device.id])

  const updateTab = useCallback((path: string, patch: Partial<FileTab>) => {
    setTabs((prev) => prev.map((tab) => (tab.path === path ? { ...tab, ...patch } : tab)))
  }, [])

  const loadFileContent = useCallback(
    async (entry: FileEntry, forceText = false): Promise<boolean> => {
      const loadId = ++nextLoadId.current
      loadIds.current.set(entry.path, loadId)
      setTabs((prev) => {
        const existing = prev.find((tab) => tab.path === entry.path)
        if (!existing) return [...prev, { ...toTab(entry), loading: true, forceText }]
        return prev.map((tab) =>
          tab.path === entry.path ? { ...tab, loading: true, error: null, forceText: forceText || tab.forceText } : tab
        )
      })
      try {
        const result = unwrap(await device.getClient().files.read(entry.path, undefined, forceText))
        if (loadIds.current.get(entry.path) !== loadId || deviceIdRef.current !== device.id) return false
        updateTab(entry.path, {
          content: result.content,
          editedContent: result.content,
          error: null,
          loading: false,
        })
        return true
      } catch (err) {
        if (loadIds.current.get(entry.path) === loadId && deviceIdRef.current === device.id) {
          updateTab(entry.path, {
            content: null,
            editedContent: '',
            isEditing: false,
            loading: false,
            error: err instanceof Error ? err.message : 'Failed to load file',
          })
        }
        return false
      }
    },
    [device, updateTab]
  )

  const openFile = useCallback(
    async (entry: FileEntry, options: { edit?: boolean; forceText?: boolean } = {}) => {
      if (entry.type === 'directory') {
        navigateTo(entry.path)
        return false
      }

      const existing = tabs.find((tab) => tab.path === entry.path)
      if (!existing) {
        setTabs((prev) => (prev.some((tab) => tab.path === entry.path) ? prev : [...prev, toTab(entry)]))
      }
      setActivePath(entry.path)

      const fileType = getFileType(entry.name)
      const needsLoad = options.forceText || fileType === 'code' || fileType === 'text'
      // Large text files are loaded only after the preview's warning is accepted.
      if (needsLoad && !shouldWarnLargeFile(entry.size) && existing?.content == null) {
        const loaded = await loadFileContent(entry, options.forceText ?? false)
        if (loaded && options.edit) updateTab(entry.path, { isEditing: true })
        return loaded
      }
      if (options.edit && existing?.content != null) {
        updateTab(entry.path, { isEditing: true })
      }
      return true
    },
    [tabs, loadFileContent, navigateTo, updateTab]
  )

  const handleEntrySelect = useCallback((entry: FileEntry) => openFile(entry), [openFile])

  const handleEdit = useCallback((entry: FileEntry) => openFile(entry, { edit: true }), [openFile])

  const openAsText = useCallback(
    (entry: FileEntry) => {
      void openFile(entry, { forceText: true })
    },
    [openFile]
  )

  const selectTab = useCallback((path: string) => setActivePath(path), [])

  // Functional updates matter here: bulk delete closes several tabs in one
  // turn and every call must see the tabs the previous call removed.
  const discardTab = useCallback((path: string) => {
    loadIds.current.delete(path)
    setTabs((prev) => prev.filter((tab) => tab.path !== path))
  }, [])

  // A tab can also disappear because a file or folder was deleted or moved.
  const discardPaths = useCallback((paths: string[]) => {
    if (paths.length === 0) return
    const covered = (path: string) => paths.some((base) => isSameOrUnder(path, base))
    for (const path of loadIds.current.keys()) {
      if (covered(path)) loadIds.current.delete(path)
    }
    setTabs((prev) => prev.filter((tab) => !covered(tab.path)))
  }, [])

  /** Ask once before a mutation throws away edits in the affected open files. */
  const confirmDiscard = useCallback(
    (paths: string[]) => {
      const dirty = tabs.filter((tab) => paths.some((base) => isSameOrUnder(tab.path, base)) && tabIsDirty(tab))
      if (dirty.length === 0) return true
      return window.confirm(
        dirty.length === 1
          ? `${dirty[0].name} has unsaved changes. Discard them and continue?`
          : `${dirty.length} open files have unsaved changes. Discard them and continue?`
      )
    },
    [tabs]
  )

  // Repair the active tab after any removal, including bulk operations.
  useEffect(() => {
    if (activePath && !tabs.some((tab) => tab.path === activePath)) {
      setActivePath(tabs[tabs.length - 1]?.path ?? null)
    }
  }, [tabs, activePath])

  const closeTab = useCallback(
    (path: string) => {
      const tab = tabs.find((candidate) => candidate.path === path)
      if (!tab) return
      if (tabIsDirty(tab) && !window.confirm('You have unsaved changes. Close this file anyway?')) {
        return
      }
      discardTab(path)
    },
    [discardTab, tabs]
  )

  const activeTab = tabs.find((tab) => tab.path === activePath) ?? null
  const fileContent = activeTab?.content ?? null
  const editedContent = activeTab?.editedContent ?? ''
  const fileError = activeTab?.error ?? null
  const isEditing = activeTab?.isEditing ?? false
  const hasUnsavedChanges = activeTab ? tabIsDirty(activeTab) : false
  const selectedFile: FileEntry | null = activeTab
    ? {
        name: activeTab.name,
        path: activeTab.path,
        type: 'file',
        size: activeTab.size,
        modified: activeTab.modified,
        permissions: '',
      }
    : null

  const setEditedContent = useCallback(
    (content: string) => {
      if (!activePath) return
      updateTab(activePath, { editedContent: content })
    },
    [activePath, updateTab]
  )

  const handleSave = useCallback(async () => {
    const tab = tabs.find((candidate) => candidate.path === activePath)
    if (!tab || tab.content === null || tab.error) return
    const path = tab.path
    setSaving(true)
    try {
      unwrap(await device.getClient().files.write(path, tab.editedContent))
      if (deviceIdRef.current !== device.id) return
      updateTab(path, { content: tab.editedContent, isEditing: false })
      toast.success('File saved successfully')
    } catch (err) {
      if (deviceIdRef.current !== device.id) return
      toast.error(err instanceof Error ? err.message : 'Failed to save file')
    } finally {
      if (deviceIdRef.current === device.id) setSaving(false)
    }
  }, [activePath, device, tabs, updateTab])

  const closePreview = useCallback(() => {
    if (activePath) closeTab(activePath)
  }, [activePath, closeTab])

  const cancelEdit = useCallback(() => {
    if (!activeTab) return
    updateTab(activeTab.path, { isEditing: false, editedContent: activeTab.content ?? '' })
  }, [activeTab, updateTab])

  const startEdit = useCallback(() => {
    if (!activeTab || activeTab.content === null || activeTab.error) return
    updateTab(activeTab.path, { isEditing: true })
  }, [activeTab, updateTab])

  return {
    tabs,
    activePath,
    selectedFile,
    fileContent,
    fileError,
    fileLoading: activeTab?.loading ?? false,
    isEditing,
    editedContent,
    saving,
    hasUnsavedChanges,
    forceText: activeTab?.forceText ?? false,
    setEditedContent,
    handleSave,
    closePreview,
    closeTab,
    discardTab,
    discardPaths,
    confirmDiscard,
    selectTab,
    openAsText,
    cancelEdit,
    startEdit,
    loadFileContent,
    handleEntrySelect,
    handleEdit,
  }
}
