/**
 * One device as a desktop table row and as a phone card, plus their shared
 * action bar. Both layouts mount the same hooks (react-compiler-safe via
 * useDeviceRowState) and a DiagnoseDialog; DevicesPage renders one layout
 * at a time by viewport.
 */
import { devicePath } from '@/app/navigation'
import { StatusBadge, StatusDot, UsageBar } from '@/shared/components'
import { agentWantedLine } from '@/shared/lib/status'
import { cn, formatBytes, formatRelativeTime, formatUptime } from '@/shared/lib/utils'
import type { FleetDevice } from '@/shared/tower/types'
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
import { TableCell, TableRow } from '@/ui/table'
import {
  ArrowUpRight,
  FolderOpen,
  ListTodo,
  MoreHorizontal,
  Play,
  RefreshCw,
  RotateCw,
  Square,
  Stethoscope,
  Terminal,
  Trash2,
} from 'lucide-react'
import { memo, useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { DiagnoseDialog } from '@/shared/components/DiagnoseDialog'
import { useDeviceActions } from '../hooks/useDeviceActions'
import { useDeviceViewState } from '../hooks/useDeviceViewState'

/**
 * The state both layouts need per device: actions, view state, the diagnose
 * dialog flag, and the status badge label derived from them. One hook so
 * the row and the card cannot drift apart.
 */
function useDeviceRowState(device: FleetDevice) {
  const { run, busy } = useDeviceActions(device)
  const [diagnoseOpen, setDiagnoseOpen] = useState(false)
  const view = useDeviceViewState(device)
  return {
    run,
    busy,
    diagnoseOpen,
    setDiagnoseOpen,
    ...view,
    statusLabel: view.online ? 'Online' : view.stopped ? 'Stopped' : 'Offline',
  }
}

function MasterBadge() {
  return (
    <Badge
      variant="outline"
      className="border-primary/30 bg-primary/10 px-1.5 py-0 text-[10px] uppercase tracking-wider text-primary"
    >
      Master
    </Badge>
  )
}

function TrustKeyButton({ busy, onTrust, className }: { busy: boolean; onTrust: () => void; className: string }) {
  return (
    <Button variant="outline" size="sm" className={className} disabled={busy} onClick={onTrust}>
      Trust new key
    </Button>
  )
}

/** CPU + memory usage bars, shared by the row and the card. */
function UsageBars({
  cpuPercent,
  memPercent,
  className,
}: {
  cpuPercent: number
  memPercent: number
  className: string
}) {
  return (
    <div className={className}>
      <UsageBar label="cpu" value={cpuPercent} />
      <UsageBar label="mem" value={memPercent} />
    </div>
  )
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

function DeviceRowComponent({ device }: { device: FleetDevice }) {
  const { run, busy, diagnoseOpen, setDiagnoseOpen, online, stats, problem, hostKeyChanged, status, statusLabel } =
    useDeviceRowState(device)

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
                {device.master && <MasterBadge />}
              </p>
              <p className="truncate text-xs text-muted-foreground">
                {[device.platform, device.hostname].filter(Boolean).join(' · ') || 'Linux device'}
              </p>
              {agentWantedLine(device) && (
                <p className="truncate text-[11px] text-muted-foreground">{agentWantedLine(device)}</p>
              )}
              {problem && (
                <p className="mt-1 max-w-md whitespace-normal text-xs text-destructive">
                  {problem}
                  {hostKeyChanged && (
                    <TrustKeyButton busy={busy} className="ml-2 h-6 px-2 text-xs" onTrust={() => void run('trust')} />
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
          <StatusBadge status={status} label={statusLabel} />
        </TableCell>
        <TableCell className="px-4 py-3">
          {online && stats ? (
            <UsageBars
              className="space-y-1.5 min-w-28"
              cpuPercent={stats.cpu.usage_percent}
              memPercent={stats.memory.used_percent}
            />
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

function DeviceMobileCardComponent({ device }: { device: FleetDevice }) {
  const { run, busy, diagnoseOpen, setDiagnoseOpen, online, stats, problem, hostKeyChanged, status, statusLabel } =
    useDeviceRowState(device)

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
              {device.master && <MasterBadge />}
            </div>
            <p className="mt-0.5 truncate text-xs text-muted-foreground">
              {[
                device.platform || device.hostname || 'Linux',
                online && stats ? `up ${formatUptime(stats.uptime)}` : null,
              ]
                .filter(Boolean)
                .join(' · ')}
            </p>
            {agentWantedLine(device) && (
              <p className="mt-0.5 truncate text-[11px] text-muted-foreground">{agentWantedLine(device)}</p>
            )}
          </div>
          <StatusBadge status={status} label={statusLabel} />
        </div>

        {online && stats ? (
          <UsageBars
            className="mt-3 space-y-1.5"
            cpuPercent={stats.cpu.usage_percent}
            memPercent={stats.memory.used_percent}
          />
        ) : (
          <div className="mt-2.5 text-xs text-muted-foreground">
            <p className={cn(problem && 'text-destructive')}>
              {problem || device.offline_reason || 'No live agent session'}
            </p>
            {hostKeyChanged && (
              <TrustKeyButton busy={busy} className="mt-1.5 h-7 px-2 text-xs" onTrust={() => void run('trust')} />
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

// Memoized: unchanged devices keep object identity across stats ticks
// (TowerContext map preserves them), so only changed devices re-render.
export const DeviceRow = memo(DeviceRowComponent)
export const DeviceMobileCard = memo(DeviceMobileCardComponent)
