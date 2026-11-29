// =============================================================================
// Branded ID Types
// =============================================================================

declare const __brand: unique symbol
export type Brand<T, B extends string> = T & { readonly [__brand]: B }

export type JobId = Brand<string, 'JobId'>
export type PinnedFolderId = Brand<string, 'PinnedFolderId'>

/** Cast a string to a JobId */
export const jobId = (id: string) => id as JobId
/** Cast a string to a PinnedFolderId */
export const pinnedFolderId = (id: string) => id as PinnedFolderId

// =============================================================================
// Result Type
// =============================================================================

export type Result<T> = { data: T; error: null } | { data: null; error: import('./errors').GloskiError }

// =============================================================================
// Client Configuration
// =============================================================================

export interface GloskiClientConfig {
  /** Server URL (e.g., "https://device.example.com") */
  url: string
  /** API key for authentication */
  apiKey?: string
  /** JWT token for authentication */
  token?: string
  /** Request timeout in milliseconds (default: 30000) */
  timeout?: number
  /** API path prefix (default: "/api") */
  apiPrefix?: string
  /** Called when device returns 401 Unauthorized */
  onUnauthorized?: () => void
  /** Called when device is unreachable (network error) */
  onOffline?: () => void
  /** Called when device comes back online */
  onOnline?: () => void
  /** Custom fetch implementation (default: globalThis.fetch) */
  fetch?: typeof globalThis.fetch
}

// =============================================================================
// API Response Types
// =============================================================================

export interface HealthResponse {
  status: string
}

// =============================================================================
// Middleware Types
// =============================================================================

export interface MiddlewareRequest {
  url: string
  method: string
  headers: Record<string, string>
  body?: string | FormData
  signal?: AbortSignal
}

export type MiddlewareNext = (request: MiddlewareRequest) => Promise<Response>
export type Middleware = (request: MiddlewareRequest, next: MiddlewareNext) => Promise<Response>

// =============================================================================
// System Types
// =============================================================================

export interface SystemStats {
  hostname: string
  platform: string
  uptime: number
  boot_time: number
  cpu: CPUStats
  memory: MemoryStats
  swap: SwapStats
  disks: DiskStats[]
  network: NetworkStats
  load_avg: LoadAvg
  processes: number
  goroutines: number
}

export interface CPUStats {
  cores: number
  model_name: string
  usage_percent: number
  user: number
  system: number
  idle: number
  iowait: number
  /** Per-core usage percentage, in /proc/stat order */
  per_core?: number[]
}

export interface MemoryStats {
  total: number
  used: number
  free: number
  available: number
  cached: number
  buffers: number
  used_percent: number
}

export interface SwapStats {
  total: number
  used: number
  free: number
  used_percent: number
}

export interface DiskStats {
  device: string
  mount_point: string
  fs_type: string
  total: number
  used: number
  free: number
  used_percent: number
}

export interface NetworkStats {
  interfaces: NetworkInterface[]
  total_rx: number
  total_tx: number
  /** Current receive rate in bytes per second */
  rx_rate: number
  /** Current transmit rate in bytes per second */
  tx_rate: number
}

export interface NetworkInterface {
  name: string
  rx_bytes: number
  tx_bytes: number
  rx_packets: number
  tx_packets: number
  rx_rate?: number
  tx_rate?: number
  up: boolean
}

export interface LoadAvg {
  load1: number
  load5: number
  load15: number
}

export interface ProcessInfo {
  pid: number
  name: string
  state: string
  user: string
  cpu: number
  memory: number
  vsz: number
  rss: number
  command: string
}

// =============================================================================
// File Types
// =============================================================================

export interface FileEntry {
  name: string
  path: string
  type: 'file' | 'directory'
  size: number
  modified: string
  permissions: string
}

export interface DirectoryListing {
  path: string
  entries: FileEntry[]
}

export interface FileContent {
  content: string
  path: string
}

export interface FileUploadResult {
  filename: string
}

// =============================================================================
// Pinned Folder Types
// =============================================================================

export interface PinnedFolder {
  id: PinnedFolderId
  path: string
  name: string
  created_at: string
}

// =============================================================================
// Job Types
// =============================================================================

// 'stopped' is a job the user cancelled; 'abandoned' is one whose agent or
// master went away before it reported a result.
export type JobStatus = 'pending' | 'running' | 'stopped' | 'failed' | 'finished' | 'abandoned'

export interface Job {
  id: JobId
  script_id?: string
  run_kind?: string
  command: string
  cwd: string
  status: JobStatus
  pid?: number
  detached?: boolean
  exit_code?: number
  error?: string
  log_file?: string
  created_at: string
  started_at?: string
  finished_at?: string
}

export interface JobsResponse {
  jobs: Job[]
}

export interface JobLogsResponse {
  logs?: string[]
  text?: string
  start_offset?: number
  end_offset?: number
  total_bytes?: number
  has_more_before?: boolean
  has_more_after?: boolean
}

export interface JobLogPage {
  text: string
  start_offset: number
  end_offset: number
  total_bytes: number
  has_more_before: boolean
  has_more_after: boolean
}

export interface JobLogDelta {
  job_id: string
  start_offset: number
  end_offset: number
  data: string
  stderr?: boolean
}

export interface StartJobOptions {
  script_id?: string
  run_kind?: string
  detach?: boolean
  stop_command?: string
  on_disconnect?: string
}

// =============================================================================
// WebSocket Types
// =============================================================================

export interface WebSocketConnectionOptions {
  /** Auto-reconnect on disconnect (default: true) */
  autoReconnect?: boolean
  /** Max reconnect attempts (default: 5) */
  maxReconnectAttempts?: number
  /** Initial reconnect delay in ms (default: 1000, with exponential backoff) */
  reconnectDelay?: number
  /** Max reconnect delay in ms (default: 30000) */
  maxReconnectDelay?: number
}

export type WebSocketConnectionState = 'connecting' | 'open' | 'closing' | 'closed' | 'reconnecting'

// =============================================================================
// Terminal Types
// =============================================================================

export interface TerminalInfo {
  id: string
  title: string
  cwd: string
  started_at: string
}

export interface TerminalOptions {
  /** Initial working directory */
  cwd?: string
  /** Stable session id; attaches to a live PTY shared by all browsers */
  sessionId?: string
  /** Shared name shown in every browser attached to the session */
  title?: string
  /** Auto-reconnect on disconnect (default: true) */
  autoReconnect?: boolean
  /** Max reconnect attempts (default: 5) */
  maxReconnectAttempts?: number
  /** Reconnect delay in ms (default: 1000, with exponential backoff) */
  reconnectDelay?: number
}

export interface TerminalEvents {
  open: []
  data: [data: string]
  close: [event: CloseEvent]
  error: [error: Event | Error]
  reconnecting: [attempt: number]
  reconnected: []
}

// =============================================================================
// Stats WebSocket Types
// =============================================================================

export interface StatsConnectionEvents {
  open: []
  stats: [stats: SystemStats]
  close: [event: CloseEvent]
  error: [error: Event | Error]
  reconnecting: [attempt: number]
  reconnected: []
}
