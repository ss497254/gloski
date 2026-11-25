import { DeviceProvider } from '@/shared/context'
import { Outlet, useParams } from 'react-router-dom'

/**
 * Provides the current device to all routes under /devices/:deviceId.
 *
 * The key remounts the device subtree when the route changes device. Without
 * it React keeps the same page mounted across a switch, so terminals, jobs,
 * files and stats would keep state from the previous device.
 */
export function DeviceLayout() {
  const { deviceId } = useParams<{ deviceId: string }>()

  return (
    <DeviceProvider key={deviceId}>
      <Outlet />
    </DeviceProvider>
  )
}
