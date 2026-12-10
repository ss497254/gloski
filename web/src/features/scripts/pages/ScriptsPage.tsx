import { devicePath } from '@/app/navigation'
import { EmptyState, PageLayout, RunScriptDialog, SearchInput } from '@/shared/components'
import { formatRelativeTime, formatTimeUntil } from '@/shared/lib/utils'
import {
  deleteScript,
  restartScriptTarget,
  runScript,
  startScriptTarget,
  stopScriptTarget,
  useScriptLibrary,
  useTower,
  type Script,
} from '@/shared/tower'
import { healthStatusText, targetBadgeVariant } from '@/shared/lib/status'
import { Alert, AlertDescription } from '@/ui/alert'
import { Badge } from '@/ui/badge'
import { Button } from '@/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/ui/card'
import { Skeleton } from '@/ui/skeleton'
import { Tabs, TabsList, TabsTrigger } from '@/ui/tabs'
import {
  CircleAlert,
  FileText,
  Loader2,
  Pencil,
  Play,
  Plus,
  RefreshCw,
  RotateCw,
  ScrollText,
  Search,
  Square,
  Trash2,
} from 'lucide-react'
import { useCallback, useMemo, useState } from 'react'
import { Link } from 'react-router-dom'
import { toast } from 'sonner'
import { ScriptFormDialog } from '../components/ScriptFormDialog'
import { ScriptLogsDialog } from '../components/ScriptLogsDialog'

export function ScriptsPage() {
  const { devices } = useTower()
  const { scripts, loading, error, refresh } = useScriptLibrary()
  const [filter, setFilter] = useState<'all' | 'service' | 'scheduled' | 'task' | 'attention'>('all')
  const [query, setQuery] = useState('')
  const [formOpen, setFormOpen] = useState(false)
  const [editing, setEditing] = useState<Script | null>(null)
  const [busyKey, setBusyKey] = useState<string | null>(null)
  const [logModal, setLogModal] = useState<{
    open: boolean
    deviceId: string | null
    deviceName: string
    jobId: string | null
    title: string
  }>({ open: false, deviceId: null, deviceName: '', jobId: null, title: '' })
  const [runModal, setRunModal] = useState<{
    open: boolean
    script: Script | null
    deviceIds: string[]
    targetLabel: string
    busyId: string
  }>({ open: false, script: null, deviceIds: [], targetLabel: '', busyId: '' })

  const deviceById = useMemo(() => new Map(devices.map((d) => [d.id, d])), [devices])

  const load = useCallback((showSpinner = false) => refresh(showSpinner), [refresh])

  const needsAttention = useCallback(
    (s: Script) => s.targets.some((t) => t.status === 'crash_loop' || t.status === 'backoff'),
    []
  )

  const attentionStats = useMemo(() => {
    let crashLoop = 0
    let backoff = 0
    for (const s of scripts) {
      for (const t of s.targets) {
        if (t.status === 'crash_loop') crashLoop++
        if (t.status === 'backoff') backoff++
      }
    }
    return { crashLoop, backoff, scripts: scripts.filter(needsAttention).length }
  }, [scripts, needsAttention])

  const visible = useMemo(() => {
    const q = query.trim().toLowerCase()
    return scripts.filter((s) => {
      if (filter === 'service' && s.kind !== 'service') return false
      if (filter === 'scheduled' && !(s.kind === 'task' && Boolean(s.schedule))) return false
      if (filter === 'task' && (s.kind !== 'task' || Boolean(s.schedule))) return false
      if (filter === 'attention' && !needsAttention(s)) return false
      if (!q) return true
      return s.name.toLowerCase().includes(q) || s.command.toLowerCase().includes(q)
    })
  }, [scripts, filter, query, needsAttention])

  const runAction = async (key: string, fn: () => Promise<unknown>, okMessage?: string) => {
    setBusyKey(key)
    try {
      await fn()
      if (okMessage) toast.success(okMessage)
      await load(false)
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Operation failed')
    } finally {
      setBusyKey(null)
    }
  }

  const executeScriptRun = async (
    targetScript: Script,
    targetIds: string[],
    label: string,
    busyId: string,
    params?: Record<string, string>
  ): Promise<boolean> => {
    let started = false
    await runAction(busyId, async () => {
      const results = await runScript(targetScript.id, { device_ids: targetIds, params })
      if (targetIds.length === 1) {
        const first = results[0]
        if (!first) {
          toast.error(`Failed to run on ${label}`)
          return
        }
        if (first.status === 'skipped') {
          toast.warning(first.error || `Skipped on ${label}`)
          return
        }
        if (first.status !== 'running') {
          toast.error(first.error || `Failed to run on ${label}`)
          return
        }
        started = true
        toast.success(`Triggered on ${label}`)
        return
      }
      const runningCount = results.filter((r) => r.status === 'running').length
      started = runningCount > 0
      const failed = results.filter((r) => r.status !== 'running')
      if (failed.length > 0) {
        const details = failed
          .slice(0, 3)
          .map((r) => `${deviceById.get(r.device_id)?.name ?? r.device_id}: ${r.error || r.status}`)
          .join('; ')
        const extra = failed.length > 3 ? ` (+${failed.length - 3} more)` : ''
        toast.warning(`Started on ${runningCount}/${results.length} devices — ${details}${extra}`)
      } else {
        toast.success(`Running on ${results.length} device(s)`)
      }
    })
    return started
  }

  return (
    <PageLayout
      title="Scripts & Services"
      description="Reusable tasks, schedules, and managed services across your fleet"
      actions={
        <div className="flex items-center gap-2">
          <Button variant="outline" size="sm" onClick={() => void load(true)}>
            <RefreshCw className="mr-2 h-4 w-4" />
            Refresh
          </Button>
          <Button
            size="sm"
            onClick={() => {
              setEditing(null)
              setFormOpen(true)
            }}
          >
            <Plus className="mr-2 h-4 w-4" />
            New script
          </Button>
        </div>
      }
    >
      {error && (
        <Alert variant="destructive" className="mb-4">
          <CircleAlert />
          <AlertDescription>{error}</AlertDescription>
        </Alert>
      )}

      {attentionStats.crashLoop + attentionStats.backoff > 0 && (
        <Alert className="mb-4">
          <CircleAlert />
          <AlertDescription>
            {attentionStats.crashLoop + attentionStats.backoff} service{' '}
            {attentionStats.crashLoop + attentionStats.backoff === 1 ? 'target needs' : 'targets need'} attention
            {attentionStats.crashLoop > 0 ? ` — ${attentionStats.crashLoop} crash-looping` : ''}
            {attentionStats.backoff > 0
              ? `${attentionStats.crashLoop > 0 ? ',' : ' —'} ${attentionStats.backoff} backing off`
              : ''}
            .
            {filter !== 'attention' && (
              <>
                {' '}
                <button
                  type="button"
                  className="font-medium underline underline-offset-2"
                  onClick={() => setFilter('attention')}
                >
                  Show them
                </button>
              </>
            )}
          </AlertDescription>
        </Alert>
      )}

      {scripts.length > 0 && (
        <div className="mb-4 flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-2 w-full sm:w-auto">
            <SearchInput value={query} onChange={setQuery} placeholder="Search scripts…" className="w-full sm:w-64" />
            <Tabs
              value={filter}
              onValueChange={(v) => setFilter(v as 'all' | 'service' | 'scheduled' | 'task' | 'attention')}
              className="max-w-full"
            >
              <TabsList className="max-w-full overflow-x-auto">
                <TabsTrigger value="all">All ({scripts.length})</TabsTrigger>
                <TabsTrigger value="service">
                  Managed services ({scripts.filter((s) => s.kind === 'service').length})
                </TabsTrigger>
                <TabsTrigger value="attention">Attention ({attentionStats.scripts})</TabsTrigger>
                <TabsTrigger value="scheduled">
                  Scheduled ({scripts.filter((s) => s.kind === 'task' && Boolean(s.schedule)).length})
                </TabsTrigger>
                <TabsTrigger value="task">
                  Tasks ({scripts.filter((s) => s.kind === 'task' && !s.schedule).length})
                </TabsTrigger>
              </TabsList>
            </Tabs>
          </div>
        </div>
      )}

      {loading && scripts.length === 0 ? (
        <div className="space-y-3">
          <Skeleton className="h-32 w-full" />
          <Skeleton className="h-32 w-full" />
        </div>
      ) : visible.length === 0 ? (
        <Card className="gap-0 py-0">
          {error ? (
            <EmptyState
              icon={CircleAlert}
              title="Could not load scripts"
              description={error}
              action={
                <Button variant="outline" onClick={() => void load(true)}>
                  <RefreshCw className="mr-2 h-4 w-4" />
                  Retry
                </Button>
              }
            />
          ) : scripts.length > 0 ? (
            <EmptyState
              icon={Search}
              title="No scripts match"
              description="Try another search term or filter."
              action={
                <Button
                  variant="outline"
                  onClick={() => {
                    setQuery('')
                    setFilter('all')
                  }}
                >
                  Clear filters
                </Button>
              }
            />
          ) : (
            <EmptyState
              icon={ScrollText}
              title="No scripts yet"
              description="Create a managed service (restarted automatically if it exits) or a scheduled/on-demand task."
              action={
                <Button
                  onClick={() => {
                    setEditing(null)
                    setFormOpen(true)
                  }}
                >
                  <Plus className="mr-2 h-4 w-4" />
                  Create your first script
                </Button>
              }
            />
          )}
        </Card>
      ) : (
        <div className="space-y-4">
          {visible.map((script) => {
            const runningTargets = script.targets.filter(
              (t) => t.status === 'running' || t.status === 'restarting' || t.status === 'backoff'
            ).length
            const metaParts = [
              script.kind === 'service'
                ? `Service · ${runningTargets}/${script.targets.length} running · restart ${script.restart_policy}`
                : script.schedule
                  ? `Scheduled · ${script.schedule}`
                  : `Task · ${script.targets.length} device${script.targets.length === 1 ? '' : 's'}`,
              script.kind === 'task' && script.timeout_sec > 0 ? `timeout ${script.timeout_sec}s` : null,
              script.kind === 'task' && script.exclusive ? 'exclusive' : null,
              script.confirm_before_run ? 'confirm' : null,
              script.params?.length ? `${script.params.length} param${script.params.length === 1 ? '' : 's'}` : null,
            ].filter(Boolean)

            const notDesired = script.targets.flatMap((t) => {
              const devName = deviceById.get(t.device_id)?.name ?? t.device_id
              if (t.status === 'crash_loop') return [`crash-looping on ${devName} (×${t.consecutive_failures} failures)`]
              if (t.status === 'backoff') return [`backing off on ${devName}`]
              if (t.desired_state === 'running' && deviceById.get(t.device_id)?.status !== 'online' && t.status !== 'running')
                return [`waiting for ${devName} to reconnect`]
              return []
            })

            const triggerRun = (targetIds: string[], label: string, busyId: string) => {
              if (script.confirm_before_run || (script.params?.length ?? 0) > 0) {
                setRunModal({ open: true, script, deviceIds: targetIds, targetLabel: label, busyId })
                return
              }
              void executeScriptRun(script, targetIds, label, busyId)
            }

            return (
              <Card key={script.id}>
                <CardHeader className="px-4 pb-3 sm:px-6">
                  <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
                    <div className="min-w-0 space-y-1">
                      <CardTitle className="flex flex-wrap items-center gap-2 text-base">
                        <span>{script.name}</span>
                        {!script.enabled && <Badge variant="secondary">disabled</Badge>}
                      </CardTitle>
                      <p className="text-xs text-muted-foreground">{metaParts.join(' · ')}</p>
                      {script.kind === 'service' && notDesired.length > 0 && (
                        <p className="text-xs text-warning">Not as desired: {notDesired.join(' · ')}</p>
                      )}
                      <p className="font-mono text-xs text-foreground/80 break-all line-clamp-2">{script.command}</p>
                    </div>

                    <div className="flex items-center gap-1">
                      {script.kind === 'task' && script.targets.length > 0 && (
                        <Button
                          size="sm"
                          variant="outline"
                          disabled={busyKey === `${script.id}-run-all`}
                          onClick={() =>
                            triggerRun(
                              script.targets.map((t) => t.device_id),
                              'all assigned devices',
                              `${script.id}-run-all`
                            )
                          }
                        >
                          {busyKey === `${script.id}-run-all` ? (
                            <Loader2 className="mr-1.5 h-3.5 w-3.5 animate-spin" />
                          ) : (
                            <Play className="mr-1.5 h-3.5 w-3.5" />
                          )}
                          Run on all
                        </Button>
                      )}
                      <Button
                        size="icon-sm"
                        variant="ghost"
                        title="Edit script"
                        onClick={() => {
                          setEditing(script)
                          setFormOpen(true)
                        }}
                      >
                        <Pencil className="h-4 w-4" />
                      </Button>
                      <Button
                        size="icon-sm"
                        variant="ghost"
                        title="Delete script"
                        disabled={busyKey === `${script.id}-delete`}
                        onClick={() => {
                          if (!window.confirm(`Delete "${script.name}"?`)) return
                          void runAction(`${script.id}-delete`, () => deleteScript(script.id), `Deleted ${script.name}`)
                        }}
                      >
                        <Trash2 className="h-4 w-4 text-destructive" />
                      </Button>
                    </div>
                  </div>
                </CardHeader>

                <CardContent className="space-y-2 px-4 sm:px-6">
                  {script.targets.length === 0 ? (
                    <p className="text-xs text-muted-foreground">No devices assigned.</p>
                  ) : (
                    script.targets.map((target) => {
                      const dev = deviceById.get(target.device_id)
                      const deviceName = dev?.name ?? target.device_id
                      const running =
                        target.status === 'running' || target.status === 'restarting' || target.status === 'backoff'
                      const actionBusy = busyKey?.startsWith(`${script.id}-${target.device_id}`) ?? false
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
                          key={target.device_id}
                          className="flex flex-wrap items-center justify-between gap-2 rounded-md border px-3 py-2 text-sm"
                        >
                          <div className="min-w-0 flex-1 space-y-0.5">
                            <div className="flex flex-wrap items-center gap-2">
                              <Link to={devicePath(target.device_id, 'jobs')} className="font-medium hover:underline">
                                {deviceName}
                              </Link>
                              <Badge variant={targetBadgeVariant(target.status)} className="text-[10px]">
                                {target.status}
                              </Badge>
                              {(target.command_override || target.cwd_override) && (
                                <Badge variant="info" className="text-[10px]">
                                  override
                                </Badge>
                              )}
                              {target.last_status && (
                                <span className="text-xs text-muted-foreground">last: {target.last_status}</span>
                              )}
                              {target.status === 'backoff' && target.next_restart_at && (
                                <span className="text-xs text-muted-foreground">
                                  retry {formatTimeUntil(target.next_restart_at)}
                                </span>
                              )}
                              {target.consecutive_failures > 0 && (
                                <span className="text-xs text-muted-foreground">
                                  {target.consecutive_failures} failure{target.consecutive_failures === 1 ? '' : 's'}
                                </span>
                              )}
                              {health && (
                                <span
                                  className={health.failing ? 'text-xs text-warning' : 'text-xs text-muted-foreground'}
                                  title={target.health_error || undefined}
                                >
                                  {health.text}
                                </span>
                              )}
                              {target.last_run_at && (
                                <span className="text-xs text-muted-foreground">
                                  {target.status === 'running' || target.status === 'restarting'
                                    ? `started ${formatRelativeTime(target.last_run_at)}`
                                    : `last run ${formatRelativeTime(target.last_run_at)}`}
                                </span>
                              )}
                            </div>
                            {target.last_error && (
                              <p className="text-xs text-destructive truncate" title={target.last_error}>
                                {target.last_error}
                              </p>
                            )}
                          </div>

                          <div className="flex items-center gap-1">
                            {(target.current_job_id || target.last_job_id) && (
                              <Button
                                size="sm"
                                variant="ghost"
                                onClick={() =>
                                  setLogModal({
                                    open: true,
                                    deviceId: target.device_id,
                                    deviceName,
                                    jobId: (target.current_job_id || target.last_job_id)!,
                                    title: script.name,
                                  })
                                }
                              >
                                <FileText className="mr-1 h-3.5 w-3.5" />
                                {target.current_job_id ? 'Logs' : 'Last logs'}
                              </Button>
                            )}

                            {script.kind === 'service' ? (
                              running ? (
                                <>
                                  <Button
                                    size="sm"
                                    variant="outline"
                                    disabled={actionBusy || !script.enabled}
                                    title={!script.enabled ? 'Enable script before restarting' : undefined}
                                    onClick={() =>
                                      void runAction(
                                        `${script.id}-${target.device_id}-restart`,
                                        () => restartScriptTarget(script.id, target.device_id),
                                        dev && dev.status !== 'online'
                                          ? `Will restart on ${deviceName} when it reconnects`
                                          : `Restarting on ${deviceName}`
                                      )
                                    }
                                  >
                                    <RotateCw className="mr-1 h-3.5 w-3.5" />
                                    Restart
                                  </Button>
                                  <Button
                                    size="sm"
                                    variant="outline"
                                    disabled={actionBusy}
                                    onClick={() =>
                                      void runAction(
                                        `${script.id}-${target.device_id}-stop`,
                                        () => stopScriptTarget(script.id, target.device_id),
                                        `Stopping on ${deviceName}`
                                      )
                                    }
                                  >
                                    <Square className="mr-1 h-3.5 w-3.5" />
                                    Stop
                                  </Button>
                                </>
                              ) : (
                                <Button
                                  size="sm"
                                  variant="outline"
                                  disabled={actionBusy || !script.enabled}
                                  title={!script.enabled ? 'Enable script before starting' : undefined}
                                  onClick={() =>
                                    void runAction(
                                      `${script.id}-${target.device_id}-start`,
                                      () => startScriptTarget(script.id, target.device_id),
                                      dev && dev.status !== 'online'
                                        ? `Will start on ${deviceName} when it reconnects`
                                        : `Starting on ${deviceName}`
                                    )
                                  }
                                >
                                  <Play className="mr-1 h-3.5 w-3.5" />
                                  Start
                                </Button>
                              )
                            ) : (
                              <Button
                                size="sm"
                                variant="outline"
                                disabled={actionBusy}
                                onClick={() =>
                                  triggerRun([target.device_id], deviceName, `${script.id}-${target.device_id}-run`)
                                }
                              >
                                <Play className="mr-1 h-3.5 w-3.5" />
                                Run
                              </Button>
                            )}
                          </div>
                        </div>
                      )
                    })
                  )}
                </CardContent>
              </Card>
            )
          })}
        </div>
      )}

      <ScriptFormDialog
        open={formOpen}
        onOpenChange={setFormOpen}
        devices={devices}
        editing={editing}
        onSaved={() => load(false)}
      />

      <ScriptLogsDialog
        open={logModal.open}
        onOpenChange={(open) => setLogModal((prev) => ({ ...prev, open }))}
        deviceId={logModal.deviceId}
        deviceName={logModal.deviceName}
        jobId={logModal.jobId}
        title={logModal.title}
      />

      <RunScriptDialog
        open={runModal.open}
        onOpenChange={(open) => setRunModal((prev) => ({ ...prev, open }))}
        script={runModal.script}
        deviceIds={runModal.deviceIds}
        targetLabel={runModal.targetLabel}
        onConfirm={async (params) => {
          const targetScript = runModal.script
          if (!targetScript) return false
          return executeScriptRun(targetScript, runModal.deviceIds, runModal.targetLabel, runModal.busyId, params)
        }}
      />
    </PageLayout>
  )
}
