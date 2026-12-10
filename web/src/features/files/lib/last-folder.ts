import type { PaneId } from '../stores/files'

/**
 * Last folder per pane and device, kept only in memory. It survives
 * navigation between the device tabs (Files -> Terminal -> Files) and
 * device switches, both of which drop the `?path=` URL parameter, but it
 * is gone after a reload.
 */
const lastFolders = new Map<string, string>()

function keyFor(paneId: PaneId, deviceId: string): string {
  return `${paneId}:${deviceId}`
}

export function rememberLastFolder(paneId: PaneId, deviceId: string, path: string): void {
  if (!path) return
  lastFolders.set(keyFor(paneId, deviceId), path)
}

export function lastFolderFor(paneId: PaneId, deviceId: string): string | undefined {
  return lastFolders.get(keyFor(paneId, deviceId))
}

/**
 * The folder a pane opens on: an explicit URL path wins, then the folder
 * it last showed on this device, then home.
 */
export function resolveInitialPath(paneId: PaneId, deviceId: string, urlPath: string | null): string {
  if (urlPath) return urlPath
  return lastFolderFor(paneId, deviceId) ?? '~'
}

/** Test helper: forget every remembered folder. */
export function clearLastFolders(): void {
  lastFolders.clear()
}
