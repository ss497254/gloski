import { afterEach, beforeEach, describe, expect, mock, test } from 'bun:test'
import {
  connectFleetSocket,
  deployDevice,
  detectTower,
  runTowerMaintenance,
  updateScriptTarget,
  updateTowerSettings,
} from '../client'
import type { DeployRequest } from '../types'

describe('tower client request logs and endpoints', () => {
  const originalFetch = globalThis.fetch
  const originalDebug = console.debug
  const originalWindow = (globalThis as { window?: unknown }).window
  const originalWebSocket = globalThis.WebSocket

  beforeEach(() => {
    globalThis.fetch = mock(() =>
      Promise.resolve(
        new Response(JSON.stringify({ success: true, data: { id: 'deployment-1' } }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        })
      )
    )
    console.debug = mock(() => {})
  })

  afterEach(() => {
    globalThis.fetch = originalFetch
    console.debug = originalDebug
    if (originalWindow === undefined) {
      delete (globalThis as { window?: unknown }).window
    } else {
      ;(globalThis as { window?: unknown }).window = originalWindow
    }
    globalThis.WebSocket = originalWebSocket
  })

  test('redacts credentials and sends a request id', async () => {
    const payload = {
      name: 'ct',
      host: '100.x.y.z',
      user: 'root',
      ssh_port: 22,
      join_token: 'super-secret-token',
      ssh_key: 'super-secret-key',
    } as DeployRequest & { join_token: string; ssh_key: string }
    await deployDevice(payload)

    const lines = (console.debug as ReturnType<typeof mock>).mock.calls
      .map((args: unknown[]) => args.map((arg) => String(arg)).join(' '))
      .join('\n')
    expect(lines).toContain('[gloski] ->')
    expect(lines).toContain('[gloski] <-')
    expect(lines).toContain('[redacted]')
    expect(lines).not.toContain('super-secret-token')
    expect(lines).not.toContain('super-secret-key')

    const [, init] = (globalThis.fetch as ReturnType<typeof mock>).mock.calls[0] as [string, RequestInit]
    const headers = init.headers as Record<string, string>
    expect(headers['X-Request-ID']).toBeTruthy()
  })

  test('updateTowerSettings, runTowerMaintenance, and updateScriptTarget hit expected routes', async () => {
    await updateTowerSettings({ log_level: 'debug', device_timeout: 45, deploy_timeout: 180 })
    await runTowerMaintenance()
    await updateScriptTarget('sc-1', 'dev-1', { command_override: 'echo hi', cwd_override: '/opt' })

    const calls = (globalThis.fetch as ReturnType<typeof mock>).mock.calls as Array<[string, RequestInit]>
    expect(calls[0][0]).toBe('/api/tower/settings')
    expect(calls[0][1].method).toBe('PATCH')
    expect(JSON.parse(calls[0][1].body as string)).toEqual({
      log_level: 'debug',
      device_timeout: 45,
      deploy_timeout: 180,
    })

    expect(calls[1][0]).toBe('/api/tower/maintenance')
    expect(calls[1][1].method).toBe('POST')

    expect(calls[2][0]).toBe('/api/scripts/sc-1/targets/dev-1')
    expect(calls[2][1].method).toBe('PATCH')
    expect(JSON.parse(calls[2][1].body as string)).toEqual({
      command_override: 'echo hi',
      cwd_override: '/opt',
    })
  })

  test('detectTower reports every failure as unreachable with its reason', async () => {
    const reply = (body: string, status: number) =>
      Promise.resolve(
        new Response(body, { status, headers: { 'Content-Type': 'application/json' } })
      ) as Promise<Response>

    globalThis.fetch = mock(() =>
      reply(JSON.stringify({ success: true, data: { mode: 'master', name: 'tower' } }), 200)
    ) as unknown as typeof fetch
    expect(await detectTower()).toMatchObject({ status: 'master', info: { mode: 'master' } })

    globalThis.fetch = mock(() => reply(JSON.stringify({ success: true, data: {} }), 200)) as unknown as typeof fetch
    expect(await detectTower()).toEqual({ status: 'unreachable', error: 'Invalid tower info response' })

    // The origin answered, it just is not a master: still retried, with a plain reason.
    globalThis.fetch = mock(() =>
      reply(JSON.stringify({ success: false, error: 'not found' }), 404)
    ) as unknown as typeof fetch
    expect(await detectTower()).toEqual({
      status: 'unreachable',
      error: 'No Gloski master answered at this address (404)',
    })

    // Access-denied responses indicate a reachable origin with an access problem.
    globalThis.fetch = mock(() =>
      reply(JSON.stringify({ success: false, error: 'authentication required' }), 401)
    ) as unknown as typeof fetch
    expect(await detectTower()).toEqual({ status: 'unreachable', error: 'authentication required' })

    globalThis.fetch = mock(() =>
      reply(JSON.stringify({ success: false, error: 'forbidden' }), 403)
    ) as unknown as typeof fetch
    expect(await detectTower()).toEqual({ status: 'unreachable', error: 'forbidden' })

    // A page that is not JSON (a proxy login page, for example) is not the master.
    globalThis.fetch = mock(() => reply('<html></html>', 200)) as unknown as typeof fetch
    expect(await detectTower()).toEqual({ status: 'unreachable', error: 'Unexpected response from the master (200)' })

    // A proxy saying the master is down is reported with its own message.
    globalThis.fetch = mock(() =>
      reply(JSON.stringify({ success: false, error: 'bad gateway' }), 502)
    ) as unknown as typeof fetch
    expect(await detectTower()).toEqual({ status: 'unreachable', error: 'bad gateway' })

    globalThis.fetch = mock(() => Promise.reject(new Error('offline'))) as unknown as typeof fetch
    expect(await detectTower()).toEqual({ status: 'unreachable', error: 'offline' })
  })

  test('connectFleetSocket sends initial topics on open and supports subscribe/unsubscribe', () => {
    const sent: string[] = []
    class FakeWebSocket {
      static OPEN = 1
      readyState = 1
      onopen: (() => void) | null = null
      onmessage: ((e: { data: string }) => void) | null = null
      onclose: (() => void) | null = null
      onerror: (() => void) | null = null
      url: string
      constructor(url: string) {
        this.url = url
        FakeWebSocket.instances.push(this)
      }
      send(data: string) {
        sent.push(data)
      }
      close() {}
      static instances: FakeWebSocket[] = []
    }
    ;(globalThis as { window?: unknown }).window = { location: { protocol: 'http:', host: '127.0.0.1:8080' } }
    ;(globalThis as unknown as { WebSocket: typeof WebSocket }).WebSocket = FakeWebSocket as unknown as typeof WebSocket

    const events: unknown[] = []
    const statuses: boolean[] = []
    const sock = connectFleetSocket({
      getInitialTopics: () => ['stats:dev-1'],
      onStatus: (ok) => statuses.push(ok),
      onEvent: (ev) => events.push(ev),
    })

    expect(FakeWebSocket.instances).toHaveLength(1)
    expect(FakeWebSocket.instances[0].url).toBe('ws://127.0.0.1:8080/api/fleet/ws')

    FakeWebSocket.instances[0].onopen?.()
    expect(statuses).toEqual([true])
    expect(sent.map((s) => JSON.parse(s))).toEqual([{ action: 'subscribe', topics: ['stats:dev-1'] }])

    sock.subscribe(['jobs:dev-1'])
    sock.unsubscribe(['stats:dev-1'])
    expect(sent.slice(1).map((s) => JSON.parse(s))).toEqual([
      { action: 'subscribe', topics: ['jobs:dev-1'] },
      { action: 'unsubscribe', topics: ['stats:dev-1'] },
    ])

    FakeWebSocket.instances[0].onmessage?.({ data: JSON.stringify({ type: 'job.log', job_id: 'j-1' }) })
    expect(events).toEqual([{ type: 'job.log', job_id: 'j-1' }])

    sock.close()
  })
})
