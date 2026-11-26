import { useDevice } from '@/shared/context'
import { formatRelativeTime } from '@/shared/lib/utils'
import {
  listScripts,
  restartScriptTarget,
  runScript,
  startScriptTarget,
  stopScriptTarget,
  useTower,
  type Script,
} from '@/shared/tower'
import { Badge } from '@/ui/badge'
import { Button } from '@/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/ui/card'
import { FileText, Loader2, Play, RotateCw, ScrollText, Square } from 'lucide-react'
import { useCallback, useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { toast } from 'sonner'
import { useJobs } from '../context'

function targetBadgeVariant(status: string): 'success' | 'warning' | 'info' | 'destructive' | 'secondary' {
  switch (status) {
    case 'running':
      return 'success'
    case 'restarting':
      return 'info'
    case 'backoff':
    case 'skipped':
      return 'warning'
    case 'crash_loop':
      return 'destructive'
    default:
      return 'secondary'
  }
}

export function DeviceServicesSection() {
  const { deviceId } = useDevice()
  const { mode } = useTower()
  const { fetchJobLogs, refresh: refreshJobs } = useJobs()
  const [scripts, setScripts] = useState<Script[]>([])
  const [busyKey, setBusyKey] = useState<string | null>(null)

  const load = useCallback(async () => {
    if (mode !== 'tower' || !deviceId) return
    try {
      const list = await listScripts(deviceId)
      setScripts(list)
    } catch {
      // Silently ignore when tower is unavailable.
    }
  }, [deviceId, mode])

  useEffect(() => {
    void load()
    const timer = setInterval(() => void load(), 5000)
    return () => clearInterval(timer)
  }, [load])

  if (mode !== 'tower' || scripts.length === 0) return null

  const act = async (key: string, fn: () => Promise<unknown>, okMessage?: string) => {
    setBusyKey(key)
    try {
      await fn()
      if (okMessage) toast.success(okMessage)
      await Promise.all([load(), refreshJobs()])
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Action failed')
    } finally {
      setBusyKey(null)
    }
  }

  return (
    <Card>
      <CardHeader className="pb-3 flex flex-row items-center justify-between space-y-0">
        <CardTitle className="text-sm flex items-center gap-2">
          <ScrollText className="h-4 w-4 text-muted-foreground" />
          Managed Services & Scheduled Scripts
        </CardTitle>
        <Button asChild variant="ghost" size="sm">
          <Link to="/scripts">Manage all</Link>
        </Button>
      </CardHeader>
      <CardContent className="space-y-2">
        {scripts.map((script) => {
          const target = script.targets[0]
          if (!target) return null
          const isService = script.kind === 'service'
          const running = target.status === 'running' || target.status === 'restarting' || target.status === 'backoff'
          const busy = busyKey?.startsWith(script.id) ?? false

          return (
            <div
              key={script.id}
              className="flex flex-wrap items-center justify-between gap-2 rounded-md border px-3 py-2.5 text-sm"
            >
              <div className="min-w-0 flex-1 space-y-0.5">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="font-medium truncate">{script.name}</span>
                  <Badge variant="outline" className="text-[10px]">
                    {script.kind}
                  </Badge>
                  <Badge variant={targetBadgeVariant(target.status)} className="text-[10px]">
                    {target.status}
                  </Badge>
                  {isService && (
                    <Badge variant="outline" className="text-[10px]">
                      restart: {script.restart_policy}
                    </Badge>
                  )}
                  {script.schedule && (
                    <Badge variant="outline" className="text-[10px]">
                      {script.schedule}
                    </Badge>
                  )}
                </div>
                <p className="truncate font-mono text-xs text-muted-foreground">{script.command}</p>
                {target.last_error && (
                  <p className="text-xs text-destructive truncate" title={target.last_error}>
                    {target.last_error}
                  </p>
                )}
                {target.last_run_at && (
                  <p className="text-[11px] text-muted-foreground">
                    Last run {formatRelativeTime(target.last_run_at)}
                    {target.consecutive_failures > 0 ? ` · ${target.consecutive_failures} consecutive failures` : ''}
                  </p>
                )}
              </div>

              <div className="flex items-center gap-1">
                {target.current_job_id && (
                  <Button
                    variant="ghost"
                    size="sm"
                    onClick={() => void fetchJobLogs(target.current_job_id!)}
                    title="View latest logs"
                  >
                    <FileText className="h-3.5 w-3.5 mr-1" />
                    Logs
                  </Button>
                )}
                {isService ? (
                  <>
                    {running ? (
                      <>
                        <Button
                          variant="outline"
                          size="sm"
                          disabled={busy || !script.enabled}
                          title={!script.enabled ? 'Enable script before restarting' : undefined}
                          onClick={() =>
                            void act(
                              `${script.id}-restart`,
                              () => restartScriptTarget(script.id, deviceId),
                              `Restarting ${script.name}`
                            )
                          }
                        >
                          {busy ? (
                            <Loader2 className="h-3.5 w-3.5 animate-spin mr-1" />
                          ) : (
                            <RotateCw className="h-3.5 w-3.5 mr-1" />
                          )}
                          Restart
                        </Button>
                        <Button
                          variant="outline"
                          size="sm"
                          disabled={busy}
                          onClick={() =>
                            void act(
                              `${script.id}-stop`,
                              () => stopScriptTarget(script.id, deviceId),
                              `Stopping ${script.name}`
                            )
                          }
                        >
                          <Square className="h-3.5 w-3.5 mr-1" />
                          Stop
                        </Button>
                      </>
                    ) : (
                      <Button
                        variant="outline"
                        size="sm"
                        disabled={busy || !script.enabled}
                        title={!script.enabled ? 'Enable script before starting' : undefined}
                        onClick={() =>
                          void act(
                            `${script.id}-start`,
                            () => startScriptTarget(script.id, deviceId),
                            `Starting ${script.name}`
                          )
                        }
                      >
                        {busy ? (
                          <Loader2 className="h-3.5 w-3.5 animate-spin mr-1" />
                        ) : (
                          <Play className="h-3.5 w-3.5 mr-1" />
                        )}
                        Start
                      </Button>
                    )}
                  </>
                ) : (
                  <Button
                    variant="outline"
                    size="sm"
                    disabled={busy}
                    onClick={() =>
                      void act(`${script.id}-run`, async () => {
                        const results = await runScript(script.id, [deviceId])
                        const first = results[0]
                        if (!first || first.status !== 'running') {
                          toast.error(first?.error || `Failed to run ${script.name}`)
                          return
                        }
                        toast.success(`Triggered ${script.name}`)
                      })
                    }
                  >
                    {busy ? (
                      <Loader2 className="h-3.5 w-3.5 animate-spin mr-1" />
                    ) : (
                      <Play className="h-3.5 w-3.5 mr-1" />
                    )}
                    Run
                  </Button>
                )}
              </div>
            </div>
          )
        })}
      </CardContent>
    </Card>
  )
}
