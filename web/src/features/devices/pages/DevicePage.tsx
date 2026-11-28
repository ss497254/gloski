import { formatRelativeTime } from '@/shared/lib/utils'
import { useTower } from '@/shared/tower'
import type { FleetDevice } from '@/shared/tower/types'
import { Alert, AlertDescription, AlertTitle } from '@/ui/alert'
import { CircleAlert } from 'lucide-react'
import { useParams } from 'react-router-dom'
import { BtopView } from '../components/BtopView'
import { useDeviceHistory } from '../hooks/useDeviceHistory'
import { useDeviceStats } from '../hooks/useDeviceStats'

export function DevicePage() {
  const { deviceId } = useParams<{ deviceId: string }>()
  const { mode, devices } = useTower()
  const device = devices.find((item) => item.id === deviceId)
  const live = useDeviceStats(device?.id, mode === 'tower' && device?.status === 'online')
  const history = useDeviceHistory(device?.id, mode === 'tower')

  if (mode === 'standalone' || !device) {
    return (
      <div className="p-6 text-sm text-muted-foreground">
        {mode === 'standalone' ? 'Not connected to a control tower.' : 'Device not found.'}
      </div>
    )
  }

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

        <BtopView
          device={managedDevice}
          stats={live.stats ?? managedDevice.stats ?? null}
          liveSamples={live.liveSamples}
          connected={live.connected}
          history={history}
        />
      </div>
    </div>
  )
}
