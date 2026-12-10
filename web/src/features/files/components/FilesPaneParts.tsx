/**
 * Static pieces of FilesPane: the sortable list headers, the split pane's
 * device picker header, and the folder-did-not-load state. They take plain
 * props (SplitPaneHeader reads the device list itself) so the pane body
 * stays about navigation and listing state.
 */
import { EmptyState } from '@/shared/components'
import { useTower } from '@/shared/tower'
import { cn } from '@/shared/lib/utils'
import { Button } from '@/ui/button'
import { NativeSelect, NativeSelectOption } from '@/ui/native-select'
import { AlertCircle, ArrowDown, ArrowUp, X } from 'lucide-react'
import { describeListError } from '../lib/errors'
import { getParentPath } from '../lib/paths'
import type { SortBy } from '../lib/types'

interface ListHeadersProps {
  sortBy: SortBy
  sortOrder: 'asc' | 'desc'
  onSort: (column: SortBy) => void
}

/** Sortable column headers for list view, aligned with the row columns. */
export function ListHeaders({ sortBy, sortOrder, onSort }: ListHeadersProps) {
  const arrow = (column: SortBy) =>
    sortBy === column ? (
      sortOrder === 'asc' ? (
        <ArrowUp className="h-3 w-3 shrink-0" />
      ) : (
        <ArrowDown className="h-3 w-3 shrink-0" />
      )
    ) : null
  const headerButton = (column: SortBy, label: string, className: string) => (
    <button
      type="button"
      onClick={() => onSort(column)}
      className={cn(
        'flex items-center gap-1 whitespace-nowrap hover:text-foreground',
        sortBy === column && 'text-foreground',
        className
      )}
    >
      {label}
      {arrow(column)}
    </button>
  )
  return (
    <div className="sticky top-0 z-10 flex items-center gap-3 border-b bg-background px-3 py-2 text-xs font-medium text-muted-foreground">
      <span className="w-[60px] shrink-0" aria-hidden="true" />
      {headerButton('name', 'Name', 'min-w-0 flex-1')}
      {headerButton('size', 'Size', 'w-20 shrink-0 justify-end hidden sm:flex')}
      {headerButton('modified', 'Modified', 'w-24 shrink-0 justify-end hidden md:flex')}
      <span className="w-24 shrink-0 truncate hidden lg:block">Permissions</span>
      <span className="w-28 shrink-0 truncate hidden lg:block">Owner</span>
    </div>
  )
}

interface SplitPaneHeaderProps {
  deviceId: string
  onDeviceChange?: (deviceId: string) => void
  onCloseSplit?: () => void
}

/** Device picker and close button for the second pane; the pane's own toolbar does the rest. */
export function SplitPaneHeader({ deviceId, onDeviceChange, onCloseSplit }: SplitPaneHeaderProps) {
  const { devices } = useTower()
  const deviceName = devices.find((item) => item.id === deviceId)?.name ?? deviceId
  return (
    <div className="flex items-center gap-1.5 border-b px-3 py-2">
      {/* NativeSelect fills its parent; keep it narrow so the label stays visible. */}
      <div className="w-40 shrink-0">
        <NativeSelect
          aria-label="Device for the second pane"
          value={deviceId}
          onChange={(event) => onDeviceChange?.(event.target.value)}
        >
          {devices.map((item) => (
            <NativeSelectOption key={item.id} value={item.id} disabled={item.status !== 'online'}>
              {item.name}
              {item.status !== 'online' ? ' (offline)' : ''}
            </NativeSelectOption>
          ))}
          {!devices.some((item) => item.id === deviceId) && (
            <NativeSelectOption value={deviceId}>{deviceName}</NativeSelectOption>
          )}
        </NativeSelect>
      </div>
      <span className="flex-1" />
      <Button variant="ghost" size="icon-sm" onClick={onCloseSplit} aria-label="Close split view">
        <X className="h-4 w-4" />
      </Button>
    </div>
  )
}

interface ListErrorStateProps {
  code?: string
  message: string
  path: string
  onRetry: () => void
  onNavigate: (path: string) => void
}

/** A folder that failed to load: plain words for the code, and ways out. */
export function ListErrorState({ code, message, path, onRetry, onNavigate }: ListErrorStateProps) {
  const text = describeListError(code, message)
  const parent = getParentPath(path)
  return (
    <EmptyState
      icon={AlertCircle}
      title={text.title}
      description={text.description}
      action={
        <div className="flex flex-wrap justify-center gap-2">
          <Button onClick={onRetry}>Try again</Button>
          {text.showParent && parent !== path && (
            <Button variant="outline" onClick={() => onNavigate(parent)}>
              Go to parent
            </Button>
          )}
          {path !== '~' && (
            <Button variant="outline" onClick={() => onNavigate('~')}>
              Home
            </Button>
          )}
        </div>
      }
      className="h-full"
    />
  )
}
