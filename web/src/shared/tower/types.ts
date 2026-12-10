import type { FileOperation, Job, JobLogDelta, SystemStats } from '@/shared/api'

/** `loading` until the master answers; `tower` from then on. */
export type TowerMode = 'loading' | 'tower'

export type TowerLogLevel = 'debug' | 'info' | 'warn' | 'error'

export interface TowerInfo {
  mode: string
  name: string
  version: string
  started_at: string
  devices: number
  online: number
  heartbeat_interval: number
  device_timeout?: number
  deploy_timeout?: number
  agent_grace?: number
  log_level?: TowerLogLevel
  observability_level?: 'full' | 'normal' | 'lean'
  last_maintenance_at?: string
  last_maintenance_error?: string
  port: number
  listen_addr?: string
  data_dir?: string
  config_file?: string
  local_agent?: boolean
  agent_grpc_port?: number
  agent_grpc_url?: string
  agent_grpc_url_effective?: string
  agent_grpc_url_error?: string
  web_source?: string
  deploy_available: boolean
  agent_builds: string[]
  tailscale_available: boolean
  tailscale_socket: string
  ssh_key_file?: string
  allowed_origins?: string[]
  /** Cross-device copies try a direct device-to-device connection first (default true). */
  direct_transfers?: boolean
  probes?: ProbeDefinition[]
  /** Settings fixed by the config file or environment: key to a GLOSKI_ variable name or the config file path. */
  pinned?: Partial<Record<TowerSettingKey, string>>
}

/** A native probe run on every device (tcp, http, dns or tls). */
export interface ProbeDefinition {
  kind: string
  target: string
  accepted?: number[]
  interval?: string
  timeout?: string
  skip_verify?: boolean
}

/** One device's latest result for a configured probe. */
export interface ProbeDeviceResult {
  device_id: string
  device_name: string
  online: boolean
  status?: string
  summary?: string
  ran_at?: string
  duration_ms?: number
  stale?: boolean
}

/** One configured probe with every device's latest result. */
export interface ProbeSummary {
  id: string
  kind: string
  target: string
  interval: string
  timeout: string
  accepted?: number[]
  skip_verify?: boolean
  devices: ProbeDeviceResult[]
}

/** One device's outcome from a run-now request. */
export interface ProbeRunResult {
  device_id: string
  status?: string
  summary?: string
  error?: string
}

export interface TowerSettingsPatch {
  log_level?: TowerLogLevel
  observability_level?: 'full' | 'normal' | 'lean'
  device_timeout?: number
  deploy_timeout?: number
  agent_grpc_url?: string
  agent_grace?: number
  ssh_key_file?: string
  heartbeat_interval?: number
  allowed_origins?: string[]
  probes?: ProbeDefinition[]
  direct_transfers?: boolean
}

export type TowerSettingKey = keyof TowerSettingsPatch

export interface Deployment {
  id: string
  name: string
  host: string
  user: string
  ssh_port: number
  master_url: string
  status: 'pending' | 'uploading' | 'starting' | 'running' | 'stopped' | 'failed'
  remote_pid?: string
  device_id?: string
  error?: string
  connect_diag?: string
  created_at: string
  updated_at: string
}

export type DiagnosisStatus = 'ok' | 'warning' | 'critical' | 'skipped'

/**
 * The one fix a health row offers, executed in place by HealthActionButton.
 * `target` carries the route, setting key, command or check id the kind
 * needs; `probe_run` uses device_id + target=check_id.
 */
export interface HealthAction {
  label: string
  kind:
    | 'navigate'
    | 'device_start'
    | 'device_restart'
    | 'device_trust'
    | 'device_diagnose'
    | 'setting_edit'
    | 'maintenance_run'
    | 'copy_command'
    | 'open_logs'
    | 'probe_run'
  device_id?: string
  target?: string
}

export interface DiagnosisStep {
  key: string
  title: string
  status: DiagnosisStatus
  summary: string
  detail?: string
  advice?: string
  action?: HealthAction
}

export interface Diagnosis {
  device_id: string
  device: string
  status: DiagnosisStatus
  headline: string
  advice?: string
  steps: DiagnosisStep[]
  generated_at: string
}

export interface DeviceAction {
  id: string
  device_id: string
  kind: 'agent_start' | 'agent_stop' | 'agent_restart' | 'trust_host' | 'undo'
  target: string
  from?: string
  to?: string
  result: 'ok' | 'failed'
  error?: string
  undoable: boolean
  undone_at?: string
  created_at: string
}

export interface SelfTestLine {
  key: string
  section: string
  title: string
  status: DiagnosisStatus
  summary: string
  detail?: string
  /** One line on what to do, when the check fails. */
  advice?: string
  /** Stable code naming the problem this check reports, such as tailscale_down. */
  code?: string
  severity?: 'critical' | 'warning' | 'info'
  /** Code of the check this one relies on. */
  depends_on?: string
  /** Set when a failed parent explains this failure; the line does not count. */
  hidden_by?: string
  /** The fix for a failing line, when the dashboard can do it. */
  action?: HealthAction
}

/** The master's SSH access to one device, from the last access check. */
export interface DeviceAccess {
  device_id: string
  device: string
  status: DiagnosisStatus
  checks: SelfTestLine[]
  checked_at?: string
}

/** One named observation about a device, shaped like a Kubernetes condition. */
export interface DeviceCondition {
  type: string
  status: 'true' | 'false' | 'unknown'
  reason: string
  message: string
  last_transition?: string
  last_probe?: string
  action?: HealthAction
}

/** One aggregated entry on a device's timeline, shaped like a Kubernetes Event. */
export interface DeviceEvent {
  type: 'Normal' | 'Warning'
  reason: string
  message: string
  source: string
  first_at: string
  last_at: string
  count: number
  action?: HealthAction
}

/** One process on a device, from the agent's process list. */
export interface DeviceProcess {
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

export interface AccessReport {
  /** The master's Tailscale checks the device checks depend on. */
  master: SelfTestLine[]
  devices: DeviceAccess[]
  checked_at?: string
}

export interface SelfTestResult {
  status: DiagnosisStatus
  lines: SelfTestLine[]
  generated_at: string
}

export interface FleetDevice {
  id: string
  name: string
  url: string
  hostname: string
  platform: string
  version: string
  status: 'online' | 'offline'
  stats?: SystemStats | null
  created_at: string
  last_seen: string
  offline_since?: string
  offline_reason?: string
  deploy_id?: string
  managed: boolean
  master: boolean
  deployment?: Deployment | null
}

export type ScriptKind = 'task' | 'service'
export type RestartPolicy = 'never' | 'on-failure' | 'always'

export interface ScriptParam {
  name: string
  label?: string
  default?: string
  required?: boolean
}

export interface SystemdUnit {
  unit: string
  load: string
  active: string
  sub: string
  description: string
}

export type ContainerInfo = Record<string, unknown> & {
  ID?: string
  Names?: string
  Image?: string
  State?: string
  Status?: string
  Ports?: string
}

export type HostToolOp = 'start' | 'stop' | 'restart'

/** Tail snapshot of a unit's journal or a container's log, newest lines last. */
export interface HostToolLogs {
  name: string
  op: string
  lines: string[]
}

export interface ScriptTarget {
  script_id: string
  device_id: string
  desired_state: 'running' | 'stopped'
  status: 'idle' | 'running' | 'restarting' | 'stopped' | 'backoff' | 'crash_loop' | 'skipped'
  current_job_id?: string
  last_job_id?: string
  command_override?: string
  cwd_override?: string
  consecutive_failures: number
  next_restart_at?: string
  last_run_at?: string
  last_status?: string
  last_error?: string
  last_health_at?: string
  health_failures: number
  health_error?: string
}

export interface Script {
  id: string
  name: string
  kind: ScriptKind
  command: string
  cwd?: string
  stop_command?: string
  schedule?: string
  enabled: boolean
  restart_policy: RestartPolicy
  timeout_sec: number
  confirm_before_run: boolean
  exclusive: boolean
  params: ScriptParam[]
  healthcheck_command?: string
  healthcheck_interval_sec: number
  healthcheck_failures: number
  last_scheduled_at?: string
  created_at: string
  updated_at: string
  targets: ScriptTarget[]
}

export interface SaveScriptRequest {
  name: string
  kind: ScriptKind
  command: string
  cwd?: string
  stop_command?: string
  schedule?: string
  enabled?: boolean
  restart_policy?: RestartPolicy
  timeout_sec?: number
  confirm_before_run?: boolean
  exclusive?: boolean
  params?: ScriptParam[]
  device_ids: string[]
  healthcheck_command?: string
  healthcheck_interval_sec?: number
  healthcheck_failures?: number
}

export interface ScriptRunResult {
  device_id: string
  job_id?: string
  status: string
  error?: string
}

/** One metric value recorded by the master from a device heartbeat. */
export interface MetricSample {
  device_id: string
  metric: string
  ts: string
  value: number
}

export interface TailnetNode {
  hostname: string
  dns_name: string
  os: string
  ips: string[]
  online: boolean
  self: boolean
}

export interface TailnetResponse {
  available: boolean
  backend_state?: string
  error?: string
  self?: TailnetNode
  peers: TailnetNode[]
}

export interface DeployRequest {
  name: string
  host: string
  user: string
  ssh_port: number
}

export interface ConnectEvidence {
  master_url?: string
  agent_alive?: boolean
  dial_error?: string
  log_tail?: string
  collect_error?: string
}

export interface DashboardIssue {
  id: string
  severity: 'error' | 'warning' | 'info'
  title: string
  detail: string
  advice?: string
  /** Stable snake_case reason, e.g. agent_offline or high_cpu. */
  reason?: string
  action?: HealthAction
  device_id?: string
  evidence?: ConnectEvidence
  /** When the underlying fact first held, e.g. offline since. */
  since?: string
}

export type CheckStatus = 'ok' | 'warning' | 'critical' | 'skipped' | 'unknown'

export interface CheckBlock {
  check_id: string
  status: CheckStatus
  summary: string
  reason?: string
  action?: HealthAction
  stale: boolean
  ran_at: string
  details?: Array<{ key: string; value: string }>
}

export interface CheckGroupCell {
  group: string
  checks: CheckBlock[]
}

export interface CheckMatrixRow {
  device_id: string
  device_name: string
  device_status: string
  cells: CheckGroupCell[]
}

export interface CheckMatrix {
  groups: string[]
  rows: CheckMatrixRow[]
}

export interface DashboardSummary {
  devices: number
  online: number
  offline: number
  verdict: { ok: number; warning: number; critical: number; unknown: number }
  issues: DashboardIssue[]
  check_matrix: CheckMatrix
  recent_jobs: Array<{
    id: string
    device_id: string
    command: string
    status: string
    created_at: string
  }>
  generated_at: string
}

export interface FleetNotification {
  level: 'info' | 'success' | 'warning' | 'error'
  title: string
  message?: string
  device_id?: string
  job_id?: string
  script_id?: string
}

export interface FleetEvent {
  type:
    | 'snapshot'
    | 'devices'
    | 'device.updated'
    | 'device.removed'
    | 'device.stats'
    | 'job.updated'
    | 'job.deleted'
    | 'job.log'
    | 'script.updated'
    | 'script.deleted'
    | 'notification'
    | 'file_op.updated'
  device?: FleetDevice
  device_id?: string
  devices?: FleetDevice[]
  stats?: SystemStats
  job?: Job
  job_id?: string
  script?: Script
  script_id?: string
  delta?: JobLogDelta
  notification?: FleetNotification
  operation?: FileOperation
}

export type LogLevel = 'debug' | 'info' | 'warn' | 'error'

/** One stored log line from the master or an agent (`GET /api/logs`). */
export interface LogEntry {
  id: number
  time: string
  level: LogLevel
  source: 'master' | 'agent'
  device_id?: string
  /** ID of the dashboard request that caused the line; the same on master and agent lines. */
  trace?: string
  msg: string
  kind?: 'log' | 'span'
  span_id?: string
  /** Stable error code, such as agent_offline, when the line reports a failure. */
  code?: string
  attrs?: Record<string, unknown>
}

/** Filters for `GET /api/logs`. Every field is optional. */
export interface LogQuery {
  device?: string
  source?: string
  /** Lowest level to return. */
  level?: string
  trace?: string
  /** `span` returns only timed operations; `log` returns only ordinary lines. */
  kind?: string
  span_id?: string
  /** One stable error code, such as agent_offline. */
  code?: string
  /** Text in the message or attributes. */
  q?: string
  /** Return lines older than this id. */
  before?: number
  /** Return lines newer than this id, oldest first (live refresh). */
  after?: number
  limit?: number
}
