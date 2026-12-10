import { copyText } from '@/shared/lib/clipboard'
import type { HostToolLogs } from '@/shared/tower'
import { Button } from '@/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/ui/dialog'
import { Copy, Loader2, RefreshCw } from 'lucide-react'
import { useCallback, useEffect, useState } from 'react'

/**
 * Tail snapshot of a unit journal or container log: last lines on open,
 * Refresh for newer ones. The agent caps the snapshot server-side.
 */
export function HostToolLogsDialog({
  open,
  onOpenChange,
  title,
  load,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  title: string
  load: () => Promise<HostToolLogs>
}) {
  const [lines, setLines] = useState<string[]>([])
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')

  const refresh = useCallback(async () => {
    setLoading(true)
    try {
      const result = await load()
      setLines(result.lines ?? [])
      setError('')
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not load logs')
    } finally {
      setLoading(false)
    }
  }, [load])

  useEffect(() => {
    if (open) void refresh()
  }, [open, refresh])

  const copy = async () => {
    await copyText(lines.join('\n'), 'Log copied', 'Could not copy the log')
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-3xl">
        <DialogHeader>
          <DialogTitle>{title} — logs</DialogTitle>
          <DialogDescription>Last lines from the device; refresh for newer ones.</DialogDescription>
        </DialogHeader>
        {error && <p className="text-sm text-destructive">{error}</p>}
        {loading && lines.length === 0 ? (
          <p className="flex items-center gap-2 py-8 text-sm text-muted-foreground">
            <Loader2 className="size-4 animate-spin" /> Loading logs…
          </p>
        ) : lines.length === 0 ? (
          !error && <p className="py-8 text-sm text-muted-foreground">No log lines yet.</p>
        ) : (
          <pre className="max-h-[50vh] overflow-auto whitespace-pre-wrap break-words rounded bg-muted/50 px-3 py-2 font-mono text-[11px] leading-relaxed">
            {lines.join('\n')}
          </pre>
        )}
        <DialogFooter>
          <Button variant="ghost" onClick={() => void copy()} disabled={lines.length === 0}>
            <Copy className="mr-2 size-4" />
            Copy
          </Button>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            Close
          </Button>
          <Button onClick={() => void refresh()} disabled={loading}>
            {loading ? <Loader2 className="mr-2 size-4 animate-spin" /> : <RefreshCw className="mr-2 size-4" />}
            Refresh
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
