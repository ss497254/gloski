import type { FileOperation } from '@/shared/api'
import { listFileOps, useTowerOptional } from '@/shared/tower'
import { useEffect, useRef } from 'react'
import { isFinished, movedItemPaths, operationTouchesFolder } from '../lib/file-ops'
import { useFileOpsStore } from '../stores/fileOps'

/**
 * Keeps the operations store current: one GET /api/file-ops on mount, then
 * `file_op.updated` events on the `file_ops` topic (the master replays every
 * known operation when the topic is subscribed, so a reconnect catches up).
 */
export function useFileOpsSync() {
  const tower = useTowerOptional()
  const subscribeTopic = tower?.subscribeTopic
  const upsert = useFileOpsStore((s) => s.upsert)
  const merge = useFileOpsStore((s) => s.merge)

  useEffect(() => {
    let cancelled = false
    listFileOps().then(
      (list) => {
        if (!cancelled) merge(list)
      },
      () => {
        // The WebSocket replay fills the list; a failed read is not worth a toast.
      }
    )
    return () => {
      cancelled = true
    }
  }, [merge])

  useEffect(() => {
    if (!subscribeTopic) return
    return subscribeTopic('file_ops', (event) => {
      if (event.type === 'file_op.updated' && event.operation) upsert(event.operation)
    })
  }, [subscribeTopic, upsert])
}

/**
 * When a cross-device move finishes, closes this pane's tabs for the items
 * that actually moved away from its device (and clears their selection).
 * Deferred to completion so a failed item keeps its tab and edits.
 */
export function useCleanupMovedTabs(
  deviceId: string,
  selectedPaths: ReadonlySet<string>,
  discardPaths: (paths: string[]) => void,
  clearSelection: () => void
) {
  const operations = useFileOpsStore((s) => s.operations)
  const seen = useRef<Map<string, FileOperation['state']> | null>(null)

  useEffect(() => {
    const previous = seen.current
    seen.current = new Map(operations.map((op) => [op.id, op.state]))
    if (!previous) return
    for (const op of operations) {
      if (op.source_device !== deviceId || previous.get(op.id) !== 'running') continue
      const moved = movedItemPaths(op)
      if (moved.length === 0) continue
      discardPaths(moved)
      if (moved.some((path) => selectedPaths.has(path))) clearSelection()
    }
  }, [operations, deviceId, selectedPaths, discardPaths, clearSelection])
}

/**
 * Calls refresh once when an operation finishes that changed the folder a
 * pane shows (the destination, or the source folder after a move).
 */
export function useRefreshOnFileOp(deviceId: string, folder: string, refresh: () => void) {
  const operations = useFileOpsStore((s) => s.operations)
  const seen = useRef<Map<string, FileOperation['state']> | null>(null)

  useEffect(() => {
    const previous = seen.current
    const next = new Map(operations.map((op) => [op.id, op.state]))
    seen.current = next
    // The first pass only records what was already finished before this pane opened.
    if (!previous) return
    const changed = operations.some(
      (op) => isFinished(op) && previous.get(op.id) === 'running' && operationTouchesFolder(op, deviceId, folder)
    )
    if (changed) refresh()
  }, [operations, deviceId, folder, refresh])
}
