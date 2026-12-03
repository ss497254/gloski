import type { FileOperation } from '@/shared/api'
import { cancelFileOp } from '@/shared/tower'
import { formatBytes } from '@/shared/lib/utils'
import { Badge } from '@/ui/badge'
import { Button } from '@/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/ui/dialog'
import { Progress } from '@/ui/progress'
import { ArrowRight, ArrowRightLeft, Loader2 } from 'lucide-react'
import { useState } from 'react'
import { toast } from 'sonner'
import { baseName, describeItems } from '../lib/clipboard'
import { operationPercent, runningCount } from '../lib/file-ops'
import { useFileOpsStore } from '../stores/fileOps'

const STATE_BADGE: Record<FileOperation['state'], 'info' | 'success' | 'destructive' | 'secondary'> = {
  running: 'info',
  done: 'success',
  failed: 'destructive',
  cancelled: 'secondary',
}

const LIST_SHOWN = 20

/** Toolbar button with the number of running cross-device operations; opens the panel. */
export function TransfersButton() {
  const operations = useFileOpsStore((s) => s.operations)
  const setPanelOpen = useFileOpsStore((s) => s.setPanelOpen)
  const running = runningCount(operations)
  if (operations.length === 0) return null
  return (
    <Button
      variant="ghost"
      size="sm"
      onClick={() => setPanelOpen(true)}
      title={running > 0 ? `${running} transfer${running === 1 ? '' : 's'} running` : 'Recent transfers'}
      aria-label="Transfers"
      className="gap-1 shrink-0"
    >
      {running > 0 ? <Loader2 className="h-4 w-4 animate-spin" /> : <ArrowRightLeft className="h-4 w-4" />}
      {running > 0 && <span className="tabular-nums">{running}</span>}
    </Button>
  )
}

/** The transfers panel: running and recent copies and moves between devices. */
export function TransfersPanel() {
  const operations = useFileOpsStore((s) => s.operations)
  const open = useFileOpsStore((s) => s.panelOpen)
  const setOpen = useFileOpsStore((s) => s.setPanelOpen)
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogContent className="sm:max-w-2xl max-h-[85vh] flex flex-col">
        <DialogHeader>
          <DialogTitle>Transfers</DialogTitle>
          <DialogDescription>
            Copies and moves between devices run on the master and continue if this page closes. Recent ones are kept
            until the master restarts.
          </DialogDescription>
        </DialogHeader>
        <div className="min-h-0 flex-1 overflow-auto space-y-3 pr-1">
          {operations.length === 0 ? (
            <p className="text-sm text-muted-foreground">No transfers yet.</p>
          ) : (
            operations.map((op) => <OperationRow key={op.id} op={op} />)
          )}
        </div>
      </DialogContent>
    </Dialog>
  )
}

function OperationRow({ op }: { op: FileOperation }) {
  const [cancelling, setCancelling] = useState(false)
  const percent = operationPercent(op)
  const upsert = useFileOpsStore((s) => s.upsert)

  const cancel = async () => {
    setCancelling(true)
    try {
      upsert(await cancelFileOp(op.id))
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Could not cancel the transfer')
    } finally {
      setCancelling(false)
    }
  }

  return (
    <div className="rounded-md border p-3 space-y-2 text-sm">
      <div className="flex items-start gap-2">
        <div className="min-w-0 flex-1">
          <div className="font-medium truncate">
            {op.mode === 'move' ? 'Move' : 'Copy'} {describeItems(op.items)}
          </div>
          <div className="flex items-center gap-1 text-xs text-muted-foreground min-w-0">
            <span className="truncate">{op.source_name || op.source_device}</span>
            <ArrowRight className="h-3 w-3 shrink-0" />
            <span className="truncate">
              {op.target_name || op.target_device}:{op.destination}
            </span>
          </div>
        </div>
        <Badge variant={op.path === 'direct' ? 'outline' : 'warning'} title={op.path_reason}>
          {op.path === 'direct' ? 'direct' : 'via master'}
        </Badge>
        <Badge variant={STATE_BADGE[op.state]}>{op.state === 'running' ? op.phase : op.state}</Badge>
      </div>

      <Progress value={percent} aria-label="Progress" />
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
        <span className="tabular-nums">
          {formatBytes(op.bytes_done)} / {formatBytes(op.bytes_total)}
        </span>
        <span className="tabular-nums">
          {op.files_done} / {op.files_total} files
        </span>
        {op.state === 'running' && op.current && (
          <span className="truncate min-w-0 flex-1 font-mono" title={op.current}>
            {baseName(op.current)}
          </span>
        )}
        {op.state === 'running' && (
          <Button variant="outline" size="xs" className="ml-auto" onClick={cancel} disabled={cancelling}>
            {cancelling && <Loader2 className="h-3 w-3 animate-spin" />}
            Cancel
          </Button>
        )}
      </div>
      {op.path === 'master' && op.path_reason && (
        <p className="text-xs text-muted-foreground">Through the master: {op.path_reason}</p>
      )}
      {op.error && (
        <p className="text-xs text-destructive">
          {op.error}
          {op.code && <span className="font-mono"> ({op.code})</span>}
        </p>
      )}
      {op.errors.length > 0 && (
        <ItemList
          title={`${op.errors.length} error${op.errors.length === 1 ? '' : 's'}`}
          items={op.errors.map((item) => ({ path: item.path, text: item.error }))}
          tone="text-destructive"
        />
      )}
      {op.skipped.length > 0 && (
        <ItemList
          title={`${op.skipped.length} skipped`}
          items={op.skipped.map((item) => ({ path: item.path, text: item.reason }))}
          tone="text-muted-foreground"
        />
      )}
    </div>
  )
}

function ItemList({ title, items, tone }: { title: string; items: { path: string; text: string }[]; tone: string }) {
  const shown = items.slice(0, LIST_SHOWN)
  return (
    <details className="text-xs">
      <summary className={`cursor-pointer ${tone}`}>{title}</summary>
      <ul className="mt-1 max-h-40 overflow-auto rounded-md border bg-muted/30 px-2 py-1 space-y-0.5">
        {shown.map((item, index) => (
          <li key={`${item.path}-${index}`} className="break-all">
            <span className="font-mono">{item.path}</span>: {item.text}
          </li>
        ))}
        {items.length > shown.length && (
          <li className="text-muted-foreground">and {items.length - shown.length} more</li>
        )}
      </ul>
    </details>
  )
}
