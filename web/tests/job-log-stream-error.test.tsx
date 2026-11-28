import { afterAll, afterEach, expect, mock, test } from 'bun:test'
import { GlobalRegistrator } from '@happy-dom/global-registrator'
import { act, useEffect } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { TowerProvider, useJobLogStream } from '@/shared/tower'

GlobalRegistrator.register()
;(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true

let latest: ReturnType<typeof useJobLogStream> | null = null

function Harness({ deviceId, jobId }: { deviceId: string; jobId: string }) {
  const value = useJobLogStream(deviceId, jobId)
  useEffect(() => {
    latest = value
  }, [value])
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

test('a failed log backfill surfaces the reason instead of silently dropping output', async () => {
  const sockets: Array<{
    onopen: (() => void) | null
    onmessage: ((e: { data: string }) => void) | null
    readyState: number
    send: () => void
    close: () => void
  }> = []
  class FakeSocket {
    static OPEN = 1
    readyState = 1
    onopen: (() => void) | null = null
    onmessage: ((e: { data: string }) => void) | null = null
    onclose: (() => void) | null = null
    onerror: (() => void) | null = null
    constructor() {
      sockets.push(this)
    }
    send() {}
    close() {}
  }
  globalThis.WebSocket = FakeSocket as unknown as typeof WebSocket

  const json = (data: unknown, status = 200) =>
    new Response(JSON.stringify(status >= 400 ? data : { success: true, data }), {
      status,
      headers: { 'Content-Type': 'application/json' },
    })

  globalThis.fetch = mock((input: RequestInfo | URL) => {
    const url = String(input)
    if (url === '/api/tower/info') {
      return Promise.resolve(json({ mode: 'master', name: 'tower', agent_builds: [] }))
    }
    if (url === '/api/devices') return Promise.resolve(json({ devices: [] }))
    if (url.includes('mode=tail')) {
      return Promise.resolve(
        json({
          text: 'ready\n',
          start_offset: 0,
          end_offset: 6,
          total_bytes: 6,
          has_more_before: false,
          has_more_after: false,
        })
      )
    }
    if (url.includes('mode=after')) {
      return Promise.resolve(json({ error: 'backfill failed' }, 500))
    }
    return Promise.reject(new Error(`unexpected fetch: ${url}`))
  }) as unknown as typeof fetch

  host = document.createElement('div')
  document.body.appendChild(host)
  root = createRoot(host)
  await act(async () => {
    root?.render(
      <TowerProvider>
        <Harness deviceId="dev-1" jobId="job-1" />
      </TowerProvider>
    )
  })
  await act(async () => {
    await Promise.resolve()
    sockets[0]?.onopen?.()
  })
  expect(latest?.text).toBe('ready\n')

  // A non-contiguous delta forces a backfill, which fails.
  await act(async () => {
    sockets[0]?.onmessage?.({
      data: JSON.stringify({
        type: 'job.log',
        job_id: 'job-1',
        delta: { job_id: 'job-1', start_offset: 12, end_offset: 18, data: 'late\n' },
      }),
    })
    await Promise.resolve()
    await Promise.resolve()
  })

  expect(latest?.text).toBe('ready\n')
  expect(latest?.error).toBe('backfill failed')
})
