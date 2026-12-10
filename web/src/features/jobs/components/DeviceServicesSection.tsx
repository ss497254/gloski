import { RunScriptDialog } from '@/shared/components'
import { useDevice } from '@/shared/context'
import { formatRelativeTime, formatTimeUntil } from '@/shared/lib/utils'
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
import { healthStatusText, targetBadgeVariant } from '@/shared/lib/status'
import { useJobsActions } from '../context'
import { isTargetActive, needsRunDialog, reportRunResult } from '../lib/script-run'

export function DeviceServicesSection() {
  const { deviceId } = useDevice()
  const { mode, devices } = useTower()
  const deviceOffline = devices.find((d) => d.id === deviceId)?.status !== 'online'
  const { selectJob, loadScriptIntoRunner, refresh: refreshJobs } = useJobsActions()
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
      <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-2 space-y-0 px-4 pb-3 sm:px-6">
        <CardTitle className="text-sm flex items-center gap-2">
          <ScrollText className="h-4 w-4 text-muted-foreground" />
          Scripts on this device
        </CardTitle>
        <Button asChild variant="ghost" size="sm">
          <Link to="/scripts">Fleet scripts</Link>
        </Button>
      </CardHeader>
      <CardContent className="space-y-2 px-4 sm:px-6">
        {scripts.map((script) => {
          const target = script.targets[0]
          if (!target) return null
          const isService = script.kind === 'service'
          const running = isTargetActive(target)
          const busy = busyKey?.startsWith(script.id) ?? false
          const hasOverride = Boolean(target.command_override || target.cwd_override)
          const effectiveCommand = target.command_override || script.command
          const health = healthStatusText({
            healthcheckCommand: script.healthcheck_command,
            healthcheckFailuresThreshold: script.healthcheck_failures,
            healthFailures: target.health_failures,
            healthError: target.health_error,
            lastHealthAt: target.last_health_at,
            lastRunAt: target.last_run_at,
          })

          return (
            <div
              key={script.id}
              className="flex flex-col gap-2 rounded-md border px-3 py-2.5 text-sm sm:flex-row sm:items-center sm:justify-between"
            >
              <div className="min-w-0 space-y-0.5 sm:flex-1">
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
                    target.status === 'backoff' && target.next_restart_at
                      ? `retry ${formatTimeUntil(target.next_restart_at)}`
                      : null,
                    target.last_run_at
                      ? `${target.status === 'running' || target.status === 'restarting' ? 'started' : 'last run'} ${formatRelativeTime(target.last_run_at)}`
                      : null,
                    target.consecutive_failures > 0 ? `${target.consecutive_failures} failures` : null,
                    health ? health.text : null,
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
                {health && target.health_error && (
                  <p
                    className={`text-xs truncate ${health.failing ? 'text-warning' : 'text-muted-foreground'}`}
                    title={target.health_error}
                  >
                    {target.health_error}
                  </p>
                )}
              </div>

              <div className="flex flex-wrap items-center justify-end gap-1">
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
                              deviceOffline
                                ? `Will restart ${script.name} when this device reconnects`
                                : `Restarting ${script.name}`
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
                            deviceOffline
                              ? `Will start ${script.name} when this device reconnects`
                              : `Starting ${script.name}`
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
                      if (needsRunDialog(script)) {
                        setRunModalScript(script)
                        return
                      }
                      void act(`${script.id}-run`, async () => {
                        const results = await runScript(script.id, [deviceId])
                        reportRunResult(results, script.name, { onStarted: selectJob })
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
          if (!runModalScript) return false
          const target = runModalScript
          let started = false
          await act(`${target.id}-run`, async () => {
            const results = await runScript(target.id, { device_ids: [deviceId], params })
            started = reportRunResult(results, target.name, { onStarted: selectJob })
          })
          return started
        }}
      />
    </Card>
  )
}
