import { afterAll, afterEach, expect, mock, test } from 'bun:test'
import { GlobalRegistrator } from '@happy-dom/global-registrator'
import { act, useEffect } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { useDeviceHistory } from '@/features/devices/hooks/useDeviceHistory'

GlobalRegistrator.register()
;(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true

let latest: ReturnType<typeof useDeviceHistory> | null = null

function Harness() {
  const value = useDeviceHistory('dev-1')
  useEffect(() => {
    latest = value
  }, [value])
  return null
}

let root: Root | null = null
let host: HTMLElement | null = null
const originalFetch = globalThis.fetch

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
})

afterAll(() => {
  GlobalRegistrator.unregister()
})

test('a failed history request surfaces its reason instead of an empty chart', async () => {
  globalThis.fetch = mock(() =>
    Promise.resolve(
      new Response(JSON.stringify({ success: false, error: 'history store unavailable' }), {
        status: 503,
        headers: { 'Content-Type': 'application/json' },
      })
    )
  ) as unknown as typeof fetch

  host = document.createElement('div')
  document.body.appendChild(host)
  root = createRoot(host)
  await act(async () => {
    root?.render(<Harness />)
  })
  await act(async () => {
    await Promise.resolve()
    await Promise.resolve()
  })

  expect(latest?.samples).toEqual([])
  expect(latest?.error).toBe('history store unavailable')
})
