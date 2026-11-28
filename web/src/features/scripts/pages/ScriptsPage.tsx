import { devicePath } from '@/app/navigation'
import { PageLayout } from '@/layouts'
import { EmptyState, SearchInput } from '@/shared/components'
import { formatRelativeTime } from '@/shared/lib/utils'
import {
  deleteScript,
  listScripts,
  restartScriptTarget,
  runScript,
  startScriptTarget,
  stopScriptTarget,
  useTower,
  type Script,
} from '@/shared/tower'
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
  Square,
  Trash2,
} from 'lucide-react'
import { useCallback, useEffect, useMemo, useState } from 'react'
import { Link } from 'react-router-dom'
import { toast } from 'sonner'
import { ScriptFormDialog } from '../components/ScriptFormDialog'
import { ScriptLogsDialog } from '../components/ScriptLogsDialog'

function statusVariant(status: string): 'success' | 'warning' | 'info' | 'destructive' | 'secondary' {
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

export function ScriptsPage() {
  const { mode, devices, connected, subscribeTopic } = useTower()
  const [scripts, setScripts] = useState<Script[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [filter, setFilter] = useState<'all' | 'service' | 'scheduled' | 'task'>('all')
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

  const deviceById = useMemo(() => new Map(devices.map((d) => [d.id, d])), [devices])

  const load = useCallback(
    async (showSpinner = false) => {
      if (mode !== 'tower') return
      if (showSpinner) setLoading(true)
      try {
        const list = await listScripts()
        setScripts(list)
        setError('')
      } catch (err) {
        setError(err instanceof Error ? err.message : 'Failed to load scripts')
      } finally {
        setLoading(false)
      }
    },
    [mode]
  )

  useEffect(() => {
    void load(true)
    return subscribeTopic('scripts', (event) => {
      if (event.type === 'script.updated' && event.script) {
        const updated = event.script
        setScripts((prev) => {
          const exists = prev.some((s) => s.id === updated.id)
          if (!exists) return [...prev, updated].sort((a, b) => a.name.localeCompare(b.name))
          return prev.map((s) => (s.id === updated.id ? updated : s))
        })
      } else if (event.type === 'script.deleted' && event.script_id) {
        setScripts((prev) => prev.filter((s) => s.id !== event.script_id))
      }
    })
  }, [load, connected, subscribeTopic])

  const visible = useMemo(() => {
    const q = query.trim().toLowerCase()
    return scripts.filter((s) => {
      if (filter === 'service' && s.kind !== 'service') return false
      if (filter === 'scheduled' && !(s.kind === 'task' && Boolean(s.schedule))) return false
      if (filter === 'task' && (s.kind !== 'task' || Boolean(s.schedule))) return false
      if (!q) return true
      return s.name.toLowerCase().includes(q) || s.command.toLowerCase().includes(q)
    })
  }, [scripts, filter, query])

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

  if (mode === 'standalone') {
    return (
      <PageLayout title="Scripts" description="Waiting for the control tower">
        <Card className="gap-0 py-0">
          <EmptyState
            icon={ScrollText}
            title="No control tower detected"
            description="Open the dashboard served by the Gloski master to manage fleet scripts and services."
          />
        </Card>
      </PageLayout>
    )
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

      {scripts.length > 0 && (
        <div className="mb-4 flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-2 w-full sm:w-auto">
            <SearchInput value={query} onChange={setQuery} placeholder="Search scripts…" className="w-full sm:w-64" />
            <Tabs
              value={filter}
              onValueChange={(v) => setFilter(v as 'all' | 'service' | 'scheduled' | 'task')}
              className="max-w-full"
            >
              <TabsList className="max-w-full overflow-x-auto">
                <TabsTrigger value="all">All ({scripts.length})</TabsTrigger>
                <TabsTrigger value="service">
                  Services ({scripts.filter((s) => s.kind === 'service').length})
                </TabsTrigger>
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
              script.kind === 'service' && !script.kill_on_agent_exit ? 'detached' : null,
            ].filter(Boolean)

            return (
              <Card key={script.id}>
                <CardHeader className="pb-3">
                  <div className="flex flex-wrap items-start justify-between gap-3">
                    <div className="min-w-0 space-y-1">
                      <CardTitle className="flex flex-wrap items-center gap-2 text-base">
                        <span>{script.name}</span>
                        {!script.enabled && <Badge variant="secondary">disabled</Badge>}
                      </CardTitle>
                      <p className="text-xs text-muted-foreground">{metaParts.join(' · ')}</p>
                      <p className="font-mono text-xs text-foreground/80 break-all line-clamp-2">{script.command}</p>
                    </div>

                    <div className="flex items-center gap-1">
                      {script.kind === 'task' && script.targets.length > 0 && (
                        <Button
                          size="sm"
                          variant="outline"
                          disabled={busyKey === `${script.id}-run-all`}
                          onClick={() =>
                            void runAction(`${script.id}-run-all`, async () => {
                              const results = await runScript(script.id)
                              const offline = results.filter((r) => r.status !== 'running').length
                              if (offline > 0) {
                                toast.warning(`Started on ${results.length - offline}/${results.length} devices`)
                              } else {
                                toast.success(`Running on ${results.length} device(s)`)
                              }
                            })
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

                <CardContent className="space-y-2">
                  {script.targets.length === 0 ? (
                    <p className="text-xs text-muted-foreground">No devices assigned.</p>
                  ) : (
                    script.targets.map((target) => {
                      const dev = deviceById.get(target.device_id)
                      const deviceName = dev?.name ?? target.device_id
                      const running =
                        target.status === 'running' || target.status === 'restarting' || target.status === 'backoff'
                      const actionBusy = busyKey?.startsWith(`${script.id}-${target.device_id}`) ?? false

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
                              <Badge variant={statusVariant(target.status)} className="text-[10px]">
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
                              {target.last_run_at && (
                                <span className="text-xs text-muted-foreground">
                                  {formatRelativeTime(target.last_run_at)}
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
                            {target.current_job_id && (
                              <Button
                                size="sm"
                                variant="ghost"
                                onClick={() =>
                                  setLogModal({
                                    open: true,
                                    deviceId: target.device_id,
                                    deviceName,
                                    jobId: target.current_job_id!,
                                    title: script.name,
                                  })
                                }
                              >
                                <FileText className="mr-1 h-3.5 w-3.5" />
                                Logs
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
                                        `Restarting on ${deviceName}`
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
                                      `Starting on ${deviceName}`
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
                                  void runAction(`${script.id}-${target.device_id}-run`, async () => {
                                    const results = await runScript(script.id, [target.device_id])
                                    const first = results[0]
                                    if (!first || first.status !== 'running') {
                                      toast.error(first?.error || `Failed to run on ${deviceName}`)
                                      return
                                    }
                                    toast.success(`Triggered on ${deviceName}`)
                                  })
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
    </PageLayout>
  )
}
