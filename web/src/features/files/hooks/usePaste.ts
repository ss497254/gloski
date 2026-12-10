import type { CopyConflict, CopyMode, CopyResult, FileOperation } from '@/shared/api'
import type { DeviceClient } from '@/shared/lib/device-client'
import { errorMessage } from '@/shared/lib/errors'
import { useCallback, useState } from 'react'
import { toast } from 'sonner'
import { conflictNames, describeItems, pasteBlockReason, summarizePaste } from '../lib/clipboard'
import { useFileOpsStore } from '../stores/fileOps'
import type { PaneId } from '../stores/files'

/** A paste that hit existing names and waits for the user's choice. */
export interface PendingPaste {
  items: string[]
  destination: string
  mode: CopyMode
  sourceDeviceId: string
  /** Pane the items were dragged or copied from, when known (split view). */
  sourcePane?: PaneId
  fromClipboard: boolean
  conflicts: string[]
}

export type PasteRequest = Omit<PendingPaste, 'conflicts'>

interface UsePasteOptions {
  /** The device the items are pasted on (the destination). */
  device: DeviceClient
  /** Asked before a move; false cancels it (unsaved edits in open tabs). */
  confirmMove?: (request: PasteRequest) => boolean
  /** A same-device copy or move finished (200 CopyResult). */
  onCopied?: (request: PasteRequest, result: CopyResult) => void
  /** A cross-device operation started on the master (202 FileOperation). */
  onStarted?: (request: PasteRequest, operation: FileOperation) => void
}

/**
 * One paste call for clipboard pastes and drops (pattern from
 * @cubone/react-file-manager, MIT): copies or moves items into destination on
 * device. Items from the same device are copied by the device and answered at
 * once; items from another device start a background operation on the master
 * whose progress shows in the transfers panel. A 409 opens the conflict
 * dialog; its choice calls paste again with a conflict mode for every item.
 */
export function usePaste({ device, confirmMove, onCopied, onStarted }: UsePasteOptions) {
  const [conflictDialog, setConflictDialog] = useState<PendingPaste | null>(null)
  const [pasting, setPasting] = useState(false)
  const upsertOperation = useFileOpsStore((s) => s.upsert)
  const setPanelOpen = useFileOpsStore((s) => s.setPanelOpen)

  const paste = useCallback(
    async (request: PasteRequest, conflict: CopyConflict = '') => {
      const { items, destination, mode, sourceDeviceId } = request
      const blocked = pasteBlockReason(items, mode, destination, sourceDeviceId, device.id)
      if (blocked) {
        toast.error(blocked)
        return
      }
      // Asked once: the conflict dialog's second call has a conflict choice.
      if (mode === 'move' && conflict === '' && confirmMove && !confirmMove(request)) return
      const crossDevice = sourceDeviceId !== device.id
      const verb = mode === 'move' ? 'move' : 'copy'
      setPasting(true)
      const toastId = toast.loading(
        crossDevice
          ? `Starting to ${verb} ${describeItems(items)} from another device…`
          : `${mode === 'move' ? 'Moving' : 'Copying'} ${describeItems(items)}…`
      )
      try {
        const body = { items, destination, mode, conflict, source_device: sourceDeviceId }
        const files = device.getClient().files
        const result = crossDevice ? await files.startCrossDeviceCopy(body) : await files.copy(body)
        if (result.error) {
          if (result.error.status === 409 && result.error.code === 'file_exists') {
            toast.dismiss(toastId)
            setConflictDialog({ ...request, conflicts: conflictNames(result.error.details) })
            return
          }
          throw result.error
        }
        if (crossDevice) {
          const operation = result.data as FileOperation
          upsertOperation(operation)
          toast.success(`${mode === 'move' ? 'Move' : 'Copy'} started: ${describeItems(items)}`, {
            id: toastId,
            description: `${operation.source_name || operation.source_device} → ${operation.target_name || operation.target_device}`,
            action: { label: 'Show', onClick: () => setPanelOpen(true) },
          })
          onStarted?.(request, operation)
          return
        }
        const copied = result.data as CopyResult
        const summary = summarizePaste(copied)
        if (summary.ok) toast.success(summary.ok, { id: toastId })
        else toast.dismiss(toastId)
        if (summary.failed) toast.error(summary.failed, { duration: 15000 })
        onCopied?.(request, copied)
      } catch (err) {
        toast.error(errorMessage(err, `Failed to ${verb}`), { id: toastId })
      } finally {
        setPasting(false)
      }
    },
    [device, confirmMove, onCopied, onStarted, upsertOperation, setPanelOpen]
  )

  const resolveConflict = useCallback(
    (choice: Exclude<CopyConflict, ''>) => {
      if (!conflictDialog) return
      const { items, destination, mode, sourceDeviceId, sourcePane, fromClipboard } = conflictDialog
      setConflictDialog(null)
      void paste({ items, destination, mode, sourceDeviceId, sourcePane, fromClipboard }, choice)
    },
    [conflictDialog, paste]
  )

  return { paste, conflictDialog, setConflictDialog, resolveConflict, pasting }
}
