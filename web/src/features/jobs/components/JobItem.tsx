import { memo } from 'react'
import type { Job } from '@/shared/api'
import { useDevice } from '@/shared/context'
import { formatRelativeTime } from '@/shared/lib/utils'
import { StatusBadge } from '@/shared/components'
import { restartScriptTarget, runScript } from '@/shared/tower'
import { Badge } from '@/ui/badge'
import { Button } from '@/ui/button'
import { Card, CardContent } from '@/ui/card'
import { RotateCcw, Square, Trash2 } from 'lucide-react'
import { toast } from 'sonner'
import { useJobsActions, useJobsSelection } from '../context'
import { reportRunResult } from '../lib/script-run'

interface JobItemProps {
  job: Job
}

const statusLabels: Record<string, string> = {
  pending: 'Starting',
  running: 'Running',
  finished: 'Finished',
  failed: 'Failed',
  stopped: 'Stopped',
  abandoned: 'Lost',
}

/** How long a job ran, or has been running; empty when it never started. */
function jobDuration(job: Job): string {
  if (!job.started_at) return ''
  const running = job.status === 'running' || job.status === 'pending'
  const end = !running && job.finished_at ? new Date(job.finished_at).getTime() : Date.now()
  const seconds = Math.max(0, Math.round((end - new Date(job.started_at).getTime()) / 1000))
  if (seconds < 60) return `${seconds}s`
  if (seconds < 3600) return `${Math.floor(seconds / 60)}m ${seconds % 60}s`
  return `${Math.floor(seconds / 3600)}h ${Math.floor((seconds % 3600) / 60)}m`
}

function JobItemComponent({ job }: JobItemProps) {
  const { deviceId } = useDevice()
  const { selectedJob } = useJobsSelection()
  const { selectJob, startJob, stopJob, deleteJob } = useJobsActions()
  const isRunning = job.status === 'running' || job.status === 'pending'
  const duration = jobDuration(job)

  // A script job must go through the script endpoints: the plain job endpoint
  // does not know about parameters, timeouts, stop commands or exclusivity,
  // and a service started there would escape the reconciler.
  const rerun = async () => {
    if (!job.script_id) {
      await startJob(job.command, job.cwd || undefined)
      return
    }
    try {
      if (job.run_kind === 'service') {
        await restartScriptTarget(job.script_id, deviceId)
        toast.success('Restarting service')
        return
      }
      const results = await runScript(job.script_id, {
        device_ids: [deviceId],
        command: job.command,
        cwd: job.cwd || undefined,
      })
      reportRunResult(results, job.command, { onStarted: selectJob })
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Failed to re-run job')
    }
  }

  return (
    <Card
      className={`gap-0 py-0 transition-colors hover:bg-accent/30 ${selectedJob === job.id ? 'ring-2 ring-primary' : ''}`}
    >
      <CardContent className="flex items-start gap-2.5 p-3">
        <button
          type="button"
          className="flex min-w-0 flex-1 items-start gap-2.5 text-left"
          aria-pressed={selectedJob === job.id}
          onClick={() => selectJob(job.id)}
        >
          <span className="min-w-0 flex-1 space-y-1.5">
            <span className="flex flex-wrap items-center gap-1.5">
              <StatusBadge status={job.status} label={statusLabels[job.status]} className="text-[10px]" />
              {job.run_kind && job.run_kind !== 'adhoc' && (
                <Badge variant="outline" className="px-1.5 py-0 text-[10px]">
                  {job.run_kind}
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
              {duration ? ` · ${isRunning ? 'running for' : 'took'} ${duration}` : ''}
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
                onClick={() => void rerun()}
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

// Memoized: the jobs array is rebuilt on every WS event, but unchanged
// jobs keep object identity, so only the changed row re-renders.
export const JobItem = memo(JobItemComponent)
