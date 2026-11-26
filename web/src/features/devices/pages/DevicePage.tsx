import { PageLayout } from '@/layouts'
import { StatusBadge } from '@/shared/components'
import { formatRelativeTime } from '@/shared/lib/utils'
import { setDevicePolicy, useTower } from '@/shared/tower'
import type { FleetDevice } from '@/shared/tower/types'
import { Alert, AlertDescription, AlertTitle } from '@/ui/alert'
import { Button } from '@/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/ui/card'
import { Input } from '@/ui/input'
import { Label } from '@/ui/label'
import { NativeSelect, NativeSelectOption } from '@/ui/native-select'
import { ArrowLeft, CircleAlert, Loader2, Play, Save, Square, Trash2 } from 'lucide-react'
import { useEffect, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { toast } from 'sonner'
import { BtopView } from '../components/BtopView'
import { DiagnoseButton } from '../components/DiagnoseDialog'
import { RecentChanges } from '../components/RecentChanges'
import { useDeviceActions } from '../hooks/useDeviceActions'
import { useDeviceHistory } from '../hooks/useDeviceHistory'
import { useDeviceStats } from '../hooks/useDeviceStats'

function DisconnectPolicyCard({ device, onSaved }: { device: FleetDevice; onSaved: () => Promise<void> }) {
  const [policy, setPolicy] = useState<'keep_running' | 'stop_after_grace'>(device.on_disconnect ?? 'keep_running')
  const [grace, setGrace] = useState(String(device.disconnect_grace_sec ?? 60))
  const [saving, setSaving] = useState(false)

  useEffect(() => {
    setPolicy(device.on_disconnect ?? 'keep_running')
    setGrace(String(device.disconnect_grace_sec ?? 60))
  }, [device.id, device.on_disconnect, device.disconnect_grace_sec])

  const handleSave = async () => {
    const parsedGrace = Math.max(5, Number.parseInt(grace, 10) || 60)
    setSaving(true)
    try {
      await setDevicePolicy(device.id, policy, parsedGrace)
      await onSaved()
      toast.success('Disconnect policy updated')
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Failed to update disconnect policy')
    } finally {
      setSaving(false)
    }
  }

  return (
    <Card>
      <CardHeader className="pb-3">
        <CardTitle className="text-sm">Network Disconnect Policy</CardTitle>
        <CardDescription>
          Controls what managed services do when this device loses connection to the master.
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-wrap items-end gap-4">
        <div className="min-w-56 flex-1 space-y-1.5">
          <Label htmlFor={`policy-${device.id}`}>When disconnected</Label>
          <NativeSelect
            id={`policy-${device.id}`}
            value={policy}
            onChange={(e) => setPolicy(e.target.value as 'keep_running' | 'stop_after_grace')}
          >
            <NativeSelectOption value="keep_running">Keep services running</NativeSelectOption>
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
        <Button size="sm" variant="outline" disabled={saving} onClick={() => void handleSave()}>
          {saving ? <Loader2 className="mr-2 h-3.5 w-3.5 animate-spin" /> : <Save className="mr-2 h-3.5 w-3.5" />}
          Save policy
        </Button>
      </CardContent>
    </Card>
  )
}

export function DevicePage() {
  const { deviceId } = useParams<{ deviceId: string }>()
  const { mode, devices, refresh } = useTower()
  const navigate = useNavigate()
  const device = devices.find((item) => item.id === deviceId)
  const live = useDeviceStats(device?.id, mode === 'tower' && device?.status === 'online')
  const history = useDeviceHistory(device?.id, mode === 'tower')
  const { run, busy } = useDeviceActions(device, () => navigate('/devices'))

  if (mode === 'standalone' || !device) {
    return (
      <PageLayout
        title="Device"
        description={mode === 'standalone' ? 'Not connected to a control tower' : 'Device not found'}
      >
        <Button asChild variant="outline">
          <Link to="/devices">
            <ArrowLeft className="mr-2 h-4 w-4" />
            Back to fleet
          </Link>
        </Button>
      </PageLayout>
    )
  }

  const managedDevice: FleetDevice = device
  const online = managedDevice.status === 'online'

  return (
    <PageLayout
      title={managedDevice.name}
      description={`${managedDevice.hostname || 'device'} · ${managedDevice.url || 'agent URL pending'}`}
      actions={
        <div className="flex items-center gap-2">
          <StatusBadge status={managedDevice.status} className="mr-1" />
          <Button asChild variant="outline" size="sm">
            <Link to="/devices">
              <ArrowLeft className="mr-2 h-4 w-4" />
              Devices
            </Link>
          </Button>
          <DiagnoseButton deviceId={managedDevice.id} deviceName={managedDevice.name} />
          {managedDevice.managed && (
            <Button variant="outline" size="sm" disabled={busy} onClick={() => void run(online ? 'stop' : 'start')}>
              {busy ? (
                <Loader2 className="mr-2 h-4 w-4 animate-spin" />
              ) : online ? (
                <Square className="mr-2 h-3.5 w-3.5" />
              ) : (
                <Play className="mr-2 h-3.5 w-3.5" />
              )}
              {online ? 'Stop agent' : 'Start agent'}
            </Button>
          )}
          <Button
            variant="ghost"
            size="icon-sm"
            disabled={busy}
            title="Remove device"
            onClick={() => void run('remove')}
          >
            <Trash2 className="h-4 w-4 text-destructive" />
          </Button>
        </div>
      }
    >
      <div className="space-y-6">
        {!online && (
          <Alert variant="destructive">
            <CircleAlert />
            <AlertTitle>
              Device offline
              {managedDevice.offline_since ? ` since ${formatRelativeTime(managedDevice.offline_since)}` : ''}
            </AlertTitle>
            <AlertDescription>
              {managedDevice.offline_reason ||
                (managedDevice.deployment?.status === 'failed' ? managedDevice.deployment.error : '') ||
                'No live agent stream. Run Diagnose to inspect the connection chain.'}
            </AlertDescription>
          </Alert>
        )}
        <BtopView
          device={managedDevice}
          stats={live.stats ?? managedDevice.stats ?? null}
          processes={live.processes}
          connected={live.connected}
          history={history}
        />
        <DisconnectPolicyCard device={managedDevice} onSaved={refresh} />
        <RecentChanges deviceId={managedDevice.id} />
      </div>
    </PageLayout>
  )
}
