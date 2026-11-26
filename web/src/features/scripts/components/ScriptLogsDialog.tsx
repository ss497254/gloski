import { GloskiClient, jobId as toJobId, unwrap, type Job } from '@/shared/api'
import { deviceApiPrefix } from '@/shared/tower'
import { Badge } from '@/ui/badge'
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/ui/dialog'
import { useEffect, useState } from 'react'

interface ScriptLogsDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  deviceId: string | null
  deviceName: string
  jobId: string | null
  title: string
}

interface LogViewState {
  key: string
  logs: string[]
  job: Job | null
  error: string
}

export function ScriptLogsDialog({ open, onOpenChange, deviceId, deviceName, jobId, title }: ScriptLogsDialogProps) {
  const currentKey = open && deviceId && jobId ? `${deviceId}:${jobId}` : ''
  const [state, setState] = useState<LogViewState>({ key: '', logs: [], job: null, error: '' })

  useEffect(() => {
    if (!open || !deviceId || !jobId) return
    const key = `${deviceId}:${jobId}`
    let cancelled = false
    const controller = new AbortController()
    let timer: ReturnType<typeof setTimeout> | null = null
    const client = new GloskiClient({ url: '', apiPrefix: deviceApiPrefix(deviceId) })

    const load = async () => {
      try {
        const [jobData, logLines] = await Promise.all([
          client.jobs.get(toJobId(jobId), { signal: controller.signal }).then(unwrap),
          client.jobs.getLogs(toJobId(jobId), { signal: controller.signal }).then(unwrap),
        ])
        if (cancelled) return
        setState({ key, logs: logLines || [], job: jobData, error: '' })
        if (jobData.status === 'pending' || jobData.status === 'running') {
          timer = setTimeout(() => void load(), 1200)
        }
      } catch (err) {
        if (!cancelled && !controller.signal.aborted) {
          setState({
            key,
            logs: [],
            job: null,
            error: err instanceof Error ? err.message : 'Failed to load logs',
          })
        }
      }
    }

    void load()
    return () => {
      cancelled = true
      controller.abort()
      if (timer) clearTimeout(timer)
    }
  }, [open, deviceId, jobId])

  const activeState = state.key === currentKey ? state : { logs: [], job: null, error: '' }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-3xl max-h-[85vh] flex flex-col">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <span className="truncate">{title}</span>
            <span className="text-xs font-normal text-muted-foreground">on {deviceName}</span>
            {activeState.job?.status && (
              <Badge variant={activeState.job.status === 'running' ? 'info' : 'outline'} className="text-[10px]">
                {activeState.job.status}
              </Badge>
            )}
          </DialogTitle>
        </DialogHeader>
        <div className="flex-1 min-h-64 overflow-auto rounded-md border bg-muted/30 p-4">
          {activeState.error ? (
            <p className="text-sm text-destructive">{activeState.error}</p>
          ) : (
            <pre className="text-xs font-mono whitespace-pre-wrap">
              {activeState.logs.length > 0 ? activeState.logs.join('\n') : 'No output yet'}
            </pre>
          )}
        </div>
      </DialogContent>
    </Dialog>
  )
}
