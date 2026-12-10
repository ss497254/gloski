import type { FileOperation } from '@/shared/api'
import { getParentPath } from './file-utils'

/**
 * Helpers for cross-device file operations (copy or move between two
 * devices, run by the master in the background; pattern from Cloud
 * Commander's fileop, MIT).
 */

/** How many operations the panel keeps; the master prunes its own list too. */
export const MAX_KEPT_OPERATIONS = 50

export function isFinished(op: FileOperation): boolean {
  return op.state !== 'running'
}

/**
 * Top-level items a finished move actually moved; their source paths are
 * gone, so a pane still showing them should close their tabs. Items that
 * errored or were skipped stay on the source device.
 */
export function movedItemPaths(op: FileOperation): string[] {
  if (op.mode !== 'move' || !isFinished(op)) return []
  return op.results.filter((item) => item.status === 'ok').map((item) => item.path)
}

/**
 * Adds or replaces op in list, newest first. A late "running" update (an
 * older WebSocket event or a slow list reply) never replaces a finished one.
 */
export function upsertOperation(list: FileOperation[], op: FileOperation): FileOperation[] {
  const existing = list.find((item) => item.id === op.id)
  if (existing && isFinished(existing) && !isFinished(op)) return list
  if (existing && !isFinished(existing) && !isFinished(op) && op.bytes_done < existing.bytes_done) {
    // Progress only moves forward within a running operation.
    if (op.files_done <= existing.files_done) return list
  }
  const next = existing ? list.map((item) => (item.id === op.id ? op : item)) : [...list, op]
  return sortOperations(next).slice(0, MAX_KEPT_OPERATIONS)
}

/** Merges a full list from GET /api/file-ops into what the WebSocket already delivered. */
export function mergeOperations(list: FileOperation[], incoming: FileOperation[]): FileOperation[] {
  return incoming.reduce(upsertOperation, list)
}

export function sortOperations(list: FileOperation[]): FileOperation[] {
  return [...list].sort((a, b) => b.started_at.localeCompare(a.started_at) || b.id.localeCompare(a.id))
}

export function runningCount(list: FileOperation[]): number {
  return list.filter((op) => op.state === 'running').length
}

/** Percent done by bytes (files when there are no bytes), 0-100. */
export function operationPercent(op: FileOperation): number {
  if (op.state === 'done') return 100
  if (op.bytes_total > 0) return Math.min(100, Math.round((op.bytes_done / op.bytes_total) * 100))
  if (op.files_total > 0) return Math.min(100, Math.round((op.files_done / op.files_total) * 100))
  return 0
}

/**
 * True when a finished op changed the folder a pane shows: the destination on
 * the target device, or the source folder on the source device after a move.
 */
export function operationTouchesFolder(op: FileOperation, deviceId: string, folder: string): boolean {
  if (op.target_device === deviceId && op.destination === folder) return true
  return op.mode === 'move' && op.source_device === deviceId && op.items.some((item) => getParentPath(item) === folder)
}
