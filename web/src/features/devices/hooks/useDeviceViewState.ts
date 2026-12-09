import type { FleetDevice } from '@/shared/tower/types'

/** The derived values both the desktop row and the mobile card render. */
export function useDeviceViewState(device: FleetDevice) {
  const online = device.status === 'online'
  const stats = device.stats
  // A failed deployment is the only structured error for a managed device;
  // the offline reason is free text reported by the agent.
  const problem = !online && device.deployment?.status === 'failed' ? device.deployment.error : undefined
  // The SSH layer reports a changed host key as text, not as a status code.
  const hostKeyChanged = problem?.includes('host key changed') ?? false
  const stopped = device.deployment?.status === 'stopped'
  const status = online ? 'online' : stopped ? 'stopped' : 'offline'
  return { online, stats, problem, hostKeyChanged, stopped, status }
}
