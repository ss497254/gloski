import { useEffect } from 'react'
import { create } from 'zustand'
import { getSelfTest } from './client'
import type { SelfTestResult } from './types'

interface MasterHealthState {
  result: SelfTestResult | null
  loading: boolean
  error: string | null
  refresh: () => Promise<SelfTestResult | null>
  ensureLoaded: () => void
  reset: () => void
}

let inFlight: Promise<SelfTestResult | null> | null = null

/** Shared master self-test state so sidebar, dashboard and settings stay in sync. */
export const useMasterHealthStore = create<MasterHealthState>((set, get) => ({
  result: null,
  loading: false,
  error: null,
  refresh: async () => {
    if (inFlight) return inFlight
    set({ loading: true, error: null })
    inFlight = getSelfTest()
      .then((result) => {
        set({ result, loading: false, error: null })
        return result
      })
      .catch((err) => {
        const message = err instanceof Error ? err.message : 'Master self-test failed'
        set({ loading: false, error: message })
        return null
      })
      .finally(() => {
        inFlight = null
      })
    return inFlight
  },
  ensureLoaded: () => {
    const { result, error, refresh } = get()
    if (!result && !error && !inFlight) {
      void refresh()
    }
  },
  reset: () => {
    inFlight = null
    set({ result: null, loading: false, error: null })
  },
}))

/** Subscribes to the shared master self-test result and loads once if needed. */
export function useMasterHealth(autoLoad = false) {
  const result = useMasterHealthStore((state) => state.result)
  const loading = useMasterHealthStore((state) => state.loading)
  const error = useMasterHealthStore((state) => state.error)
  const refresh = useMasterHealthStore((state) => state.refresh)
  const ensureLoaded = useMasterHealthStore((state) => state.ensureLoaded)

  useEffect(() => {
    if (autoLoad) ensureLoaded()
  }, [autoLoad, ensureLoaded])

  return { result, loading, error, refresh }
}
