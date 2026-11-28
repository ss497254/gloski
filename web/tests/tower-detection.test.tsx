import { afterAll, afterEach, expect, mock, test } from 'bun:test'
import { GlobalRegistrator } from '@happy-dom/global-registrator'
import { act, useEffect } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { TowerProvider, useTower } from '@/shared/tower'
import type { TowerMode } from '@/shared/tower/types'

GlobalRegistrator.register()
;(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true

let latest: { mode: TowerMode; error: string | null } | null = null

function Harness() {
  const { mode, error } = useTower()
  useEffect(() => {
    latest = { mode, error }
  }, [mode, error])
  return null
}

let root: Root | null = null
let host: HTMLElement | null = null
const originalFetch = globalThis.fetch
const originalWebSocket = globalThis.WebSocket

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
  globalThis.fetch = originalFetch
  globalThis.WebSocket = originalWebSocket
})

afterAll(() => {
  GlobalRegistrator.unregister()
})

test('an unreachable master is retried and recovers to tower mode without a reload', async () => {
  class FakeSocket {
    static OPEN = 1
    readyState = 1
    onopen: (() => void) | null = null
    onmessage: ((e: { data: string }) => void) | null = null
    onclose: (() => void) | null = null
    onerror: (() => void) | null = null
    send() {}
    close() {}
  }
  globalThis.WebSocket = FakeSocket as unknown as typeof WebSocket

  let infoCalls = 0
  const json = (data: unknown) =>
    new Response(JSON.stringify({ success: true, data }), {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    })

  globalThis.fetch = mock((input: RequestInfo | URL) => {
    const url = String(input)
    if (url === '/api/tower/info') {
      infoCalls += 1
      if (infoCalls === 1) return Promise.reject(new Error('master restarting'))
      return Promise.resolve(json({ mode: 'master', name: 'tower', agent_builds: [] }))
    }
    if (url === '/api/devices') {
      return Promise.resolve(json({ devices: [] }))
    }
    return Promise.reject(new Error(`unexpected fetch: ${url}`))
  }) as unknown as typeof fetch

  host = document.createElement('div')
  document.body.appendChild(host)
  root = createRoot(host)
  await act(async () => {
    root?.render(
      <TowerProvider>
        <Harness />
      </TowerProvider>
    )
  })
  await act(async () => {
    await Promise.resolve()
  })

  expect(latest?.mode).toBe('loading')
  expect(latest?.error).toBe('master restarting')

  // Coming back online asks the master again immediately instead of waiting
  // for the retry timer.
  await act(async () => {
    window.dispatchEvent(new Event('online'))
    await Promise.resolve()
    await Promise.resolve()
    await Promise.resolve()
  })

  expect(latest?.mode).toBe('tower')
  expect(latest?.error).toBeNull()
})
