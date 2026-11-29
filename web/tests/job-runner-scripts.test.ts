import { afterEach, beforeEach, expect, mock, test } from 'bun:test'
import {
  applyService,
  saveDeviceOverride,
  updateScriptFromForm,
  type ScriptFormValues,
} from '@/features/jobs/lib/saved-script'
import { isTargetActive, needsRunDialog, scriptRunMode } from '@/features/jobs/lib/script-run'
import type { Script, ScriptTarget } from '@/shared/tower'

const originalFetch = globalThis.fetch
const originalDebug = console.debug

function target(deviceId: string, extra: Partial<ScriptTarget> = {}): ScriptTarget {
  return {
    script_id: 'sc-1',
    device_id: deviceId,
    desired_state: 'stopped',
    status: 'idle',
    consecutive_failures: 0,
    ...extra,
  }
}

function script(extra: Partial<Script> = {}): Script {
  return {
    id: 'sc-1',
    name: 'backup',
    kind: 'task',
    command: 'tar czf /backup.tgz /srv',
    cwd: '/srv',
    enabled: true,
    restart_policy: 'never',
    kill_on_agent_exit: true,
    on_disconnect: 'inherit',
    timeout_sec: 600,
    confirm_before_run: true,
    exclusive: true,
    params: [],
    created_at: '2026-11-29T10:00:00Z',
    updated_at: '2026-11-29T10:00:00Z',
    targets: [target('dev-a')],
    ...extra,
  }
}

const form: ScriptFormValues = {
  name: 'backup',
  command: 'tar czf /mnt/usb/backup.tgz /srv',
  cwd: '/srv',
  runMode: 'once',
  schedule: '',
  restartPolicy: 'on-failure',
  killOnAgentExit: true,
  onDisconnect: 'inherit',
  stopCommand: '',
}

/** Every request the code under test made, as [method, path, body]. */
function calls(): Array<[string, string, unknown]> {
  return (globalThis.fetch as ReturnType<typeof mock>).mock.calls.map((call) => {
    const [url, init] = call as [string, RequestInit]
    return [init.method ?? 'GET', url, init.body ? JSON.parse(init.body as string) : undefined]
  })
}

beforeEach(() => {
  console.debug = mock(() => {})
  // The master echoes the script back; the tests only inspect what was sent.
  globalThis.fetch = mock((_url: string, init?: RequestInit) => {
    const sent = init?.body ? (JSON.parse(init.body as string) as { device_ids?: string[] }) : {}
    const saved = script({ targets: (sent.device_ids ?? ['dev-a']).map((id) => target(id)) })
    return Promise.resolve(new Response(JSON.stringify({ success: true, data: saved }), { status: 200 }))
  }) as unknown as typeof fetch
})

afterEach(() => {
  globalThis.fetch = originalFetch
  console.debug = originalDebug
})

test('a script is a service, a schedule, or a one-off run', () => {
  expect(scriptRunMode(script({ kind: 'service' }))).toBe('service')
  expect(scriptRunMode(script({ schedule: '0 3 * * *' }))).toBe('schedule')
  expect(scriptRunMode(script())).toBe('once')
})

test('a service that is up or coming back up counts as active', () => {
  for (const status of ['running', 'restarting', 'backoff'] as const) expect(isTargetActive({ status })).toBe(true)
  for (const status of ['idle', 'stopped', 'crash_loop'] as const) expect(isTargetActive({ status })).toBe(false)
  expect(isTargetActive(null)).toBe(false)
})

test('tasks with parameters or a confirmation step open the run dialog', () => {
  expect(needsRunDialog(script({ confirm_before_run: false }))).toBe(false)
  expect(needsRunDialog(script({ confirm_before_run: true }))).toBe(true)
  expect(needsRunDialog(script({ confirm_before_run: false, params: [{ name: 'target' }] as Script['params'] }))).toBe(
    true
  )
})

test('a device override leaves the shared script alone and stores only what differs', async () => {
  await saveDeviceOverride(script(), 'dev-a', 'tar czf /mnt/usb/backup.tgz /srv', '/srv')

  expect(calls()).toEqual([
    [
      'PATCH',
      '/api/scripts/sc-1/targets/dev-a',
      // The working directory matches the shared one, so its override is cleared.
      { command_override: 'tar czf /mnt/usb/backup.tgz /srv', cwd_override: '' },
    ],
  ])
})

test('a device that is not assigned yet is assigned before its override is saved', async () => {
  await saveDeviceOverride(script(), 'dev-b', 'echo other', '/srv')

  const made = calls()
  expect(made.map(([method, path]) => `${method} ${path}`)).toEqual([
    'PATCH /api/scripts/sc-1',
    'PATCH /api/scripts/sc-1/targets/dev-b',
  ])
  const assign = made[0][2] as { device_ids: string[]; command: string }
  expect(assign.device_ids).toEqual(['dev-a', 'dev-b'])
  expect(assign.command).toBe('tar czf /backup.tgz /srv')
})

test('saving a script with a device override keeps the shared command unless told to replace it', async () => {
  const saved = script({ targets: [target('dev-a', { command_override: 'tar czf /mnt/usb/backup.tgz /srv' })] })

  await updateScriptFromForm(form, saved, 'dev-a', { keepBase: true, clearOverride: false })
  let made = calls()
  expect(made).toHaveLength(1)
  expect((made[0][2] as { command: string }).command).toBe('tar czf /backup.tgz /srv')
  // A task keeps its own run settings.
  expect(made[0][2]).toMatchObject({ kind: 'task', timeout_sec: 600, confirm_before_run: true, exclusive: true })
  ;(globalThis.fetch as ReturnType<typeof mock>).mockClear()
  const result = await updateScriptFromForm(form, saved, 'dev-a', { keepBase: false, clearOverride: true })
  made = calls()
  expect((made[0][2] as { command: string }).command).toBe('tar czf /mnt/usb/backup.tgz /srv')
  expect(made[1]).toEqual(['PATCH', '/api/scripts/sc-1/targets/dev-a', { command_override: '', cwd_override: '' }])
  expect(result.targets[0].command_override).toBe('')
})

test('saving a disabled script does not silently enable it', async () => {
  await updateScriptFromForm(form, script({ enabled: false }), 'dev-a', {
    keepBase: false,
    clearOverride: false,
  })

  expect((calls()[0][2] as { enabled: boolean }).enabled).toBe(false)
})

test('turning a task into a service drops task-only settings', async () => {
  await updateScriptFromForm({ ...form, runMode: 'service' }, script(), 'dev-a', {
    keepBase: false,
    clearOverride: false,
  })

  expect(calls()[0][2]).toMatchObject({
    kind: 'service',
    restart_policy: 'on-failure',
    timeout_sec: 0,
    confirm_before_run: false,
    exclusive: false,
    params: [],
  })
})

test('a service is restarted when the master says it is up, and started otherwise', async () => {
  const answer = (status: ScriptTarget['status']) => {
    globalThis.fetch = mock(() =>
      Promise.resolve(
        new Response(JSON.stringify({ success: true, data: script({ targets: [target('dev-a', { status })] }) }))
      )
    ) as unknown as typeof fetch
  }

  answer('running')
  expect(await applyService('sc-1', 'dev-a')).toBe('restarted')
  expect(calls().map(([method, path]) => `${method} ${path}`)).toEqual([
    'GET /api/scripts/sc-1',
    'POST /api/scripts/sc-1/targets/dev-a/restart',
  ])

  answer('stopped')
  expect(await applyService('sc-1', 'dev-a')).toBe('started')
  expect(calls().map(([method, path]) => `${method} ${path}`)).toEqual([
    'GET /api/scripts/sc-1',
    'POST /api/scripts/sc-1/targets/dev-a/start',
  ])
})
