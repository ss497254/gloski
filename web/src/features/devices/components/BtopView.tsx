import type { ProcessInfo, SystemStats } from '@/shared/api'
import { MetricsChart, ProgressBar, SearchInput, StatusDot, type StatusTone } from '@/shared/components'
import { chartCeiling, fillGaps, pointsForMetric } from '@/features/devices/lib/history'
import { cn, formatBytes, formatUptime } from '@/shared/lib/utils'
import type { FleetDevice, MetricSample } from '@/shared/tower'
import { Card, CardContent, CardHeader, CardTitle } from '@/ui/card'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/ui/table'
import { ArrowDown, ArrowUp, Cpu, HardDrive, MemoryStick, Server } from 'lucide-react'
import { useMemo, useState } from 'react'

const toneText: Record<StatusTone, string> = {
  success: 'text-success',
  warning: 'text-warning',
  info: 'text-info',
  destructive: 'text-destructive',
  muted: 'text-muted-foreground',
}

interface BtopViewProps {
  device: FleetDevice
  stats: SystemStats | null
  processes: ProcessInfo[]
  connected: boolean
  history?: MetricSample[]
}

const metric = {
  cpu: 'cpu',
  memory: 'memory',
  rx: 'network_rx',
  tx: 'network_tx',
}

function usageTone(percent: number): StatusTone {
  if (percent > 85) return 'destructive'
  if (percent > 65) return 'warning'
  return 'success'
}

type ProcessSortKey = 'cpu' | 'memory' | 'rss'

export function BtopView({ device, stats, processes, connected, history = [] }: BtopViewProps) {
  const [procQuery, setProcQuery] = useState('')
  const [procSort, setProcSort] = useState<ProcessSortKey>('cpu')
  const [procDesc, setProcDesc] = useState(true)

  const filteredProcesses = useMemo(() => {
    const q = procQuery.trim().toLowerCase()
    const list = q
      ? processes.filter(
          (p) =>
            p.command?.toLowerCase().includes(q) ||
            p.name?.toLowerCase().includes(q) ||
            p.user?.toLowerCase().includes(q) ||
            String(p.pid).includes(q)
        )
      : processes
    return [...list]
      .sort((a, b) => {
        const diff = a[procSort] - b[procSort]
        return procDesc ? -diff : diff
      })
      .slice(0, 25)
  }, [processes, procQuery, procSort, procDesc])

  const toggleSort = (key: ProcessSortKey) => {
    if (procSort === key) {
      setProcDesc((prev) => !prev)
    } else {
      setProcSort(key)
      setProcDesc(true)
    }
  }

  if (!stats) {
    return (
      <div className="flex h-64 items-center justify-center rounded-xl border border-dashed border-border text-sm text-muted-foreground">
        {device.status === 'online' ? 'Waiting for device statistics…' : 'Device is offline'}
      </div>
    )
  }

  const cpu = stats.cpu.usage_percent
  const memory = stats.memory.used_percent
  const sampleInterval = 5 * 60 * 1000
  const cpuHistory = fillGaps(pointsForMetric(history, metric.cpu), sampleInterval, 500)
  const memoryHistory = fillGaps(pointsForMetric(history, metric.memory), sampleInterval, 500)
  const rxHistory = fillGaps(pointsForMetric(history, metric.rx), sampleInterval, 500)
  const txHistory = fillGaps(pointsForMetric(history, metric.tx), sampleInterval, 500)
  const activeIfaces = (stats.network.interfaces ?? []).filter((iface) => iface.up && iface.name !== 'lo')
  const perCore = stats.cpu.per_core ?? []

  return (
    <div className="space-y-4">
      {/* 2x2 live vitals + metric history grid */}
      <div className="grid gap-3 sm:grid-cols-2">
        <MetricsChart
          title="CPU"
          icon={<Cpu className="size-4 text-primary" />}
          currentValue={cpu}
          subtitle={`${stats.cpu.cores} cores · usr ${stats.cpu.user.toFixed(0)}% · sys ${stats.cpu.system.toFixed(0)}%`}
          headerExtra={
            perCore.length > 0 ? (
              <div className="flex h-3 items-end gap-0.5" title="Per-core utilization">
                {perCore.slice(0, 32).map((corePct, idx) => (
                  <div
                    key={idx}
                    className="flex h-full flex-1 items-end overflow-hidden rounded-xs bg-muted"
                    title={`Core ${idx}: ${corePct.toFixed(0)}%`}
                  >
                    <div
                      className={cn(
                        'w-full transition-all',
                        corePct > 85 ? 'bg-destructive' : corePct > 65 ? 'bg-warning' : 'bg-primary/70'
                      )}
                      style={{ height: `${Math.max(8, Math.min(100, corePct))}%` }}
                    />
                  </div>
                ))}
              </div>
            ) : undefined
          }
          data={cpuHistory}
          dataKey="value"
          color="hsl(221, 83%, 53%)"
          unit="%"
        />
        <MetricsChart
          title="Memory"
          icon={<MemoryStick className="size-4 text-success" />}
          currentValue={memory}
          subtitle={`${formatBytes(stats.memory.used)} / ${formatBytes(stats.memory.total)} · ${formatBytes(stats.memory.available)} free${stats.swap.total > 0 ? ` · swap ${stats.swap.used_percent.toFixed(0)}%` : ''}`}
          data={memoryHistory}
          dataKey="value"
          color="hsl(142, 71%, 45%)"
          unit="%"
        />
        <MetricsChart
          title="Network in"
          icon={<ArrowDown className="size-4 text-info" />}
          currentValue={stats.network.rx_rate}
          subtitle={`total ${formatBytes(stats.network.total_rx)}`}
          neutralTone
          data={rxHistory}
          dataKey="value"
          color="hsl(199, 89%, 48%)"
          unit="B/s"
          formatValue={(value) => `${formatBytes(value)}/s`}
          max={chartCeiling(rxHistory, 1024)}
        />
        <MetricsChart
          title="Network out"
          icon={<ArrowUp className="size-4 text-primary" />}
          currentValue={stats.network.tx_rate}
          subtitle={`total ${formatBytes(stats.network.total_tx)}`}
          neutralTone
          data={txHistory}
          dataKey="value"
          color="hsl(262, 83%, 58%)"
          unit="B/s"
          formatValue={(value) => `${formatBytes(value)}/s`}
          max={chartCeiling(txHistory, 1024)}
        />
      </div>

      {/* Host details + Disks & Interfaces side-by-side */}
      <div className="grid gap-3 lg:grid-cols-12">
        <Card className="lg:col-span-5 gap-0 py-0">
          <CardHeader className="flex flex-row items-center justify-between border-b border-border px-4 py-3">
            <CardTitle className="flex items-center gap-2 text-sm">
              <Server className="size-4 text-muted-foreground" />
              Host & Agent
            </CardTitle>
            <span className="flex items-center gap-1.5 text-[11px] text-muted-foreground">
              <StatusDot status={connected ? 'online' : 'connecting'} className="size-1.5" />
              {connected ? 'Live' : 'Syncing'}
            </span>
          </CardHeader>
          <CardContent className="divide-y divide-border/60 px-4 py-1 text-xs">
            <div className="flex items-center justify-between gap-4 py-2">
              <span className="text-muted-foreground">Hostname</span>
              <span className="font-mono text-foreground truncate">{stats.hostname}</span>
            </div>
            <div className="flex items-center justify-between gap-4 py-2">
              <span className="text-muted-foreground">Platform</span>
              <span className="text-foreground truncate">{device.platform || stats.platform || 'Linux'}</span>
            </div>
            {stats.cpu.model_name && (
              <div className="flex items-center justify-between gap-4 py-2">
                <span className="text-muted-foreground shrink-0">Processor</span>
                <span className="text-foreground truncate" title={stats.cpu.model_name}>
                  {stats.cpu.model_name}
                </span>
              </div>
            )}
            <div className="flex items-center justify-between gap-4 py-2">
              <span className="text-muted-foreground">Load average</span>
              <span className="font-mono text-foreground">
                {stats.load_avg.load1.toFixed(2)} · {stats.load_avg.load5.toFixed(2)} ·{' '}
                {stats.load_avg.load15.toFixed(2)}
              </span>
            </div>
            <div className="flex items-center justify-between gap-4 py-2">
              <span className="text-muted-foreground">Uptime</span>
              <span className="font-mono text-foreground">{formatUptime(stats.uptime)}</span>
            </div>
            <div className="flex items-center justify-between gap-4 py-2">
              <span className="text-muted-foreground">Agent version</span>
              <span className="font-mono text-foreground">{device.version || 'dev'}</span>
            </div>
            <div className="flex items-center justify-between gap-4 py-2">
              <span className="text-muted-foreground">Disconnect policy</span>
              <span className="text-foreground">
                {device.on_disconnect === 'stop_after_grace'
                  ? `Stop after ${device.disconnect_grace_sec ?? 60}s`
                  : 'Keep services running'}
              </span>
            </div>
          </CardContent>
        </Card>

        <Card className="lg:col-span-7 gap-0 overflow-hidden py-0">
          <CardHeader className="flex flex-row items-center justify-between border-b border-border px-4 py-3">
            <CardTitle className="flex items-center gap-2 text-sm">
              <HardDrive className="size-4 text-muted-foreground" />
              Mounts & Interfaces
            </CardTitle>
            <span className="font-mono text-[11px] text-muted-foreground">
              {stats.disks.length} mount{stats.disks.length === 1 ? '' : 's'}
            </span>
          </CardHeader>
          <div className="divide-y divide-border/60">
            {stats.disks.slice(0, 6).map((disk) => (
              <div key={disk.mount_point} className="flex items-center gap-3 px-4 py-2.5 text-xs">
                <div className="w-32 shrink-0 min-w-0">
                  <p className="truncate font-mono text-foreground">{disk.mount_point}</p>
                  {disk.fs_type && <p className="text-[10px] text-muted-foreground">{disk.fs_type}</p>}
                </div>
                <ProgressBar value={disk.used_percent} size="sm" variant="auto" className="flex-1" />
                <span className="w-10 shrink-0 text-right font-mono tabular-nums text-muted-foreground">
                  {disk.used_percent.toFixed(0)}%
                </span>
                <span className="w-28 shrink-0 text-right font-mono text-muted-foreground hidden sm:inline">
                  {formatBytes(disk.free)} free
                </span>
              </div>
            ))}
            {stats.disks.length === 0 && <p className="px-4 py-3 text-xs text-muted-foreground">No disks reported</p>}

            {activeIfaces.length > 0 && (
              <div className="bg-muted/20 px-4 py-2.5">
                <p className="mb-1.5 text-[10px] font-semibold uppercase tracking-wider text-muted-foreground">
                  Active interfaces
                </p>
                <div className="grid gap-1.5 sm:grid-cols-2">
                  {activeIfaces.slice(0, 6).map((iface) => (
                    <div key={iface.name} className="flex items-center justify-between gap-2 text-xs font-mono">
                      <span className="truncate text-foreground">{iface.name}</span>
                      <span className="text-muted-foreground shrink-0">
                        ↓ {formatBytes(iface.rx_rate ?? 0)}/s · ↑ {formatBytes(iface.tx_rate ?? 0)}/s
                      </span>
                    </div>
                  ))}
                </div>
              </div>
            )}
          </div>
        </Card>
      </div>

      {/* Processes */}
      <Card className="gap-0 overflow-hidden py-0">
        <header className="flex flex-wrap items-center justify-between gap-2 border-b border-border px-4 py-3">
          <div className="flex items-center gap-2">
            <h2 className="text-sm font-semibold text-foreground">Processes</h2>
            <span className="text-xs text-muted-foreground tabular-nums">
              {processes.length} / {stats.processes} total
            </span>
          </div>
          <SearchInput
            value={procQuery}
            onChange={setProcQuery}
            placeholder="Filter by command, user, PID…"
            className="w-full sm:w-64"
          />
        </header>
        <Table className="text-xs">
          <TableHeader className="bg-muted/40 hover:bg-muted/40">
            <TableRow>
              <TableHead className="px-3 sm:px-4 py-2 text-[10px] uppercase tracking-wider text-muted-foreground">
                pid
              </TableHead>
              <TableHead className="hidden sm:table-cell px-4 py-2 text-[10px] uppercase tracking-wider text-muted-foreground">
                user
              </TableHead>
              <TableHead className="px-3 sm:px-4 py-2 text-right text-[10px] uppercase tracking-wider text-muted-foreground">
                <button
                  type="button"
                  onClick={() => toggleSort('cpu')}
                  className="inline-flex items-center gap-1 hover:text-foreground"
                >
                  cpu%
                  {procSort === 'cpu' && (procDesc ? <ArrowDown className="size-3" /> : <ArrowUp className="size-3" />)}
                </button>
              </TableHead>
              <TableHead className="px-3 sm:px-4 py-2 text-right text-[10px] uppercase tracking-wider text-muted-foreground">
                <button
                  type="button"
                  onClick={() => toggleSort('memory')}
                  className="inline-flex items-center gap-1 hover:text-foreground"
                >
                  mem%
                  {procSort === 'memory' &&
                    (procDesc ? <ArrowDown className="size-3" /> : <ArrowUp className="size-3" />)}
                </button>
              </TableHead>
              <TableHead className="hidden sm:table-cell px-4 py-2 text-right text-[10px] uppercase tracking-wider text-muted-foreground">
                <button
                  type="button"
                  onClick={() => toggleSort('rss')}
                  className="inline-flex items-center gap-1 hover:text-foreground"
                >
                  rss
                  {procSort === 'rss' && (procDesc ? <ArrowDown className="size-3" /> : <ArrowUp className="size-3" />)}
                </button>
              </TableHead>
              <TableHead className="px-3 sm:px-4 py-2 text-[10px] uppercase tracking-wider text-muted-foreground">
                command
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody className="divide-y divide-border/60">
            {filteredProcesses.map((process) => (
              <TableRow key={process.pid} className="hover:bg-muted/50">
                <TableCell className="px-3 sm:px-4 py-2 font-mono text-muted-foreground">{process.pid}</TableCell>
                <TableCell className="hidden sm:table-cell px-4 py-2 text-foreground/80">
                  {process.user || '?'}
                </TableCell>
                <TableCell
                  className={cn(
                    'px-3 sm:px-4 py-2 text-right font-mono tabular-nums',
                    toneText[usageTone(process.cpu)]
                  )}
                >
                  {process.cpu.toFixed(1)}
                </TableCell>
                <TableCell className="px-3 sm:px-4 py-2 text-right font-mono tabular-nums text-info">
                  {process.memory.toFixed(1)}
                </TableCell>
                <TableCell className="hidden sm:table-cell px-4 py-2 text-right font-mono text-muted-foreground">
                  {formatBytes(process.rss)}
                </TableCell>
                <TableCell
                  className="max-w-0 min-w-36 truncate px-3 sm:px-4 py-2 text-foreground/90"
                  title={process.command || process.name}
                >
                  {process.command || process.name}
                </TableCell>
              </TableRow>
            ))}
            {filteredProcesses.length === 0 && (
              <TableRow>
                <TableCell colSpan={6} className="px-4 py-4 text-center text-muted-foreground">
                  {procQuery ? 'No matching processes' : 'No process data yet'}
                </TableCell>
              </TableRow>
            )}
          </TableBody>
        </Table>
      </Card>
    </div>
  )
}
