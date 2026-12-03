import type { CopyMode, CopyResult } from '@/shared/api'
import { getParentPath } from './file-utils'

/**
 * The files clipboard (pattern from @cubone/react-file-manager, MIT): Copy or
 * Cut remembers the items and the device they are on; Paste sends one copy or
 * move request. A copy stays on the clipboard after pasting so it can be
 * pasted again; a cut is cleared once moved.
 */
export interface FilesClipboard {
  mode: 'copy' | 'cut'
  items: string[]
  /** Device the items are on. Pasting on another device starts a cross-device operation on the master. */
  deviceId: string
}

export function pasteMode(clipboard: FilesClipboard): CopyMode {
  return clipboard.mode === 'cut' ? 'move' : 'copy'
}

/**
 * The clipboard to keep after a paste: a copy stays so it can be pasted again;
 * a cut is used up, except the items that failed to move, which stay to retry.
 */
export function clipboardAfterPaste(clipboard: FilesClipboard | null, result: CopyResult): FilesClipboard | null {
  if (!clipboard || clipboard.mode === 'copy') return clipboard
  const failed = result.results.filter((item) => item.status === 'error').map((item) => item.path)
  return failed.length > 0 ? { ...clipboard, items: failed } : null
}

/** True when destination is path itself or below it. */
export function isSameOrInside(destination: string, path: string): boolean {
  return destination === path || destination.startsWith(path.endsWith('/') ? path : path + '/')
}

/**
 * Why items cannot be pasted or dropped into destination, or null when they
 * can. The master and the device check again; this keeps obvious mistakes
 * from reaching them and explains a disabled Paste.
 */
export function pasteBlockReason(
  items: string[],
  mode: CopyMode,
  destination: string,
  sourceDeviceId: string,
  deviceId: string
): string | null {
  if (items.length === 0) return 'Nothing to paste'
  // Between two devices the paths name different files, so the same-device
  // rules (into itself, already in this folder) do not apply.
  if (sourceDeviceId !== deviceId) return null
  if (items.some((item) => isSameOrInside(destination, item))) return 'A folder cannot be pasted into itself'
  if (mode === 'move' && items.every((item) => getParentPath(item) === destination)) {
    return 'The items are already in this folder'
  }
  return null
}

/** Dragging moves; holding Ctrl (Cmd on a Mac) or Alt copies. */
export function dragMode(event: { ctrlKey: boolean; altKey: boolean; metaKey?: boolean }): CopyMode {
  return event.ctrlKey || event.altKey || event.metaKey ? 'copy' : 'move'
}

/** Dragging to the other pane of the split view copies; holding Shift moves. */
export function crossPaneDragMode(event: { shiftKey: boolean }): CopyMode {
  return event.shiftKey ? 'move' : 'copy'
}

/** The items an action on entry applies to: the selection when entry is part of it, else entry alone. */
export function itemsForEntry(entryPath: string, selected: ReadonlySet<string>): string[] {
  return selected.has(entryPath) ? Array.from(selected) : [entryPath]
}

export function baseName(path: string): string {
  const parts = path.split('/').filter(Boolean)
  return parts[parts.length - 1] ?? path
}

/** "notes.txt" for one item, "3 items" for more. */
export function describeItems(paths: string[]): string {
  return paths.length === 1 ? `"${baseName(paths[0])}"` : `${paths.length} items`
}

export interface PasteSummary {
  /** Success line, or null when nothing was copied or skipped. */
  ok: string | null
  /** Failure line naming the items that failed and why, or null. */
  failed: string | null
}

/** Turns per-item results into the toasts shown after a paste. */
export function summarizePaste(result: CopyResult): PasteSummary {
  const verb = result.mode === 'move' ? 'Moved' : 'Copied'
  const parts: string[] = []
  if (result.copied > 0) parts.push(`${verb} ${result.copied} item${result.copied === 1 ? '' : 's'}`)
  if (result.skipped > 0) parts.push(`skipped ${result.skipped}`)
  const failures = result.results.filter((item) => item.status === 'error')
  let failed: string | null = null
  if (failures.length > 0) {
    const shown = failures.slice(0, 3).map((item) => `${baseName(item.path)}: ${item.error ?? 'failed'}`)
    const extra = failures.length > 3 ? `; and ${failures.length - 3} more` : ''
    failed = `${failures.length} item${failures.length === 1 ? '' : 's'} failed. ${shown.join('; ')}${extra}`
  }
  return { ok: parts.length > 0 ? parts.join(', ') : null, failed }
}

/** Reads the conflicting names from a 409 `file_exists` error's details. */
export function conflictNames(details: unknown): string[] {
  if (details && typeof details === 'object' && 'conflicts' in details) {
    const conflicts = (details as { conflicts: unknown }).conflicts
    if (Array.isArray(conflicts)) return conflicts.filter((name): name is string => typeof name === 'string')
  }
  return []
}
