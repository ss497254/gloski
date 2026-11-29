import {
  createScript,
  getScript,
  restartScriptTarget,
  startScriptTarget,
  updateScript,
  updateScriptTarget,
  type DisconnectOverride,
  type RestartPolicy,
  type Script,
} from '@/shared/tower'
import { isTargetActive, type RunMode } from './script-run'

/** What the runner form holds when it is saved as a script. */
export interface ScriptFormValues {
  name: string
  command: string
  cwd: string
  runMode: RunMode
  schedule: string
  restartPolicy: RestartPolicy
  killOnAgentExit: boolean
  onDisconnect: DisconnectOverride
  stopCommand: string
}

/** Fields that mean the same whether the script is new or already saved. */
function commonFields(form: ScriptFormValues, enabled = true) {
  const service = form.runMode === 'service'
  return {
    name: form.name,
    kind: service ? ('service' as const) : ('task' as const),
    stop_command: form.stopCommand.trim() || undefined,
    schedule: form.runMode === 'schedule' ? form.schedule.trim() : undefined,
    enabled,
    restart_policy: service ? form.restartPolicy : ('never' as const),
    kill_on_agent_exit: form.killOnAgentExit,
    on_disconnect: form.onDisconnect,
  }
}

function deviceIdsIncluding(script: Script, deviceId: string): string[] {
  const ids = script.targets.map((t) => t.device_id)
  return ids.includes(deviceId) ? ids : [...ids, deviceId]
}

/** Save the form as a new script assigned to this device. */
export function createScriptFromForm(form: ScriptFormValues, deviceId: string): Promise<Script> {
  return createScript({
    ...commonFields(form),
    command: form.command.trim(),
    cwd: form.cwd.trim() || undefined,
    device_ids: [deviceId],
  })
}

/**
 * Save the form over an existing script and make sure this device is assigned.
 *
 * `keepBase` leaves the shared command and working directory alone: the form
 * then shows this device's override, which must not leak to other devices.
 * `clearOverride` is the opposite choice ("Update base script"): the form's
 * command becomes the shared one and this device's override is dropped.
 */
export async function updateScriptFromForm(
  form: ScriptFormValues,
  script: Script,
  deviceId: string,
  options: { keepBase: boolean; clearOverride: boolean }
): Promise<Script> {
  const service = form.runMode === 'service'
  const saved = await updateScript(script.id, {
    ...commonFields(form, script.enabled),
    command: options.keepBase ? script.command : form.command.trim(),
    cwd: options.keepBase ? script.cwd : form.cwd.trim() || undefined,
    // A service has no timeout, confirmation, exclusivity or parameters.
    timeout_sec: service ? 0 : script.timeout_sec,
    confirm_before_run: service ? false : script.confirm_before_run,
    exclusive: service ? false : script.exclusive,
    params: service ? [] : script.params,
    device_ids: deviceIdsIncluding(script, deviceId),
  })
  if (!options.clearOverride) return saved

  await updateScriptTarget(saved.id, deviceId, { command_override: '', cwd_override: '' })
  return {
    ...saved,
    targets: saved.targets.map((t) =>
      t.device_id === deviceId ? { ...t, command_override: '', cwd_override: '' } : t
    ),
  }
}

/**
 * Keep the shared script as it is and store this device's command and working
 * directory as an override. A value equal to the shared one clears the override.
 */
export async function saveDeviceOverride(
  script: Script,
  deviceId: string,
  command: string,
  cwd: string
): Promise<Script> {
  let current = script
  if (!script.targets.some((t) => t.device_id === deviceId)) {
    // Assign the device first; everything else about the script stays the same.
    current = await updateScript(script.id, {
      name: script.name,
      kind: script.kind,
      command: script.command,
      cwd: script.cwd,
      stop_command: script.stop_command,
      schedule: script.schedule,
      enabled: script.enabled,
      restart_policy: script.restart_policy,
      kill_on_agent_exit: script.kill_on_agent_exit,
      on_disconnect: script.on_disconnect,
      timeout_sec: script.timeout_sec,
      confirm_before_run: script.confirm_before_run,
      exclusive: script.exclusive,
      params: script.params,
      device_ids: deviceIdsIncluding(script, deviceId),
    })
  }
  await updateScriptTarget(current.id, deviceId, {
    command_override: command.trim() === current.command.trim() ? '' : command.trim(),
    cwd_override: cwd.trim() === (current.cwd || '').trim() ? '' : cwd.trim(),
  })
  return current
}

/**
 * Bring a service up with its latest settings: restart it if it is up,
 * otherwise start it. The status is read from the master first, because the
 * copy held by the form can be minutes old.
 */
export async function applyService(scriptId: string, deviceId: string): Promise<'restarted' | 'started'> {
  const target = (await getScript(scriptId)).targets.find((t) => t.device_id === deviceId)
  if (isTargetActive(target)) {
    await restartScriptTarget(scriptId, deviceId)
    return 'restarted'
  }
  await startScriptTarget(scriptId, deviceId)
  return 'started'
}
