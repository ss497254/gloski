import { afterAll, afterEach, expect, mock, test } from 'bun:test'
import { GlobalRegistrator } from '@happy-dom/global-registrator'
import { act, useEffect } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import type { FleetEvent, Script, ScriptTarget } from '@/shared/tower/types'

GlobalRegistrator.register()
;(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true

let listeners: Array<(event: FleetEvent) => void> = []
let resolveList: ((response: Response) => void) | null = null
const originalFetch = globalThis.fetch
const subscribeTopic = (_topic: string, callback: (event: FleetEvent) => void) => {
  listeners.push(callback)
  return () => {
    listeners = listeners.filter((listener) => listener !== callback)
  }
}

mock.module('@/shared/tower/TowerContext', () => ({
  useTowerOptional: () => ({ mode: 'tower', connected: true, subscribeTopic }),
}))

const { useScriptLibrary } = await import('@/shared/tower/useScriptLibrary')

let latest: ReturnType<typeof useScriptLibrary> | null = null
let root: Root | null = null
let host: HTMLElement | null = null

function Harness() {
  const value = useScriptLibrary()
  useEffect(() => {
    latest = value
  }, [value])
  return null
}

function script(name: string): Script {
  const target: ScriptTarget = {
    script_id: `id-${name}`,
    device_id: 'dev-1',
    desired_state: 'stopped',
    status: 'idle',
    consecutive_failures: 0,
  }
  return {
    id: `id-${name}`,
    name,
    kind: 'task',
    command: `echo ${name}`,
    cwd: '',
    enabled: true,
    restart_policy: 'never',
    kill_on_agent_exit: true,
    on_disconnect: 'inherit',
    timeout_sec: 0,
    confirm_before_run: false,
    exclusive: false,
    params: [],
    created_at: '2026-11-29T10:00:00Z',
    updated_at: '2026-11-29T10:00:00Z',
    targets: [target],
  }
}

afterEach(async () => {
  if (root) {
    await act(async () => {
      root?.unmount()
    })
  }
  root = null
  host?.remove()
  host = null
  latest = null
  listeners = []
  resolveList = null
  globalThis.fetch = originalFetch
})

afterAll(() => {
  GlobalRegistrator.unregister()
})

test('a script event during the first load is replayed onto the fetched list', async () => {
  globalThis.fetch = mock((input: RequestInfo | URL) => {
    if (String(input).includes('/api/scripts')) {
      return new Promise<Response>((resolve) => {
        resolveList = resolve
      })
    }
    return Promise.resolve(new Response('not found', { status: 404 }))
  }) as unknown as typeof fetch

  host = document.createElement('div')
  document.body.appendChild(host)
  root = createRoot(host)
  await act(async () => {
    root?.render(<Harness />)
  })

  expect(listeners.length).toBe(1)
  await act(async () => {
    listeners.forEach((listener) => listener({ type: 'script.updated', script: script('new') }))
  })
  await act(async () => {
    resolveList?.(
      new Response(JSON.stringify({ success: true, data: { scripts: [script('a'), script('b')] } }), { status: 200 })
    )
    await Promise.resolve()
  })

  expect(latest?.scripts.map((item) => item.name)).toEqual(['a', 'b', 'new'])
  expect(latest?.loading).toBe(false)
})
