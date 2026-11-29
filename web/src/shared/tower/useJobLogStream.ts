import { GloskiClient, jobId as toJobId, unwrap, type JobLogDelta, type JobLogPage } from '@/shared/api'
import { deviceApiPrefix } from './client'
import { useTowerOptional } from './TowerContext'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'

export interface JobLogStreamState {
  text: string
  startOffset: number
  endOffset: number
  totalBytes: number
  hasMoreBefore: boolean
  loading: boolean
  loadingOlder: boolean
  error: string
}

interface ScopedLogState extends JobLogStreamState {
  key: string
}

const EMPTY_LOG_STATE: JobLogStreamState = {
  text: '',
  startOffset: 0,
  endOffset: 0,
  totalBytes: 0,
  hasMoreBefore: false,
  loading: false,
  loadingOlder: false,
  error: '',
}

/**
 * Tail-first addressed log store:
 * - Fetches the latest tail slice once on open.
 * - Subscribes to `job_logs:<jobId>` on the global WebSocket and appends
 *   addressed deltas (`start_offset` / `end_offset`).
 * - Backfills via `?mode=after&offset=...` on gaps, partial overlaps (avoiding
 *   UTF-16 vs UTF-8 slicing mismatches), or WebSocket reconnects.
 * - Supports strict `before` pagination (`loadOlder`) and `jumpToLatest`.
 */
export function useJobLogStream(deviceId: string | undefined, jobId: string | null) {
  const tower = useTowerOptional()
  const subscribeTopic = tower?.subscribeTopic
  const wsConnected = tower?.connected ?? false

  const currentKey = deviceId && jobId ? `${deviceId}:${jobId}` : ''
  const client = useMemo(
    () => (deviceId ? new GloskiClient({ url: '', apiPrefix: deviceApiPrefix(deviceId) }) : null),
    [deviceId]
  )
  const [state, setState] = useState<ScopedLogState>({ key: '', ...EMPTY_LOG_STATE })
  const stateRef = useRef<ScopedLogState>({ key: '', ...EMPTY_LOG_STATE })

  useEffect(() => () => client?.dispose(), [client])

  const gapRequestsRef = useRef(new Map<string, { fetching: boolean; pending: boolean }>())
  const activeKeyRef = useRef('')
  const loadedKeyRef = useRef('')

  const setScoped = useCallback((key: string, updater: (prev: JobLogStreamState) => JobLogStreamState) => {
    // Keep the ref authoritative and current. React batches state updates, so
    // relying on a lazy updater to refresh the ref loses offsets between two
    // deltas arriving in the same tick.
    const base: JobLogStreamState = stateRef.current.key === key ? stateRef.current : EMPTY_LOG_STATE
    const next: ScopedLogState = { key, ...updater(base) }
    stateRef.current = next
    setState(next)
  }, [])

  const applyPage = useCallback(
    (key: string, page: JobLogPage) => {
      setScoped(key, (prev) => ({
        ...prev,
        text: page.text,
        startOffset: page.start_offset,
        endOffset: page.end_offset,
        totalBytes: page.total_bytes,
        hasMoreBefore: page.has_more_before,
        loading: false,
        error: '',
      }))
    },
    [setScoped]
  )

  const recoverGap = useCallback(
    async (client: GloskiClient, id: string, key: string) => {
      const requestState = gapRequestsRef.current.get(key) ?? { fetching: false, pending: false }
      if (requestState.fetching) {
        requestState.pending = true
        gapRequestsRef.current.set(key, requestState)
        return
      }
      requestState.fetching = true
      gapRequestsRef.current.set(key, requestState)
      try {
        do {
          requestState.pending = false
          for (let step = 0; step < 8; step++) {
            if (activeKeyRef.current !== key) return
            const cur = stateRef.current.key === key ? stateRef.current : EMPTY_LOG_STATE
            const from = cur.endOffset
            const page = unwrap(await client.jobs.getLogPage(toJobId(id), { mode: 'after', offset: from }))
            if (activeKeyRef.current !== key) return
            if (!page.text || page.end_offset <= from) {
              setScoped(key, (prev) => ({ ...prev, totalBytes: Math.max(prev.totalBytes, page.total_bytes) }))
              break
            }
            // A delta may have advanced the store while this page was in
            // flight. Retry from the new end instead of discarding the page.
            const current = stateRef.current.key === key ? stateRef.current : EMPTY_LOG_STATE
            if (page.start_offset !== current.endOffset) continue
            setScoped(key, (prev) => ({
              ...prev,
              text: prev.text + page.text,
              endOffset: page.end_offset,
              totalBytes: Math.max(prev.totalBytes, page.total_bytes),
            }))
            if (!page.has_more_after) break
          }
        } while (requestState.pending && activeKeyRef.current === key)
        if (activeKeyRef.current === key) {
          setScoped(key, (prev) => (prev.error ? { ...prev, error: '' } : prev))
        }
      } catch (err) {
        if (activeKeyRef.current !== key) return
        if (err instanceof Error && err.message === 'Request cancelled') return
        setScoped(key, (prev) => ({
          ...prev,
          error: err instanceof Error ? err.message : 'Failed to catch up on new log output',
        }))
      } finally {
        gapRequestsRef.current.delete(key)
      }
    },
    [setScoped]
  )

  useEffect(() => {
    if (!deviceId || !jobId || !client) {
      activeKeyRef.current = ''
      loadedKeyRef.current = ''
      return
    }

    const key = `${deviceId}:${jobId}`
    activeKeyRef.current = key
    const controller = new AbortController()

    const alreadyLoaded = loadedKeyRef.current === key
    let initialized = alreadyLoaded
    const bufferedDeltas: JobLogDelta[] = []

    const applyDelta = (delta: JobLogDelta) => {
      const cur = stateRef.current.key === key ? stateRef.current : EMPTY_LOG_STATE
      if (delta.end_offset <= cur.endOffset) {
        return
      }
      if (delta.start_offset === cur.endOffset) {
        setScoped(key, (prev) => ({
          ...prev,
          text: prev.text + delta.data,
          endOffset: delta.end_offset,
          totalBytes: Math.max(prev.totalBytes, delta.end_offset),
        }))
        return
      }
      // Either a gap (start_offset > cur.endOffset) or partial byte overlap
      // (start_offset < cur.endOffset): recover exact UTF-8 slice via after API.
      void recoverGap(client, jobId, key)
    }

    // Subscribe to live job log deltas via /api/fleet/ws (`job_logs:<jobId>`).
    // Standalone mode was removed, so TowerProvider always supplies subscribeTopic.
    const unsubscribe = subscribeTopic
      ? subscribeTopic(`job_logs:${jobId}`, (event) => {
          if (activeKeyRef.current !== key || event.type !== 'job.log' || !event.delta) return
          if (!initialized) {
            bufferedDeltas.push(event.delta)
            return
          }
          applyDelta(event.delta)
        })
      : () => {}

    if (alreadyLoaded) {
      // On WebSocket reconnect, catch up from endOffset without wiping older
      // pages already loaded via "Load older".
      if (wsConnected) {
        void recoverGap(client, jobId, key)
      }
    } else {
      void client.jobs
        .getLogPage(toJobId(jobId), { mode: 'tail' }, { signal: controller.signal })
        .then(unwrap)
        .then((page) => {
          if (activeKeyRef.current !== key || controller.signal.aborted) return
          loadedKeyRef.current = key
          applyPage(key, page)
          initialized = true
          for (const d of bufferedDeltas) {
            applyDelta(d)
          }
          bufferedDeltas.length = 0
        })
        .catch((err) => {
          if (activeKeyRef.current !== key || controller.signal.aborted) return
          setScoped(key, (prev) => ({
            ...prev,
            loading: false,
            error: err instanceof Error ? err.message : 'Failed to load logs',
          }))
        })
    }

    return () => {
      controller.abort()
      unsubscribe()
    }
  }, [deviceId, jobId, client, wsConnected, subscribeTopic, applyPage, recoverGap, setScoped])

  const loadOlder = useCallback(async () => {
    if (!deviceId || !jobId || !client) return
    const key = `${deviceId}:${jobId}`
    const cur = stateRef.current.key === key ? stateRef.current : EMPTY_LOG_STATE
    if (!cur.hasMoreBefore || cur.loadingOlder) return
    setScoped(key, (prev) => ({ ...prev, loadingOlder: true }))
    try {
      const page = unwrap(await client.jobs.getLogPage(toJobId(jobId), { mode: 'before', offset: cur.startOffset }))
      if (activeKeyRef.current !== key) return
      setScoped(key, (prev) => {
        if (page.end_offset !== prev.startOffset) {
          return { ...prev, loadingOlder: false }
        }
        return {
          ...prev,
          text: page.text + prev.text,
          startOffset: page.start_offset,
          totalBytes: Math.max(prev.totalBytes, page.total_bytes),
          hasMoreBefore: page.has_more_before,
          loadingOlder: false,
        }
      })
    } catch (err) {
      if (activeKeyRef.current !== key) return
      setScoped(key, (prev) => ({
        ...prev,
        loadingOlder: false,
        error: err instanceof Error ? err.message : 'Failed to load earlier logs',
      }))
    }
  }, [deviceId, jobId, client, setScoped])

  const jumpToLatest = useCallback(async () => {
    if (!deviceId || !jobId || !client) return
    const key = `${deviceId}:${jobId}`
    setScoped(key, (prev) => ({ ...prev, loading: true }))
    try {
      const page = unwrap(await client.jobs.getLogPage(toJobId(jobId), { mode: 'tail' }))
      if (activeKeyRef.current !== key) return
      loadedKeyRef.current = key
      applyPage(key, page)
    } catch (err) {
      if (activeKeyRef.current !== key) return
      setScoped(key, (prev) => ({
        ...prev,
        loading: false,
        error: err instanceof Error ? err.message : 'Failed to load latest logs',
      }))
    }
  }, [deviceId, jobId, client, applyPage, setScoped])

  const active: JobLogStreamState =
    state.key === currentKey ? state : { ...EMPTY_LOG_STATE, loading: Boolean(currentKey) }

  return {
    ...active,
    loadOlder,
    jumpToLatest,
  }
}
