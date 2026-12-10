import { PageLayout } from '@/shared/components'
import { useDevice } from '@/shared/context'
import {
  listDeviceContainers,
  listDeviceServices,
  listDeviceUserServices,
  runDeviceContainer,
  runDeviceService,
  runDeviceUserService,
  useTower,
  type ContainerInfo,
  type HostToolOp,
  type SystemdUnit,
} from '@/shared/tower'
import { Badge } from '@/ui/badge'
import { Button } from '@/ui/button'
import { Card } from '@/ui/card'
import { Tabs, TabsList, TabsTrigger } from '@/ui/tabs'
import { AlertCircle, Info, Loader2, RefreshCw } from 'lucide-react'
import { useCallback, useEffect, useState } from 'react'
import { toast } from 'sonner'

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

function ActionButtons({ busy, onAction }: { busy: boolean; onAction: (op: HostToolOp) => void }) {
  return (
    <div className="flex shrink-0 items-center gap-1">
      {(['restart', 'stop', 'start'] as HostToolOp[]).map((op) => (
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
    // A new load identity (switching device or System/User scope) must not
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
function missingTool(error: string, scope: 'system' | 'user' = 'system'): { title: string; detail: string } | null {
  const lower = error.toLowerCase()
  if (scope === 'user' && (lower.includes('failed to connect to bus') || lower.includes('--user'))) {
    return {
      title: 'No systemd user manager here',
      detail:
        "The agent's user has no running systemd user session on this device, so there are no user units to manage. System units are under the System scope.",
    }
  }
  if (
    lower.includes('not been booted with systemd') ||
    (lower.includes('systemctl') && toolNotFound(lower))
  ) {
    return {
      title: 'This device does not use systemd',
      detail: 'There are no systemd units to manage here. Services you run through Gloski are on the Jobs tab.',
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
  const [scope, setScope] = useState<'system' | 'user'>('system')
  const load = useCallback(
    () => (scope === 'user' ? listDeviceUserServices(deviceId ?? '') : listDeviceServices(deviceId ?? '')),
    [deviceId, scope]
  )
  const { items, loading, error, busyKey, refresh, run } = useHostTools<SystemdUnit>(load, enabled)
  const missing = error ? missingTool(error, scope) : null

  return (
    <PageLayout
      title="Services"
      description={
        scope === 'user'
          ? "The agent user's systemd units on this device — failed and inactive first"
          : 'Systemd units on this device — failed and inactive first'
      }
      actions={
        <Button variant="outline" size="sm" onClick={() => void refresh(true)} disabled={!enabled}>
          <RefreshCw className="mr-2 h-4 w-4" />
          Refresh
        </Button>
      }
    >
      <Tabs value={scope} onValueChange={(v) => setScope(v as 'system' | 'user')} className="mb-4">
        <TabsList>
          <TabsTrigger value="system">System</TabsTrigger>
          <TabsTrigger value="user">User</TabsTrigger>
        </TabsList>
      </Tabs>
      {error && !missing && (
        <Card className="mb-4 border-destructive/40 p-3 text-sm text-destructive">
          <span className="inline-flex items-center gap-2">
            <AlertCircle className="h-4 w-4" /> {error}
          </span>
        </Card>
      )}
      {mode === 'tower' && device && !enabled ? (
        <Unavailable reason={offlineReason(device)} kind={scope === 'user' ? 'User units' : 'Systemd units'} />
      ) : missing ? (
        <NotAvailable {...missing} />
      ) : error && items.length === 0 ? null : loading && items.length === 0 ? (
        <Card className="p-6 text-sm text-muted-foreground">
          {scope === 'user' ? 'Loading user units…' : 'Loading systemd units…'}
        </Card>
      ) : items.length === 0 ? (
        <Card className="p-6 text-sm text-muted-foreground">
          {scope === 'user' ? 'No user units for the agent user on this device.' : 'No systemd units on this device.'}
        </Card>
      ) : (
        <Card className="divide-y divide-border">
          {items.map((unit) => (
            <div key={unit.unit} className="flex flex-wrap items-center justify-between gap-3 px-4 py-3">
              <div className="min-w-0 flex-1">
                <div className="flex items-center gap-2">
                  <span className="truncate font-medium">{unit.unit}</span>
                  <Badge variant={statusVariant(unit.active)} className="text-[10px]">
                    {unit.active}/{unit.sub}
                  </Badge>
                </div>
                <p className="truncate text-xs text-muted-foreground">{unit.description || unit.load}</p>
              </div>
              <ActionButtons
                busy={busyKey === unit.unit}
                onAction={(op) =>
                  void run(unit.unit, () =>
                    scope === 'user'
                      ? runDeviceUserService(deviceId ?? '', unit.unit, op)
                      : runDeviceService(deviceId ?? '', unit.unit, op)
                  )
                }
              />
            </div>
          ))}
        </Card>
      )}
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
            return (
              <div
                key={`${text(container.ID)}-${index}`}
                className="flex flex-wrap items-center justify-between gap-3 px-4 py-3"
              >
                <div className="min-w-0 flex-1">
                  <div className="flex items-center gap-2">
                    <span className="truncate font-medium">{name}</span>
                    <Badge
                      variant={state === 'running' ? 'success' : state === 'exited' ? 'warning' : 'secondary'}
                      className="text-[10px]"
                    >
                      {text(container.Status) || state || 'unknown'}
                    </Badge>
                  </div>
                  <p className="truncate text-xs text-muted-foreground">
                    {text(container.Image)} {text(container.Ports)}
                  </p>
                </div>
                <ActionButtons
                  busy={busyKey === name}
                  onAction={(op) => void run(name, () => runDeviceContainer(deviceId ?? '', name, op))}
                />
              </div>
            )
          })}
        </Card>
      )}
    </PageLayout>
  )
}
