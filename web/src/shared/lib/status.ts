import type { DiagnosisStatus, FleetDevice } from '@/shared/tower/types'
import { formatRelativeTime } from './utils'

export type StatusTone = 'success' | 'warning' | 'info' | 'destructive' | 'muted'

/** Map the status strings used across the API to one of five visual tones. */
export function statusTone(status: string): StatusTone {
  switch (status.toLowerCase()) {
    case 'online':
    case 'ok':
    case 'healthy':
    case 'success':
    case 'finished':
    case 'connected':
      return 'success'
    case 'connecting':
    case 'degraded':
    case 'warning':
    case 'queued':
    case 'pending':
      return 'warning'
    case 'running':
    case 'active':
    case 'info':
      return 'info'
    case 'unauthorized':
    case 'failed':
    case 'error':
    case 'critical':
    case 'destructive':
      return 'destructive'
    default:
      // offline, stopped, skipped, unknown and idle are all neutral.
      return 'muted'
  }
}

/** Badge colour for a script target's status, shared by the Scripts page and the device service list. */
export function targetBadgeVariant(status: string): 'success' | 'warning' | 'info' | 'destructive' | 'secondary' {
  switch (status) {
    case 'running':
      return 'success'
    case 'restarting':
      return 'info'
    case 'backoff':
    case 'skipped':
      return 'warning'
    case 'crash_loop':
      return 'destructive'
    default:
      return 'secondary'
  }
}

export interface HealthStatusView {
  text: string
  failing: boolean
}

/**
 * One-line health state for a managed service target, shared by the Scripts
 * page and the device service list. Null when the service has no
 * healthcheck. The threshold is the stored value; 0 means the default of 3.
 */
export function healthStatusText(args: {
  healthcheckCommand?: string
  healthcheckFailuresThreshold: number
  healthFailures: number
  healthError?: string
  lastHealthAt?: string
  lastRunAt?: string
}): HealthStatusView | null {
  if (!args.healthcheckCommand) return null
  if (args.healthFailures > 0) {
    const threshold = args.healthcheckFailuresThreshold > 0 ? args.healthcheckFailuresThreshold : 3
    return { text: `health failing (${args.healthFailures}/${threshold})`, failing: true }
  }
  if (
    args.healthError &&
    args.lastHealthAt &&
    args.lastRunAt &&
    Date.parse(args.lastHealthAt) <= Date.parse(args.lastRunAt)
  ) {
    // The last failed check predates the current instance: it restarted
    // because of that failure, and the new instance has not been checked.
    return { text: 'restarted after health failure', failing: false }
  }
  if (args.healthError) {
    // Counted failures are zero but the last attempt produced no verdict
    // (agent too old, transport error): say unknown, not healthy.
    return { text: 'health unknown', failing: false }
  }
  if (args.lastHealthAt) {
    return { text: `health ok · checked ${formatRelativeTime(args.lastHealthAt)}`, failing: false }
  }
  return { text: 'health not checked yet', failing: false }
}

/**
 * Desired-vs-actual for a device's agent, one line: what the master
 * wants ("agent running") beside what is actual ("connected · vX" or
 * "offline — <reason>"). Null when the master manages nothing here.
 */
export function agentWantedLine(
  device: Pick<FleetDevice, 'status' | 'managed' | 'master' | 'version' | 'deployment' | 'offline_reason'>
): string | null {
  const deployStatus = device.deployment?.status
  if (!device.master && !device.managed && !deployStatus) return null
  const wanted = device.master
    ? 'local agent'
    : deployStatus === 'stopped'
      ? 'agent stopped'
      : deployStatus === 'pending' || deployStatus === 'uploading' || deployStatus === 'starting'
        ? 'installing agent'
        : deployStatus === 'failed'
          ? 'agent running (last install failed)'
          : 'agent running'
  const actual =
    device.status === 'online'
      ? `connected${device.version ? ` · v${device.version}` : ''}`
      : `offline${device.offline_reason ? ` — ${device.offline_reason}` : ''}`
  return `Wanted: ${wanted} · Actual: ${actual}`
}

/** Solid fills for small status marks (matrix blocks, legend dots) that must be readable at a glance. */
export const toneSolid: Record<StatusTone, string> = {
  success: 'bg-success',
  warning: 'bg-warning',
  info: 'bg-info',
  destructive: 'bg-destructive',
  muted: 'bg-muted-foreground/40',
}

/**
 * Tinted alert container for a diagnosis verdict (self-test result or a
 * device diagnosis step). Keyed by the diagnosis status strings the master
 * sends; keep in step with the `statusTone` mapping above.
 */
export const diagnosisAlertClass: Record<DiagnosisStatus, string> = {
  ok: 'border-success/30 bg-success/5',
  warning: 'border-warning/30 bg-warning/5',
  critical: 'border-destructive/30 bg-destructive/5',
  skipped: 'border-border bg-muted/30',
}
