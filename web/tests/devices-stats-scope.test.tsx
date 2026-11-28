import { afterAll, afterEach, expect, mock, test } from 'bun:test'
import { GlobalRegistrator } from '@happy-dom/global-registrator'
import { act, useEffect } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { TowerProvider } from '@/shared/tower'
import { useDeviceStats } from '@/features/devices/hooks/useDeviceStats'

GlobalRegistrator.register()
;(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true

let first: ReturnType<typeof useDeviceStats> | null = null
let second: ReturnType<typeof useDeviceStats> | null = null

function Harness() {
  const one = useDeviceStats('dev-1')
  const two = useDeviceStats('dev-2')
  useEffect(() => {
    first = one
    second = two
  }, [one, two])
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
  first = null
  second = null
  globalThis.fetch = originalFetch
  globalThis.WebSocket = originalWebSocket
})

afterAll(() => {
  GlobalRegistrator.unregister()
})

test('live stats are scoped to the device that sent them and stop on disconnect', async () => {
  class FakeSocket {
    static OPEN = 1
    static instances: FakeSocket[] = []
    readyState = 1
    onopen: (() => void) | null = null
    onmessage: ((e: { data: string }) => void) | null = null
    onclose: (() => void) | null = null
    onerror: (() => void) | null = null
    constructor() {
      FakeSocket.instances.push(this)
    }
    send() {}
    close() {}
  }
  globalThis.WebSocket = FakeSocket as unknown as typeof WebSocket

  const json = (data: unknown) =>
    new Response(JSON.stringify({ success: true, data }), {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    })
  globalThis.fetch = mock((input: RequestInfo | URL) => {
    const url = String(input)
    if (url === '/api/tower/info') {
      return Promise.resolve(json({ mode: 'master', name: 'tower', agent_builds: [] }))
    }
    if (url === '/api/devices') return Promise.resolve(json({ devices: [] }))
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
    FakeSocket.instances[0]?.onopen?.()
  })

  await act(async () => {
    FakeSocket.instances[0]?.onmessage?.({
      data: JSON.stringify({
        type: 'device.stats',
        device_id: 'dev-1',
        stats: { hostname: 'one' },
      }),
    })
    await Promise.resolve()
  })

  expect(first?.connected).toBe(true)
  expect(first?.stats).toMatchObject({ hostname: 'one' })
  expect(second?.connected).toBe(false)
  expect(second?.stats).toBeNull()

  await act(async () => {
    FakeSocket.instances[0]?.onclose?.()
    await Promise.resolve()
  })
  expect(first?.connected).toBe(false)
})
