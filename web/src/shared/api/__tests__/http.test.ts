import { describe, test, expect, mock, beforeEach, afterEach } from 'bun:test'
import { HttpClient } from '../http'
import { GloskiError } from '../errors'

// Helper to create a mock Response
function mockResponse(body: unknown, status = 200, statusText = 'OK'): Response {
  return new Response(JSON.stringify(body), {
    status,
    statusText,
    headers: { 'Content-Type': 'application/json' },
  })
}

describe('HttpClient', () => {
  const originalFetch = globalThis.fetch

  beforeEach(() => {
    globalThis.fetch = mock(() => Promise.resolve(mockResponse({ success: true, data: 'ok' })))
  })

  afterEach(() => {
    globalThis.fetch = originalFetch
  })

  test('tells the master which dashboard area called', async () => {
    const client = new HttpClient({ url: 'http://localhost:3000' })

    await client.request('/devices')

    const init = (globalThis.fetch as ReturnType<typeof mock>).mock.calls[0][1] as RequestInit
    const header = (init.headers as Record<string, string>)['X-Gloski-Client']
    expect(header === 'web' || header?.startsWith('web:')).toBe(true)
  })

  test('sends GET request with correct URL and auth header (apiKey)', async () => {
    const client = new HttpClient({ url: 'http://localhost:3000', apiKey: 'test-key' })

    await client.request('/system/stats')

    expect(globalThis.fetch).toHaveBeenCalledTimes(1)
    const [url, options] = (globalThis.fetch as ReturnType<typeof mock>).mock.calls[0] as [string, RequestInit]
    expect(url).toBe('http://localhost:3000/api/system/stats')
    expect(options.headers).toEqual(expect.objectContaining({ 'X-API-Key': 'test-key' }))
  })

  test('sends auth via Bearer token when token is set', async () => {
    const client = new HttpClient({ url: 'http://localhost:3000', token: 'jwt-token' })

    await client.request('/auth/status')

    const [, options] = (globalThis.fetch as ReturnType<typeof mock>).mock.calls[0] as [string, RequestInit]
    expect((options.headers as Record<string, string>)['Authorization']).toBe('Bearer jwt-token')
  })

  test('prefers apiKey over token when both are set', async () => {
    const client = new HttpClient({ url: 'http://localhost:3000', apiKey: 'key', token: 'token' })

    await client.request('/test')

    const [, options] = (globalThis.fetch as ReturnType<typeof mock>).mock.calls[0] as [string, RequestInit]
    const headers = options.headers as Record<string, string>
    expect(headers['X-API-Key']).toBe('key')
    expect(headers['Authorization']).toBeUndefined()
  })

  test('unwraps { success, data } envelope', async () => {
    globalThis.fetch = mock(() => Promise.resolve(mockResponse({ success: true, data: { id: 1 } })))

    const client = new HttpClient({ url: 'http://localhost:3000', apiKey: 'key' })
    const result = await client.get<{ id: number }>('/test')

    expect(result).toEqual({ id: 1 })
  })

  test('returns raw body when no envelope', async () => {
    globalThis.fetch = mock(() => Promise.resolve(mockResponse({ status: 'ok' })))

    const client = new HttpClient({ url: 'http://localhost:3000', apiKey: 'key' })
    const result = await client.get<{ status: string }>('/test')

    expect(result).toEqual({ status: 'ok' })
  })

  test('POST sends JSON body', async () => {
    const client = new HttpClient({ url: 'http://localhost:3000', apiKey: 'key' })

    await client.post('/jobs', { command: 'ls', cwd: '/tmp' })

    const [, options] = (globalThis.fetch as ReturnType<typeof mock>).mock.calls[0] as [string, RequestInit]
    expect(options.method).toBe('POST')
    expect(options.body).toBe(JSON.stringify({ command: 'ls', cwd: '/tmp' }))
  })

  test('DELETE request', async () => {
    const client = new HttpClient({ url: 'http://localhost:3000', apiKey: 'key' })

    await client.delete('/jobs/123')

    const [url, options] = (globalThis.fetch as ReturnType<typeof mock>).mock.calls[0] as [string, RequestInit]
    expect(url).toBe('http://localhost:3000/api/jobs/123')
    expect(options.method).toBe('DELETE')
  })

  test('deduplicates identical GET requests', async () => {
    let resolvePromise: (v: Response) => void
    globalThis.fetch = mock(
      () =>
        new Promise<Response>((resolve) => {
          resolvePromise = resolve
        })
    )

    const client = new HttpClient({ url: 'http://localhost:3000', apiKey: 'key' })

    const p1 = client.get('/test')
    const p2 = client.get('/test')

    // Only one fetch call should have been made
    expect(globalThis.fetch).toHaveBeenCalledTimes(1)

    resolvePromise!(mockResponse({ success: true, data: 'result' }))

    const [r1, r2] = await Promise.all([p1, p2])
    expect(r1).toBe(r2)
  })

  test('does NOT deduplicate POST requests', async () => {
    globalThis.fetch = mock(() => Promise.resolve(mockResponse({ success: true, data: 'ok' })))

    const client = new HttpClient({ url: 'http://localhost:3000', apiKey: 'key' })

    await client.post('/jobs', { command: 'ls' })
    await client.post('/jobs', { command: 'ls' })

    expect(globalThis.fetch).toHaveBeenCalledTimes(2)
  })

  test('throws GloskiError on 401 and calls onUnauthorized', async () => {
    globalThis.fetch = mock(() => Promise.resolve(mockResponse({ error: 'Invalid key' }, 401)))

    const onUnauthorized = mock(() => {})
    const client = new HttpClient({ url: 'http://localhost:3000', apiKey: 'bad-key' }, { onUnauthorized })

    try {
      await client.get('/test')
      expect(true).toBe(false) // should not reach
    } catch (e) {
      expect(e).toBeInstanceOf(GloskiError)
      expect((e as GloskiError).status).toBe(401)
    }

    expect(onUnauthorized).toHaveBeenCalledTimes(1)
  })

  test('throws GloskiError with device error message on non-ok response', async () => {
    globalThis.fetch = mock(() => Promise.resolve(mockResponse({ error: 'File not found' }, 404)))

    const client = new HttpClient({ url: 'http://localhost:3000', apiKey: 'key' })

    try {
      await client.get('/files/nonexistent')
      expect(true).toBe(false)
    } catch (e) {
      expect(e).toBeInstanceOf(GloskiError)
      expect((e as GloskiError).status).toBe(404)
      expect((e as GloskiError).message).toBe('File not found')
    }
  })

  test('keeps the code and data of an error body (409 file_exists conflicts)', async () => {
    globalThis.fetch = mock(() =>
      Promise.resolve(
        mockResponse(
          {
            success: false,
            error: '1 item(s) already exist in /dst',
            code: 'file_exists',
            data: { conflicts: ['a.txt'] },
          },
          409
        )
      )
    )

    const client = new HttpClient({ url: 'http://localhost:3000', apiKey: 'key' })

    try {
      await client.post('/files/copy', { items: ['/src/a.txt'], destination: '/dst' })
      expect(true).toBe(false)
    } catch (e) {
      expect(e).toBeInstanceOf(GloskiError)
      expect((e as GloskiError).status).toBe(409)
      expect((e as GloskiError).code).toBe('file_exists')
      expect((e as GloskiError).details).toEqual({ conflicts: ['a.txt'] })
    }
  })

  test('throws GloskiError on network failure and calls onOffline', async () => {
    globalThis.fetch = mock(() => Promise.reject(new TypeError('Failed to fetch')))

    const onOffline = mock(() => {})
    const client = new HttpClient({ url: 'http://localhost:3000', apiKey: 'key' }, { onOffline })

    try {
      await client.get('/test')
      expect(true).toBe(false)
    } catch (e) {
      expect(e).toBeInstanceOf(GloskiError)
      expect((e as GloskiError).status).toBe(0)
      expect((e as GloskiError).isNetworkError).toBe(true)
    }

    expect(onOffline).toHaveBeenCalledTimes(1)
  })

  test('calls onOnline when device recovers', async () => {
    const onOffline = mock(() => {})
    const onOnline = mock(() => {})
    const client = new HttpClient({ url: 'http://localhost:3000', apiKey: 'key' }, { onOffline, onOnline })

    // First request fails
    globalThis.fetch = mock(() => Promise.reject(new TypeError('Failed to fetch')))
    try {
      await client.get('/test')
    } catch {
      // Expected to fail; we only care about the offline callback.
    }
    expect(onOffline).toHaveBeenCalledTimes(1)

    // Second request succeeds
    globalThis.fetch = mock(() => Promise.resolve(mockResponse({ success: true, data: 'ok' })))
    await client.get('/test')
    expect(onOnline).toHaveBeenCalledTimes(1)
  })

  test('custom apiPrefix', async () => {
    const client = new HttpClient({ url: 'http://localhost:3000', apiKey: 'key', apiPrefix: '/v2' })

    await client.get('/system/stats')

    const [url] = (globalThis.fetch as ReturnType<typeof mock>).mock.calls[0] as [string, RequestInit]
    expect(url).toBe('http://localhost:3000/v2/system/stats')
  })

  test('does not duplicate apiPrefix if already in path', async () => {
    const client = new HttpClient({ url: 'http://localhost:3000', apiKey: 'key' })

    await client.get('/api/system/stats')

    const [url] = (globalThis.fetch as ReturnType<typeof mock>).mock.calls[0] as [string, RequestInit]
    expect(url).toBe('http://localhost:3000/api/system/stats')
  })

  test('buildAuthUrl constructs URL with api_key', () => {
    const client = new HttpClient({ url: 'http://localhost:3000', apiKey: 'my-key' })
    const url = client.buildAuthUrl('/downloads/123/file')

    expect(url).toContain('api_key=my-key')
    expect(url).toContain('/api/downloads/123/file')
  })

  test('buildAuthUrl with extra params', () => {
    const client = new HttpClient({ url: 'http://localhost:3000', apiKey: 'key' })
    const url = client.buildAuthUrl('/test', { format: 'json' })

    expect(url).toContain('format=json')
    expect(url).toContain('api_key=key')
  })

  test('buildWebSocketUrl converts http to ws', () => {
    const client = new HttpClient({ url: 'http://localhost:3000', apiKey: 'key' })
    const url = client.buildWebSocketUrl('/ws/stats')

    expect(url).toMatch(/^ws:/)
    expect(url).toContain('/api/ws/stats')
  })

  test('buildWebSocketUrl converts https to wss', () => {
    const client = new HttpClient({ url: 'https://device.example.com', apiKey: 'key' })
    const url = client.buildWebSocketUrl('/ws/stats')

    expect(url).toMatch(/^wss:/)
  })

  test('dispose clears pending requests', async () => {
    let resolvePromise: (v: Response) => void
    globalThis.fetch = mock(
      () =>
        new Promise<Response>((resolve) => {
          resolvePromise = resolve
        })
    )

    const client = new HttpClient({ url: 'http://localhost:3000', apiKey: 'key' })

    // Start a request that won't resolve
    const promise = client.get('/slow')
    client.dispose()

    // Starting a new identical request should make a new fetch (not deduplicated)
    globalThis.fetch = mock(() => Promise.resolve(mockResponse({ success: true, data: 'fresh' })))
    const result = await client.get('/slow')
    expect(result).toBe('fresh')

    // Clean up dangling promise
    resolvePromise!(mockResponse({ success: true, data: 'stale' }))
    await promise.catch(() => {})
  })

  test('uses custom fetch when provided', async () => {
    const customFetch = mock(() => Promise.resolve(mockResponse({ success: true, data: 'custom' })))
    const client = new HttpClient({
      url: 'http://localhost:3000',
      apiKey: 'key',
      fetch: customFetch as unknown as typeof globalThis.fetch,
    })

    const result = await client.get('/test')

    expect(customFetch).toHaveBeenCalledTimes(1)
    expect(result).toBe('custom')
  })

  test('getFetch() returns the configured fetch function', () => {
    const customFetch = mock(() => Promise.resolve(new Response()))
    const client = new HttpClient({
      url: 'http://localhost:3000',
      apiKey: 'key',
      fetch: customFetch as unknown as typeof globalThis.fetch,
    })

    expect(client.getFetch()).toBe(customFetch)
  })

  test('middleware intercepts requests in order', async () => {
    const order: number[] = []
    const client = new HttpClient({ url: 'http://localhost:3000', apiKey: 'key' })

    client.use(async (req, next) => {
      order.push(1)
      const res = await next(req)
      order.push(3)
      return res
    })
    client.use(async (req, next) => {
      order.push(2)
      return next(req)
    })

    await client.get('/test')
    expect(order).toEqual([1, 2, 3])
  })

  test('middleware can modify request headers', async () => {
    const client = new HttpClient({ url: 'http://localhost:3000', apiKey: 'key' })

    client.use(async (req, next) => {
      req.headers['X-Custom'] = 'value'
      return next(req)
    })

    await client.get('/test')

    const [, options] = (globalThis.fetch as ReturnType<typeof mock>).mock.calls[0] as [string, RequestInit]
    expect((options.headers as Record<string, string>)['X-Custom']).toBe('value')
  })

  test('middleware can short-circuit without calling next', async () => {
    const client = new HttpClient({ url: 'http://localhost:3000', apiKey: 'key' })

    client.use(async () => {
      return new Response(JSON.stringify({ data: 'intercepted' }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      })
    })

    const result = await client.get('/test')
    expect(result).toBe('intercepted')
    expect(globalThis.fetch).not.toHaveBeenCalled()
  })

  test('requestNoAuth does not include auth headers', async () => {
    const client = new HttpClient({ url: 'http://localhost:3000', apiKey: 'key' })

    await client.requestNoAuth('/health')

    const [, options] = (globalThis.fetch as ReturnType<typeof mock>).mock.calls[0] as [string, RequestInit]
    const headers = options.headers as Record<string, string>
    expect(headers['X-API-Key']).toBeUndefined()
    expect(headers['Authorization']).toBeUndefined()
  })

  test('dispose aborts in-flight requests without marking device offline', async () => {
    const onOffline = mock(() => {})
    let capturedSignal: AbortSignal | undefined

    globalThis.fetch = mock(
      (_url: string | URL | Request, init?: RequestInit) =>
        new Promise<Response>((_resolve, reject) => {
          capturedSignal = init?.signal ?? undefined
          init?.signal?.addEventListener('abort', () => {
            reject(new DOMException('Aborted', 'AbortError'))
          })
        })
    ) as unknown as typeof globalThis.fetch

    const client = new HttpClient({ url: 'http://localhost:3000', apiKey: 'key' }, { onOffline })
    const promise = client.get('/slow')
    expect(capturedSignal?.aborted).toBe(false)

    client.dispose()
    expect(capturedSignal?.aborted).toBe(true)

    await expect(promise).rejects.toThrow('Request cancelled')
    expect(onOffline).not.toHaveBeenCalled()
  })

  test('does not share GET promises when a request passes an AbortSignal', async () => {
    globalThis.fetch = mock(
      (_url: string | URL | Request, init?: RequestInit) =>
        new Promise<Response>((resolve, reject) => {
          if (init?.signal?.aborted) {
            reject(new DOMException('Aborted', 'AbortError'))
            return
          }
          const onAbort = () => reject(new DOMException('Aborted', 'AbortError'))
          init?.signal?.addEventListener('abort', onAbort, { once: true })
          setTimeout(() => {
            init?.signal?.removeEventListener('abort', onAbort)
            resolve(mockResponse({ success: true, data: 'ok' }))
          }, 20)
        })
    ) as unknown as typeof globalThis.fetch

    const client = new HttpClient({ url: 'http://localhost:3000', apiKey: 'key' })
    const c1 = new AbortController()
    const c2 = new AbortController()

    const p1 = client.get('/test', { signal: c1.signal })
    const p2 = client.get('/test', { signal: c2.signal })
    c1.abort()

    await expect(p1).rejects.toThrow('Request cancelled')
    expect(await p2).toBe('ok')
  })

  test('timeouts do not mark the device offline', async () => {
    const onOffline = mock(() => {})
    globalThis.fetch = mock(
      (_url: string | URL | Request, init?: RequestInit) =>
        new Promise<Response>((_resolve, reject) => {
          init?.signal?.addEventListener('abort', () => {
            reject(new DOMException('Timed out', 'AbortError'))
          })
        })
    ) as unknown as typeof globalThis.fetch

    const client = new HttpClient({ url: 'http://localhost:3000', apiKey: 'key', timeout: 10 }, { onOffline })

    await expect(client.get('/slow')).rejects.toThrow('Request timed out')
    expect(onOffline).not.toHaveBeenCalled()
  })

  test('uploads have no time limit and are cancelled only by dispose', async () => {
    const originalXhr = globalThis.XMLHttpRequest

    class MockXHR {
      upload = { onprogress: null as ((event: ProgressEvent) => void) | null }
      onload: (() => void) | null = null
      onerror: (() => void) | null = null
      onabort: (() => void) | null = null
      ontimeout: (() => void) | null = null
      open() {}
      setRequestHeader() {}
      send() {}
      abort() {
        this.onabort?.()
      }
    }

    globalThis.XMLHttpRequest = MockXHR as unknown as typeof XMLHttpRequest
    try {
      // A large file can take far longer than any request timeout; the upload must outlive it.
      const client = new HttpClient({ url: 'http://localhost:3000', apiKey: 'key', timeout: 10 })
      const pending = client.uploadWithProgress('/files/upload', new FormData(), () => {})
      let settled = false
      pending.then(
        () => (settled = true),
        () => (settled = true)
      )
      await new Promise((resolve) => setTimeout(resolve, 60))
      expect(settled).toBe(false)

      client.dispose()
      await expect(pending).rejects.toThrow('Request cancelled')
    } finally {
      globalThis.XMLHttpRequest = originalXhr
    }
  })

  test('combineSignals fallback cleans up earlier listeners when a later signal is already aborted', async () => {
    const abortSignalStatic = AbortSignal as unknown as { any?: typeof AbortSignal.any }
    const originalAny = abortSignalStatic.any
    abortSignalStatic.any = undefined

    const controller1 = new AbortController()
    const controller2 = new AbortController()
    controller2.abort()

    let removed = false
    const originalRemove = controller1.signal.removeEventListener.bind(controller1.signal)
    controller1.signal.removeEventListener = ((type: string, listener: EventListenerOrEventListenerObject) => {
      if (type === 'abort') removed = true
      return originalRemove(type, listener)
    }) as typeof controller1.signal.removeEventListener

    try {
      const client = new HttpClient({ url: 'http://localhost:3000', apiKey: 'key' })
      const combined = (
        client as unknown as {
          combineSignals: (signals: AbortSignal[]) => { signal: AbortSignal; cleanup: () => void }
        }
      ).combineSignals([controller1.signal, controller2.signal])

      expect(combined.signal.aborted).toBe(true)
      expect(removed).toBe(true)
      combined.cleanup()
    } finally {
      abortSignalStatic.any = originalAny
    }
  })
})

describe('HttpClient request tracing and envelope', () => {
  const originalFetch = globalThis.fetch
  const originalDebug = console.debug
  const originalWarn = console.warn

  beforeEach(() => {
    console.debug = mock(() => {})
    console.warn = mock(() => {})
  })

  afterEach(() => {
    globalThis.fetch = originalFetch
    console.debug = originalDebug
    console.warn = originalWarn
  })

  const logged = (fn: unknown) =>
    (fn as ReturnType<typeof mock>).mock.calls.map((args: unknown[]) => args.map(String).join(' ')).join('\n')

  test('every request carries an id that is also in the console trace', async () => {
    globalThis.fetch = mock(() => Promise.resolve(mockResponse({ success: true, data: { jobs: [] } })))
    const client = new HttpClient({ url: '', apiPrefix: '/api/devices/dev-1/api' })

    await client.request('/jobs')

    const [url, init] = (globalThis.fetch as ReturnType<typeof mock>).mock.calls[0] as [string, RequestInit]
    const id = (init.headers as Record<string, string>)['X-Request-ID']
    expect(url).toBe('/api/devices/dev-1/api/jobs')
    expect(id).toBeTruthy()
    expect(logged(console.debug)).toContain(`[gloski] -> ${id} GET /api/devices/dev-1/api/jobs`)
    expect(logged(console.debug)).toContain(`[gloski] <- ${id} GET /api/devices/dev-1/api/jobs 200`)
  })

  test('file contents are never printed, in either direction', async () => {
    globalThis.fetch = mock(() =>
      Promise.resolve(mockResponse({ content: 'TOP-SECRET-FILE-BODY', path: '/etc/app.conf' }))
    )
    const client = new HttpClient({ url: '', apiPrefix: '/api/devices/dev-1/api' })

    await client.request('/files/read?path=%2Fetc%2Fapp.conf')
    await client.request('/files/write', {
      method: 'POST',
      body: { path: '/etc/app.conf', content: 'NEW-SECRET-BODY' },
    })

    const lines = logged(console.debug)
    expect(lines).toContain('<file content>')
    expect(lines).not.toContain('TOP-SECRET-FILE-BODY')
    expect(lines).not.toContain('NEW-SECRET-BODY')
  })

  test('a 200 answer that says success:false is an error with the given reason', async () => {
    globalThis.fetch = mock(() => Promise.resolve(mockResponse({ success: false, error: 'device is offline' })))
    const client = new HttpClient({ url: '' })

    await expect(client.request('/devices')).rejects.toMatchObject({ message: 'device is offline', status: 200 })
  })

  test('a failed request is logged as a warning with the reason', async () => {
    globalThis.fetch = mock(() => Promise.resolve(mockResponse({ success: false, error: 'bad gateway' }, 502)))
    const client = new HttpClient({ url: '' })

    await expect(client.request('/devices')).rejects.toBeInstanceOf(GloskiError)
    expect(logged(console.warn)).toContain('502')
    expect(logged(console.warn)).toContain('bad gateway')
  })
})
