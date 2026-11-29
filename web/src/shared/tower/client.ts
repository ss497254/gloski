import type {
  DashboardSummary,
  Deployment,
  DeployRequest,
  Diagnosis,
  DeviceAction,
  FleetDevice,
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

interface Envelope<T> {
  success: boolean
  data: T
  error?: string
}

const logLimit = 4000
const secretKey = /(token|password|secret|key|authorization|credential)/i

/** Hide credentials wherever they appear in a logged JSON value. */
function redact(value: unknown, seen = new WeakSet<object>()): unknown {
  if (Array.isArray(value)) {
    if (seen.has(value)) return '[circular]'
    seen.add(value)
    return value.map((item) => redact(item, seen))
  }
  if (value !== null && typeof value === 'object') {
    if (seen.has(value)) return '[circular]'
    seen.add(value)
    return Object.fromEntries(
      Object.entries(value).map(([key, item]) => [key, secretKey.test(key) ? '[redacted]' : redact(item, seen)])
    )
  }
  return value
}

/** One short line describing a body; uploads and binary data are not printed. */
function describe(body: unknown): string {
  if (body === undefined || body === null) return '-'
  if (body instanceof FormData) return '<form-data>'
  if (body instanceof Blob || body instanceof ArrayBuffer) return '<binary>'
  let value = body
  if (typeof body === 'string') {
    try {
      value = JSON.parse(body)
    } catch {
      // Plain text: log it as-is.
    }
  }
  let text: string
  try {
    text = JSON.stringify(redact(value))
  } catch {
    text = '<unserializable>'
  }
  return text.length > logLimit ? `${text.slice(0, logLimit)}…` : text
}

function requestId(): string {
  return globalThis.crypto?.randomUUID?.() ?? `${Date.now().toString(36)}-${Math.random().toString(36).slice(2)}`
}

/** Error carrying the HTTP status so callers can tell "not a master" from "master down". */
export class TowerRequestError extends Error {
  readonly status: number

  constructor(message: string, status: number) {
    super(message)
    this.name = 'TowerRequestError'
    this.status = status
  }
}

/**
 * Every dashboard API call goes through here. The request id is sent to the
 * master and returned in its response header, so the browser console and the
 * master log can be matched line for line.
 */
async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const id = requestId()
  const method = init?.method ?? 'GET'
  const headers = new Headers(init?.headers)
  headers.set('Content-Type', 'application/json')
  headers.set('X-Request-ID', id)
  console.debug(`[gloski] -> ${id} ${method} ${path}`, describe(init?.body))

  const started = performance.now()
  let response: Response
  let payload: Envelope<T> | null
  try {
    response = await fetch(path, { cache: 'no-store', ...init, headers })
    payload = (await response.json().catch(() => null)) as Envelope<T> | null
  } catch (error) {
    console.warn(`[gloski] !! ${id} ${method} ${path} ${Math.round(performance.now() - started)}ms`, error)
    throw error
  }
  const elapsed = `${Math.round(performance.now() - started)}ms`

  if (!response.ok || !payload?.success) {
    const error = new TowerRequestError(payload?.error || `Tower request failed (${response.status})`, response.status)
    console.warn(`[gloski] <- ${id} ${method} ${path} ${response.status} ${elapsed}`, describe(payload))
    throw error
  }
  console.debug(`[gloski] <- ${id} ${method} ${path} ${response.status} ${elapsed}`, describe(payload))
  return payload.data
}

/** What this origin is: a master, a non-master, or a master we could not reach. */
export type TowerDetection =
  | { status: 'master'; info: TowerInfo }
  | { status: 'standalone' }
  | { status: 'unreachable'; error: string }

/**
 * Detect whether this origin is a control tower. A 404 means this origin does
 * not expose the master API; other failures may be temporary, so callers retry.
 */
export async function detectTower(): Promise<TowerDetection> {
  try {
    // Go through request() so detection has a request id in both logs too.
    const info = await request<TowerInfo>('/api/tower/info')
    if (!info || typeof info !== 'object' || info.mode !== 'master') {
      return { status: 'unreachable', error: 'Invalid tower info response' }
    }
    return { status: 'master', info }
  } catch (err) {
    if (err instanceof TowerRequestError && err.status === 404) {
      return { status: 'standalone' }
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
  await request<{ removed: boolean }>(`/api/devices/${encodeURIComponent(id)}`, { method: 'DELETE' })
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
    method: 'POST',
    body: JSON.stringify(payload),
  })
}

export async function getDeployment(id: string): Promise<Deployment> {
  return request<Deployment>(`/api/deployments/${encodeURIComponent(id)}`)
}

export async function startDevice(id: string): Promise<{ pid: string; status: string }> {
  return request<{ pid: string; status: string }>(`/api/devices/${encodeURIComponent(id)}/start`, { method: 'POST' })
}

/** Accept a device's new SSH host key and install the agent again. */
export async function trustDeviceHost(id: string): Promise<{ pid: string; status: string }> {
  return request<{ pid: string; status: string }>(`/api/devices/${encodeURIComponent(id)}/trust-host`, {
    method: 'POST',
  })
}

export async function stopDevice(id: string): Promise<{ stopped: boolean; status: string }> {
  return request<{ stopped: boolean; status: string }>(`/api/devices/${encodeURIComponent(id)}/stop`, {
    method: 'POST',
  })
}

/** Walk the master-to-agent connection chain and explain the first broken link. */
export async function diagnoseDevice(id: string): Promise<Diagnosis> {
  return request<Diagnosis>(`/api/devices/${encodeURIComponent(id)}/diagnose`, { method: 'POST' })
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
    { method: 'POST' }
  )
}

export async function setDevicePolicy(
  id: string,
  onDisconnect: 'keep_running' | 'stop_after_grace',
  disconnectGraceSec: number
): Promise<FleetDevice> {
  return request<FleetDevice>(`/api/devices/${encodeURIComponent(id)}/policy`, {
    method: 'PATCH',
    body: JSON.stringify({ on_disconnect: onDisconnect, disconnect_grace_sec: disconnectGraceSec }),
  })
}

export async function updateTowerSettings(patch: TowerSettingsPatch): Promise<TowerInfo> {
  return request<TowerInfo>('/api/tower/settings', {
    method: 'PATCH',
    body: JSON.stringify(patch),
  })
}

export async function runTowerMaintenance(): Promise<{ last_maintenance_at: string }> {
  return request<{ last_maintenance_at: string }>('/api/tower/maintenance', {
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
    body: JSON.stringify(payload),
  })
}

export async function updateScript(id: string, payload: SaveScriptRequest): Promise<Script> {
  return request<Script>(`/api/scripts/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    body: JSON.stringify(payload),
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
    body: body ? JSON.stringify(body) : undefined,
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
    { method: 'POST' }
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
    { method: 'POST' }
  )
}

export async function updateScriptTarget(
  scriptId: string,
  deviceId: string,
  overrides: { command_override: string; cwd_override: string }
): Promise<ScriptTarget> {
  return request<ScriptTarget>(`/api/scripts/${encodeURIComponent(scriptId)}/targets/${encodeURIComponent(deviceId)}`, {
    method: 'PATCH',
    body: JSON.stringify(overrides),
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
