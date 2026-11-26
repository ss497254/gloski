import { deviceApiPrefix, useTowerOptional } from '@/shared/tower'
import type { ProcessInfo, SystemStats } from '@/shared/api'
import { useEffect, useState } from 'react'

interface DeviceStatsState {
  stats: SystemStats | null
  processes: ProcessInfo[]
  connected: boolean
  error: string | null
}

interface ScopedDeviceStatsState extends DeviceStatsState {
  deviceId: string | undefined
}

interface ProcessResponse {
  processes?: ProcessInfo[]
  data?: { processes?: ProcessInfo[] }
}

const EMPTY_STATE: DeviceStatsState = {
  stats: null,
  processes: [],
  connected: false,
  error: null,
}

const PROCESS_POLL_MS = 2500

/** Live stats over the global WebSocket topic subscription (`stats:<deviceId>`) plus processes fetch. */
export function useDeviceStats(deviceId: string | undefined, enabled = true): DeviceStatsState {
  const tower = useTowerOptional()
  const subscribeTopic = tower?.subscribeTopic
  const wsConnected = tower?.connected ?? false
  const cachedStats = deviceId ? (tower?.devices.find((d) => d.id === deviceId)?.stats ?? null) : null

  const [state, setState] = useState<ScopedDeviceStatsState>({
    deviceId: undefined,
    ...EMPTY_STATE,
  })

  useEffect(() => {
    if (!deviceId || !enabled || !subscribeTopic) return

    let stopped = false
    let processTimer: ReturnType<typeof setTimeout> | null = null
    let processController: AbortController | null = null

    const unsubscribe = subscribeTopic(`stats:${deviceId}`, (event) => {
      if (stopped || event.type !== 'device.stats' || !event.stats) return
      setState((current) => ({
        ...(current.deviceId === deviceId ? current : EMPTY_STATE),
        deviceId,
        stats: event.stats!,
        error: null,
      }))
    })

    const scheduleProcesses = () => {
      if (stopped) return
      if (processTimer) clearTimeout(processTimer)
      if (typeof document !== 'undefined' && document.visibilityState === 'hidden') return
      processTimer = setTimeout(() => void fetchProcesses(), PROCESS_POLL_MS)
    }

    const fetchProcesses = async () => {
      if (stopped) return
      if (typeof document !== 'undefined' && document.visibilityState === 'hidden') return
      processController?.abort()
      const controller = new AbortController()
      processController = controller
      try {
        const response = await fetch(`${deviceApiPrefix(deviceId)}/system/processes?limit=20&sort=cpu`, {
          cache: 'no-store',
          signal: controller.signal,
        })
        if (!response.ok) return
        const payload = (await response.json()) as ProcessResponse
        const list = payload.data?.processes ?? payload.processes
        if (!stopped && !controller.signal.aborted && list) {
          setState((current) => ({
            ...(current.deviceId === deviceId ? current : EMPTY_STATE),
            deviceId,
            processes: list,
          }))
        }
      } catch {
        // The global WebSocket surfaces connectivity.
      } finally {
        if (processController === controller) {
          processController = null
        }
        scheduleProcesses()
      }
    }

    const handleVisibility = () => {
      if (stopped || typeof document === 'undefined') return
      if (document.visibilityState === 'visible') {
        if (processTimer) clearTimeout(processTimer)
        void fetchProcesses()
      } else if (processTimer) {
        clearTimeout(processTimer)
        processTimer = null
      }
    }

    void fetchProcesses()
    if (typeof document !== 'undefined') {
      document.addEventListener('visibilitychange', handleVisibility)
    }

    return () => {
      stopped = true
      unsubscribe()
      if (processTimer) clearTimeout(processTimer)
      processController?.abort()
      if (typeof document !== 'undefined') {
        document.removeEventListener('visibilitychange', handleVisibility)
      }
    }
  }, [deviceId, enabled, subscribeTopic])

  if (!deviceId || !enabled) {
    return EMPTY_STATE
  }
  const active = state.deviceId === deviceId ? state : EMPTY_STATE
  return {
    stats: active.stats ?? cachedStats,
    processes: active.processes,
    connected: wsConnected,
    error: active.error,
  }
}
