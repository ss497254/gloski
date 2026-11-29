import { useCallback, useEffect, useRef, useState } from 'react'
import { useTowerOptional } from './TowerContext'
import { listScripts } from './client'
import type { FleetEvent, Script } from './types'

function scopedScript(script: Script, deviceId?: string): Script | null {
  if (!deviceId) return script
  const target = script.targets.find((item) => item.device_id === deviceId)
  return target ? { ...script, targets: [target] } : null
}

function applyEvent(current: Script[], event: FleetEvent, deviceId?: string): Script[] {
  if (event.type === 'script.deleted' && event.script_id) {
    return current.filter((script) => script.id !== event.script_id)
  }
  if (event.type !== 'script.updated' || !event.script) return current

  const updated = scopedScript(event.script, deviceId)
  if (!updated) return current.filter((script) => script.id !== event.script!.id)
  const exists = current.some((script) => script.id === updated.id)
  if (!exists) return [...current, updated].sort((a, b) => a.name.localeCompare(b.name))
  return current.map((script) => (script.id === updated.id ? updated : script))
}

/** Loads the shared script library and keeps it current from the master event stream. */
export function useScriptLibrary(deviceId?: string, enabled = true) {
  const tower = useTowerOptional()
  const mode = tower?.mode
  const connected = tower?.connected ?? false
  const subscribeTopic = tower?.subscribeTopic
  const scopeKey = deviceId ?? '*'
  const [state, setState] = useState<{
    scope: string
    scripts: Script[]
    loading: boolean
    error: string | null
  }>({ scope: '', scripts: [], loading: true, error: null })
  // Events that arrive while a list request is in flight; replayed on its
  // result so a slow response cannot erase scripts added during the fetch.
  const eventsDuringFetch = useRef<FleetEvent[]>([])
  const requestRef = useRef(0)

  const refresh = useCallback(
    async (showLoading = false) => {
      if (!enabled || mode !== 'tower') return
      const request = ++requestRef.current
      eventsDuringFetch.current = []
      if (showLoading) {
        setState((current) => ({
          scope: scopeKey,
          scripts: current.scope === scopeKey ? current.scripts : [],
          loading: true,
          error: null,
        }))
      }
      try {
        const next = await listScripts(deviceId)
        if (request !== requestRef.current) return
        const scripts = next
          .map((script) => scopedScript(script, deviceId))
          .filter((script): script is Script => !!script)
        // Replay events received during the fetch on top of the fresh list.
        const merged = eventsDuringFetch.current.reduce((list, event) => applyEvent(list, event, deviceId), scripts)
        setState({ scope: scopeKey, scripts: merged, loading: false, error: null })
      } catch (err) {
        if (request === requestRef.current) {
          setState((current) => ({
            scope: scopeKey,
            scripts: current.scope === scopeKey ? current.scripts : [],
            loading: false,
            error: err instanceof Error ? err.message : 'Failed to load scripts',
          }))
        }
      } finally {
        if (request === requestRef.current) eventsDuringFetch.current = []
      }
    },
    [deviceId, enabled, mode, scopeKey]
  )

  const upsertScript = useCallback(
    (script: Script) => {
      setState((state) => {
        const current = state.scope === scopeKey ? state.scripts : []
        const scoped = scopedScript(script, deviceId)
        if (!scoped) {
          return { ...state, scope: scopeKey, scripts: current.filter((item) => item.id !== script.id) }
        }
        const exists = current.some((item) => item.id === scoped.id)
        const scripts = !exists
          ? [...current, scoped].sort((a, b) => a.name.localeCompare(b.name))
          : current.map((item) => (item.id === scoped.id ? scoped : item))
        return { ...state, scope: scopeKey, scripts }
      })
    },
    [deviceId, scopeKey]
  )

  useEffect(() => {
    if (!enabled || mode !== 'tower') return
    void refresh()
    if (!subscribeTopic) return
    return subscribeTopic('scripts', (event) => {
      if (event.type !== 'script.updated' && event.type !== 'script.deleted') return
      eventsDuringFetch.current.push(event)
      setState((state) => ({
        ...state,
        scope: scopeKey,
        scripts: applyEvent(state.scope === scopeKey ? state.scripts : [], event, deviceId),
      }))
    })
  }, [connected, deviceId, enabled, mode, refresh, scopeKey, subscribeTopic])

  const active = state.scope === scopeKey ? state : { scripts: [], loading: true, error: null }
  return { ...active, refresh, upsertScript }
}
