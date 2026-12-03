import type { FileEntry } from '@/shared/api'
import { EmptyState, FilesListSkeleton } from '@/shared/components'
import { DeviceClient } from '@/shared/lib/device'
import { cn } from '@/shared/lib/utils'
import { useTower } from '@/shared/tower'
import { Button } from '@/ui/button'
import { NativeSelect, NativeSelectOption } from '@/ui/native-select'
import { AlertCircle, ArrowLeft, Folder, RefreshCw, X } from 'lucide-react'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useFileDirectory } from '../hooks/useFileDirectory'
import { useRefreshOnFileOp } from '../hooks/useFileOps'
import { useDropTarget, useItemDrag } from '../hooks/useFileDrag'
import { usePaste } from '../hooks/usePaste'
import { itemsForEntry } from '../lib/clipboard'
import { getFileColor, getFileIcon } from '../lib/file-icons'
import { formatSize, getParentPath } from '../lib/file-utils'
import { useFilesStore } from '../stores/files'
import { ConflictDialog } from './FileDialogs'

interface SplitPaneProps {
  /** The main pane's device, shown first until another is picked. */
  initialDeviceId: string
}

/**
 * The second list of the desktop split view (idea from Termix and SVAR, no
 * code taken): its own device and folder. Dragging items between the two
 * lists copies them (Shift moves); between two devices the master runs the
 * copy in the background and it shows in the transfers panel. It is a lighter
 * list than the main one: browse, select and drag, nothing else.
 */
export function SplitPane({ initialDeviceId }: SplitPaneProps) {
  const { devices } = useTower()
  const setSplitOpen = useFilesStore((s) => s.setSplitOpen)
  const listingsChanged = useFilesStore((s) => s.listingsChanged)
  const notifyListingsChanged = useFilesStore((s) => s.notifyListingsChanged)
  const [deviceId, setDeviceId] = useState(initialDeviceId)
  const [path, setPath] = useState('~')
  const [selected, setSelected] = useState<Set<string>>(new Set())

  const client = useMemo(
    () =>
      new DeviceClient({
        id: deviceId,
        name: deviceId,
        url: window.location.origin,
        status: 'offline',
        apiPrefix: `/api/devices/${encodeURIComponent(deviceId)}/api`,
      }),
    [deviceId]
  )
  useEffect(() => () => client.getClient().dispose(), [client])

  const { data, loading, error, loadDirectory } = useFileDirectory(client, path)
  const currentPath = data?.path || path
  const reload = useCallback(() => void loadDirectory(path), [loadDirectory, path])

  // Reload after a copy or move in either pane, and when a cross-device
  // operation that changed this folder finishes.
  const seenChange = useRef(listingsChanged)
  useEffect(() => {
    if (seenChange.current === listingsChanged) return
    seenChange.current = listingsChanged
    reload()
  }, [listingsChanged, reload])
  useRefreshOnFileOp(deviceId, currentPath, reload)

  const { paste, conflictDialog, setConflictDialog, resolveConflict } = usePaste({
    device: client,
    onCopied: () => notifyListingsChanged(),
  })
  const onDrop = useCallback(
    (items: string[], folder: string, mode: 'copy' | 'move', sourceDeviceId: string) =>
      void paste({ items, destination: folder, mode, sourceDeviceId, fromClipboard: false }),
    [paste]
  )
  const area = useDropTarget({ pane: 'split', deviceId, folder: currentPath, otherPaneOnly: true, onDrop })

  const entries = useMemo(() => {
    const list = [...(data?.entries ?? [])]
    list.sort((a, b) => (a.type !== b.type ? (a.type === 'directory' ? -1 : 1) : a.name.localeCompare(b.name)))
    return list
  }, [data])

  const navigate = (next: string) => {
    setSelected(new Set())
    setPath(next)
  }

  const deviceName = (id: string) => devices.find((item) => item.id === id)?.name ?? id

  return (
    <div className="flex min-w-0 flex-1 flex-col border-l" aria-label="Second file list" data-files-split>
      <div className="flex items-center gap-1.5 border-b px-3 py-2">
        {/* NativeSelect fills its parent; keep it narrow so the path stays visible. */}
        <div className="w-40 shrink-0">
          <NativeSelect
            aria-label="Device for the second list"
            value={deviceId}
            onChange={(event) => {
              setDeviceId(event.target.value)
              navigate('~')
            }}
          >
            {devices.map((item) => (
              <NativeSelectOption key={item.id} value={item.id} disabled={item.status !== 'online'}>
                {item.name}
                {item.status !== 'online' ? ' (offline)' : ''}
              </NativeSelectOption>
            ))}
            {!devices.some((item) => item.id === deviceId) && (
              <NativeSelectOption value={deviceId}>{deviceName(deviceId)}</NativeSelectOption>
            )}
          </NativeSelect>
        </div>
        <Button
          variant="ghost"
          size="icon-sm"
          onClick={() => navigate(getParentPath(currentPath))}
          disabled={currentPath === '/'}
          aria-label="Go to parent folder in the second list"
        >
          <ArrowLeft className="h-4 w-4" />
        </Button>
        <span className="min-w-0 flex-1 truncate font-mono text-xs text-muted-foreground" title={currentPath}>
          {currentPath}
        </span>
        <Button variant="ghost" size="icon-sm" onClick={reload} aria-label="Refresh the second list">
          <RefreshCw className={cn('h-4 w-4', loading && 'animate-spin')} />
        </Button>
        <Button variant="ghost" size="icon-sm" onClick={() => setSplitOpen(false)} aria-label="Close split view">
          <X className="h-4 w-4" />
        </Button>
      </div>

      <div
        {...area.dropProps}
        className={cn('min-h-0 flex-1 overflow-auto', area.dropMode && 'bg-primary/10 ring-2 ring-inset ring-primary')}
        title={area.dropMode ? (area.dropMode === 'copy' ? 'Copy here' : 'Move here') : undefined}
      >
        {error ? (
          <EmptyState icon={AlertCircle} title="Cannot list this folder" description={error} className="h-full" />
        ) : loading && !data ? (
          <FilesListSkeleton />
        ) : entries.length === 0 ? (
          <EmptyState
            icon={Folder}
            title="Empty directory"
            description="Drop items here to copy them"
            className="h-full"
          />
        ) : (
          <div className="p-2">
            {entries.map((entry) => (
              <SplitRow
                key={entry.path}
                entry={entry}
                deviceId={deviceId}
                checked={selected.has(entry.path)}
                selected={selected}
                onToggle={() =>
                  setSelected((prev) => {
                    const next = new Set(prev)
                    if (next.has(entry.path)) next.delete(entry.path)
                    else next.add(entry.path)
                    return next
                  })
                }
                onOpen={() => entry.type === 'directory' && navigate(entry.path)}
                onDrop={onDrop}
              />
            ))}
          </div>
        )}
      </div>

      <div className="border-t bg-muted/30 px-3 py-2 text-xs text-muted-foreground">
        {entries.length} items{selected.size > 0 ? ` · ${selected.size} selected` : ''} · drag to the other list to
        copy, Shift to move
      </div>

      <ConflictDialog pending={conflictDialog} onClose={() => setConflictDialog(null)} onChoose={resolveConflict} />
    </div>
  )
}

interface SplitRowProps {
  entry: FileEntry
  deviceId: string
  checked: boolean
  selected: ReadonlySet<string>
  onToggle: () => void
  onOpen: () => void
  onDrop: (items: string[], folder: string, mode: 'copy' | 'move', sourceDeviceId: string) => void
}

function SplitRow({ entry, deviceId, checked, selected, onToggle, onOpen, onDrop }: SplitRowProps) {
  const Icon = getFileIcon(entry.name, entry.type)
  const color = getFileColor(entry.name, entry.type)
  const isFolder = entry.type === 'directory'
  const { onDragStart, onDragEnd } = useItemDrag({ deviceId, pane: 'split' })
  const folderDrop = useDropTarget({ pane: 'split', deviceId, folder: entry.path, onDrop })
  const dropProps = isFolder ? folderDrop.dropProps : {}

  return (
    <div
      role="button"
      tabIndex={0}
      draggable
      onDragStart={(event) => onDragStart(event, itemsForEntry(entry.path, selected))}
      onDragEnd={onDragEnd}
      {...dropProps}
      onClick={(event) => {
        if (event.ctrlKey || event.metaKey || !isFolder) onToggle()
        else onOpen()
      }}
      onKeyDown={(event) => {
        if (event.key === 'Enter') onOpen()
        if (event.key === ' ') {
          event.preventDefault()
          onToggle()
        }
      }}
      className={cn(
        'flex items-center gap-2 rounded-md px-2 py-1.5 text-sm cursor-pointer hover:bg-accent',
        checked && 'bg-accent',
        isFolder && folderDrop.dropMode && 'bg-primary/15 ring-2 ring-primary'
      )}
      title={isFolder ? 'Open folder (Ctrl+click to select)' : 'Click to select'}
    >
      {/* eslint-disable-next-line react-hooks/static-components */}
      <Icon className={cn('h-4 w-4 shrink-0', color)} />
      <span className="min-w-0 flex-1 truncate">{entry.name}</span>
      {!isFolder && (
        <span className="shrink-0 text-xs text-muted-foreground tabular-nums">{formatSize(entry.size)}</span>
      )}
    </div>
  )
}
