import type { SystemStats } from '@/shared/api'
import type { LiveStatsSample } from '../hooks/useDeviceStats'
import { ProgressBar, StatusDot, type StatusTone } from '@/shared/components'
import { MetricsChart } from '@/shared/components/MetricsChart'
import {
  chartCeiling,
  chartTimeRange,
  fillGaps,
  mergeLivePoints,
  type ChartRange,
  type HistoryPoint,
} from '@/features/devices/lib/history'
import { cn, formatBytes, formatRelativeTime, formatUptime } from '@/shared/lib/utils'
import type { FleetDevice, MetricSample } from '@/shared/tower'
import { Card, CardContent, CardHeader, CardTitle } from '@/ui/card'
import { NativeSelect, NativeSelectOption } from '@/ui/native-select'
import { Tabs, TabsList, TabsTrigger } from '@/ui/tabs'
import { Activity, Cpu, HardDrive, MemoryStick, Network, Server } from 'lucide-react'
import { useEffect, useMemo, useState } from 'react'
import { ConditionsCard } from './ConditionsCard'
import { EventsCard } from './EventsCard'
import { ProcessesCard } from './ProcessesCard'

const toneText: Record<StatusTone, string> = {
  success: 'text-success',
  warning: 'text-warning',
  info: 'text-info',
  destructive: 'text-destructive',
  muted: 'text-muted-foreground',
}

interface OverviewProps {
  device: FleetDevice
  stats: SystemStats | null
  liveSamples?: LiveStatsSample[]
  connected: boolean
  history?: MetricSample[]
  historyError?: string | null
  onDiagnose?: (deviceId: string) => void
}

const metric = {
  cpu: 'cpu',
  memory: 'memory',
  load: 'load1',
  rx: 'network_rx',
  tx: 'network_tx',
  disk: (mount: string) => `disk:${mount}`,
}

const SAMPLE_INTERVAL_MS = 30 * 1000

// Module-level formatters: inline closures here invalidated MetricsChart's
// options memo on every render (i.e. every live stats tick).
const formatTwoDecimals = (value: number) => value.toFixed(2)
const formatBytesPerSecond = (value: number) => `${formatBytes(value)}/s`

function usageTone(percent: number): StatusTone {
  if (percent > 85) return 'destructive'
  if (percent > 65) return 'warning'
  return 'success'
}

export function Overview({
  device,
  stats,
  liveSamples = [],
  connected,
  history = [],
  historyError,
  onDiagnose,
}: OverviewProps) {
  const [selectedMount, setSelectedMount] = useState<string>('')
  const [chartRange, setChartRange] = useState<ChartRange>('5m')
  const [chartTab, setChartTab] = useState<'cpu' | 'memory' | 'disk' | 'load' | 'network'>('cpu')

  // Health issues deep-link here (`#processes`): jump to the card.
  useEffect(() => {
    if (window.location.hash === '#processes') {
      document.getElementById('processes')?.scrollIntoView({ behavior: 'smooth', block: 'start' })
    }
  }, [])

  const usableDisks = useMemo(() => {
    const list = (stats?.disks ?? []).filter((d) => d.total > 0)
    return [...list].sort((a, b) => {
      if (a.mount_point === '/') return -1
      if (b.mount_point === '/') return 1
      return b.total - a.total
    })
  }, [stats?.disks])

  const activeDisk = useMemo(() => {
    if (usableDisks.length === 0) return null
    return usableDisks.find((d) => d.mount_point === selectedMount) ?? usableDisks[0]
  }, [usableDisks, selectedMount])

  // History can hold 10k samples; group it once per fetch rather than scanning
  // it six times on every live stats tick.
  const seriesByMetric = useMemo(() => {
    const byMetric = new Map<string, HistoryPoint[]>()
    for (const sample of history) {
      let list = byMetric.get(sample.metric)
      if (!list) {
        list = []
        byMetric.set(sample.metric, list)
      }
      list.push({ ts: sample.ts, value: sample.value })
    }
    return byMetric
  }, [history])

  // End the window at the newest sample so a live chart advances with the
  // stream and a cached snapshot still shows its last few minutes. Memoized
  // with the series below: this used to re-merge, re-gap-fill and re-parse
  // dates for all six charts on every live stats tick.
  const anchorMs = useMemo(
    () =>
      liveSamples.length > 0
        ? Date.parse(liveSamples[liveSamples.length - 1].ts)
        : history.length > 0
          ? Date.parse(history[history.length - 1].ts)
          : 0,
    [liveSamples, history]
  )
  const timeRange = useMemo(() => chartTimeRange(chartRange, anchorMs), [chartRange, anchorMs])

  const series = useMemo(() => {
    const build = (metricName: string, pick: (s: SystemStats) => number | null) =>
      fillGaps(
        mergeLivePoints(seriesByMetric.get(metricName) ?? [], liveSamples, pick, chartRange, anchorMs),
        SAMPLE_INTERVAL_MS,
        500
      )
    return {
      cpu: build(metric.cpu, (s) => s.cpu.usage_percent),
      memory: build(metric.memory, (s) => s.memory.used_percent),
      load: build(metric.load, (s) => s.load_avg.load1),
      rx: build(metric.rx, (s) => s.network.rx_rate),
      tx: build(metric.tx, (s) => s.network.tx_rate),
      disk: activeDisk
        ? build(metric.disk(activeDisk.mount_point), (s) => {
            const found = s.disks?.find((d) => d.mount_point === activeDisk.mount_point)
            return found ? found.used_percent : null
          })
        : [],
    }
  }, [seriesByMetric, liveSamples, chartRange, anchorMs, activeDisk])
  const { cpu: cpuHistory, memory: memoryHistory, load: loadHistory, rx: rxHistory, tx: txHistory, disk: diskHistory } = series

  if (!stats) {
    return (
      <div className="flex h-64 items-center justify-center rounded-xl border border-dashed border-border text-sm text-muted-foreground">
        {device.status === 'online' ? 'Waiting for device statistics…' : 'Device is offline'}
      </div>
    )
  }

  const cpu = stats.cpu.usage_percent
  const memory = stats.memory.used_percent
  const online = device.status === 'online'
  const isLive = online && connected

  const interfaces = (stats.network.interfaces ?? []).filter((iface) => iface.name !== 'lo')
  const perCore = stats.cpu.per_core ?? []
  const loadCeiling = Math.max(1, stats.cpu.cores || 1, chartCeiling(loadHistory, 1))
  const bootIso = stats.boot_time > 0 ? new Date(stats.boot_time * 1000).toISOString() : ''

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
          <StatusDot status={isLive ? 'online' : online ? 'connecting' : 'offline'} className="size-1.5" />
          {!online ? 'Cached snapshot (device offline)' : connected ? 'Live stats stream' : 'Reconnecting…'}
          {historyError && <span className="text-destructive break-words">History unavailable: {historyError}</span>}
        </span>
        <Tabs value={chartRange} onValueChange={(v) => setChartRange(v as ChartRange)}>
          <TabsList>
            <TabsTrigger value="5m" className="px-2.5 text-xs">
              5m
            </TabsTrigger>
            <TabsTrigger value="30m" className="px-2.5 text-xs">
              30m
            </TabsTrigger>
            <TabsTrigger value="1h" className="px-2.5 text-xs">
              1h
            </TabsTrigger>
          </TabsList>
        </Tabs>
      </div>

      <ConditionsCard deviceId={device.id} deviceStatus={device.status} onDiagnose={onDiagnose} />

      {/* One usage chart at a time: live value + details + history chart. */}
      <Tabs value={chartTab} onValueChange={(v) => setChartTab(v as typeof chartTab)}>
        <TabsList>
          <TabsTrigger value="cpu" className="px-2.5 text-xs">
            CPU
          </TabsTrigger>
          <TabsTrigger value="memory" className="px-2.5 text-xs">
            Memory
          </TabsTrigger>
          <TabsTrigger value="disk" className="px-2.5 text-xs">
            Disk
          </TabsTrigger>
          <TabsTrigger value="load" className="px-2.5 text-xs">
            Load
          </TabsTrigger>
          <TabsTrigger value="network" className="px-2.5 text-xs">
            Network
          </TabsTrigger>
        </TabsList>
      </Tabs>

      {chartTab === 'cpu' && (
        <MetricsChart
          title="CPU Usage"
          icon={<Cpu className="size-3.5" />}
          data={cpuHistory}
          dataKey="value"
          timeRange={timeRange}
          color="hsl(221, 83%, 53%)"
          unit="%"
          currentValue={cpu}
          subtitle={`${stats.cpu.cores} cores · usr ${stats.cpu.user.toFixed(0)}% · sys ${stats.cpu.system.toFixed(0)}%${stats.cpu.iowait > 0.5 ? ` · io ${stats.cpu.iowait.toFixed(0)}%` : ''} · warn >85%`}
          headerExtra={
            perCore.length > 0 ? (
              <div className="flex items-end gap-0.5 h-3.5" title="Per-core utilization">
                {perCore.slice(0, 32).map((corePct, idx) => (
                  <div
                    key={idx}
                    className="flex-1 bg-muted rounded-xs overflow-hidden h-full flex items-end"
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
        />
      )}

      {chartTab === 'memory' && (
        <MetricsChart
          title="Memory Usage"
          icon={<MemoryStick className="size-3.5" />}
          data={memoryHistory}
          dataKey="value"
          timeRange={timeRange}
          color="hsl(142, 71%, 45%)"
          unit="%"
          currentValue={memory}
          subtitle={`${formatBytes(stats.memory.used)} / ${formatBytes(stats.memory.total)} · ${formatBytes(stats.memory.available)} avail · warn >90%`}
          headerExtra={
            stats.swap.total > 0 ? (
              <div className="flex items-center gap-2 text-[11px] font-mono text-muted-foreground">
                <span>swap</span>
                <ProgressBar value={stats.swap.used_percent} size="sm" variant="auto" className="flex-1" />
                <span>
                  {formatBytes(stats.swap.used)} / {formatBytes(stats.swap.total)} ({stats.swap.used_percent.toFixed(0)}
                  %)
                </span>
              </div>
            ) : undefined
          }
        />
      )}

      {chartTab === 'disk' && (
        <MetricsChart
          title="Disk Usage"
          icon={<HardDrive className="size-3.5" />}
          data={diskHistory}
          dataKey="value"
          timeRange={timeRange}
          color="hsl(38, 92%, 50%)"
          unit="%"
          currentValue={activeDisk ? activeDisk.used_percent : null}
          subtitle={
            activeDisk
              ? `${activeDisk.mount_point} · ${formatBytes(activeDisk.free)} free of ${formatBytes(activeDisk.total)}`
              : 'No mounted filesystems'
          }
          headerExtra={
            usableDisks.length > 1 ? (
              <div className="flex items-center justify-between gap-2 text-xs">
                <span className="text-muted-foreground">Mount</span>
                <div className="w-44">
                  <NativeSelect
                    size="sm"
                    aria-label="Disk mount history"
                    value={activeDisk?.mount_point ?? ''}
                    onChange={(e) => setSelectedMount(e.target.value)}
                    className="h-7 text-xs font-mono"
                  >
                    {usableDisks.map((d) => (
                      <NativeSelectOption key={d.mount_point} value={d.mount_point}>
                        {d.mount_point} ({d.used_percent.toFixed(0)}%)
                      </NativeSelectOption>
                    ))}
                  </NativeSelect>
                </div>
              </div>
            ) : undefined
          }
        />
      )}

      {chartTab === 'load' && (
        <MetricsChart
          title="Load Average (1m)"
          icon={<Activity className="size-3.5" />}
          data={loadHistory}
          dataKey="value"
          timeRange={timeRange}
          color="hsl(24, 95%, 53%)"
          unit=""
          max={loadCeiling}
          currentValue={stats.load_avg.load1}
          formatValue={formatTwoDecimals}
          neutralTone
          subtitle={`5m ${stats.load_avg.load5.toFixed(2)} · 15m ${stats.load_avg.load15.toFixed(2)} · ${stats.processes} procs`}
        />
      )}

      {chartTab === 'network' && (
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <MetricsChart
            title="Network In"
          icon={<Network className="size-3.5" />}
          data={rxHistory}
          dataKey="value"
          timeRange={timeRange}
          color="hsl(199, 89%, 48%)"
          unit="B/s"
          currentValue={stats.network.rx_rate}
          formatValue={formatBytesPerSecond}
          max={chartCeiling(rxHistory, 1024)}
          neutralTone
          subtitle={`total ${formatBytes(stats.network.total_rx)}`}
        />

        <MetricsChart
          title="Network Out"
          icon={<Network className="size-3.5" />}
          data={txHistory}
          dataKey="value"
          timeRange={timeRange}
          color="hsl(262, 83%, 58%)"
          unit="B/s"
          currentValue={stats.network.tx_rate}
          formatValue={formatBytesPerSecond}
          max={chartCeiling(txHistory, 1024)}
          neutralTone
            subtitle={`total ${formatBytes(stats.network.total_tx)}`}
          />
        </div>
      )}

      <ProcessesCard deviceId={device.id} online={online} />

      {/* Dedicated Disks & Filesystems breakdown */}
      <Card className="gap-0 overflow-hidden py-0">
        <CardHeader className="flex flex-row items-center justify-between border-b border-border px-4 py-3">
          <CardTitle className="flex items-center gap-2 text-sm">
            <HardDrive className="size-4 text-muted-foreground" />
            Disks & Filesystems
          </CardTitle>
          <span className="font-mono text-[11px] text-muted-foreground">
            {usableDisks.length} mount{usableDisks.length === 1 ? '' : 's'}
          </span>
        </CardHeader>
        <div className="divide-y divide-border/60">
          {usableDisks.map((disk) => (
            <div key={disk.mount_point} className="grid grid-cols-12 items-center gap-3 px-4 py-2.5 text-xs">
              <div className="col-span-5 sm:col-span-4 min-w-0">
                <p className="truncate font-mono font-medium text-foreground">{disk.mount_point}</p>
                <p className="truncate font-mono text-[10px] text-muted-foreground">
                  {[disk.device, disk.fs_type].filter(Boolean).join(' · ') || 'filesystem'}
                </p>
              </div>
              <div className="col-span-4 sm:col-span-4">
                <ProgressBar value={disk.used_percent} size="sm" variant="auto" />
              </div>
              <div className="col-span-3 sm:col-span-4 flex items-baseline justify-end gap-3 font-mono">
                <span className="hidden sm:inline text-muted-foreground">
                  {formatBytes(disk.used)} / {formatBytes(disk.total)}
                </span>
                <span className="hidden md:inline text-muted-foreground">{formatBytes(disk.free)} free</span>
                <span
                  className={cn('w-10 text-right tabular-nums font-medium', toneText[usageTone(disk.used_percent)])}
                >
                  {disk.used_percent.toFixed(0)}%
                </span>
              </div>
            </div>
          ))}
          {usableDisks.length === 0 && (
            <p className="px-4 py-4 text-xs text-muted-foreground">No mounted filesystems reported</p>
          )}
        </div>
      </Card>

      {/* Host details + Network interfaces split */}
      <div className="grid gap-3 lg:grid-cols-12">
        <Card className="lg:col-span-6 gap-0 py-0">
          <CardHeader className="border-b border-border px-4 py-3">
            <CardTitle className="flex items-center gap-2 text-sm">
              <Server className="size-4 text-muted-foreground" />
              Host & Runtime
            </CardTitle>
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
              <span className="text-muted-foreground">Memory breakdown</span>
              <span className="font-mono text-foreground truncate">
                avail {formatBytes(stats.memory.available)} · cache {formatBytes(stats.memory.cached)} · buf{' '}
                {formatBytes(stats.memory.buffers)}
              </span>
            </div>
            <div className="flex items-center justify-between gap-4 py-2">
              <span className="text-muted-foreground">Uptime / Booted</span>
              <span className="font-mono text-foreground">
                {formatUptime(stats.uptime)}
                {bootIso ? ` (${formatRelativeTime(bootIso)})` : ''}
              </span>
            </div>
            <div className="flex items-center justify-between gap-4 py-2">
              <span className="text-muted-foreground">Agent</span>
              <span className="font-mono text-foreground">
                {device.version || 'dev'} · {stats.goroutines} goroutines
              </span>
            </div>
          </CardContent>
        </Card>

        <Card className="lg:col-span-6 gap-0 overflow-hidden py-0">
          <CardHeader className="flex flex-row items-center justify-between border-b border-border px-4 py-3">
            <CardTitle className="flex items-center gap-2 text-sm">
              <Network className="size-4 text-muted-foreground" />
              Network Interfaces
            </CardTitle>
            <span className="font-mono text-[11px] text-muted-foreground">
              {interfaces.filter((i) => i.up).length} up
            </span>
          </CardHeader>
          <div className="divide-y divide-border/60">
            {interfaces.map((iface) => (
              <div key={iface.name} className="flex flex-wrap items-center justify-between gap-2 px-4 py-2.5 text-xs">
                <div className="flex items-center gap-2 min-w-0">
                  <StatusDot status={iface.up ? 'online' : 'offline'} className="size-1.5" />
                  <span className="font-mono font-medium text-foreground truncate">{iface.name}</span>
                </div>
                <div className="flex flex-wrap items-center gap-3 font-mono text-[11px] text-muted-foreground">
                  <span className="text-success">↓ {formatBytes(iface.rx_rate ?? 0)}/s</span>
                  <span className="text-info">↑ {formatBytes(iface.tx_rate ?? 0)}/s</span>
                  <span className="hidden sm:inline">
                    total {formatBytes(iface.rx_bytes)} / {formatBytes(iface.tx_bytes)}
                  </span>
                </div>
              </div>
            ))}
            {interfaces.length === 0 && (
              <p className="px-4 py-4 text-xs text-muted-foreground">No network interfaces reported</p>
            )}
          </div>
        </Card>
      </div>

      <EventsCard deviceId={device.id} deviceStatus={device.status} onDiagnose={onDiagnose} />
    </div>
  )
}
