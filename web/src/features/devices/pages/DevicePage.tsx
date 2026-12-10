import { formatRelativeTime } from '@/shared/lib/utils'
import { useTower } from '@/shared/tower'
import type { FleetDevice } from '@/shared/tower/types'
import { Alert, AlertDescription, AlertTitle } from '@/ui/alert'
import { CircleAlert } from 'lucide-react'
import { useState } from 'react'
import { useParams } from 'react-router-dom'
import { DiagnoseDialog } from '@/shared/components/DiagnoseDialog'
import { Overview } from '../components/Overview'
import { useDeviceHistory } from '../hooks/useDeviceHistory'
import { useDeviceStats } from '../hooks/useDeviceStats'

export function DevicePage() {
  const { deviceId } = useParams<{ deviceId: string }>()
  const { devices } = useTower()
  const device = devices.find((item) => item.id === deviceId)
  const live = useDeviceStats(device?.id, device?.status === 'online')
  const history = useDeviceHistory(device?.id)
  const [diagnoseOpen, setDiagnoseOpen] = useState(false)

  // DeviceProvider already renders the not-found and connecting states.
  if (!device) return null

  const managedDevice: FleetDevice = device
  const online = managedDevice.status === 'online'
  const problem = !online && managedDevice.deployment?.status === 'failed' ? managedDevice.deployment.error : undefined

  return (
    <div className="h-full overflow-auto p-4 md:p-6">
      <div className="space-y-4">
        {!online && (
          <Alert variant="destructive">
            <CircleAlert className="h-4 w-4" />
            <AlertTitle>
              Offline{managedDevice.offline_since ? ` since ${formatRelativeTime(managedDevice.offline_since)}` : ''}
            </AlertTitle>
            <AlertDescription>
              {problem ||
                managedDevice.offline_reason ||
                'No live agent stream. Use Start agent or Diagnose in the device bar above.'}
            </AlertDescription>
          </Alert>
        )}

        <Overview
          device={managedDevice}
          stats={live.stats ?? managedDevice.stats ?? null}
          liveSamples={live.liveSamples}
          connected={live.connected}
          history={history.samples}
          historyError={history.error}
          onDiagnose={() => setDiagnoseOpen(true)}
        />
        <DiagnoseDialog
          deviceId={managedDevice.id}
          deviceName={managedDevice.name}
          open={diagnoseOpen}
          onOpenChange={setDiagnoseOpen}
        />
      </div>
    </div>
  )
}
