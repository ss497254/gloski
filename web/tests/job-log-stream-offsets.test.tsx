import { afterAll, afterEach, expect, mock, test } from 'bun:test'
import { GlobalRegistrator } from '@happy-dom/global-registrator'
import { act, useEffect } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { TowerProvider, useJobLogStream } from '@/shared/tower'

GlobalRegistrator.register()
;(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true

let latest: ReturnType<typeof useJobLogStream> | null = null

function Harness() {
  const value = useJobLogStream('dev-1', 'job-1')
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
  if (root) await act(async () => root?.unmount())
  root = null
  host?.remove()
  host = null
  latest = null
  globalThis.fetch = originalFetch
  globalThis.WebSocket = originalWebSocket
})

afterAll(() => GlobalRegistrator.unregister())

test('same-tick deltas keep offsets and a mismatched gap page is retried', async () => {
  const sockets: FakeSocket[] = []
  class FakeSocket {
    static OPEN = 1
    readyState = 1
    onopen: (() => void) | null = null
    onmessage: ((event: { data: string }) => void) | null = null
    onclose: (() => void) | null = null
    onerror: (() => void) | null = null
    constructor() {
      sockets.push(this)
    }
    send() {}
    close() {}
  }
  globalThis.WebSocket = FakeSocket as unknown as typeof WebSocket

  type Page = {
    text: string
    start_offset: number
    end_offset: number
    total_bytes: number
    has_more_before: boolean
    has_more_after: boolean
  }
  const tail: Page = {
    text: 'A\n',
    start_offset: 0,
    end_offset: 2,
    total_bytes: 2,
    has_more_before: false,
    has_more_after: false,
  }
  const backfills: Page[] = [
    // A stale page that no longer starts at the stored end offset.
    { text: '?', start_offset: 7, end_offset: 9, total_bytes: 9, has_more_before: false, has_more_after: false },
    // The retry from the correct offset.
    { text: 'D\nE\n', start_offset: 6, end_offset: 10, total_bytes: 10, has_more_before: false, has_more_after: false },
  ]
  const afterRequests: string[] = []

  const json = (data: unknown) =>
    new Response(JSON.stringify({ success: true, data }), {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    })
  globalThis.fetch = mock((input: RequestInfo | URL) => {
    const url = String(input)
    if (url === '/api/tower/info') return Promise.resolve(json({ mode: 'master', name: 'tower', agent_builds: [] }))
    if (url === '/api/devices') return Promise.resolve(json({ devices: [] }))
    if (url.includes('mode=tail')) return Promise.resolve(json(tail))
    if (url.includes('mode=after')) {
      afterRequests.push(url)
      const page = backfills.shift()
      if (!page) throw new Error(`unexpected fetch: ${url}`)
      return Promise.resolve(json(page))
    }
    throw new Error(`unexpected fetch: ${url}`)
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
  expect(latest?.text).toBe('A\n')

  const emit = (start_offset: number, end_offset: number, data: string) =>
    sockets[0]?.onmessage?.({
      data: JSON.stringify({
        type: 'job.log',
        job_id: 'job-1',
        delta: { job_id: 'job-1', start_offset, end_offset, data },
      }),
    })

  // Both deltas land in the same React tick; the second must still see the
  // end offset written by the first.
  await act(async () => {
    emit(2, 4, 'B\n')
    emit(4, 6, 'C\n')
    await Promise.resolve()
  })
  expect(latest?.text).toBe('A\nB\nC\n')
  expect(afterRequests).toEqual([])

  // A gap starts a backfill; the first page is stale, so it must retry.
  await act(async () => {
    emit(8, 10, 'E\n')
    await new Promise((resolve) => setTimeout(resolve, 0))
  })
  expect(afterRequests).toHaveLength(2)
  expect(latest?.text).toBe('A\nB\nC\nD\nE\n')
})
