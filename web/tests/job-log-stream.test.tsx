import { afterAll, afterEach, describe, expect, mock, test } from 'bun:test'
import { GlobalRegistrator } from '@happy-dom/global-registrator'
import { act, useEffect } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { TowerProvider } from '@/shared/tower'
import { useJobLogStream } from '@/features/jobs/hooks/useJobLogStream'

GlobalRegistrator.register()
;(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true

let latest: ReturnType<typeof useJobLogStream> | null = null

function Harness({ deviceId, jobId }: { deviceId: string; jobId: string | null }) {
  const value = useJobLogStream(deviceId, jobId)
  useEffect(() => {
    latest = value
  }, [value])
  return <pre data-testid="log">{value.text}</pre>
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

describe('useJobLogStream with TowerProvider', () => {
  test('loads tail logs, appends contiguous WS deltas, recovers gaps, and loads older pages', async () => {
    const sockets: FakeSocket[] = []
    const sentFrames: Array<{ action: string; topics: string[] }> = []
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
      send(raw: string) {
        sentFrames.push(JSON.parse(raw))
      }
      close() {}
    }
    globalThis.WebSocket = FakeSocket as unknown as typeof WebSocket

    const logPages: Array<{
      url: string
      body: {
        text: string
        start_offset: number
        end_offset: number
        total_bytes: number
        has_more_before: boolean
        has_more_after: boolean
      }
    }> = [
      {
        url: '/api/devices/dev-1/api/jobs/job-1/logs?mode=tail',
        body: {
          text: 'line-2\n',
          start_offset: 7,
          end_offset: 14,
          total_bytes: 14,
          has_more_before: true,
          has_more_after: false,
        },
      },
    ]

    globalThis.fetch = mock((input: RequestInfo | URL) => {
      const url = String(input)
      if (url === '/api/tower/info') {
        return Promise.resolve(
          new Response(JSON.stringify({ success: true, data: { mode: 'master', name: 'tower', agent_builds: [] } }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          })
        )
      }
      if (url === '/api/devices') {
        return Promise.resolve(
          new Response(JSON.stringify({ success: true, data: { devices: [] } }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          })
        )
      }
      const match = logPages.shift()
      if (!match) throw new Error(`unexpected fetch: ${url}`)
      expect(url).toContain(match.url)
      return Promise.resolve(
        new Response(JSON.stringify(match.body), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        })
      )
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
    // Allow boot() promises and WebSocket open to flush.
    await act(async () => {
      await Promise.resolve()
      sockets[0]?.onopen?.()
    })

    expect(latest?.text).toBe('line-2\n')
    expect(latest?.hasMoreBefore).toBe(true)
    expect(sentFrames.some((f) => f.action === 'subscribe' && f.topics.includes('job_logs:job-1'))).toBe(true)

    const emitDelta = async (start_offset: number, end_offset: number, data: string) => {
      await act(async () => {
        sockets[0]?.onmessage?.({
          data: JSON.stringify({
            type: 'job.log',
            job_id: 'job-1',
            delta: { job_id: 'job-1', start_offset, end_offset, data },
          }),
        })
        await Promise.resolve()
      })
    }

    // Contiguous WS delta appends cleanly.
    await emitDelta(14, 21, 'line-3\n')
    expect(latest?.text).toBe('line-2\nline-3\n')

    // Non-contiguous gap triggers mode=after backfill.
    logPages.push({
      url: '/api/devices/dev-1/api/jobs/job-1/logs?mode=after&offset=21',
      body: {
        text: 'line-4\nline-5\n',
        start_offset: 21,
        end_offset: 35,
        total_bytes: 35,
        has_more_before: true,
        has_more_after: false,
      },
    })
    await emitDelta(28, 35, 'line-5\n')
    expect(latest?.text).toBe('line-2\nline-3\nline-4\nline-5\n')

    // Load older prepends mode=before page without losing newer tail lines.
    logPages.push({
      url: '/api/devices/dev-1/api/jobs/job-1/logs?mode=before&offset=7',
      body: {
        text: 'line-1\n',
        start_offset: 0,
        end_offset: 7,
        total_bytes: 35,
        has_more_before: false,
        has_more_after: true,
      },
    })
    await act(async () => {
      await latest?.loadOlder()
    })
    expect(latest?.text).toBe('line-1\nline-2\nline-3\nline-4\nline-5\n')
    expect(latest?.hasMoreBefore).toBe(false)
  })
})
