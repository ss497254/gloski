import { getDeviceHistory } from '@/shared/tower'
import type { MetricSample } from '@/shared/tower'
import { useEffect, useState } from 'react'

const refreshEvery = 60_000

interface DeviceHistoryState {
  samples: MetricSample[]
  error: string | null
}

/** Master-recorded metric history, refreshed slowly; live stats use the WS. */
export function useDeviceHistory(deviceId: string | undefined, enabled = true): DeviceHistoryState {
  const [samples, setSamples] = useState<MetricSample[]>([])
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    if (!deviceId || !enabled) {
      setSamples([])
      setError(null)
      return
    }

    let stopped = false
    let timer: ReturnType<typeof setTimeout> | null = null

    // Wait for each response before scheduling the next refresh so slow
    // requests cannot pile up.
    const load = async () => {
      try {
        // Up to 1 hour at 10-second sampling across ~8–15 series is ~2880–5400 rows.
        const data = await getDeviceHistory(deviceId, { range: '1h', limit: 10000 })
        if (stopped) return
        setSamples(data)
        setError(null)
      } catch (err) {
        if (!stopped) {
          setError(err instanceof Error ? err.message : 'Failed to load metric history')
        }
      } finally {
        if (!stopped) timer = setTimeout(() => void load(), refreshEvery)
      }
    }

    void load()
    return () => {
      stopped = true
      if (timer) clearTimeout(timer)
    }
  }, [deviceId, enabled])

  return { samples, error }
}
