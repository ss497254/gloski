import { RunScriptDialog } from '@/shared/components'
import { useDevice } from '@/shared/context'
import { formatRelativeTime } from '@/shared/lib/utils'
import {
  restartScriptTarget,
  runScript,
  startScriptTarget,
  stopScriptTarget,
  useScriptLibrary,
  useTower,
  type Script,
} from '@/shared/tower'
import { Badge } from '@/ui/badge'
import { Button } from '@/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/ui/card'
import { FileText, Loader2, Pencil, Play, RotateCw, ScrollText, Square } from 'lucide-react'
import { useCallback, useState } from 'react'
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
  const { selectJob, loadScriptIntoRunner, refresh: refreshJobs } = useJobs()
  const { scripts, refresh } = useScriptLibrary(deviceId, mode === 'tower')
  const [busyKey, setBusyKey] = useState<string | null>(null)
  const [runModalScript, setRunModalScript] = useState<Script | null>(null)

  const load = useCallback(() => refresh(), [refresh])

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
      <CardHeader className="pb-3 flex flex-row flex-wrap items-center justify-between gap-2 space-y-0">
        <CardTitle className="text-sm flex items-center gap-2">
          <ScrollText className="h-4 w-4 text-muted-foreground" />
          Assigned Services & Scheduled Scripts
        </CardTitle>
        <Button asChild variant="ghost" size="sm">
          <Link to="/scripts">Fleet scripts</Link>
        </Button>
      </CardHeader>
      <CardContent className="space-y-2">
        {scripts.map((script) => {
          const target = script.targets[0]
          if (!target) return null
          const isService = script.kind === 'service'
          const running = target.status === 'running' || target.status === 'restarting' || target.status === 'backoff'
          const busy = busyKey?.startsWith(script.id) ?? false
          const hasOverride = Boolean(target.command_override || target.cwd_override)
          const effectiveCommand = target.command_override || script.command

          return (
            <div
              key={script.id}
              className="flex flex-wrap items-center justify-between gap-2 rounded-md border px-3 py-2.5 text-sm"
            >
              <div className="min-w-0 flex-1 space-y-0.5">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="font-medium truncate">{script.name}</span>
                  <Badge variant={targetBadgeVariant(target.status)} className="text-[10px]">
                    {target.status}
                  </Badge>
                </div>
                <p className="text-[11px] text-muted-foreground">
                  {[
                    isService
                      ? `Service · restart ${script.restart_policy}`
                      : script.schedule
                        ? `Schedule · ${script.schedule}`
                        : 'Task',
                    hasOverride ? 'device override' : null,
                    target.last_run_at ? `last run ${formatRelativeTime(target.last_run_at)}` : null,
                    target.consecutive_failures > 0 ? `${target.consecutive_failures} failures` : null,
                  ]
                    .filter(Boolean)
                    .join(' · ')}
                </p>
                <p className="truncate font-mono text-xs text-muted-foreground">{effectiveCommand}</p>
                {target.last_error && (
                  <p className="text-xs text-destructive truncate" title={target.last_error}>
                    {target.last_error}
                  </p>
                )}
              </div>

              <div className="flex items-center gap-1">
                <Button
                  variant="ghost"
                  size="sm"
                  onClick={() => loadScriptIntoRunner(script)}
                  title="Load into runner to edit or override for this device"
                >
                  <Pencil className="h-3.5 w-3.5 mr-1" />
                  Edit
                </Button>
                {target.current_job_id && (
                  <Button
                    variant="ghost"
                    size="sm"
                    onClick={() => selectJob(target.current_job_id!)}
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
                    onClick={() => {
                      if (script.confirm_before_run || (script.params?.length ?? 0) > 0) {
                        setRunModalScript(script)
                        return
                      }
                      void act(`${script.id}-run`, async () => {
                        const results = await runScript(script.id, [deviceId])
                        const first = results[0]
                        if (!first) {
                          toast.error(`Failed to run ${script.name}`)
                          return
                        }
                        if (first.status === 'skipped') {
                          toast.warning(first.error || `Skipped ${script.name}`)
                          return
                        }
                        if (first.status !== 'running') {
                          toast.error(first.error || `Failed to run ${script.name}`)
                          return
                        }
                        if (first.job_id) selectJob(first.job_id)
                        toast.success(`Triggered ${script.name}`)
                      })
                    }}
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

      <RunScriptDialog
        open={runModalScript !== null}
        onOpenChange={(open) => {
          if (!open) setRunModalScript(null)
        }}
        script={runModalScript}
        deviceIds={[deviceId]}
        targetLabel="this device"
        onConfirm={async (params) => {
          if (!runModalScript) return
          const target = runModalScript
          await act(`${target.id}-run`, async () => {
            const results = await runScript(target.id, { device_ids: [deviceId], params })
            const first = results[0]
            if (!first) {
              toast.error(`Failed to run ${target.name}`)
              return
            }
            if (first.status === 'skipped') {
              toast.warning(first.error || `Skipped ${target.name}`)
              return
            }
            if (first.status !== 'running') {
              toast.error(first.error || `Failed to run ${target.name}`)
              return
            }
            if (first.job_id) selectJob(first.job_id)
            toast.success(`Triggered ${target.name}`)
          })
        }}
      />
    </Card>
  )
}
