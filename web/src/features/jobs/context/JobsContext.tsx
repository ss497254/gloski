/* eslint-disable react-refresh/only-export-components */
import { useDevice } from '@/shared/context'
import { jobId as toJobId, unwrap, type Job, type StartJobOptions } from '@/shared/api'
import { useTowerOptional, type Script } from '@/shared/tower'
import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { useSearchParams } from 'react-router-dom'

interface JobsContextValue {
  jobs: Job[]
  loading: boolean
  error: string

  selectedJob: string | null
  draftScript: Script | null
  loadScriptIntoRunner: (script: Script | null) => void

  startJob: (command: string, cwd?: string, options?: StartJobOptions) => Promise<Job | null>
  stopJob: (id: string) => Promise<void>
  deleteJob: (id: string) => Promise<void>
  selectJob: (id: string) => void
  clearSelectedJob: () => void
  refresh: () => Promise<void>
}

const JobsContext = createContext<JobsContextValue | null>(null)

interface JobsProviderProps {
  children: ReactNode
}

export function JobsProvider({ children }: JobsProviderProps) {
  const { device, deviceId } = useDevice()
  const [searchParams, setSearchParams] = useSearchParams()
  const tower = useTowerOptional()
  const subscribeTopic = tower?.subscribeTopic
  const wsConnected = tower?.connected ?? false

  const [jobs, setJobs] = useState<Job[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [selectedJob, setSelectedJob] = useState<string | null>(() => searchParams.get('job'))
  const [draftScript, setDraftScript] = useState<Script | null>(null)

  const queryJob = searchParams.get('job')
  useEffect(() => {
    // The URL is the source of truth, so Back and device switches cannot leave
    // a job selected that the current URL no longer refers to.
    setSelectedJob(queryJob)
  }, [queryJob])

  const inFlightControllerRef = useRef<AbortController | null>(null)
  const requestSeqRef = useRef(0)

  const fetchJobs = useCallback(
    async (force = false) => {
      if (!force && inFlightControllerRef.current) return
      if (force) {
        inFlightControllerRef.current?.abort()
      }

      const controller = new AbortController()
      inFlightControllerRef.current = controller
      const seq = ++requestSeqRef.current

      try {
        const result = unwrap(await device.getClient().jobs.list({ signal: controller.signal }))
        if (seq === requestSeqRef.current && !controller.signal.aborted) {
          setJobs(result || [])
          setError('')
        }
      } catch (err) {
        if (controller.signal.aborted || (err instanceof Error && err.message === 'Request cancelled')) {
          return
        }
        if (seq === requestSeqRef.current) {
          setError(err instanceof Error ? err.message : 'Failed to fetch jobs')
        }
      } finally {
        if (inFlightControllerRef.current === controller) {
          inFlightControllerRef.current = null
        }
      }
    },
    [device]
  )

  const refresh = useCallback(async () => {
    setLoading(true)
    setError('')
    try {
      await fetchJobs(true)
    } finally {
      setLoading(false)
    }
  }, [fetchJobs])

  const selectJob = useCallback(
    (id: string) => {
      setSelectedJob(id)
      setError('')
      setSearchParams(
        (prev) => {
          const next = new URLSearchParams(prev)
          next.set('job', id)
          return next
        },
        { replace: true }
      )
    },
    [setSearchParams]
  )

  const clearSelectedJob = useCallback(() => {
    setSelectedJob(null)
    setSearchParams(
      (prev) => {
        if (!prev.has('job')) return prev
        const next = new URLSearchParams(prev)
        next.delete('job')
        return next
      },
      { replace: true }
    )
  }, [setSearchParams])

  const startJob = useCallback(
    async (command: string, cwd?: string, options?: StartJobOptions): Promise<Job | null> => {
      if (!command.trim()) return null
      try {
        const job = unwrap(await device.getClient().jobs.start(command, cwd || undefined, options))
        setError('')
        setJobs((prev) => [job, ...prev.filter((j) => j.id !== job.id)])
        selectJob(job.id)
        return job
      } catch (e) {
        setError(e instanceof Error ? e.message : 'Failed to start job')
        return null
      }
    },
    [device, selectJob]
  )

  const stopJob = useCallback(
    async (id: string) => {
      try {
        unwrap(await device.getClient().jobs.stop(toJobId(id)))
        setError('')
      } catch (e) {
        setError(e instanceof Error ? e.message : 'Failed to stop job')
      }
    },
    [device]
  )

  const deleteJob = useCallback(
    async (id: string) => {
      try {
        unwrap(await device.getClient().jobs.delete(toJobId(id)))
        setJobs((prev) => prev.filter((j) => j.id !== id))
        if (selectedJob === id) clearSelectedJob()
        setError('')
      } catch (e) {
        setError(e instanceof Error ? e.message : 'Failed to delete job')
      }
    },
    [device, selectedJob, clearSelectedJob]
  )

  const loadScriptIntoRunner = useCallback((script: Script | null) => {
    setDraftScript(script)
  }, [])

  // Fetch initial job list on device change / WS reconnect, then keep it synced
  // solely via the global WebSocket `jobs:<deviceId>` topic (standalone mode
  // was removed; TowerProvider always supplies subscribeTopic at runtime).
  useEffect(() => {
    void refresh()
    if (!deviceId || !subscribeTopic) return

    const unsubscribe = subscribeTopic(`jobs:${deviceId}`, (event) => {
      if (event.type === 'job.updated' && event.job) {
        const updated = event.job
        setJobs((prev) => {
          const exists = prev.some((j) => j.id === updated.id)
          if (!exists) return [updated, ...prev]
          return prev.map((j) => (j.id === updated.id ? updated : j))
        })
      } else if (event.type === 'job.deleted' && event.job_id) {
        setJobs((prev) => prev.filter((j) => j.id !== event.job_id))
      }
    })

    return () => {
      unsubscribe()
      inFlightControllerRef.current?.abort()
      inFlightControllerRef.current = null
    }
  }, [deviceId, wsConnected, subscribeTopic, refresh])

  const value: JobsContextValue = useMemo(
    () => ({
      jobs,
      loading,
      error,
      selectedJob,
      draftScript,
      loadScriptIntoRunner,
      startJob,
      stopJob,
      deleteJob,
      selectJob,
      clearSelectedJob,
      refresh,
    }),
    [
      jobs,
      loading,
      error,
      selectedJob,
      draftScript,
      loadScriptIntoRunner,
      startJob,
      stopJob,
      deleteJob,
      selectJob,
      clearSelectedJob,
      refresh,
    ]
  )

  return <JobsContext.Provider value={value}>{children}</JobsContext.Provider>
}

export function useJobs(): JobsContextValue {
  const context = useContext(JobsContext)
  if (!context) {
    throw new Error('useJobs must be used within a JobsProvider.')
  }
  return context
}
