import { useTowerOptional } from '@/shared/tower'
import type { SystemStats } from '@/shared/api'
import { useEffect, useState } from 'react'

export interface LiveStatsSample {
  ts: string
  stats: SystemStats
}

interface DeviceStatsState {
  stats: SystemStats | null
  liveSamples: LiveStatsSample[]
  connected: boolean
  error: string | null
}

interface ScopedDeviceStatsState extends DeviceStatsState {
  deviceId: string | undefined
}

const MAX_LIVE_SAMPLES = 150

const EMPTY_STATE: DeviceStatsState = {
  stats: null,
  liveSamples: [],
  connected: false,
  error: null,
}

/** Live stats streamed over the global WebSocket topic subscription (`stats:<deviceId>`). */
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
    const unsubscribe = subscribeTopic(`stats:${deviceId}`, (event) => {
      if (stopped || event.type !== 'device.stats' || !event.stats) return
      const nextStats = event.stats
      const ts = new Date().toISOString()
      setState((current) => {
        const prevSamples = current.deviceId === deviceId ? current.liveSamples : []
        const nextSamples = [...prevSamples, { ts, stats: nextStats }].slice(-MAX_LIVE_SAMPLES)
        return {
          deviceId,
          stats: nextStats,
          liveSamples: nextSamples,
          connected: true,
          error: null,
        }
      })
    })

    return () => {
      stopped = true
      unsubscribe()
    }
  }, [deviceId, enabled, subscribeTopic])

  if (!deviceId || !enabled) {
    return EMPTY_STATE
  }
  const active = state.deviceId === deviceId ? state : EMPTY_STATE
  return {
    stats: active.stats ?? cachedStats,
    liveSamples: active.liveSamples,
    connected: wsConnected,
    error: active.error,
  }
}
