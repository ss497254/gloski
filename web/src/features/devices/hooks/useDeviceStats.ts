import { deviceApiPrefix, deviceStatsSocketUrl } from '@/shared/tower'
import type { ProcessInfo, SystemStats } from '@/shared/api'
import { useEffect, useRef, useState } from 'react'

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

/** Live stats over the master's WebSocket proxy plus a processes poll. */
export function useDeviceStats(deviceId: string | undefined, enabled = true): DeviceStatsState {
  const [state, setState] = useState<ScopedDeviceStatsState>({
    deviceId: undefined,
    ...EMPTY_STATE,
  })
  const reconnectDelay = useRef(1000)

  useEffect(() => {
    if (!deviceId || !enabled) return

    let stopped = false
    let socket: WebSocket | null = null
    let reconnectTimer: ReturnType<typeof setTimeout> | null = null
    let processTimer: ReturnType<typeof setTimeout> | null = null
    let processController: AbortController | null = null

    const connect = () => {
      if (stopped) return
      socket = new WebSocket(deviceStatsSocketUrl(deviceId))

      socket.onopen = () => {
        if (stopped) return
        reconnectDelay.current = 1000
        setState((current) => ({
          ...(current.deviceId === deviceId ? current : EMPTY_STATE),
          deviceId,
          connected: true,
          error: null,
        }))
      }

      socket.onmessage = (event) => {
        if (stopped) return
        try {
          const stats = JSON.parse(event.data) as SystemStats
          setState((current) => ({
            ...(current.deviceId === deviceId ? current : EMPTY_STATE),
            deviceId,
            stats,
            error: null,
          }))
        } catch {
          // Ignore malformed frames.
        }
      }

      socket.onerror = () => {
        if (stopped) return
        setState((current) => ({
          ...(current.deviceId === deviceId ? current : EMPTY_STATE),
          deviceId,
          connected: false,
        }))
      }

      socket.onclose = () => {
        if (stopped) return
        setState((current) => ({
          ...(current.deviceId === deviceId ? current : EMPTY_STATE),
          deviceId,
          connected: false,
        }))
        reconnectTimer = setTimeout(connect, reconnectDelay.current)
        reconnectDelay.current = Math.min(reconnectDelay.current * 2, 15000)
      }
    }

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
        // The stats WebSocket already surfaces connectivity.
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

    connect()
    void fetchProcesses()
    if (typeof document !== 'undefined') {
      document.addEventListener('visibilitychange', handleVisibility)
    }

    return () => {
      stopped = true
      if (reconnectTimer) clearTimeout(reconnectTimer)
      if (processTimer) clearTimeout(processTimer)
      processController?.abort()
      if (typeof document !== 'undefined') {
        document.removeEventListener('visibilitychange', handleVisibility)
      }
      socket?.close()
    }
  }, [deviceId, enabled])

  if (!deviceId || !enabled || state.deviceId !== deviceId) {
    return EMPTY_STATE
  }
  return {
    stats: state.stats,
    processes: state.processes,
    connected: state.connected,
    error: state.error,
  }
}
