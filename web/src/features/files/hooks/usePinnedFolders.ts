import { unwrap, type PinnedFolder } from '@/shared/api'
import type { DeviceClient } from '@/shared/lib/device'
import { useCallback, useEffect, useRef, useState } from 'react'

/** Loads and holds device-scoped pinned folders, ignoring stale responses across device switches. */
export function usePinnedFolders(device: DeviceClient) {
  const [pinnedFolders, setPinnedFolders] = useState<PinnedFolder[]>([])
  const [homeDir, setHomeDir] = useState<string | undefined>()
  const [pinnedError, setPinnedError] = useState<string | null>(null)
  const requestRef = useRef(0)
  const controllerRef = useRef<AbortController | null>(null)

  const loadPinnedFolders = useCallback(async () => {
    controllerRef.current?.abort()
    const controller = new AbortController()
    controllerRef.current = controller
    const request = ++requestRef.current
    setPinnedError(null)
    try {
      const response = unwrap(await device.getClient().files.pinned.list({ signal: controller.signal }))
      if (request !== requestRef.current || controller.signal.aborted) return
      setPinnedFolders(response.folders || [])
      setHomeDir(response.home_dir)
      setPinnedError(null)
    } catch (err) {
      if (controller.signal.aborted || (err instanceof Error && err.message === 'Request cancelled')) {
        return
      }
      if (request === requestRef.current) {
        setPinnedError(err instanceof Error ? err.message : 'Failed to load pinned folders')
      }
    } finally {
      if (controllerRef.current === controller) {
        controllerRef.current = null
      }
    }
  }, [device])

  useEffect(() => {
    const refForCleanup = requestRef
    setPinnedFolders([])
    setHomeDir(undefined)
    setPinnedError(null)
    void loadPinnedFolders()
    return () => {
      refForCleanup.current++
      controllerRef.current?.abort()
    }
  }, [loadPinnedFolders])

  const addPinnedFolder = useCallback((folder: PinnedFolder) => {
    setPinnedFolders((prev) => (prev.some((item) => item.id === folder.id) ? prev : [...prev, folder]))
  }, [])

  const removePinnedFolder = useCallback((id: string) => {
    setPinnedFolders((prev) => prev.filter((item) => item.id !== id))
  }, [])

  return {
    pinnedFolders,
    homeDir,
    pinnedError,
    loadPinnedFolders,
    addPinnedFolder,
    removePinnedFolder,
  }
}
