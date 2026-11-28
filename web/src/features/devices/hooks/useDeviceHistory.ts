import { getDeviceHistory } from '@/shared/tower'
import type { MetricSample } from '@/shared/tower'
import { useEffect, useState } from 'react'

const refreshEvery = 60_000

/** Master-recorded metric history, refreshed slowly; live stats use the WS. */
export function useDeviceHistory(deviceId: string | undefined, enabled = true) {
  const [samples, setSamples] = useState<MetricSample[]>([])

  useEffect(() => {
    if (!deviceId || !enabled) return
    let stopped = false

    const load = async () => {
      try {
        // Up to 1 hour at 10-second sampling across ~8–15 series is ~2880–5400 rows.
        const data = await getDeviceHistory(deviceId, { range: '1h', limit: 10000 })
        if (!stopped) setSamples(data)
      } catch {
        // History is a chart; the live WebSocket already shows connectivity.
      }
    }

    void load()
    const timer = setInterval(() => void load(), refreshEvery)
    return () => {
      stopped = true
      clearInterval(timer)
    }
  }, [deviceId, enabled])

  return samples
}
