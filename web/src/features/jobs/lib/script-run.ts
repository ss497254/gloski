import type { Script, ScriptRunResult, ScriptTarget } from '@/shared/tower'
import { toast } from 'sonner'

/** How the runner treats a command: run it now, keep it running, or run it on a schedule. */
export type RunMode = 'once' | 'service' | 'schedule'

export function scriptRunMode(script: Script): RunMode {
  if (script.kind === 'service') return 'service'
  return script.schedule ? 'schedule' : 'once'
}

/** A service that is up or on its way back up; applying a change to it means restart, not start. */
export function isTargetActive(target: Pick<ScriptTarget, 'status'> | null | undefined): boolean {
  return target?.status === 'running' || target?.status === 'restarting' || target?.status === 'backoff'
}

/** True when a saved task must ask before it runs: it has parameters or a confirmation step. */
export function needsRunDialog(script: Script): boolean {
  return script.confirm_before_run || (script.params?.length ?? 0) > 0
}

export function errorText(err: unknown, fallback: string): string {
  return err instanceof Error && err.message ? err.message : fallback
}

/**
 * Tell the user what happened when a saved task was run on one device, and
 * open its job log if it started. Returns whether it started.
 */
export function reportRunResult(
  results: ScriptRunResult[],
  scriptName: string,
  options: { successMsg?: string; onStarted?: (jobId: string) => void } = {}
): boolean {
  const first = results[0]
  if (!first) {
    toast.error(`Failed to run ${scriptName}`)
    return false
  }
  if (first.status === 'skipped') {
    toast.warning(first.error || `Skipped ${scriptName}`)
    return false
  }
  if (first.status !== 'running') {
    toast.error(first.error || `Failed to run ${scriptName}`)
    return false
  }
  if (first.job_id) options.onStarted?.(first.job_id)
  toast.success(options.successMsg || `Triggered ${scriptName}`)
  return true
}
