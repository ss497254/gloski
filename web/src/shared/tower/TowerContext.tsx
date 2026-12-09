/* eslint-disable react-refresh/only-export-components */
import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { toast } from 'sonner'
import {
  connectFleetSocket,
  deleteDevice,
  detectTower,
  listDevices,
  startDevice as startDeviceRequest,
  stopDevice as stopDeviceRequest,
  type FleetSocket,
} from './client'
import type { FleetDevice, FleetEvent, TowerInfo, TowerMode } from './types'

type EventListener = (event: FleetEvent) => void

interface TowerContextValue {
  mode: TowerMode
  info: TowerInfo | null
  devices: FleetDevice[]
  connected: boolean
  error: string | null
  refresh: () => Promise<void>
  removeDevice: (id: string) => Promise<void>
  startDevice: (id: string) => Promise<void>
  stopDevice: (id: string) => Promise<void>
  subscribeTopic: (topic: string, listener: EventListener) => () => void
  subscribeEvent: (listener: EventListener) => () => void
}

const TowerContext = createContext<TowerContextValue | null>(null)

function sortDevices(devices: FleetDevice[]): FleetDevice[] {
  return [...devices].sort((a, b) => {
    if (a.status !== b.status) return a.status === 'online' ? -1 : 1
    return a.name.localeCompare(b.name)
  })
}

export function TowerProvider({ children }: { children: ReactNode }) {
  const [mode, setMode] = useState<TowerMode>('loading')
  const [info, setInfo] = useState<TowerInfo | null>(null)
  const [devices, setDevices] = useState<FleetDevice[]>([])
  const [connected, setConnected] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const modeRef = useRef<TowerMode>('loading')
  const socketRef = useRef<FleetSocket | null>(null)
  const topicListenersRef = useRef<Map<string, Set<EventListener>>>(new Map())
  const globalListenersRef = useRef<Set<EventListener>>(new Set())
  // Live stats arrive every second while a stats page is open. Buffer them and
  // publish once per window so one `device.stats` event does not rebuild the
  // context value (and re-render every useTower consumer) on its own.
  const statsBufferRef = useRef<Map<string, NonNullable<FleetEvent['stats']>>>(new Map())
  const statsTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null)

  useEffect(() => {
    modeRef.current = mode
  }, [mode])

  const refresh = useCallback(async () => {
    try {
      const [list, detection] = await Promise.all([listDevices(), detectTower()])
      setDevices(sortDevices(list))
      if (detection.status === 'master') setInfo(detection.info)
      setError(null)
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to load devices')
    }
  }, [])

  const subscribeTopic = useCallback((topic: string, listener: EventListener) => {
    const map = topicListenersRef.current
    let set = map.get(topic)
    const isFirst = !set || set.size === 0
    if (!set) {
      set = new Set()
      map.set(topic, set)
    }
    set.add(listener)
    if (isFirst) {
      socketRef.current?.subscribe([topic])
    }

    return () => {
      const cur = map.get(topic)
      if (!cur) return
      cur.delete(listener)
      if (cur.size === 0) {
        map.delete(topic)
        socketRef.current?.unsubscribe([topic])
      }
    }
  }, [])

  const subscribeEvent = useCallback((listener: EventListener) => {
    globalListenersRef.current.add(listener)
    return () => {
      globalListenersRef.current.delete(listener)
    }
  }, [])

  useEffect(() => {
    let cancelled = false
    let booting = false
    let timer: ReturnType<typeof setTimeout> | null = null
    let failures = 0

    const clearTimer = () => {
      if (timer) {
        clearTimeout(timer)
        timer = null
      }
    }

    const boot = async () => {
      if (booting) return
      booting = true
      try {
        const detected = await detectTower()
        if (cancelled) return

        if (detected.status === 'unreachable') {
          failures += 1
          setError(detected.error)
          // Once the dashboard is up, the WebSocket reports its own state; do not
          // drop back to the loading screen on a single failed probe.
          if (modeRef.current !== 'tower') setMode('loading')
          // Back off 2, 4, 8, 16 then 30 s: a master behind a proxy can be
          // briefly unreachable during a restart, so do not hammer it.
          const delay = Math.min(2000 * 2 ** Math.min(failures - 1, 4), 30000)
          timer = setTimeout(() => void boot(), delay)
          return
        }

        failures = 0
        clearTimer()
        setInfo(detected.info)
        setError(null)
        setMode('tower')
        await refresh()
        if (cancelled || socketRef.current) return

        socketRef.current = connectFleetSocket({
          onStatus: setConnected,
          getInitialTopics: () => Array.from(topicListenersRef.current.keys()),
          onEvent: (event) => {
            if (
              event.type === 'snapshot' ||
              event.type === 'devices' ||
              event.type === 'device.updated' ||
              event.type === 'device.removed'
            ) {
              setDevices((current) => {
                switch (event.type) {
                  case 'snapshot':
                  case 'devices':
                    return sortDevices(event.devices ?? current)
                  case 'device.updated': {
                    if (!event.device) return current
                    const next = current.filter((d) => d.id !== event.device!.id)
                    next.push(event.device)
                    return sortDevices(next)
                  }
                  case 'device.removed':
                    return current.filter((d) => d.id !== event.device_id)
                  default:
                    return current
                }
              })
            }

            if (event.type === 'device.stats' && event.device_id && event.stats) {
              const devId = event.device_id
              statsBufferRef.current.set(devId, event.stats)
              if (!statsTimerRef.current) {
                statsTimerRef.current = setTimeout(() => {
                  statsTimerRef.current = null
                  const pending = statsBufferRef.current
                  statsBufferRef.current = new Map()
                  setDevices((current) => {
                    let changed = false
                    const next = current.map((device) => {
                      const stats = pending.get(device.id)
                      if (!stats) return device
                      changed = true
                      return { ...device, stats }
                    })
                    return changed ? next : current
                  })
                }, 2000)
              }
            }

            if (event.type === 'notification' && event.notification) {
              const n = event.notification
              const fn =
                n.level === 'error'
                  ? toast.error
                  : n.level === 'warning'
                    ? toast.warning
                    : n.level === 'success'
                      ? toast.success
                      : toast.info
              fn(n.title, n.message ? { description: n.message } : undefined)
            }

            // Fan out to global listeners.
            for (const listener of globalListenersRef.current) {
              listener(event)
            }

            // Fan out to topic subscribers. One event can serve several
            // topics: a stats event feeds both its device and the fleet view.
            const topics: string[] = []
            if (event.type === 'device.stats' && event.device_id) {
              topics.push(`stats:${event.device_id}`, 'fleet:stats')
            } else if ((event.type === 'job.updated' || event.type === 'job.deleted') && event.device_id) {
              topics.push(`jobs:${event.device_id}`)
            } else if (event.type === 'job.log' && event.job_id) {
              topics.push(`job_logs:${event.job_id}`)
            } else if (event.type === 'script.updated' || event.type === 'script.deleted') {
              topics.push('scripts')
            } else if (event.type === 'file_op.updated') {
              topics.push('file_ops')
            }
            for (const topic of topics) {
              const listeners = topicListenersRef.current.get(topic)
              if (!listeners) continue
              for (const listener of listeners) {
                listener(event)
              }
            }
          },
        })
      } finally {
        booting = false
      }
    }

    const retryNow = () => {
      if (cancelled || modeRef.current === 'tower') return
      clearTimer()
      void boot()
    }
    const onVisibilityChange = () => {
      if (document.visibilityState === 'visible') retryNow()
    }

    void boot()
    window.addEventListener('online', retryNow)
    document.addEventListener('visibilitychange', onVisibilityChange)

    return () => {
      cancelled = true
      clearTimer()
      if (statsTimerRef.current) {
        clearTimeout(statsTimerRef.current)
        statsTimerRef.current = null
      }
      statsBufferRef.current.clear()
      window.removeEventListener('online', retryNow)
      document.removeEventListener('visibilitychange', onVisibilityChange)
      socketRef.current?.close()
      socketRef.current = null
    }
  }, [refresh])

  const removeDevice = useCallback(async (id: string) => {
    await deleteDevice(id)
    setDevices((current) => current.filter((device) => device.id !== id))
  }, [])

  const startDevice = useCallback(
    async (id: string) => {
      await startDeviceRequest(id)
      await refresh()
    },
    [refresh]
  )

  const stopDevice = useCallback(
    async (id: string) => {
      await stopDeviceRequest(id)
      await refresh()
    },
    [refresh]
  )

  const value = useMemo<TowerContextValue>(
    () => ({
      mode,
      info,
      devices,
      connected,
      error,
      refresh,
      removeDevice,
      startDevice,
      stopDevice,
      subscribeTopic,
      subscribeEvent,
    }),
    [
      mode,
      info,
      devices,
      connected,
      error,
      refresh,
      removeDevice,
      startDevice,
      stopDevice,
      subscribeTopic,
      subscribeEvent,
    ]
  )

  return <TowerContext.Provider value={value}>{children}</TowerContext.Provider>
}

export function useTower(): TowerContextValue {
  const context = useContext(TowerContext)
  if (!context) {
    throw new Error('useTower must be used within a TowerProvider')
  }
  return context
}

export function useTowerOptional(): TowerContextValue | null {
  return useContext(TowerContext)
}
