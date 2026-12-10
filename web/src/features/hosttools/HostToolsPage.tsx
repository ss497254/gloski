import { PageLayout } from '@/shared/components'
import { useDevice } from '@/shared/context'
import {
  getDeviceContainerLogs,
  getDeviceUserServiceLogs,
  listDeviceContainers,
  listDeviceUserServices,
  runDeviceContainer,
  runDeviceUserService,
  useTower,
  type ContainerInfo,
  type HostToolLogs,
  type HostToolOp,
  type SystemdUnit,
} from '@/shared/tower'
import { Badge } from '@/ui/badge'
import { Button } from '@/ui/button'
import { Card } from '@/ui/card'
import { AlertCircle, ChevronDown, Info, Loader2, RefreshCw, ScrollText } from 'lucide-react'
import { useCallback, useEffect, useState } from 'react'
import { toast } from 'sonner'
import { HostToolLogsDialog } from './HostToolLogsDialog'

function statusVariant(active: string): 'success' | 'warning' | 'destructive' | 'secondary' {
  switch (active) {
    case 'active':
      return 'success'
    case 'failed':
      return 'destructive'
    case 'activating':
    case 'deactivating':
      return 'warning'
    default:
      return 'secondary'
  }
}

function text(value: unknown): string {
  return typeof value === 'string' || typeof value === 'number' ? String(value) : ''
}

/**
 * Buttons follow the row's state, like a Pod's controls: a running
 * workload offers Restart/Stop, a stopped or failed one offers Start,
 * and transitional states offer neither (Logs always applies).
 */
function ActionButtons({
  busy,
  running,
  transitional,
  onAction,
  onLogs,
}: {
  busy: boolean
  running: boolean
  transitional: boolean
  onAction: (op: HostToolOp) => void
  onLogs: () => void
}) {
  const ops: HostToolOp[] = transitional ? [] : running ? ['restart', 'stop'] : ['start']
  return (
    <div className="flex shrink-0 items-center gap-1">
      <Button size="sm" variant="ghost" disabled={busy} onClick={onLogs} title="View logs">
        <ScrollText className="mr-1 h-3.5 w-3.5" />
        Logs
      </Button>
      {ops.map((op) => (
        <Button
          key={op}
          size="sm"
          variant={op === 'restart' ? 'outline' : 'ghost'}
          disabled={busy}
          onClick={() => onAction(op)}
          className="capitalize"
        >
          {busy && <Loader2 className="mr-1 h-3.5 w-3.5 animate-spin" />}
          {op}
        </Button>
      ))}
    </div>
  )
}

function DetailRow({ label, value }: { label: string; value: string }) {
  if (!value) return null
  return (
    <div className="flex gap-2 text-xs">
      <span className="w-24 shrink-0 text-muted-foreground">{label}</span>
      <span className="min-w-0 break-words font-mono text-foreground/90">{value}</span>
    </div>
  )
}

function useHostTools<T>(load: () => Promise<T[]>, enabled: boolean) {
  const [items, setItems] = useState<T[]>([])
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')
  const [busyKey, setBusyKey] = useState('')

  const refresh = useCallback(
    async (showSpinner = false, throwOnError = false) => {
      if (!enabled) return
      if (showSpinner) setLoading(true)
      try {
        setItems(await load())
        setError('')
      } catch (err) {
        setError(err instanceof Error ? err.message : 'Failed to load')
        if (throwOnError) throw err
      } finally {
        setLoading(false)
      }
    },
    [enabled, load]
  )

  useEffect(() => {
    // A new load identity (switching device) must not
    // keep showing the previous list: its rows would act on the wrong units.
    setItems([])
    setError('')
    setBusyKey('')
    void refresh(true)
  }, [refresh])

  const run = async (key: string, action: () => Promise<unknown>) => {
    setBusyKey(key)
    try {
      await action()
      // A failed follow-up load is not "Done": the page shows the old list
      // and an error card, so the success toast must not fire.
      await refresh(false, true)
      toast.success('Done')
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Action failed')
    } finally {
      setBusyKey('')
    }
  }

  return { items, loading, error, busyKey, refresh, run }
}

function Unavailable({ reason, kind }: { reason: string; kind: string }) {
  return (
    <Card className="p-6 text-sm text-muted-foreground">
      <span className="inline-flex items-center gap-2 font-medium text-foreground">
        <AlertCircle className="h-4 w-4 text-warning" />
        The device is offline, so {kind.toLowerCase()} cannot be read.
      </span>
      {reason && <p className="mt-2 break-words">{reason}</p>}
    </Card>
  )
}

/**
 * Some devices simply do not have the tool: containers and minimal images have no systemd,
 * and many hosts have no Podman. That is a fact about the device, not a failure, so it is
 * shown as a plain note instead of a red error.
 */
function missingTool(error: string, userUnits = false): { title: string; detail: string } | null {
  const lower = error.toLowerCase()
  // The bus branch is Services-only: a Podman error mentioning the bus must
  // not render as a systemd user-manager problem on the Containers page.
  if (userUnits && (lower.includes('failed to connect to bus') || lower.includes('--user'))) {
    return {
      title: 'No systemd user manager here',
      detail:
        "The agent's user has no running systemd user session on this device, so there are no user units to manage here.",
    }
  }
  if (lower.includes('not been booted with systemd') || (lower.includes('systemctl') && toolNotFound(lower))) {
    return {
      title: 'This device does not use systemd',
      detail: 'There are no user units to manage here. Services you run through Gloski are on the Jobs tab.',
    }
  }
  if (lower.includes('podman') && (lower.includes('not installed') || toolNotFound(lower))) {
    return {
      title: 'Podman is not installed on this device',
      detail: 'Install Podman on the device and its containers will be listed here.',
    }
  }
  return null
}

function toolNotFound(error: string): boolean {
  return error.includes('not found') || error.includes('command not found') || error.includes('executable file')
}

function NotAvailable({ title, detail }: { title: string; detail: string }) {
  return (
    <Card className="items-center gap-1.5 border-dashed px-6 py-10 text-center">
      <Info className="mb-1 h-5 w-5 text-muted-foreground" />
      <p className="text-sm font-medium text-foreground">{title}</p>
      <p className="max-w-md text-sm text-muted-foreground">{detail}</p>
    </Card>
  )
}

function offlineReason(
  device: { offline_reason?: string; deployment?: { error?: string } | null } | undefined
): string {
  return device?.offline_reason || device?.deployment?.error || 'Start the agent to use this view.'
}

export function ServicesPage() {
  const { deviceId } = useDevice()
  const { mode, devices } = useTower()
  const device = devices.find((d) => d.id === deviceId)
  const enabled = mode === 'tower' && device?.status === 'online'
  const load = useCallback(() => listDeviceUserServices(deviceId ?? ''), [deviceId])
  const { items, loading, error, busyKey, refresh, run } = useHostTools<SystemdUnit>(load, enabled)
  const missing = error ? missingTool(error, true) : null
  const [expanded, setExpanded] = useState<string | null>(null)
  const [logUnit, setLogUnit] = useState<string | null>(null)
  const loadLogs: () => Promise<HostToolLogs> = useCallback(
    () => getDeviceUserServiceLogs(deviceId ?? '', logUnit ?? ''),
    [deviceId, logUnit]
  )

  return (
    <PageLayout
      title="Services"
      description="The agent user's systemd units on this device — failed and inactive first"
      actions={
        <Button variant="outline" size="sm" onClick={() => void refresh(true)} disabled={!enabled}>
          <RefreshCw className="mr-2 h-4 w-4" />
          Refresh
        </Button>
      }
    >
      {error && !missing && (
        <Card className="mb-4 border-destructive/40 p-3 text-sm text-destructive">
          <span className="inline-flex items-center gap-2">
            <AlertCircle className="h-4 w-4" /> {error}
          </span>
        </Card>
      )}
      {mode === 'tower' && device && !enabled ? (
        <Unavailable reason={offlineReason(device)} kind="User units" />
      ) : missing ? (
        <NotAvailable {...missing} />
      ) : error && items.length === 0 ? null : loading && items.length === 0 ? (
        <Card className="p-6 text-sm text-muted-foreground">Loading user units…</Card>
      ) : items.length === 0 ? (
        <Card className="p-6 text-sm text-muted-foreground">No user units for the agent user on this device.</Card>
      ) : (
        <Card className="divide-y divide-border">
          {items.map((unit) => (
            <div key={unit.unit} className="px-4 py-3">
              <div className="flex flex-wrap items-center justify-between gap-3">
                <button
                  type="button"
                  className="flex min-w-0 flex-1 items-center gap-2 text-left"
                  aria-expanded={expanded === unit.unit}
                  onClick={() => setExpanded((cur) => (cur === unit.unit ? null : unit.unit))}
                >
                  <ChevronDown
                    className={`size-4 shrink-0 text-muted-foreground transition-transform ${expanded === unit.unit ? 'rotate-180' : ''}`}
                  />
                  <span className="min-w-0">
                    <span className="flex items-center gap-2">
                      <span className="truncate font-medium">{unit.unit}</span>
                      <Badge variant={statusVariant(unit.active)} className="text-[10px]">
                        {unit.active}/{unit.sub}
                      </Badge>
                    </span>
                    <span className="block truncate text-xs text-muted-foreground">{unit.description || unit.load}</span>
                  </span>
                </button>
                <ActionButtons
                  busy={busyKey === unit.unit}
                  running={unit.active === 'active'}
                  transitional={unit.active === 'activating' || unit.active === 'deactivating'}
                  onAction={(op) => void run(unit.unit, () => runDeviceUserService(deviceId ?? '', unit.unit, op))}
                  onLogs={() => setLogUnit(unit.unit)}
                />
              </div>
              {expanded === unit.unit && (
                <div className="mt-2 space-y-1 pl-6">
                  <DetailRow label="Unit" value={unit.unit} />
                  <DetailRow label="Loaded" value={unit.load} />
                  <DetailRow label="Active" value={`${unit.active}/${unit.sub}`} />
                  <DetailRow label="Description" value={unit.description} />
                </div>
              )}
            </div>
          ))}
        </Card>
      )}
      <HostToolLogsDialog
        open={logUnit !== null}
        onOpenChange={(open) => !open && setLogUnit(null)}
        title={logUnit ?? ''}
        load={loadLogs}
      />
    </PageLayout>
  )
}

function containerName(container: ContainerInfo): string {
  const names = container.Names
  if (Array.isArray(names)) {
    for (const name of names) {
      if (text(name)) return text(name)
    }
  }
  return text(names) || text(container.ID).slice(0, 12) || 'container'
}

export function ContainersPage() {
  const { deviceId } = useDevice()
  const { mode, devices } = useTower()
  const device = devices.find((d) => d.id === deviceId)
  const enabled = mode === 'tower' && device?.status === 'online'
  const load = useCallback(() => listDeviceContainers(deviceId ?? ''), [deviceId])
  const { items, loading, error, busyKey, refresh, run } = useHostTools<ContainerInfo>(load, enabled)
  const missing = error ? missingTool(error) : null
  const [expanded, setExpanded] = useState<string | null>(null)
  const [logName, setLogName] = useState<string | null>(null)
  const loadLogs: () => Promise<HostToolLogs> = useCallback(
    () => getDeviceContainerLogs(deviceId ?? '', logName ?? ''),
    [deviceId, logName]
  )

  return (
    <PageLayout
      title="Containers"
      description="Rootless Podman containers on this device — stopped first"
      actions={
        <Button variant="outline" size="sm" onClick={() => void refresh(true)} disabled={!enabled}>
          <RefreshCw className="mr-2 h-4 w-4" />
          Refresh
        </Button>
      }
    >
      {error && !missing && (
        <Card className="mb-4 border-destructive/40 p-3 text-sm text-destructive">
          <span className="inline-flex items-center gap-2">
            <AlertCircle className="h-4 w-4" /> {error}
          </span>
        </Card>
      )}
      {mode === 'tower' && device && !enabled ? (
        <Unavailable reason={offlineReason(device)} kind="Containers" />
      ) : missing ? (
        <NotAvailable {...missing} />
      ) : error && items.length === 0 ? null : loading && items.length === 0 ? (
        <Card className="p-6 text-sm text-muted-foreground">Loading containers…</Card>
      ) : items.length === 0 ? (
        <Card className="p-6 text-sm text-muted-foreground">No containers on this device yet.</Card>
      ) : (
        <Card className="divide-y divide-border">
          {items.map((container, index) => {
            const name = containerName(container)
            const state = text(container.State)
            const running = state === 'running'
            const transitional = state === 'paused' || state === 'restarting'
            return (
              <div key={`${text(container.ID)}-${index}`} className="px-4 py-3">
                <div className="flex flex-wrap items-center justify-between gap-3">
                  <button
                    type="button"
                    className="flex min-w-0 flex-1 items-center gap-2 text-left"
                    aria-expanded={expanded === name}
                    onClick={() => setExpanded((cur) => (cur === name ? null : name))}
                  >
                    <ChevronDown
                      className={`size-4 shrink-0 text-muted-foreground transition-transform ${expanded === name ? 'rotate-180' : ''}`}
                    />
                    <span className="min-w-0">
                      <span className="flex items-center gap-2">
                        <span className="truncate font-medium">{name}</span>
                        <Badge
                          variant={running ? 'success' : state === 'exited' ? 'warning' : 'secondary'}
                          className="text-[10px]"
                        >
                          {text(container.Status) || state || 'unknown'}
                        </Badge>
                      </span>
                      <span className="block truncate text-xs text-muted-foreground">
                        {text(container.Image)} {text(container.Ports)}
                      </span>
                    </span>
                  </button>
                  <ActionButtons
                    busy={busyKey === name}
                    running={running}
                    transitional={transitional}
                    onAction={(op) => void run(name, () => runDeviceContainer(deviceId ?? '', name, op))}
                    onLogs={() => setLogName(name)}
                  />
                </div>
                {expanded === name && (
                  <div className="mt-2 space-y-1 pl-6">
                    <DetailRow label="Container" value={name} />
                    <DetailRow label="State" value={text(container.Status) || state} />
                    <DetailRow label="Image" value={text(container.Image)} />
                    <DetailRow label="Ports" value={text(container.Ports)} />
                    <DetailRow label="ID" value={text(container.ID).slice(0, 12)} />
                  </div>
                )}
              </div>
            )
          })}
        </Card>
      )}
      <HostToolLogsDialog
        open={logName !== null}
        onOpenChange={(open) => !open && setLogName(null)}
        title={logName ?? ''}
        load={loadLogs}
      />
    </PageLayout>
  )
}
