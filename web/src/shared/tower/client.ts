import type { FileOperation } from '@/shared/api'
import { GloskiError } from '@/shared/api/errors'
import { HttpClient, type RequestOptions } from '@/shared/api/http'
import type {
  AccessReport,
  DashboardSummary,
  Deployment,
  DeployRequest,
  Diagnosis,
  DeviceAction,
  FleetDevice,
  LogEntry,
  LogQuery,
  MetricSample,
  SaveScriptRequest,
  Script,
  ScriptRunResult,
  ScriptTarget,
  SelfTestResult,
  SystemdUnit,
  ContainerInfo,
  HostToolOp,
  FleetEvent,
  TailnetResponse,
  TowerInfo,
  TowerSettingsPatch,
} from './types'

/**
 * Actions that make the master do slow work (SSH to a device, a backup, a
 * systemd or Podman command) can take minutes. Only they get this limit;
 * reads keep the default so a stuck poll frees itself quickly.
 */
const SLOW_ACTION_TIMEOUT_MS = 10 * 60 * 1000
const slow = { timeout: SLOW_ACTION_TIMEOUT_MS }

/**
 * Master-level calls use the same transport as the device clients, so they
 * share its request ids, console trace and `GloskiError`.
 */
const master = new HttpClient({ url: '' })

function request<T>(path: string, options?: RequestOptions): Promise<T> {
  return master.request<T>(path, options)
}

/** What this origin is: a master, or something that did not answer as one (callers retry). */
export type TowerDetection = { status: 'master'; info: TowerInfo } | { status: 'unreachable'; error: string }

/**
 * Detect whether this origin is a control tower. Every failure is treated as
 * possibly temporary, so callers retry.
 */
export async function detectTower(): Promise<TowerDetection> {
  try {
    const info = await request<TowerInfo>('/api/tower/info')
    if (!info || typeof info !== 'object' || info.mode !== 'master') {
      return { status: 'unreachable', error: 'Invalid tower info response' }
    }
    return { status: 'master', info }
  } catch (err) {
    if (err instanceof GloskiError && err.status === 404) {
      return { status: 'unreachable', error: 'No Gloski master answered at this address (404)' }
    }
    return { status: 'unreachable', error: err instanceof Error ? err.message : 'Master unreachable' }
  }
}

export async function getDashboard(): Promise<DashboardSummary> {
  return request<DashboardSummary>('/api/dashboard')
}

/** Read-only health checks of the master itself. */
export async function getSelfTest(): Promise<SelfTestResult> {
  return request<SelfTestResult>('/api/system/self-test')
}

export async function listDevices(): Promise<FleetDevice[]> {
  const data = await request<{ devices: FleetDevice[] }>('/api/devices')
  return data.devices ?? []
}

export async function deleteDevice(id: string): Promise<void> {
  await request<{ removed: boolean }>(`/api/devices/${encodeURIComponent(id)}`, { ...slow, method: 'DELETE' })
}

export async function listTailnetPeers(): Promise<TailnetResponse> {
  return request<TailnetResponse>('/api/tailnet/peers')
}

export async function tailnetAvailable(): Promise<boolean> {
  try {
    const result = await listTailnetPeers()
    return result.available && result.peers.length > 0
  } catch {
    return false
  }
}

export async function deployDevice(payload: DeployRequest): Promise<Deployment> {
  return request<Deployment>('/api/devices/deploy', {
    ...slow,
    method: 'POST',
    body: payload,
  })
}

export async function getDeployment(id: string): Promise<Deployment> {
  return request<Deployment>(`/api/deployments/${encodeURIComponent(id)}`)
}

export async function startDevice(id: string): Promise<{ pid: string; status: string }> {
  return request<{ pid: string; status: string }>(`/api/devices/${encodeURIComponent(id)}/start`, {
    ...slow,
    method: 'POST',
  })
}

/** Accept a device's new SSH host key and install the agent again. */
export async function trustDeviceHost(id: string): Promise<{ pid: string; status: string }> {
  return request<{ pid: string; status: string }>(`/api/devices/${encodeURIComponent(id)}/trust-host`, {
    ...slow,
    method: 'POST',
  })
}

export async function stopDevice(id: string): Promise<{ stopped: boolean; status: string }> {
  return request<{ stopped: boolean; status: string }>(`/api/devices/${encodeURIComponent(id)}/stop`, {
    ...slow,
    method: 'POST',
  })
}

/** Walk the master-to-agent connection chain and explain the first broken link. */
export async function diagnoseDevice(id: string): Promise<Diagnosis> {
  return request<Diagnosis>(`/api/devices/${encodeURIComponent(id)}/diagnose`, { ...slow, method: 'POST' })
}

/** The last SSH access check of every device, with its time; never runs SSH. */
export async function getDeviceAccess(): Promise<AccessReport> {
  return request<AccessReport>('/api/health/access')
}

/** Log in to every deployed device over SSH now and return the fresh result. */
export async function checkDeviceAccess(): Promise<AccessReport> {
  return request<AccessReport>('/api/health/access', { ...slow, method: 'POST' })
}

/** Recent master-owned changes to a device, newest first. */
export async function listDeviceActions(id: string): Promise<DeviceAction[]> {
  const data = await request<{ actions: DeviceAction[] }>(`/api/devices/${encodeURIComponent(id)}/actions`)
  return data.actions ?? []
}

/** Restore the wanted state recorded in a reversible device action. */
export async function undoDeviceAction(id: string, actionId: string): Promise<{ undone: boolean }> {
  return request<{ undone: boolean }>(
    `/api/devices/${encodeURIComponent(id)}/actions/${encodeURIComponent(actionId)}/undo`,
    { ...slow, method: 'POST' }
  )
}

export async function updateTowerSettings(patch: TowerSettingsPatch): Promise<TowerInfo> {
  return request<TowerInfo>('/api/tower/settings', {
    method: 'PATCH',
    body: patch,
  })
}

/** Cross-device copies and moves the master knows about, newest first. */
export async function listFileOps(): Promise<FileOperation[]> {
  const data = await request<FileOperation[] | null>('/api/file-ops')
  return data ?? []
}

export async function getFileOp(id: string): Promise<FileOperation> {
  return request<FileOperation>(`/api/file-ops/${encodeURIComponent(id)}`)
}

/** Ask the master to stop a running cross-device operation; a partial target is removed. */
export async function cancelFileOp(id: string): Promise<FileOperation> {
  return request<FileOperation>(`/api/file-ops/${encodeURIComponent(id)}/cancel`, { method: 'POST' })
}

export async function runTowerMaintenance(): Promise<{ last_maintenance_at: string }> {
  return request<{ last_maintenance_at: string }>('/api/tower/maintenance', {
    ...slow,
    method: 'POST',
  })
}

export async function listScripts(deviceId?: string): Promise<Script[]> {
  const query = deviceId ? `?device_id=${encodeURIComponent(deviceId)}` : ''
  const data = await request<{ scripts: Script[] }>(`/api/scripts${query}`)
  return data.scripts ?? []
}

export async function getScript(id: string): Promise<Script> {
  return request<Script>(`/api/scripts/${encodeURIComponent(id)}`)
}

export async function createScript(payload: SaveScriptRequest): Promise<Script> {
  return request<Script>('/api/scripts', {
    method: 'POST',
    body: payload,
  })
}

export async function updateScript(id: string, payload: SaveScriptRequest): Promise<Script> {
  return request<Script>(`/api/scripts/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    body: payload,
  })
}

export async function deleteScript(id: string): Promise<void> {
  await request<null>(`/api/scripts/${encodeURIComponent(id)}`, { method: 'DELETE' })
}

export async function runScript(
  id: string,
  opts?: string[] | { device_ids?: string[]; command?: string; cwd?: string; params?: Record<string, string> }
): Promise<ScriptRunResult[]> {
  const body = Array.isArray(opts) ? { device_ids: opts } : opts
  const data = await request<{ results: ScriptRunResult[] }>(`/api/scripts/${encodeURIComponent(id)}/run`, {
    method: 'POST',
    body,
  })
  return data.results ?? []
}

/** Systemd units on a device, failed and inactive first. */
export async function listDeviceServices(deviceId: string): Promise<SystemdUnit[]> {
  const data = await request<SystemdUnit[]>(`/api/devices/${encodeURIComponent(deviceId)}/api/services`)
  return data ?? []
}

/** Start, stop or restart a systemd unit on a device. */
export async function runDeviceService(deviceId: string, unit: string, op: HostToolOp): Promise<unknown> {
  return request<unknown>(
    `/api/devices/${encodeURIComponent(deviceId)}/api/services/${encodeURIComponent(unit)}/${op}`,
    { ...slow, method: 'POST' }
  )
}

/** The agent user's own systemd units (systemctl --user), failed and inactive first. */
export async function listDeviceUserServices(deviceId: string): Promise<SystemdUnit[]> {
  const data = await request<SystemdUnit[]>(`/api/devices/${encodeURIComponent(deviceId)}/api/user-services`)
  return data ?? []
}

/** Start, stop or restart one of the agent user's systemd units. */
export async function runDeviceUserService(deviceId: string, unit: string, op: HostToolOp): Promise<unknown> {
  return request<unknown>(
    `/api/devices/${encodeURIComponent(deviceId)}/api/user-services/${encodeURIComponent(unit)}/${op}`,
    { ...slow, method: 'POST' }
  )
}

/** Containers on a device, stopped first. Uses the device's podman CLI. */
export async function listDeviceContainers(deviceId: string): Promise<ContainerInfo[]> {
  const data = await request<ContainerInfo[]>(`/api/devices/${encodeURIComponent(deviceId)}/api/containers`)
  return data ?? []
}

/** Start, stop or restart a container on a device. */
export async function runDeviceContainer(deviceId: string, name: string, op: HostToolOp): Promise<unknown> {
  return request<unknown>(
    `/api/devices/${encodeURIComponent(deviceId)}/api/containers/${encodeURIComponent(name)}/${op}`,
    { ...slow, method: 'POST' }
  )
}

export async function updateScriptTarget(
  scriptId: string,
  deviceId: string,
  overrides: { command_override: string; cwd_override: string }
): Promise<ScriptTarget> {
  return request<ScriptTarget>(`/api/scripts/${encodeURIComponent(scriptId)}/targets/${encodeURIComponent(deviceId)}`, {
    method: 'PATCH',
    body: overrides,
  })
}

export async function startScriptTarget(scriptId: string, deviceId: string): Promise<ScriptTarget> {
  return request<ScriptTarget>(
    `/api/scripts/${encodeURIComponent(scriptId)}/targets/${encodeURIComponent(deviceId)}/start`,
    { method: 'POST' }
  )
}

export async function stopScriptTarget(scriptId: string, deviceId: string): Promise<ScriptTarget> {
  return request<ScriptTarget>(
    `/api/scripts/${encodeURIComponent(scriptId)}/targets/${encodeURIComponent(deviceId)}/stop`,
    { method: 'POST' }
  )
}

export async function restartScriptTarget(scriptId: string, deviceId: string): Promise<ScriptTarget> {
  return request<ScriptTarget>(
    `/api/scripts/${encodeURIComponent(scriptId)}/targets/${encodeURIComponent(deviceId)}/restart`,
    { method: 'POST' }
  )
}

/**
 * Metric history recorded by the master. An empty metric means every series;
 * samples are oldest first.
 */
export async function getDeviceHistory(
  id: string,
  params: { metric?: string; range?: string; limit?: number } = {}
): Promise<MetricSample[]> {
  const query = new URLSearchParams()
  if (params.metric) query.set('metric', params.metric)
  if (params.range) query.set('range', params.range)
  if (params.limit) query.set('limit', String(params.limit))
  const suffix = query.toString()
  const data = await request<{ samples: MetricSample[] }>(
    `/api/devices/${encodeURIComponent(id)}/history${suffix ? `?${suffix}` : ''}`
  )
  return data.samples ?? []
}

/** API prefix to give the SDK when talking to a device through the master. */
export function deviceApiPrefix(id: string): string {
  return `/api/devices/${encodeURIComponent(id)}/api`
}

export interface FleetSocket {
  close: () => void
  subscribe: (topics: string[]) => void
  unsubscribe: (topics: string[]) => void
}

/** Subscribe to fleet updates and dynamic topic streams. Reconnects automatically. */
export function connectFleetSocket(handlers: {
  onEvent: (event: FleetEvent) => void
  onStatus?: (connected: boolean) => void
  getInitialTopics?: () => string[]
}): FleetSocket {
  let ws: WebSocket | null = null
  let stopped = false
  let attempts = 0
  let timer: ReturnType<typeof setTimeout> | null = null

  const sendControl = (action: 'subscribe' | 'unsubscribe', topics: string[]) => {
    if (!ws || ws.readyState !== WebSocket.OPEN || topics.length === 0) return
    ws.send(JSON.stringify({ action, topics }))
  }

  const connect = () => {
    if (stopped) return
    const protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
    ws = new WebSocket(`${protocol}//${window.location.host}/api/fleet/ws`)

    ws.onopen = () => {
      attempts = 0
      handlers.onStatus?.(true)
      const topics = handlers.getInitialTopics?.() ?? []
      if (topics.length > 0) {
        sendControl('subscribe', topics)
      }
    }
    ws.onmessage = (event) => {
      try {
        handlers.onEvent(JSON.parse(event.data) as FleetEvent)
      } catch {
        // Ignore malformed events.
      }
    }
    ws.onerror = () => handlers.onStatus?.(false)
    ws.onclose = () => {
      handlers.onStatus?.(false)
      if (stopped) return
      attempts += 1
      const delay = Math.min(1000 * 2 ** Math.min(attempts, 5), 30000)
      timer = setTimeout(connect, delay)
    }
  }

  connect()

  return {
    subscribe: (topics: string[]) => sendControl('subscribe', topics),
    unsubscribe: (topics: string[]) => sendControl('unsubscribe', topics),
    close: () => {
      stopped = true
      if (timer) clearTimeout(timer)
      ws?.close()
    },
  }
}

/** Stored log lines from the master and every agent, newest first. */
export async function listLogs(query: LogQuery = {}): Promise<LogEntry[]> {
  const params = new URLSearchParams()
  for (const [key, value] of Object.entries(query)) {
    if (value !== undefined && value !== '') params.set(key, String(value))
  }
  const suffix = params.size > 0 ? `?${params}` : ''
  const data = await request<{ logs: LogEntry[] }>(`/api/logs${suffix}`)
  return data.logs ?? []
}
