import { Badge } from '@/ui/badge'
import { Button } from '@/ui/button'
import { X } from 'lucide-react'
import { useEffect, useRef } from 'react'
import { useJobs } from '../context'

export function JobLogs() {
  const { jobs, selectedJob, jobLogs, clearSelectedJob } = useJobs()
  const scrollRef = useRef<HTMLDivElement>(null)
  const pinnedToBottomRef = useRef(true)

  const current = jobs.find((j) => j.id === selectedJob)
  const isLive = current?.status === 'running' || current?.status === 'pending'

  useEffect(() => {
    const el = scrollRef.current
    if (!el || !pinnedToBottomRef.current) return
    el.scrollTop = el.scrollHeight
  }, [jobLogs, selectedJob])

  if (!selectedJob) return null

  return (
    <div className="w-1/2 border-l flex flex-col">
      <div className="p-3 border-b flex items-center justify-between gap-2">
        <div className="flex items-center gap-2 min-w-0">
          <span className="font-medium text-sm truncate">Job Logs</span>
          {isLive && (
            <Badge variant="info" className="text-[10px]">
              Live
            </Badge>
          )}
          {current?.status && !isLive && (
            <Badge variant="outline" className="text-[10px]">
              {current.status}
            </Badge>
          )}
        </div>
        <Button variant="ghost" size="icon" onClick={clearSelectedJob} aria-label="Close job logs">
          <X className="h-4 w-4" />
        </Button>
      </div>
      <div
        ref={scrollRef}
        onScroll={(e) => {
          const el = e.currentTarget
          pinnedToBottomRef.current = el.scrollHeight - el.scrollTop - el.clientHeight < 48
        }}
        className="flex-1 overflow-auto p-4 bg-muted/30"
      >
        <pre className="text-xs font-mono whitespace-pre-wrap">
          {jobLogs.length > 0 ? jobLogs.join('\n') : isLive ? 'Waiting for output…' : 'No output yet'}
        </pre>
      </div>
    </div>
  )
}
