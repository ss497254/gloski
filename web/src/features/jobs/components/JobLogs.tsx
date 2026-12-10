import { StatusBadge } from '@/shared/components'
import { useDevice } from '@/shared/context'
import { useJobLogStream } from '@/shared/tower'
import { Badge } from '@/ui/badge'
import { Button } from '@/ui/button'
import { Card } from '@/ui/card'
import { ArrowDownToLine, ChevronUp, Copy, Loader2, X } from 'lucide-react'
import { useEffect, useRef } from 'react'
import { toast } from 'sonner'
import { useJobsActions, useJobsData, useJobsSelection } from '../context'

export function JobLogs() {
  const { deviceId } = useDevice()
  const { jobs } = useJobsData()
  const { selectedJob } = useJobsSelection()
  const { clearSelectedJob } = useJobsActions()
  const { text, totalBytes, hasMoreBefore, loading, loadingOlder, error, loadOlder, jumpToLatest } = useJobLogStream(
    deviceId,
    selectedJob
  )

  const scrollRef = useRef<HTMLDivElement>(null)
  const pinnedToBottomRef = useRef(true)

  const current = jobs.find((j) => j.id === selectedJob)
  const isLive = current?.status === 'running' || current?.status === 'pending'

  useEffect(() => {
    pinnedToBottomRef.current = true
  }, [selectedJob])

  useEffect(() => {
    const el = scrollRef.current
    if (!el || !pinnedToBottomRef.current) return
    el.scrollTop = el.scrollHeight
  }, [text, selectedJob])

  if (!selectedJob) return null

  const copyLogs = async () => {
    try {
      await navigator.clipboard.writeText(text)
      toast.success('Logs copied')
    } catch {
      toast.error('Failed to copy logs')
    }
  }

  return (
    <Card className="flex h-[24rem] sm:h-[28rem] flex-col gap-0 overflow-hidden py-0 lg:h-[calc(100vh-16rem)] lg:min-h-[26rem]">
      <div className="flex flex-wrap items-center justify-between gap-2 border-b px-3 py-2.5">
        <div className="flex items-center gap-2 min-w-0 flex-1">
          {current ? (
            <StatusBadge status={current.status} className="shrink-0" />
          ) : (
            <Badge variant="outline">Logs</Badge>
          )}
          {typeof current?.exit_code === 'number' && !isLive && current.exit_code !== 0 && (
            <Badge variant="destructive" className="text-[10px] shrink-0">
              exit {current.exit_code}
            </Badge>
          )}
          {totalBytes > 0 && (
            <span className="text-[11px] text-muted-foreground shrink-0">{Math.ceil(totalBytes / 1024)} KB</span>
          )}
        </div>

        <div className="flex items-center gap-1 shrink-0">
          {hasMoreBefore && (
            <Button
              variant="ghost"
              size="sm"
              className="h-7 px-2 text-xs"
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
              Older
            </Button>
          )}
          <Button
            variant="ghost"
            size="sm"
            className="h-7 px-2 text-xs"
            title="Jump to latest tail logs"
            onClick={() => {
              pinnedToBottomRef.current = true
              void jumpToLatest()
            }}
          >
            <ArrowDownToLine className="mr-1 h-3.5 w-3.5" />
            Tail
          </Button>
          <Button
            variant="ghost"
            size="icon-sm"
            title="Copy logs"
            aria-label="Copy logs"
            disabled={!text}
            onClick={() => void copyLogs()}
          >
            <Copy className="h-3.5 w-3.5" />
          </Button>
          <Button variant="ghost" size="icon-sm" onClick={clearSelectedJob} aria-label="Close job logs">
            <X className="h-4 w-4" />
          </Button>
        </div>
      </div>

      {current && (
        <div className="border-b bg-muted/20 px-3 py-2 text-xs space-y-1">
          <pre className="max-h-16 overflow-auto font-mono text-foreground/90 whitespace-pre-wrap break-all">
            {current.command}
          </pre>
          {current.error && <p className="text-destructive">{current.error}</p>}
        </div>
      )}

      <div
        ref={scrollRef}
        onScroll={(e) => {
          const el = e.currentTarget
          pinnedToBottomRef.current = el.scrollHeight - el.scrollTop - el.clientHeight < 48
        }}
        className="flex-1 overflow-auto p-3 bg-muted/30"
      >
        {error ? (
          <p className="text-sm text-destructive">{error}</p>
        ) : loading && !text ? (
          <p className="text-xs text-muted-foreground">Loading tail logs…</p>
        ) : (
          <pre className="text-xs font-mono whitespace-pre-wrap break-words">
            {text || (isLive ? 'Waiting for output…' : 'No output yet')}
          </pre>
        )}
      </div>
    </Card>
  )
}
