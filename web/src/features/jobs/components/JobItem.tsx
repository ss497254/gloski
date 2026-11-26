import { formatRelativeTime } from '@/shared/lib/utils'
import { Badge } from '@/ui/badge'
import { Button } from '@/ui/button'
import { Card, CardContent } from '@/ui/card'
import type { Job } from '@/shared/api'
import { AlertCircle, CheckCircle, Clock, RotateCcw, Square, Trash2, XCircle } from 'lucide-react'
import { useJobs } from '../context'

interface JobItemProps {
  job: Job
}

function getStatusIcon(status: string) {
  switch (status) {
    case 'running':
      return <Clock className="h-4 w-4 shrink-0 text-info animate-pulse" />
    case 'finished':
      return <CheckCircle className="h-4 w-4 shrink-0 text-success" />
    case 'failed':
      return <XCircle className="h-4 w-4 shrink-0 text-destructive" />
    case 'stopped':
    case 'abandoned':
      return <AlertCircle className="h-4 w-4 shrink-0 text-warning" />
    case 'pending':
      return <Clock className="h-4 w-4 shrink-0 text-muted-foreground" />
    default:
      return null
  }
}

export function JobItem({ job }: JobItemProps) {
  const { selectedJob, selectJob, startJob, stopJob, deleteJob } = useJobs()
  const isRunning = job.status === 'running' || job.status === 'pending'

  return (
    <Card className={`gap-0 py-0 transition-colors ${selectedJob === job.id ? 'ring-2 ring-primary' : ''}`}>
      <CardContent className="flex items-start gap-2.5 p-3">
        <button
          type="button"
          className="flex min-w-0 flex-1 items-start gap-2.5 text-left"
          aria-pressed={selectedJob === job.id}
          onClick={() => selectJob(job.id)}
        >
          <span className="mt-0.5">{getStatusIcon(job.status)}</span>
          <span className="min-w-0 flex-1 space-y-1">
            <span className="flex flex-wrap items-center gap-1.5">
              {job.run_kind && job.run_kind !== 'adhoc' && (
                <Badge variant="outline" className="px-1.5 py-0 text-[10px]">
                  {job.run_kind}
                </Badge>
              )}
              {job.detached && (
                <Badge variant="secondary" className="px-1.5 py-0 text-[10px]">
                  detached
                </Badge>
              )}
              {typeof job.exit_code === 'number' && job.status !== 'running' && job.exit_code !== 0 && (
                <Badge variant="destructive" className="px-1.5 py-0 text-[10px]">
                  exit {job.exit_code}
                </Badge>
              )}
            </span>
            <span className="block line-clamp-2 font-mono text-xs text-foreground break-all">{job.command}</span>
            <span className="block text-[11px] text-muted-foreground">
              {job.started_at ? formatRelativeTime(job.started_at) : formatRelativeTime(job.created_at)}
              {job.pid ? ` · PID ${job.pid}` : ''}
              {job.cwd ? ` · ${job.cwd}` : ''}
            </span>
          </span>
        </button>

        <div className="flex items-center gap-0.5 shrink-0">
          {isRunning ? (
            <Button
              variant="ghost"
              size="icon-sm"
              title="Stop job"
              aria-label={`Stop job ${job.command}`}
              onClick={() => void stopJob(job.id)}
            >
              <Square className="h-3.5 w-3.5" />
            </Button>
          ) : (
            <>
              <Button
                variant="ghost"
                size="icon-sm"
                title="Re-run command"
                aria-label={`Re-run ${job.command}`}
                onClick={() =>
                  void startJob(job.command, job.cwd || undefined, {
                    script_id: job.script_id,
                    run_kind: job.run_kind,
                    detach: job.detached,
                  })
                }
              >
                <RotateCcw className="h-3.5 w-3.5" />
              </Button>
              <Button
                variant="ghost"
                size="icon-sm"
                title="Delete job"
                aria-label={`Delete job ${job.command}`}
                onClick={() => void deleteJob(job.id)}
              >
                <Trash2 className="h-3.5 w-3.5 text-muted-foreground hover:text-destructive" />
              </Button>
            </>
          )}
        </div>
      </CardContent>
    </Card>
  )
}
