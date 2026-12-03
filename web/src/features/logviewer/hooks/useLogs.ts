import { listLogs, type LogEntry, type LogQuery } from '@/shared/tower'
import { useCallback, useEffect, useRef, useState } from 'react'
import { LOG_PAGE_SIZE, mergeNewest } from '../lib/logs'

const LIVE_REFRESH_MS = 3000

export type LogFilters = Pick<LogQuery, 'device' | 'source' | 'level' | 'trace' | 'q' | 'kind' | 'code'>

/**
 * Loads log lines for the given filters, newest first. `loadOlder` pages
 * backwards; while `live` is on, new lines are fetched every few seconds and
 * put on top.
 */
export function useLogs(filters: LogFilters, live: boolean) {
  const [entries, setEntries] = useState<LogEntry[]>([])
  const [loading, setLoading] = useState(true)
  const [loadingOlder, setLoadingOlder] = useState(false)
  const [hasOlder, setHasOlder] = useState(false)
  const [error, setError] = useState<string | null>(null)

  // Filters change while requests are in flight; a reply for old filters must
  // not land in the new list.
  const generation = useRef(0)
  const entriesRef = useRef<LogEntry[]>([])
  entriesRef.current = entries
  const busyOlder = useRef(false)
  const busyRefresh = useRef(false)

  const { device, source, level, trace, q, kind, code } = filters

  const fetchPage = useCallback(
    (before?: number) => listLogs({ device, source, level, trace, q, kind, code, before, limit: LOG_PAGE_SIZE }),
    [device, source, level, trace, q, kind, code]
  )

  // First page, and again whenever the filters change.
  useEffect(() => {
    const current = ++generation.current
    setLoading(true)
    setEntries([])
    setHasOlder(false)
    fetchPage()
      .then((page) => {
        if (current !== generation.current) return
        setEntries(page)
        setHasOlder(page.length >= LOG_PAGE_SIZE)
        setError(null)
      })
      .catch((err: unknown) => {
        if (current !== generation.current) return
        setError(err instanceof Error ? err.message : 'Failed to load logs')
      })
      .finally(() => {
        if (current === generation.current) setLoading(false)
      })
  }, [fetchPage])

  const refresh = useCallback(async () => {
    if (busyRefresh.current) return
    busyRefresh.current = true
    const current = generation.current
    try {
      const page = await fetchPage()
      if (current !== generation.current) return
      setEntries((shown) => mergeNewest(shown, page))
      setError(null)
    } catch (err) {
      if (current !== generation.current) return
      setError(err instanceof Error ? err.message : 'Failed to load logs')
    } finally {
      busyRefresh.current = false
    }
  }, [fetchPage])

  useEffect(() => {
    if (!live) return
    const timer = setInterval(() => void refresh(), LIVE_REFRESH_MS)
    return () => clearInterval(timer)
  }, [live, refresh])

  const loadOlder = useCallback(async () => {
    const shown = entriesRef.current
    if (busyOlder.current || shown.length === 0) return
    busyOlder.current = true
    setLoadingOlder(true)
    const current = generation.current
    try {
      const page = await fetchPage(shown[shown.length - 1].id)
      if (current !== generation.current) return
      setEntries((now) => [...now, ...page])
      setHasOlder(page.length >= LOG_PAGE_SIZE)
    } catch (err) {
      if (current === generation.current) setError(err instanceof Error ? err.message : 'Failed to load older logs')
    } finally {
      busyOlder.current = false
      setLoadingOlder(false)
    }
  }, [fetchPage])

  return { entries, loading, loadingOlder, hasOlder, error, refresh, loadOlder }
}
