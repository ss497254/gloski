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

  test('jobs.getLogPage() passes mode/offset/limit', async () => {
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
  })

  // ─── Error handling ───────────────────────────────────────────────────

  test('resource methods return error on API failure', async () => {
    globalThis.fetch = mock(() => Promise.resolve(mockResponse({ error: 'Not found' }, 404)))
    const client = setupClient()

    const result = await client.jobs.list()

    expect(result.data).toBeNull()
    expect(result.error).not.toBeNull()
    expect(result.error!.status).toBe(404)
  })
})
