import { useJobLogStream } from '@/features/jobs/hooks/useJobLogStream'
import { Button } from '@/ui/button'
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/ui/dialog'
import { ArrowDownToLine, ChevronUp, Loader2 } from 'lucide-react'
import { useEffect, useRef } from 'react'

interface ScriptLogsDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  deviceId: string | null
  deviceName: string
  jobId: string | null
  title: string
}

export function ScriptLogsDialog({ open, onOpenChange, deviceId, deviceName, jobId, title }: ScriptLogsDialogProps) {
  const { text, totalBytes, hasMoreBefore, loading, loadingOlder, error, loadOlder, jumpToLatest } = useJobLogStream(
    open ? (deviceId ?? undefined) : undefined,
    open ? jobId : null
  )
  const scrollRef = useRef<HTMLDivElement>(null)
  const pinnedToBottomRef = useRef(true)

  useEffect(() => {
    const el = scrollRef.current
    if (!el || !pinnedToBottomRef.current) return
    el.scrollTop = el.scrollHeight
  }, [text, jobId, open])

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-3xl max-h-[85vh] flex flex-col">
        <DialogHeader>
          <DialogTitle className="flex flex-wrap items-center justify-between gap-2 pr-6">
            <span className="flex items-center gap-2 min-w-0">
              <span className="truncate">{title}</span>
              <span className="text-xs font-normal text-muted-foreground">on {deviceName}</span>
              {totalBytes > 0 && (
                <span className="text-xs font-normal text-muted-foreground">({Math.ceil(totalBytes / 1024)} KB)</span>
              )}
            </span>
            <span className="flex items-center gap-1">
              {hasMoreBefore && (
                <Button
                  variant="outline"
                  size="sm"
                  disabled={loadingOlder}
                  onClick={() => {
                    pinnedToBottomRef.current = false
                    void loadOlder()
                  }}
                >
                  {loadingOlder ? (
                    <Loader2 className="mr-1 h-3.5 w-3.5 animate-spin" />
                  ) : (
                    <ChevronUp className="mr-1 h-3.5 w-3.5" />
                  )}
                  Load older
                </Button>
              )}
              <Button
                variant="outline"
                size="sm"
                onClick={() => {
                  pinnedToBottomRef.current = true
                  void jumpToLatest()
                }}
              >
                <ArrowDownToLine className="mr-1 h-3.5 w-3.5" />
                Tail
              </Button>
            </span>
          </DialogTitle>
        </DialogHeader>
        <div
          ref={scrollRef}
          onScroll={(e) => {
            const el = e.currentTarget
            pinnedToBottomRef.current = el.scrollHeight - el.scrollTop - el.clientHeight < 48
          }}
          className="flex-1 min-h-64 overflow-auto rounded-md border bg-muted/30 p-4"
        >
          {error ? (
            <p className="text-sm text-destructive">{error}</p>
          ) : loading && !text ? (
            <p className="text-xs text-muted-foreground">Loading tail logs…</p>
          ) : (
            <pre className="text-xs font-mono whitespace-pre-wrap">{text || 'No output yet'}</pre>
          )}
        </div>
      </DialogContent>
    </Dialog>
  )
}
