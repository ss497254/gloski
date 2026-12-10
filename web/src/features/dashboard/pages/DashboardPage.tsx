import { devicePath } from '@/app/navigation'
import {
  DeployDeviceDialog,
  EmptyState,
  HealthActionButton,
  PageLayout,
  StatusBadge,
  StatusDot,
  StatusMark,
  UsageBar,
} from '@/shared/components'
import { DiagnoseDialog } from '@/shared/components/DiagnoseDialog'
import { agentWantedLine } from '@/shared/lib/status'
import { cn, formatRelativeTime, formatUptime } from '@/shared/lib/utils'
import { useDashboardSummary, useMasterHealth, useTower } from '@/shared/tower'
import type { FleetDevice } from '@/shared/tower/types'
import { Badge } from '@/ui/badge'
import { Button } from '@/ui/button'
import { Card } from '@/ui/card'
import { Skeleton } from '@/ui/skeleton'
import {
  AlertTriangle,
  ArrowUpRight,
  FolderOpen,
  ListTodo,
  Plus,
  RefreshCw,
  ScrollText,
  Server,
  Terminal,
} from 'lucide-react'
import { memo, useEffect, useMemo, useState } from 'react'
import { Link } from 'react-router-dom'
import { toast } from 'sonner'

function DeviceCardComponent({ device }: { device: FleetDevice }) {
  const online = device.status === 'online'
  const stopped = device.deployment?.status === 'stopped'
  const statusKey = online ? 'online' : stopped ? 'stopped' : 'offline'
  const stats = device.stats
  const problem = !online && device.deployment?.status === 'failed' ? device.deployment.error : undefined

  return (
    <Card className="flex h-full flex-col justify-between gap-0 overflow-hidden py-0 transition-colors hover:border-primary/40">
      <div className="p-4">
        <Link to={devicePath(device.id)} className="group flex items-start justify-between gap-2">
          <div className="min-w-0">
            <div className="flex items-center gap-2">
              <StatusDot status={statusKey} />
              <h3 className="truncate font-semibold text-foreground group-hover:text-primary transition-colors">
                {device.name}
              </h3>
              {device.master && (
                <Badge
                  variant="outline"
                  className="border-primary/30 bg-primary/10 px-1.5 py-0 text-[10px] uppercase tracking-wider text-primary"
                >
                  Master
                </Badge>
              )}
            </div>
            <p className="mt-0.5 truncate text-xs text-muted-foreground">
              {device.platform || device.hostname || 'Linux'} ·{' '}
              {online && stats ? `up ${formatUptime(stats.uptime)}` : stopped ? 'stopped' : 'offline'}
            </p>
            {agentWantedLine(device) && (
              <p className="mt-0.5 truncate text-[11px] text-muted-foreground">{agentWantedLine(device)}</p>
            )}
          </div>
          <ArrowUpRight className="size-4 shrink-0 text-muted-foreground transition-colors group-hover:text-primary" />
        </Link>

        {online && stats ? (
          <div className="mt-3.5 space-y-2">
            <UsageBar label="cpu" value={stats.cpu.usage_percent} />
            <UsageBar label="mem" value={stats.memory.used_percent} />
          </div>
        ) : (
          <div className="mt-4 rounded-md bg-muted/50 px-3 py-2.5 text-xs text-muted-foreground">
            <p className={cn('line-clamp-2', problem && 'text-destructive')}>
              {problem || device.offline_reason || 'Agent is not connected.'}
            </p>
            {device.last_seen && (
              <p className="mt-1 text-[11px] opacity-80">Last seen {formatRelativeTime(device.last_seen)}</p>
            )}
          </div>
        )}
      </div>

      <div className="grid grid-cols-3 divide-x divide-border border-t border-border bg-muted/20 text-xs">
        <Link
          to={devicePath(device.id, 'terminal')}
          className="flex items-center justify-center gap-1.5 py-2 text-muted-foreground transition-colors hover:bg-accent hover:text-foreground"
        >
          <Terminal className="size-3.5" />
          Terminal
        </Link>
        <Link
          to={devicePath(device.id, 'files')}
          className="flex items-center justify-center gap-1.5 py-2 text-muted-foreground transition-colors hover:bg-accent hover:text-foreground"
        >
          <FolderOpen className="size-3.5" />
          Files
        </Link>
        <Link
          to={devicePath(device.id, 'jobs')}
          className="flex items-center justify-center gap-1.5 py-2 text-muted-foreground transition-colors hover:bg-accent hover:text-foreground"
        >
          <ListTodo className="size-3.5" />
          Jobs
        </Link>
      </div>
    </Card>
  )
}

// Memoized: unchanged devices keep object identity across stats ticks.
const DeviceCard = memo(DeviceCardComponent)

export function DashboardPage() {
  const { mode, devices, info, subscribeTopic } = useTower()
  const { result: health, refresh: refreshHealth } = useMasterHealth()
  const { summary, loading, refreshing, error, refresh } = useDashboardSummary({
    enabled: mode === 'tower',
    refreshEvery: 10000,
  })
  const [deployOpen, setDeployOpen] = useState(false)
  const [diagnoseId, setDiagnoseId] = useState<string | null>(null)
  const reloadAll = () => {
    void refresh(true)
    void refreshHealth()
  }

  const deviceById = useMemo(() => new Map(devices.map((d) => [d.id, d])), [devices])

  useEffect(() => {
    if (mode !== 'tower') return
    const unsubStats = subscribeTopic?.('fleet:stats', () => {})
    return () => unsubStats?.()
  }, [mode, subscribeTopic])

  useEffect(() => {
    if (error) toast.error(error)
  }, [error])

  if (mode === 'loading') {
    return (
      <PageLayout title="Dashboard" description="Connecting to the control tower…">
        <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
          {[0, 1, 2].map((index) => (
            <Skeleton key={index} className="h-44 w-full" />
          ))}
        </div>
      </PageLayout>
    )
  }

  const online = summary?.online ?? devices.filter((device) => device.status === 'online').length
  const issues = summary?.issues ?? []
  const masterHasProblem = health?.status === 'warning' || health?.status === 'critical'
  const hasAttention = issues.length > 0 || masterHasProblem

  return (
    <PageLayout
      title="Dashboard"
      description={`${online} of ${devices.length} online${info?.name ? ` · ${info.name}` : ''}`}
      actions={
        <div className="flex items-center gap-2">
          <Button
            variant="outline"
            size="sm"
            onClick={() => {
              void refresh(true)
              void refreshHealth()
            }}
            disabled={refreshing}
          >
            <RefreshCw className={cn('mr-2 h-4 w-4', refreshing && 'animate-spin')} />
            Refresh
          </Button>
          <Button size="sm" onClick={() => setDeployOpen(true)}>
            <Plus className="mr-2 h-4 w-4" />
            Deploy agent
          </Button>
        </div>
      }
    >
      {/* Only surface alerts when something actually needs attention */}
      {hasAttention && (
        <Card
          className={cn(
            'mb-6 gap-0 overflow-hidden py-0',
            health?.status === 'critical' || issues.some((i) => i.severity === 'error')
              ? 'border-destructive/40'
              : 'border-warning/40'
          )}
        >
          <header className="flex items-center justify-between border-b border-border/70 bg-muted/30 px-4 py-2.5">
            <div className="flex items-center gap-2 text-sm font-medium">
              <AlertTriangle
                className={cn(
                  'size-4',
                  health?.status === 'critical' || issues.some((i) => i.severity === 'error')
                    ? 'text-destructive'
                    : 'text-warning'
                )}
              />
              <span>Needs attention</span>
              <Badge variant="secondary" className="px-1.5 py-0 text-[10px] tabular-nums">
                {issues.length + (masterHasProblem ? 1 : 0)}
              </Badge>
            </div>
            <Link to="/health" className="flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground">
              Diagnostics
              <ArrowUpRight className="size-3.5" />
            </Link>
          </header>
          <div className="divide-y divide-border/70">
            {masterHasProblem && (
              <Link
                to="/health"
                className="flex items-center justify-between gap-3 px-4 py-2.5 text-xs hover:bg-muted/40 transition-colors"
              >
                <div className="flex items-center gap-2.5 min-w-0">
                  <StatusMark tone={health?.status === 'critical' ? 'destructive' : 'warning'} />
                  <span className="font-medium text-foreground truncate">
                    Master self-test reported {health?.status}
                  </span>
                </div>
                <span className="shrink-0 text-muted-foreground">Inspect →</span>
              </Link>
            )}
            {issues.slice(0, 4).map((issue) => {
              const target =
                issue.action?.kind === 'navigate' || issue.action?.kind === 'open_logs'
                  ? (issue.action.target ?? '/health')
                  : issue.device_id
                    ? devicePath(issue.device_id)
                    : '/health'
              const tone = issue.severity === 'error' ? 'destructive' : issue.severity === 'info' ? 'info' : 'warning'
              return (
                <div
                  key={issue.id}
                  className="flex items-center justify-between gap-3 px-4 py-2.5 text-xs transition-colors hover:bg-muted/40"
                >
                  <Link to={target} className="flex min-w-0 items-center gap-2.5">
                    <StatusMark tone={tone} />
                    <div className="min-w-0 sm:flex sm:items-baseline sm:gap-2">
                      <span className="block truncate font-medium text-foreground sm:shrink-0">{issue.title}</span>
                      <span className="block truncate text-muted-foreground">{issue.detail}</span>
                    </div>
                  </Link>
                  {issue.action ? (
                    <HealthActionButton
                      action={issue.action}
                      onDiagnose={setDiagnoseId}
                      onDone={reloadAll}
                      className="shrink-0"
                    />
                  ) : (
                    <Link to={target} className="shrink-0 text-muted-foreground">
                      Open →
                    </Link>
                  )}
                </div>
              )
            })}
          </div>
        </Card>
      )}

      {/* Devices front and center */}
      <section>
        <div className="mb-3 flex items-center justify-between">
          <h2 className="text-sm font-semibold text-foreground">Devices</h2>
          <Link to="/devices" className="flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground">
            Manage all
            <ArrowUpRight className="size-3" />
          </Link>
        </div>
        {devices.length === 0 ? (
          <Card className="gap-0 py-0">
            <EmptyState
              icon={Server}
              title="No devices yet"
              description="Deploy an agent to a machine on your tailnet, or wait for the master device to appear."
              action={
                <Button onClick={() => setDeployOpen(true)}>
                  <Plus className="mr-2 h-4 w-4" />
                  Deploy agent
                </Button>
              }
            />
          </Card>
        ) : (
          <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
            {devices.map((device) => (
              <DeviceCard key={device.id} device={device} />
            ))}
          </div>
        )}
      </section>

      {/* Recent jobs across the fleet */}
      {summary && summary.recent_jobs.length > 0 && (
        <Card className="mt-6 gap-0 overflow-hidden py-0">
          <header className="flex items-center justify-between border-b border-border px-4 py-3">
            <h2 className="flex items-center gap-2 text-sm font-semibold text-foreground">
              <ListTodo className="size-4 text-muted-foreground" />
              Recent jobs
            </h2>
            <Link to="/scripts" className="flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground">
              <ScrollText className="size-3.5" />
              Scripts & Services
            </Link>
          </header>
          <div className="divide-y divide-border/70">
            {summary.recent_jobs.slice(0, 8).map((job) => {
              const devName = deviceById.get(job.device_id)?.name ?? job.device_id
              return (
                <Link
                  key={job.id}
                  to={`${devicePath(job.device_id, 'jobs')}?job=${encodeURIComponent(job.id)}`}
                  className="flex items-center gap-3 px-4 py-2.5 text-xs hover:bg-muted/40 transition-colors"
                >
                  <StatusBadge
                    status={job.status}
                    className="min-w-[4.5rem] justify-center px-1.5 py-0 text-[10px] uppercase tracking-wider"
                  />
                  <Badge variant="outline" className="shrink-0 font-normal">
                    {devName}
                  </Badge>
                  <code className="min-w-0 flex-1 truncate font-mono text-foreground/80">
                    {job.command.replace(/\s+/g, ' ').trim()}
                  </code>
                  <span className="shrink-0 text-muted-foreground">{formatRelativeTime(job.created_at)}</span>
                </Link>
              )
            })}
          </div>
        </Card>
      )}

      <DeployDeviceDialog open={deployOpen} onOpenChange={setDeployOpen} onDeployed={() => void refresh()} />
      <DiagnoseDialog
        deviceId={diagnoseId ?? ''}
        deviceName={devices.find((d) => d.id === diagnoseId)?.name ?? 'device'}
        open={diagnoseId !== null}
        onOpenChange={(open) => {
          if (!open) setDiagnoseId(null)
        }}
      />
      {loading && <span className="sr-only">Loading dashboard…</span>}
    </PageLayout>
  )
}
