import { pinnedFolderId, type PinnedFolder } from '@/shared/api'
import { useCallback, useEffect, useMemo, useState } from 'react'

const storageKey = (deviceId: string) => `gloski-pinned-folders:${deviceId}`

function readPinned(deviceId: string): PinnedFolder[] {
  try {
    const parsed: unknown = JSON.parse(localStorage.getItem(storageKey(deviceId)) ?? '[]')
    if (!Array.isArray(parsed)) return []
    return parsed.filter(
      (item): item is PinnedFolder =>
        typeof item === 'object' && item !== null && typeof item.path === 'string' && typeof item.name === 'string'
    )
  } catch {
    return []
  }
}

function writePinned(deviceId: string, folders: PinnedFolder[]): boolean {
  try {
    localStorage.setItem(storageKey(deviceId), JSON.stringify(folders))
    return true
  } catch {
    return false
  }
}

// Every mounted instance (one per pane) shares a version counter, so
// pinning in one pane refreshes the other when both show the same device.
let sharedVersion = 0
const listeners = new Set<() => void>()

function bumpAllInstances(): void {
  sharedVersion++
  for (const listener of listeners) listener()
}

/**
 * Pinned folders for one device. They are a per-browser convenience kept in
 * localStorage, keyed by device id, so switching devices shows that device's pins.
 */
export function usePinnedFolders(deviceId: string) {
  const [version, setVersion] = useState(sharedVersion)
  useEffect(() => {
    const listener = () => setVersion(sharedVersion)
    listeners.add(listener)
    return () => {
      listeners.delete(listener)
    }
  }, [])
  // eslint-disable-next-line react-hooks/exhaustive-deps -- version re-reads storage after a write
  const pinnedFolders = useMemo(() => readPinned(deviceId), [deviceId, version])

  const pinFolder = useCallback(
    (path: string, name: string): boolean => {
      const current = readPinned(deviceId)
      if (current.some((item) => item.path === path)) return true
      const next = [...current, { id: pinnedFolderId(path), path, name, created_at: new Date().toISOString() }]
      if (!writePinned(deviceId, next)) return false
      bumpAllInstances()
      return true
    },
    [deviceId]
  )

  const unpinFolder = useCallback(
    (id: string): boolean => {
      const next = readPinned(deviceId).filter((item) => item.id !== id)
      if (!writePinned(deviceId, next)) return false
      bumpAllInstances()
      return true
    },
    [deviceId]
  )

  return { pinnedFolders, pinFolder, unpinFolder }
}
