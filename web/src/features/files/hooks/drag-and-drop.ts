/**
 * Drag-and-drop between file panes: dragging items out of a listing
 * (`useItemDrag`) and dropping them on a folder or pane background
 * (`useFolderDrop`). Same-device drops move, cross-device drops copy;
 * modifier keys override, via `dropModeFor` in lib/clipboard.
 */
import type { CopyMode } from '@/shared/api'
import { useCallback, useState, type DragEvent } from 'react'
import { useFilesActions, useFilesDirectory } from '../context'
import { dropModeFor, pasteBlockReason } from '../lib/clipboard'
import { useFilesStore, type DragSource, type PaneId } from '../stores/files'

/** MIME type of an internal drag, so the upload drop zone can ignore it. */
const FILES_DRAG_TYPE = 'application/x-gloski-files'

/** True when the drag carries files from the user's computer (an upload). */
export function isExternalFileDrag(event: DragEvent): boolean {
  return Array.from(event.dataTransfer?.types ?? []).includes('Files')
}

/** Starts dragging items from a list; source says which device and pane they come from. */
export function useItemDrag(source: DragSource) {
  const setDragItems = useFilesStore((s) => s.setDragItems)
  const { deviceId, pane } = source

  const onDragStart = useCallback(
    (event: DragEvent, items: string[]) => {
      event.dataTransfer.effectAllowed = 'copyMove'
      event.dataTransfer.setData(FILES_DRAG_TYPE, JSON.stringify(items))
      event.dataTransfer.setData('text/plain', items.join('\n'))
      // Changing the page inside dragstart can cancel the drag in Chromium.
      setTimeout(() => setDragItems(items, { deviceId, pane }), 0)
    },
    [setDragItems, deviceId, pane]
  )

  const onDragEnd = useCallback(() => setDragItems(null), [setDragItems])

  return { onDragStart, onDragEnd }
}

interface DropTargetOptions {
  /** The pane the target is in. */
  pane: PaneId
  /** The device the target folder is on. */
  deviceId: string
  folder: string
  /** Accept only drags that started in the other pane (a list's empty area). */
  otherPaneOnly?: boolean
  onDrop: (items: string[], folder: string, mode: CopyMode, sourceDeviceId: string, sourcePane?: PaneId) => void
}

/**
 * Makes a folder a drop target for dragged items. Dropping moves on the
 * same device and copies across devices, whichever pane started the drag;
 * Ctrl/Cmd or Alt forces a copy and Shift forces a move. dropMode says
 * which while the pointer is over the folder, for the label.
 */
function useDropTarget({ pane, deviceId, folder, otherPaneOnly, onDrop }: DropTargetOptions) {
  const dragItems = useFilesStore((s) => s.dragItems)
  const dragSource = useFilesStore((s) => s.dragSource)
  const setDragItems = useFilesStore((s) => s.setDragItems)
  const [dropMode, setDropMode] = useState<CopyMode | null>(null)

  const modeFor = useCallback(
    (event: DragEvent) => dropModeFor(event, !dragSource || dragSource.deviceId === deviceId),
    [dragSource, deviceId]
  )

  const accepts = useCallback(
    (mode: CopyMode) =>
      !!dragItems &&
      !!dragSource &&
      (!otherPaneOnly || dragSource.pane !== pane) &&
      pasteBlockReason(dragItems, mode, folder, dragSource.deviceId, deviceId) === null,
    [dragItems, dragSource, otherPaneOnly, pane, folder, deviceId]
  )

  const onDragOver = useCallback(
    (event: DragEvent) => {
      const mode = modeFor(event)
      if (!accepts(mode)) return
      event.preventDefault()
      event.stopPropagation()
      event.dataTransfer.dropEffect = mode
      setDropMode(mode)
    },
    [accepts, modeFor]
  )

  const onDragLeave = useCallback(() => setDropMode(null), [])

  const handleDrop = useCallback(
    (event: DragEvent) => {
      const mode = modeFor(event)
      setDropMode(null)
      if (!dragItems || !dragSource || !accepts(mode)) return
      // The destination paste asks the source pane before a move
      // (confirmMove); its tabs are cleaned up when the move reports back.
      event.preventDefault()
      event.stopPropagation()
      // The dragged row may vanish after a move, so dragend may never fire.
      setDragItems(null)
      onDrop(dragItems, folder, mode, dragSource.deviceId, dragSource.pane)
    },
    [accepts, modeFor, dragItems, dragSource, onDrop, folder, setDragItems]
  )

  return { dropMode, dropProps: { onDragOver, onDragLeave, onDrop: handleDrop } }
}

/** A folder in this pane (a list row or a breadcrumb) as a drop target. */
export function useFolderDrop(folder: string, otherPaneOnly = false) {
  const { deviceId, paneId } = useFilesDirectory()
  const { dropItems } = useFilesActions()
  return useDropTarget({ pane: paneId, deviceId, folder, otherPaneOnly, onDrop: dropItems })
}
