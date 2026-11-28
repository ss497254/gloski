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
  const revisionRef = useRef(0)
  const requestRef = useRef(0)

  const refresh = useCallback(
    async (showLoading = false) => {
      if (!enabled || mode !== 'tower') return
      const request = ++requestRef.current
      const revision = revisionRef.current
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
        // Do not let a slow list response erase updates delivered while it ran.
        if (revision === revisionRef.current) {
          const scripts = next
            .map((script) => scopedScript(script, deviceId))
            .filter((script): script is Script => !!script)
          setState({ scope: scopeKey, scripts, loading: false, error: null })
        } else {
          setState((current) => ({
            scope: scopeKey,
            scripts: current.scope === scopeKey ? current.scripts : [],
            loading: false,
            error: null,
          }))
        }
      } catch (err) {
        if (request === requestRef.current) {
          setState((current) => ({
            scope: scopeKey,
            scripts: current.scope === scopeKey ? current.scripts : [],
            loading: false,
            error: err instanceof Error ? err.message : 'Failed to load scripts',
          }))
        }
      }
    },
    [deviceId, enabled, mode, scopeKey]
  )

  const upsertScript = useCallback(
    (script: Script) => {
      revisionRef.current++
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
      revisionRef.current++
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
