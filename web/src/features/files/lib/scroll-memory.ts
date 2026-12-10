import type { PaneId } from '../stores/files'

/**
 * Scroll position per pane, device and folder, kept only in memory (like
 * the last-folder memory in `last-folder.ts`), so leaving a folder and
 * coming back restores where the list was scrolled to.
 */
const positions = new Map<string, number>()

function keyFor(paneId: PaneId, deviceId: string, path: string): string {
  return `${paneId}:${deviceId}:${path}`
}

export function rememberScroll(paneId: PaneId, deviceId: string, path: string, top: number): void {
  positions.set(keyFor(paneId, deviceId, path), top)
}

export function scrollFor(paneId: PaneId, deviceId: string, path: string): number | undefined {
  return positions.get(keyFor(paneId, deviceId, path))
}

/** Test helper: forget every remembered position. */
export function clearScrollMemory(): void {
  positions.clear()
}
