import { devicePath } from '@/app/navigation'
import {
  DeployDeviceDialog,
  EmptyState,
  PageLayout,
  SearchInput,
  StatusBadge,
  StatusDot,
  UsageBar,
} from '@/shared/components'
import { cn, formatBytes, formatRelativeTime, formatUptime } from '@/shared/lib/utils'
import { useTower } from '@/shared/tower'
import type { FleetDevice } from '@/shared/tower/types'
import { Alert, AlertDescription } from '@/ui/alert'
import { Badge } from '@/ui/badge'
import { Button } from '@/ui/button'
import { Card } from '@/ui/card'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/ui/dropdown-menu'
import { NativeSelect, NativeSelectOption } from '@/ui/native-select'
import { Skeleton } from '@/ui/skeleton'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/ui/table'
import { Tabs, TabsList, TabsTrigger } from '@/ui/tabs'
import {
  ArrowUpRight,
  CircleAlert,
  FolderOpen,
  ListTodo,
  MoreHorizontal,
  Play,
  Plus,
  RefreshCw,
  RotateCw,
  Square,
  Stethoscope,
  Terminal,
  Trash2,
  Wifi,
} from 'lucide-react'
import { useEffect, useMemo, useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { DiagnoseDialog } from '../components/DiagnoseDialog'
import { useDeviceActions } from '../hooks/useDeviceActions'
import { sortDevices, type DeviceSort } from '../lib/table'

/** Render one layout at a time; both variants mount a DiagnoseDialog per device. */
function useIsDesktop(): boolean {
  const [isDesktop, setIsDesktop] = useState(() =>
    typeof window !== 'undefined' && typeof window.matchMedia === 'function'
      ? window.matchMedia('(min-width: 768px)').matches
      : true
  )
  useEffect(() => {
    if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return
    const query = window.matchMedia('(min-width: 768px)')
    const onChange = () => setIsDesktop(query.matches)
    onChange()
    query.addEventListener?.('change', onChange)
    return () => query.removeEventListener?.('change', onChange)
  }, [])
  return isDesktop
}

function DeviceActionBar({
  device,
  busy,
  run,
  onDiagnose,
}: {
  device: FleetDevice
  busy: boolean
  run: (action: 'start' | 'stop' | 'restart' | 'remove' | 'trust') => Promise<void>
  onDiagnose: () => void
}) {
  const navigate = useNavigate()
  const online = device.status === 'online'

  return (
    <div className="flex items-center justify-end gap-1">
      {!online && device.managed && (
        <Button
          variant="outline"
          size="sm"
          className="mr-1 h-7 px-2 text-xs"
          disabled={busy}
          onClick={() => void run('start')}
        >
          {busy ? <RefreshCw className="mr-1 h-3 w-3 animate-spin" /> : <Play className="mr-1 h-3 w-3" />}
          Start
        </Button>
      )}
      <Button asChild variant="ghost" size="icon-sm" title={`Terminal on ${device.name}`}>
        <Link to={devicePath(device.id, 'terminal')} aria-label={`Terminal on ${device.name}`}>
          <Terminal className="h-4 w-4" />
        </Link>
      </Button>
      <Button asChild variant="ghost" size="icon-sm" title={`Files on ${device.name}`}>
        <Link to={devicePath(device.id, 'files')} aria-label={`Files on ${device.name}`}>
          <FolderOpen className="h-4 w-4" />
        </Link>
      </Button>
      <Button asChild variant="ghost" size="icon-sm" title={`Jobs on ${device.name}`}>
        <Link to={devicePath(device.id, 'jobs')} aria-label={`Jobs on ${device.name}`}>
          <ListTodo className="h-4 w-4" />
        </Link>
      </Button>

      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button variant="ghost" size="icon-sm" aria-label={`More actions for ${device.name}`}>
            <MoreHorizontal className="h-4 w-4" />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="w-48">
          <DropdownMenuItem onClick={() => navigate(devicePath(device.id))}>
            <ArrowUpRight className="mr-2 h-4 w-4" />
            Overview
          </DropdownMenuItem>
          <DropdownMenuItem onClick={onDiagnose}>
            <Stethoscope className="mr-2 h-4 w-4" />
            Diagnose
          </DropdownMenuItem>
          {(device.managed || (online && !device.master)) && <DropdownMenuSeparator />}
          {device.managed && online && (
            <DropdownMenuItem disabled={busy} onClick={() => void run('restart')}>
              <RotateCw className="mr-2 h-4 w-4" />
              Restart agent
            </DropdownMenuItem>
          )}
          {(device.managed || (online && !device.master)) && (
            <DropdownMenuItem disabled={busy} onClick={() => void run(online ? 'stop' : 'start')}>
              {online ? (
                <>
                  <Square className="mr-2 h-4 w-4" />
                  Stop agent
                </>
              ) : (
                <>
                  <Play className="mr-2 h-4 w-4" />
                  Install / Start agent
                </>
              )}
            </DropdownMenuItem>
          )}
          <DropdownMenuSeparator />
          <DropdownMenuItem
            disabled={busy}
            onClick={() => void run('remove')}
            className="text-destructive focus:text-destructive"
          >
            <Trash2 className="mr-2 h-4 w-4" />
            Remove device
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
    </div>
  )
}

function DeviceRow({ device }: { device: FleetDevice }) {
  const { run, busy } = useDeviceActions(device)
  const [diagnoseOpen, setDiagnoseOpen] = useState(false)

  const online = device.status === 'online'
  const stats = device.stats
  const problem = !online && device.deployment?.status === 'failed' ? device.deployment.error : undefined
  const hostKeyChanged = problem?.includes('host key changed') ?? false
  const stopped = device.deployment?.status === 'stopped'
  const status = online ? 'online' : stopped ? 'stopped' : 'offline'

  return (
    <>
      <TableRow>
        <TableCell className="px-4 py-3">
          <div className="flex items-center gap-3">
            <StatusDot status={status} />
            <div className="min-w-0">
              <p className="flex items-center gap-2 truncate text-sm font-medium text-foreground">
                <Link to={devicePath(device.id)} className="truncate hover:underline focus-visible:underline">
                  {device.name}
                </Link>
                {device.master && (
                  <Badge
                    variant="outline"
                    className="border-primary/30 bg-primary/10 px-1.5 py-0 text-[10px] uppercase tracking-wider text-primary"
                  >
                    Master
                  </Badge>
                )}
              </p>
              <p className="truncate text-xs text-muted-foreground">
                {[device.platform, device.hostname].filter(Boolean).join(' · ') || 'Linux device'}
              </p>
              {problem && (
                <p className="mt-1 max-w-md whitespace-normal text-xs text-destructive">
                  {problem}
                  {hostKeyChanged && (
                    <Button
                      variant="outline"
                      size="sm"
                      className="ml-2 h-6 px-2 text-xs"
                      disabled={busy}
                      onClick={() => void run('trust')}
                    >
                      Trust new key
                    </Button>
                  )}
                </p>
              )}
              {!online && !problem && (
                <p className="mt-1 max-w-md whitespace-normal text-xs text-muted-foreground">
                  {device.offline_reason || 'No live agent session'}
                  {device.offline_since
                    ? ` · offline ${formatRelativeTime(device.offline_since)}`
                    : device.last_seen
                      ? ` · last seen ${formatRelativeTime(device.last_seen)}`
                      : ''}
                </p>
              )}
            </div>
          </div>
        </TableCell>
        <TableCell className="px-4 py-3">
          <StatusBadge status={status} label={online ? 'Online' : stopped ? 'Stopped' : 'Offline'} />
        </TableCell>
        <TableCell className="px-4 py-3">
          {online && stats ? (
            <div className="space-y-1.5 min-w-28">
              <UsageBar label="cpu" value={stats.cpu.usage_percent} />
              <UsageBar label="mem" value={stats.memory.used_percent} />
            </div>
          ) : (
            <span className="text-xs text-muted-foreground">—</span>
          )}
        </TableCell>
        <TableCell className="px-4 py-3 font-mono text-xs text-muted-foreground">
          {online && stats ? (
            <>
              <div className="text-success">↓ {formatBytes(stats.network.rx_rate)}/s</div>
              <div className="text-info">↑ {formatBytes(stats.network.tx_rate)}/s</div>
            </>
          ) : (
            '—'
          )}
        </TableCell>
        <TableCell className="px-4 py-3 font-mono text-xs text-muted-foreground">
          {online && stats ? formatUptime(stats.uptime) : formatRelativeTime(device.last_seen)}
        </TableCell>
        <TableCell className="px-4 py-3">
          <DeviceActionBar device={device} busy={busy} run={run} onDiagnose={() => setDiagnoseOpen(true)} />
        </TableCell>
      </TableRow>
      <DiagnoseDialog
        deviceId={device.id}
        deviceName={device.name}
        open={diagnoseOpen}
        onOpenChange={setDiagnoseOpen}
      />
    </>
  )
}

function DeviceMobileCard({ device }: { device: FleetDevice }) {
  const { run, busy } = useDeviceActions(device)
  const [diagnoseOpen, setDiagnoseOpen] = useState(false)

  const online = device.status === 'online'
  const stats = device.stats
  const problem = !online && device.deployment?.status === 'failed' ? device.deployment.error : undefined
  const hostKeyChanged = problem?.includes('host key changed') ?? false
  const stopped = device.deployment?.status === 'stopped'
  const status = online ? 'online' : stopped ? 'stopped' : 'offline'

  return (
    <>
      <Card className="gap-0 p-3.5">
        <div className="flex items-start justify-between gap-2">
          <div className="min-w-0">
            <div className="flex items-center gap-2">
              <StatusDot status={status} />
              <Link to={devicePath(device.id)} className="truncate text-sm font-semibold hover:underline">
                {device.name}
              </Link>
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
              {[
                device.platform || device.hostname || 'Linux',
                online && stats ? `up ${formatUptime(stats.uptime)}` : null,
              ]
                .filter(Boolean)
                .join(' · ')}
            </p>
          </div>
          <StatusBadge status={status} label={online ? 'Online' : stopped ? 'Stopped' : 'Offline'} />
        </div>

        {online && stats ? (
          <div className="mt-3 space-y-1.5">
            <UsageBar label="cpu" value={stats.cpu.usage_percent} />
            <UsageBar label="mem" value={stats.memory.used_percent} />
          </div>
        ) : (
          <div className="mt-2.5 text-xs text-muted-foreground">
            <p className={cn(problem && 'text-destructive')}>
              {problem || device.offline_reason || 'No live agent session'}
            </p>
            {hostKeyChanged && (
              <Button
                variant="outline"
                size="sm"
                className="mt-1.5 h-7 px-2 text-xs"
                disabled={busy}
                onClick={() => void run('trust')}
              >
                Trust new key
              </Button>
            )}
          </div>
        )}

        <div className="mt-3 flex items-center justify-between border-t border-border/60 pt-2">
          <span className="font-mono text-[11px] text-muted-foreground">
            {online && stats
              ? `↓ ${formatBytes(stats.network.rx_rate)}/s · ↑ ${formatBytes(stats.network.tx_rate)}/s`
              : formatRelativeTime(device.last_seen)}
          </span>
          <DeviceActionBar device={device} busy={busy} run={run} onDiagnose={() => setDiagnoseOpen(true)} />
        </div>
      </Card>
      <DiagnoseDialog
        deviceId={device.id}
        deviceName={device.name}
        open={diagnoseOpen}
        onOpenChange={setDiagnoseOpen}
      />
    </>
  )
}

export function DevicesPage() {
  const { mode, info, devices, error, refresh, subscribeTopic } = useTower()
  const isDesktop = useIsDesktop()
  const [deployOpen, setDeployOpen] = useState(false)

  useEffect(() => {
    if (mode !== 'tower' || !subscribeTopic) return
    return subscribeTopic('fleet:stats', () => {})
  }, [mode, subscribeTopic])
  const [refreshing, setRefreshing] = useState(false)
  const [search, setSearch] = useState('')
  const [statusFilter, setStatusFilter] = useState<'all' | 'online' | 'offline'>('all')
  const [sort, setSort] = useState<DeviceSort>('name')

  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase()
    const matching = devices.filter((device) => {
      if (statusFilter === 'online' && device.status !== 'online') return false
      if (statusFilter === 'offline' && device.status === 'online') return false
      if (!q) return true
      return (
        device.name.toLowerCase().includes(q) ||
        device.hostname?.toLowerCase().includes(q) ||
        device.platform?.toLowerCase().includes(q)
      )
    })
    return sortDevices(matching, sort)
  }, [devices, search, statusFilter, sort])

  if (mode === 'loading') {
    return (
      <PageLayout title="Devices" description="Connecting to the control tower…">
        <Card className="gap-0 py-0 p-4">
          {[0, 1, 2].map((index) => (
            <Skeleton key={index} className="mb-2 h-12 w-full last:mb-0" />
          ))}
        </Card>
      </PageLayout>
    )
  }

  const online = devices.filter((device) => device.status === 'online').length
  const deployDisabled = !info?.deploy_available

  return (
    <PageLayout
      title="Devices"
      description={`${online} of ${devices.length} online${info?.name ? ` · ${info.name}` : ''}`}
      actions={
        <div className="flex items-center gap-2">
          <Button
            variant="outline"
            size="sm"
            onClick={async () => {
              setRefreshing(true)
              try {
                await refresh()
              } finally {
                setRefreshing(false)
              }
            }}
          >
            <RefreshCw className={cn('mr-2 h-4 w-4', refreshing && 'animate-spin')} />
            Refresh
          </Button>
          <Button
            size="sm"
            onClick={() => setDeployOpen(true)}
            disabled={deployDisabled}
            title={deployDisabled ? "The master has no agent builds; run 'make build'" : undefined}
          >
            <Plus className="mr-2 h-4 w-4" />
            Deploy agent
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

      {devices.length === 0 ? (
        <Card className="gap-0 py-0">
          <EmptyState
            icon={Wifi}
            title="No devices yet"
            description="Deploy gloski-agent to a machine on your tailnet. The master installs it over SSH and keeps it running from then on."
            action={
              <Button onClick={() => setDeployOpen(true)} disabled={deployDisabled}>
                <Plus className="mr-2 h-4 w-4" />
                Deploy your first agent
              </Button>
            }
          />
        </Card>
      ) : (
        <div className="space-y-3">
          {/* Search & filter bar */}
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-2 w-full sm:w-auto">
              <SearchInput
                value={search}
                onChange={setSearch}
                placeholder="Filter devices…"
                className="w-full sm:w-64"
              />
              <Tabs
                value={statusFilter}
                onValueChange={(v) => setStatusFilter(v as 'all' | 'online' | 'offline')}
                className="max-w-full"
              >
                <TabsList className="max-w-full overflow-x-auto">
                  <TabsTrigger value="all">All ({devices.length})</TabsTrigger>
                  <TabsTrigger value="online">Online ({online})</TabsTrigger>
                  <TabsTrigger value="offline">Offline ({devices.length - online})</TabsTrigger>
                </TabsList>
              </Tabs>
            </div>
            <div className="flex items-center gap-2">
              <span className="text-xs text-muted-foreground">Sort</span>
              <NativeSelect value={sort} onChange={(e) => setSort(e.target.value as DeviceSort)} className="w-32 h-8">
                <NativeSelectOption value="name">Name</NativeSelectOption>
                <NativeSelectOption value="status">Status</NativeSelectOption>
                <NativeSelectOption value="uptime">Uptime</NativeSelectOption>
                <NativeSelectOption value="seen">Last seen</NativeSelectOption>
              </NativeSelect>
            </div>
          </div>

          {!isDesktop && (
            <div className="space-y-3 md:hidden">
              {filtered.length === 0 ? (
                <Card className="p-6 text-center text-sm text-muted-foreground">No devices match your filter.</Card>
              ) : (
                filtered.map((device) => <DeviceMobileCard key={device.id} device={device} />)
              )}
            </div>
          )}

          {isDesktop && (
            <Card className="hidden md:block gap-0 overflow-hidden py-0">
              <div className="overflow-auto">
                <Table className="min-w-[820px]">
                  <TableHeader className="bg-muted/50 hover:bg-muted/50">
                    <TableRow>
                      <TableHead className="px-4 py-2.5 text-[11px] uppercase tracking-wider text-muted-foreground">
                        Device
                      </TableHead>
                      <TableHead className="px-4 py-2.5 text-[11px] uppercase tracking-wider text-muted-foreground">
                        Status
                      </TableHead>
                      <TableHead className="px-4 py-2.5 text-[11px] uppercase tracking-wider text-muted-foreground">
                        Usage
                      </TableHead>
                      <TableHead className="px-4 py-2.5 text-[11px] uppercase tracking-wider text-muted-foreground">
                        Network
                      </TableHead>
                      <TableHead className="px-4 py-2.5 text-[11px] uppercase tracking-wider text-muted-foreground">
                        Uptime / Seen
                      </TableHead>
                      <TableHead className="px-4 py-2.5 text-right text-[11px] uppercase tracking-wider text-muted-foreground">
                        Actions
                      </TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {filtered.length === 0 ? (
                      <TableRow>
                        <TableCell colSpan={6} className="px-4 py-8 text-center text-sm text-muted-foreground">
                          No devices match your filter.
                        </TableCell>
                      </TableRow>
                    ) : (
                      filtered.map((device) => <DeviceRow key={device.id} device={device} />)
                    )}
                  </TableBody>
                </Table>
              </div>
            </Card>
          )}
        </div>
      )}

      <DeployDeviceDialog open={deployOpen} onOpenChange={setDeployOpen} onDeployed={refresh} />
    </PageLayout>
  )
}
