import { describe, test, expect, mock, beforeEach, afterEach } from 'bun:test'
import { GloskiClient } from '../client'
import { jobId } from '../types'

function mockResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

describe('GloskiClient', () => {
  const originalFetch = globalThis.fetch

  beforeEach(() => {
    globalThis.fetch = mock(() => Promise.resolve(mockResponse({ success: true, data: {} })))
  })

  afterEach(() => {
    globalThis.fetch = originalFetch
  })

  test('initializes all resource properties', () => {
    const client = new GloskiClient({ url: 'http://localhost:3000', apiKey: 'key' })

    expect(client.system).toBeDefined()
    expect(client.files).toBeDefined()
    expect(client.jobs).toBeDefined()
    expect(client.terminal).toBeDefined()
  })

  test('normalizes trailing slashes in URL', async () => {
    const client = new GloskiClient({ url: 'http://localhost:3000///', apiKey: 'key' })

    await client.system.getStats()

    const [url] = (globalThis.fetch as ReturnType<typeof mock>).mock.calls[0] as [string, RequestInit]
    expect(url).toBe('http://localhost:3000/api/system/stats')
  })

  test('dispose() does not throw', () => {
    const client = new GloskiClient({ url: 'http://localhost:3000', apiKey: 'key' })
    expect(() => client.dispose()).not.toThrow()
  })

  test('passes callbacks to HttpClient', async () => {
    const onUnauthorized = mock(() => {})
    globalThis.fetch = mock(() => Promise.resolve(mockResponse({ error: 'Unauthorized' }, 401)))

    const client = new GloskiClient({
      url: 'http://localhost:3000',
      apiKey: 'bad',
      onUnauthorized,
    })

    const result = await client.system.getStats()
    expect(result.error).not.toBeNull()

    expect(onUnauthorized).toHaveBeenCalledTimes(1)
  })
})

describe('GloskiClient resources', () => {
  const originalFetch = globalThis.fetch

  afterEach(() => {
    globalThis.fetch = originalFetch
  })

  function setupClient() {
    const client = new GloskiClient({ url: 'http://localhost:3000', apiKey: 'key' })
    return client
  }

  function getLastFetchCall(): [string, RequestInit] {
    const calls = (globalThis.fetch as ReturnType<typeof mock>).mock.calls
    return calls[calls.length - 1] as [string, RequestInit]
  }

  // ─── System ───────────────────────────────────────────────────────────

  test('system.getStats() calls /system/stats', async () => {
    globalThis.fetch = mock(() => Promise.resolve(mockResponse({ success: true, data: { hostname: 'test' } })))
    const client = setupClient()

    const result = await client.system.getStats()

    const [url] = getLastFetchCall()
    expect(url).toContain('/api/system/stats')
    expect(result.data!.hostname).toBe('test')
    expect(result.error).toBeNull()
  })

  test('system.getProcesses() calls /system/processes with limit', async () => {
    globalThis.fetch = mock(() => Promise.resolve(mockResponse({ success: true, data: { processes: [{ pid: 1 }] } })))
    const client = setupClient()

    const result = await client.system.getProcesses(50)

    const [url] = getLastFetchCall()
    expect(url).toContain('limit=50')
    expect(result.data).toEqual([{ pid: 1 }])
    expect(result.error).toBeNull()
  })

  // ─── Jobs ─────────────────────────────────────────────────────────────

  test('jobs.list() calls /jobs and unwraps .jobs', async () => {
    globalThis.fetch = mock(() =>
      Promise.resolve(mockResponse({ success: true, data: { jobs: [{ id: '1', command: 'ls' }] } }))
    )
    const client = setupClient()

    const result = await client.jobs.list()

    const [url] = getLastFetchCall()
    expect(url).toContain('/api/jobs')
    expect(result.data).toEqual([{ id: '1', command: 'ls' }])
    expect(result.error).toBeNull()
  })

  test('jobs.start() sends POST with command', async () => {
    globalThis.fetch = mock(() =>
      Promise.resolve(mockResponse({ success: true, data: { id: '2', command: 'echo hi' } }))
    )
    const client = setupClient()

    const result = await client.jobs.start('echo hi', '/tmp')

    const [url, options] = getLastFetchCall()
    expect(url).toContain('/api/jobs')
    expect(options.method).toBe('POST')
    expect(JSON.parse(options.body as string)).toEqual({ command: 'echo hi', cwd: '/tmp' })
    expect(result.error).toBeNull()
  })

  test('jobs.stop() sends POST to /jobs/:id/stop', async () => {
    globalThis.fetch = mock(() => Promise.resolve(mockResponse({ success: true, data: {} })))
    const client = setupClient()

    const result = await client.jobs.stop(jobId('abc'))

    const [url, options] = getLastFetchCall()
    expect(url).toContain('/api/jobs/abc/stop')
    expect(options.method).toBe('POST')
    expect(result.error).toBeNull()
  })

  test('jobs.delete() sends DELETE to /jobs/:id', async () => {
    globalThis.fetch = mock(() => Promise.resolve(mockResponse({ success: true, data: {} })))
    const client = setupClient()

    const result = await client.jobs.delete(jobId('abc'))

    const [url, options] = getLastFetchCall()
    expect(url).toContain('/api/jobs/abc')
    expect(options.method).toBe('DELETE')
    expect(result.error).toBeNull()
  })

  test('jobs.getLogPage() passes mode/offset/limit and jobs.getLogs() splits text lines', async () => {
    globalThis.fetch = mock(() =>
      Promise.resolve(
        mockResponse({
          success: true,
          data: {
            text: 'first\nsecond\n',
            start_offset: 10,
            end_offset: 23,
            total_bytes: 23,
            has_more_before: true,
            has_more_after: false,
          },
        })
      )
    )
    const client = setupClient()

    const pageRes = await client.jobs.getLogPage(jobId('abc'), { mode: 'before', offset: 10, limit: 2048 })
    const [pageUrl] = getLastFetchCall()
    expect(pageUrl).toContain('/api/jobs/abc/logs?mode=before&offset=10&limit=2048')
    expect(pageRes.data?.has_more_before).toBe(true)
    expect(pageRes.data?.end_offset).toBe(23)

    const linesRes = await client.jobs.getLogs(jobId('abc'))
    expect(linesRes.data).toEqual(['first', 'second'])
  })

  test('jobs.streamLogs() yields new log lines and stops on terminal status', async () => {
    let callCount = 0
    globalThis.fetch = mock(() => {
      callCount++
      // Calls alternate: getLogs, get (job status), getLogs, get, getLogs (final)
      if (callCount === 1) {
        // First getLogs: 2 lines
        return Promise.resolve(mockResponse({ success: true, data: { logs: ['line1', 'line2'] } }))
      }
      if (callCount === 2) {
        // First get: still running
        return Promise.resolve(mockResponse({ success: true, data: { id: '1', status: 'running' } }))
      }
      if (callCount === 3) {
        // Second getLogs: 1 new line
        return Promise.resolve(mockResponse({ success: true, data: { logs: ['line1', 'line2', 'line3'] } }))
      }
      if (callCount === 4) {
        // Second get: finished
        return Promise.resolve(mockResponse({ success: true, data: { id: '1', status: 'finished' } }))
      }
      // Final getLogs check
      return Promise.resolve(mockResponse({ success: true, data: { logs: ['line1', 'line2', 'line3', 'line4'] } }))
    })
    const client = setupClient()

    const allLines: string[][] = []
    for await (const lines of client.jobs.streamLogs(jobId('1'), { interval: 1 })) {
      allLines.push(lines)
    }

    expect(allLines).toEqual([['line1', 'line2'], ['line3'], ['line4']])
  })

  // ─── Batch Operations ───────────────────────────────────────────────

  test('files.deleteMany() deletes multiple paths', async () => {
    globalThis.fetch = mock(() => Promise.resolve(mockResponse({ success: true, data: {} })))
    const client = setupClient()

    const results = await client.files.deleteMany(['/tmp/a', '/tmp/b', '/tmp/c'])

    expect(results).toHaveLength(3)
    expect(results.every((result) => result.error === null)).toBe(true)
    expect(globalThis.fetch).toHaveBeenCalledTimes(3)
  })

  test('batch operations return per-item errors', async () => {
    let callCount = 0
    globalThis.fetch = mock(() => {
      callCount++
      if (callCount === 2) {
        return Promise.resolve(mockResponse({ error: 'Not found' }, 404))
      }
      return Promise.resolve(mockResponse({ success: true, data: {} }))
    })
    const client = setupClient()

    const results = await client.files.deleteMany(['/tmp/a', '/tmp/b', '/tmp/c'])

    expect(results[0].error).toBeNull()
    expect(results[1].error).not.toBeNull()
    expect(results[1].error!.status).toBe(404)
    expect(results[2].error).toBeNull()
  })

  // ─── Error handling ───────────────────────────────────────────────────

  test('resource methods return error on API failure', async () => {
    globalThis.fetch = mock(() => Promise.resolve(mockResponse({ error: 'Not found' }, 404)))
    const client = setupClient()

    const result = await client.jobs.get(jobId('nonexistent'))

    expect(result.data).toBeNull()
    expect(result.error).not.toBeNull()
    expect(result.error!.status).toBe(404)
  })
})
