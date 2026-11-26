/* eslint-disable react-refresh/only-export-components */
import { useDevice } from '@/shared/context'
import { jobId as toJobId, unwrap, type Job } from '@/shared/api'
import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'

// ─────────────────────────────────────────────────────────────────────────────
// Types
// ─────────────────────────────────────────────────────────────────────────────

interface JobsContextValue {
  // Data
  jobs: Job[]
  loading: boolean
  error: string

  // Selected job
  selectedJob: string | null
  jobLogs: string[]

  // New job form
  newCommand: string
  setNewCommand: (cmd: string) => void
  newCwd: string
  setNewCwd: (cwd: string) => void

  // Actions
  startJob: () => Promise<void>
  stopJob: (id: string) => Promise<void>
  fetchJobLogs: (id: string) => Promise<void>
  clearSelectedJob: () => void
  refresh: () => Promise<void>
}

const JobsContext = createContext<JobsContextValue | null>(null)

// ─────────────────────────────────────────────────────────────────────────────
// Constants
// ─────────────────────────────────────────────────────────────────────────────

const POLLING_INTERVAL = 5000

// ─────────────────────────────────────────────────────────────────────────────
// Provider
// ─────────────────────────────────────────────────────────────────────────────

interface JobsProviderProps {
  children: ReactNode
}

export function JobsProvider({ children }: JobsProviderProps) {
  const { device, deviceId } = useDevice()
  const [jobs, setJobs] = useState<Job[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')

  const [newCommand, setNewCommand] = useState('')
  const [newCwd, setNewCwd] = useState('')

  const [selectedJob, setSelectedJob] = useState<string | null>(null)
  const [jobLogs, setJobLogs] = useState<string[]>([])
  const inFlightControllerRef = useRef<AbortController | null>(null)
  const requestSeqRef = useRef(0)

  const fetchJobs = useCallback(
    async (force = false) => {
      if (!force && inFlightControllerRef.current) return
      if (!force && typeof document !== 'undefined' && document.visibilityState === 'hidden') return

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

  const startJob = useCallback(async () => {
    if (!newCommand.trim()) return

    try {
      unwrap(await device.getClient().jobs.start(newCommand, newCwd || undefined))
      setNewCommand('')
      setNewCwd('')
      setError('') // Clear error on success
      void fetchJobs(true)
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Failed to start job')
    }
  }, [device, newCommand, newCwd, fetchJobs])

  const stopJob = useCallback(
    async (id: string) => {
      try {
        unwrap(await device.getClient().jobs.stop(toJobId(id)))
        setError('') // Clear error on success
        void fetchJobs(true)
      } catch (e) {
        setError(e instanceof Error ? e.message : 'Failed to stop job')
      }
    },
    [device, fetchJobs]
  )

  const fetchJobLogs = useCallback(
    async (id: string) => {
      try {
        const logs = unwrap(await device.getClient().jobs.getLogs(toJobId(id)))
        setJobLogs(logs || [])
        setSelectedJob(id)
        setError('') // Clear error on success
      } catch (e) {
        setError(e instanceof Error ? e.message : 'Failed to fetch logs')
      }
    },
    [device]
  )

  const clearSelectedJob = useCallback(() => {
    setSelectedJob(null)
    setJobLogs([])
  }, [])

  const selectedJobObj = useMemo(() => jobs.find((j) => j.id === selectedJob) ?? null, [jobs, selectedJob])
  const selectedActive = selectedJobObj
    ? selectedJobObj.status === 'pending' || selectedJobObj.status === 'running'
    : false

  // Live-poll logs while the selected job is still running or pending.
  useEffect(() => {
    if (!selectedJob) return
    let cancelled = false
    const controller = new AbortController()
    let timer: ReturnType<typeof setTimeout> | null = null

    const pollLogs = async () => {
      if (cancelled) return
      try {
        const logs = unwrap(await device.getClient().jobs.getLogs(toJobId(selectedJob), { signal: controller.signal }))
        if (!cancelled && !controller.signal.aborted) {
          setJobLogs(logs || [])
        }
      } catch {
        // Ignore abort/transient poll errors; list polling surfaces connectivity.
      }
      if (!cancelled && selectedActive) {
        timer = setTimeout(() => void pollLogs(), 1200)
      }
    }

    if (selectedActive) {
      timer = setTimeout(() => void pollLogs(), 1200)
    }

    return () => {
      cancelled = true
      controller.abort()
      if (timer) clearTimeout(timer)
    }
  }, [device, selectedJob, selectedActive])

  // Initial load and serialized polling lifecycle follow the current device.
  useEffect(() => {
    let stopped = false
    let timer: ReturnType<typeof setTimeout> | null = null

    const schedule = () => {
      if (stopped) return
      if (timer) clearTimeout(timer)
      if (typeof document !== 'undefined' && document.visibilityState === 'hidden') return
      timer = setTimeout(async () => {
        await fetchJobs(false)
        schedule()
      }, POLLING_INTERVAL)
    }

    const handleVisibility = () => {
      if (stopped || typeof document === 'undefined') return
      if (document.visibilityState === 'visible') {
        if (timer) clearTimeout(timer)
        void fetchJobs(false).then(schedule)
      } else if (timer) {
        clearTimeout(timer)
        timer = null
      }
    }

    void refresh().then(schedule)
    if (typeof document !== 'undefined') {
      document.addEventListener('visibilitychange', handleVisibility)
    }

    return () => {
      stopped = true
      if (timer) clearTimeout(timer)
      inFlightControllerRef.current?.abort()
      inFlightControllerRef.current = null
      if (typeof document !== 'undefined') {
        document.removeEventListener('visibilitychange', handleVisibility)
      }
    }
  }, [deviceId, refresh, fetchJobs])

  const value: JobsContextValue = useMemo(
    () => ({
      jobs,
      loading,
      error,
      selectedJob,
      jobLogs,
      newCommand,
      setNewCommand,
      newCwd,
      setNewCwd,
      startJob,
      stopJob,
      fetchJobLogs,
      clearSelectedJob,
      refresh,
    }),
    [
      jobs,
      loading,
      error,
      selectedJob,
      jobLogs,
      newCommand,
      newCwd,
      startJob,
      stopJob,
      fetchJobLogs,
      clearSelectedJob,
      refresh,
    ]
  )

  return <JobsContext.Provider value={value}>{children}</JobsContext.Provider>
}

// ─────────────────────────────────────────────────────────────────────────────
// Hook
// ─────────────────────────────────────────────────────────────────────────────

export function useJobs(): JobsContextValue {
  const context = useContext(JobsContext)

  if (!context) {
    throw new Error('useJobs must be used within a JobsProvider.')
  }

  return context
}
