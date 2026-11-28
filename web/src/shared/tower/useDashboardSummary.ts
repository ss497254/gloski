import { useCallback, useEffect, useRef, useState } from 'react'
import { getDashboard } from './client'
import type { DashboardSummary } from './types'

interface DashboardSummaryOptions {
  enabled?: boolean
  refreshEvery?: number
}

/** Loads the master's fleet summary and optionally refreshes it at a steady interval. */
export function useDashboardSummary({ enabled = true, refreshEvery }: DashboardSummaryOptions = {}) {
  const [summary, setSummary] = useState<DashboardSummary | null>(null)
  const [loading, setLoading] = useState(true)
  const [refreshing, setRefreshing] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const inFlightRef = useRef(false)

  const refresh = useCallback(async (manual = false) => {
    if (inFlightRef.current) return
    inFlightRef.current = true
    if (manual) setRefreshing(true)

    try {
      const next = await getDashboard()
      setSummary(next)
      setError(null)
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to load dashboard summary')
    } finally {
      inFlightRef.current = false
      setLoading(false)
      setRefreshing(false)
    }
  }, [])

  useEffect(() => {
    if (!enabled) return
    void refresh()
    if (!refreshEvery) return
    const timer = setInterval(() => void refresh(), refreshEvery)
    return () => clearInterval(timer)
  }, [enabled, refreshEvery, refresh])

  return { summary, loading, refreshing, error, refresh }
}
