import { formatRelativeTime } from '@/shared/lib/utils'
import { useTower } from '@/shared/tower'
import { setDevicePolicy } from '@/shared/tower/client'
import { Button } from '@/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/ui/card'
import { Input } from '@/ui/input'
import { Label } from '@/ui/label'
import { NativeSelect, NativeSelectOption } from '@/ui/native-select'
import { Loader2, Play, RotateCw, Save, ShieldAlert, Square, Stethoscope, Trash2 } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useNavigate, useParams } from 'react-router-dom'
import { toast } from 'sonner'
import { DiagnoseDialog } from '../components/DiagnoseDialog'
import { RecentChanges } from '../components/RecentChanges'
import { useDeviceActions } from '../hooks/useDeviceActions'

export function DeviceSettingsPage() {
  const { deviceId } = useParams<{ deviceId: string }>()
  const navigate = useNavigate()
  const { mode, devices, refresh } = useTower()
  const device = devices.find((item) => item.id === deviceId)
  const { run, busy } = useDeviceActions(device, () => navigate('/devices'))

  const [policy, setPolicy] = useState<'keep_running' | 'stop_after_grace'>(device?.on_disconnect ?? 'keep_running')
  const [grace, setGrace] = useState(String(device?.disconnect_grace_sec ?? 60))
  const [savingPolicy, setSavingPolicy] = useState(false)
  const [diagnoseOpen, setDiagnoseOpen] = useState(false)

  useEffect(() => {
    if (!device) return
    setPolicy(device.on_disconnect ?? 'keep_running')
    setGrace(String(device.disconnect_grace_sec ?? 60))
  }, [device?.id, device?.on_disconnect, device?.disconnect_grace_sec]) // eslint-disable-line react-hooks/exhaustive-deps

  if (mode === 'standalone' || !device) {
    return (
      <div className="p-6 text-sm text-muted-foreground">
        {mode === 'standalone' ? 'Not connected to a control tower.' : 'Device not found.'}
      </div>
    )
  }

  const online = device.status === 'online'
  const problem = !online && device.deployment?.status === 'failed' ? device.deployment.error : undefined
  const hostKeyChanged = problem?.includes('host key changed') ?? false

  const handleSavePolicy = async () => {
    const parsedGrace = Math.max(5, Number.parseInt(grace, 10) || 60)
    setSavingPolicy(true)
    try {
      await setDevicePolicy(device.id, policy, parsedGrace)
      await refresh()
      toast.success('Disconnect policy updated')
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Failed to update disconnect policy')
    } finally {
      setSavingPolicy(false)
    }
  }

  return (
    <div className="h-full overflow-auto p-4 md:p-6">
      <div className="max-w-3xl space-y-6">
        {/* Agent Behaviour */}
        <Card>
          <CardHeader>
            <CardTitle className="text-base">Agent Behaviour</CardTitle>
            <CardDescription>
              Controls how managed services on this device react when connection to the master drops.
            </CardDescription>
          </CardHeader>
          <CardContent className="space-y-4">
            <div className="flex flex-wrap items-end gap-4">
              <div className="min-w-56 flex-1 space-y-1.5">
                <Label htmlFor={`policy-${device.id}`}>On network disconnect</Label>
                <NativeSelect
                  id={`policy-${device.id}`}
                  value={policy}
                  onChange={(e) => setPolicy(e.target.value as 'keep_running' | 'stop_after_grace')}
                >
                  <NativeSelectOption value="keep_running">Keep managed services running</NativeSelectOption>
                  <NativeSelectOption value="stop_after_grace">Stop services after grace period</NativeSelectOption>
                </NativeSelect>
              </div>
              {policy === 'stop_after_grace' && (
                <div className="w-36 space-y-1.5">
                  <Label htmlFor={`grace-${device.id}`}>Grace (seconds)</Label>
                  <Input
                    id={`grace-${device.id}`}
                    type="number"
                    min={5}
                    value={grace}
                    onChange={(e) => setGrace(e.target.value)}
                  />
                </div>
              )}
              <Button size="sm" disabled={savingPolicy} onClick={() => void handleSavePolicy()}>
                {savingPolicy ? <Loader2 className="mr-2 h-4 w-4 animate-spin" /> : <Save className="mr-2 h-4 w-4" />}
                Save policy
              </Button>
            </div>
          </CardContent>
        </Card>

        {/* Agent Lifecycle & Diagnostics */}
        <Card>
          <CardHeader>
            <CardTitle className="text-base">Agent Lifecycle & Diagnostics</CardTitle>
            <CardDescription>
              Inspect connectivity or start, restart, and stop the agent process on {device.name}.
            </CardDescription>
          </CardHeader>
          <CardContent className="space-y-4">
            <div className="flex flex-wrap items-center gap-2">
              <Button variant="outline" size="sm" onClick={() => setDiagnoseOpen(true)}>
                <Stethoscope className="mr-2 h-4 w-4" />
                Diagnose connection
              </Button>
              {hostKeyChanged && (
                <Button variant="outline" size="sm" disabled={busy} onClick={() => void run('trust')}>
                  <ShieldAlert className="mr-2 h-4 w-4 text-warning" />
                  Trust new SSH host key
                </Button>
              )}
              {device.managed && online && (
                <Button variant="outline" size="sm" disabled={busy} onClick={() => void run('restart')}>
                  <RotateCw className="mr-2 h-4 w-4" />
                  Restart agent
                </Button>
              )}
              {(device.managed || (online && !device.master)) && (
                <Button variant="outline" size="sm" disabled={busy} onClick={() => void run(online ? 'stop' : 'start')}>
                  {busy ? (
                    <Loader2 className="mr-2 h-4 w-4 animate-spin" />
                  ) : online ? (
                    <Square className="mr-2 h-4 w-4" />
                  ) : (
                    <Play className="mr-2 h-4 w-4" />
                  )}
                  {online ? 'Stop agent' : 'Install / Start agent'}
                </Button>
              )}
            </div>

            <div className="divide-y divide-border/60 rounded-md border px-3 text-xs">
              <div className="flex items-center justify-between gap-4 py-2">
                <span className="text-muted-foreground">Device ID</span>
                <span className="font-mono text-foreground">{device.id}</span>
              </div>
              <div className="flex items-center justify-between gap-4 py-2">
                <span className="text-muted-foreground">Hostname</span>
                <span className="font-mono text-foreground">{device.hostname || '—'}</span>
              </div>
              <div className="flex items-center justify-between gap-4 py-2">
                <span className="text-muted-foreground">Platform / Version</span>
                <span className="font-mono text-foreground">
                  {[device.platform, device.version].filter(Boolean).join(' · ') || '—'}
                </span>
              </div>
              {device.deployment && (
                <div className="flex items-center justify-between gap-4 py-2">
                  <span className="text-muted-foreground">SSH target</span>
                  <span className="font-mono text-foreground">
                    {device.deployment.user}@{device.deployment.host}:{device.deployment.ssh_port}
                  </span>
                </div>
              )}
              <div className="flex items-center justify-between gap-4 py-2">
                <span className="text-muted-foreground">Last seen</span>
                <span className="text-foreground">{device.last_seen ? formatRelativeTime(device.last_seen) : '—'}</span>
              </div>
            </div>
          </CardContent>
        </Card>

        {/* Recent Agent Activity */}
        <RecentChanges deviceId={device.id} />

        {/* Danger Zone */}
        <Card className="border-destructive/30">
          <CardHeader>
            <CardTitle className="text-base text-destructive">Danger Zone</CardTitle>
            <CardDescription>
              Uninstalls the agent if reachable and removes this device and its history from the control tower.
            </CardDescription>
          </CardHeader>
          <CardContent>
            <Button variant="destructive" size="sm" disabled={busy || device.master} onClick={() => void run('remove')}>
              <Trash2 className="mr-2 h-4 w-4" />
              Remove device
            </Button>
            {device.master && (
              <p className="mt-2 text-xs text-muted-foreground">
                The local master device cannot be removed while the master’s local agent is enabled.
              </p>
            )}
          </CardContent>
        </Card>
      </div>

      <DiagnoseDialog
        deviceId={device.id}
        deviceName={device.name}
        open={diagnoseOpen}
        onOpenChange={setDiagnoseOpen}
      />
    </div>
  )
}
