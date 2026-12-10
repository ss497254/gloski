import { GloskiError, getErrorMessage } from './errors'
import { traceRequest } from './request-log'
import type { GloskiClientConfig } from './types'

const DEFAULT_TIMEOUT = 30000
const DEFAULT_API_PREFIX = '/api'

/** The dashboard area that caused a call, so the master can log who called it. */
function clientName(): string {
  if (typeof window === 'undefined') return 'web:root'
  const area = window.location.pathname.split('/').filter(Boolean)[0] ?? 'root'
  return `web:${area}`
}

export interface RequestOptions {
  method?: 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE'
  body?: unknown
  headers?: Record<string, string>
  timeout?: number
  signal?: AbortSignal
}

export interface ClientCallbacks {
  onUnauthorized?: () => void
  onOffline?: () => void
  onOnline?: () => void
}

/**
 * The one HTTP transport of the dashboard. Device-scoped clients and the
 * master-level helpers in `shared/tower` both send through it, so every call
 * gets a request id, a console trace, a timeout and the same error type.
 */
export class HttpClient {
  private isDisconnected = false
  private config: GloskiClientConfig
  private callbacks: ClientCallbacks
  private apiPrefix: string
  private pendingRequests: Map<string, Promise<unknown>> = new Map()
  private activeControllers: Set<AbortController> = new Set()
  private activeXhrs: Set<XMLHttpRequest> = new Set()
  private customFetch?: typeof globalThis.fetch

  constructor(config: GloskiClientConfig, callbacks: ClientCallbacks = {}) {
    this.config = config
    this.callbacks = callbacks
    this.apiPrefix = config.apiPrefix ?? DEFAULT_API_PREFIX
    this.customFetch = config.fetch
  }

  /**
   * The credential for the next call: the API key wins over a bearer token,
   * matching the master's own precedence. Headers and download URLs carry
   * it under different names, hence two helpers over one choice.
   */
  private authHeader(): [string, string] | null {
    if (this.config.apiKey) return ['X-API-Key', this.config.apiKey]
    if (this.config.token) return ['Authorization', `Bearer ${this.config.token}`]
    return null
  }

  private authQueryParam(): [string, string] | null {
    if (this.config.apiKey) return ['api_key', this.config.apiKey]
    if (this.config.token) return ['token', this.config.token]
    return null
  }

  private applyAuth(headers: Record<string, string>): void {
    const auth = this.authHeader()
    if (auth) headers[auth[0]] = auth[1]
  }
  getFetch(): typeof globalThis.fetch {
    return this.customFetch ?? globalThis.fetch
  }

  /** Abort every in-flight request and forget the dedupe cache. */
  dispose(): void {
    this.pendingRequests.clear()
    for (const controller of this.activeControllers) {
      controller.abort(new DOMException('Client disposed', 'AbortError'))
    }
    this.activeControllers.clear()
    for (const xhr of this.activeXhrs) {
      xhr.abort()
    }
    this.activeXhrs.clear()
  }

  private buildEndpoint(path: string): string {
    // If path already starts with the prefix, don't add it again
    if (path.startsWith(this.apiPrefix)) {
      return path
    }
    return `${this.apiPrefix}${path}`
  }

  /** Full authenticated URL for an endpoint (downloads, beacons). */
  getFullUrl(endpoint: string): string {
    return this.buildAuthUrl(endpoint)
  }

  /**
   * One authenticated API request. Callers state the method in `options`;
   * there are no per-verb wrappers to drift from this path.
   */
  async request<T>(endpoint: string, options: RequestOptions = {}): Promise<T> {
    const fullEndpoint = this.buildEndpoint(endpoint)
    const url = `${this.config.url}${fullEndpoint}`
    const headers: Record<string, string> = {
      'Content-Type': 'application/json',
      ...options.headers,
    }
    this.applyAuth(headers)

    return this.doRequest<T>(url, {
      ...options,
      headers,
    })
  }

  /** Upload a file as multipart/form-data, with no time limit. */
  async upload<T>(endpoint: string, formData: FormData): Promise<T> {
    const fullEndpoint = this.buildEndpoint(endpoint)
    const url = `${this.config.url}${fullEndpoint}`
    const headers: Record<string, string> = {}
    this.applyAuth(headers)

    const lifecycleController = new AbortController()
    this.activeControllers.add(lifecycleController)
    // No time limit: a large file over a slow link legitimately takes minutes or hours.
    const trace = traceRequest('POST', url, formData)
    headers['X-Request-ID'] = trace.id

    try {
      const response = await this.getFetch()(url, {
        cache: 'no-store',
        method: 'POST',
        headers,
        body: formData,
        signal: lifecycleController.signal,
      })

      if (lifecycleController.signal.aborted) {
        throw new GloskiError(0, 'Request cancelled')
      }
      this.handleOnline()

      if (response.status === 401) {
        this.callbacks.onUnauthorized?.()
        trace.done(401)
        throw new GloskiError(401, 'Unauthorized')
      }

      if (!response.ok) {
        const data = await response.json().catch(() => ({ error: 'Unknown error' }))
        trace.done(response.status, data)
        throw new GloskiError(response.status, data.error || `HTTP ${response.status}`, data.code)
      }

      const json = await response.json()
      trace.done(response.status, json)
      return json.data ?? json
    } catch (error) {
      if (error instanceof GloskiError) throw error
      trace.fail(error)

      if (lifecycleController.signal.aborted || (error instanceof Error && error.name === 'AbortError')) {
        throw new GloskiError(0, 'Request cancelled')
      }

      this.handleOffline()
      const message = getErrorMessage(error)
      throw new GloskiError(0, message)
    } finally {
      this.activeControllers.delete(lifecycleController)
    }
  }

  /** Upload with progress via XMLHttpRequest (fetch cannot report upload progress); falls back to upload(). */
  async uploadWithProgress<T>(
    endpoint: string,
    formData: FormData,
    onProgress: (loaded: number, total: number | null) => void
  ): Promise<T> {
    if (typeof XMLHttpRequest === 'undefined') {
      return this.upload<T>(endpoint, formData)
    }

    const fullEndpoint = this.buildEndpoint(endpoint)
    const url = `${this.config.url}${fullEndpoint}`

    return new Promise<T>((resolve, reject) => {
      const xhr = new XMLHttpRequest()
      const trace = traceRequest('POST', url, formData)
      this.activeXhrs.add(xhr)
      xhr.open('POST', url)
      xhr.setRequestHeader('X-Request-ID', trace.id)

      const auth = this.authHeader()
      if (auth) xhr.setRequestHeader(auth[0], auth[1])

      xhr.upload.onprogress = (event) => {
        onProgress(event.loaded, event.lengthComputable ? event.total : null)
      }

      xhr.onload = () => {
        this.activeXhrs.delete(xhr)
        this.handleOnline()
        trace.done(xhr.status)

        if (xhr.status === 401) {
          this.callbacks.onUnauthorized?.()
          reject(new GloskiError(401, 'Unauthorized'))
          return
        }

        if (xhr.status < 200 || xhr.status >= 300) {
          try {
            const data = JSON.parse(xhr.responseText)
            reject(new GloskiError(xhr.status, data.error || `HTTP ${xhr.status}`, data.code))
          } catch {
            reject(new GloskiError(xhr.status, `HTTP ${xhr.status}`))
          }
          return
        }

        try {
          const json = JSON.parse(xhr.responseText)
          resolve((json.data ?? json) as T)
        } catch {
          reject(new GloskiError(0, 'Invalid JSON response'))
        }
      }

      xhr.onerror = () => {
        this.activeXhrs.delete(xhr)
        this.handleOffline()
        trace.fail('network error')
        reject(new GloskiError(0, 'Network error'))
      }

      xhr.onabort = () => {
        this.activeXhrs.delete(xhr)
        reject(new GloskiError(0, 'Request cancelled'))
      }

      xhr.send(formData)
    })
  }

  /** Authenticated URL for downloads and WebSockets, which cannot set headers. */
  buildAuthUrl(endpoint: string, params: Record<string, string> = {}): string {
    const fullEndpoint = this.buildEndpoint(endpoint)
    const url = new URL(this.config.url)

    // Ensure there's a slash between the old path and the new one
    // The URL object will automatically handle the formatting
    url.pathname = `${url.pathname}/${fullEndpoint}`.replace(/\/+/g, '/')

    const auth = this.authQueryParam()
    if (auth) url.searchParams.set(auth[0], auth[1])

    for (const [key, value] of Object.entries(params)) {
      url.searchParams.set(key, value)
    }

    return url.toString()
  }

  buildWebSocketUrl(endpoint: string, params: Record<string, string> = {}): string {
    const httpUrl = this.buildAuthUrl(endpoint, params)
    return httpUrl.replace(/^http/, 'ws')
  }

  /** Key for GET dedupe: identical concurrent reads share one request. */
  private getCacheKey(url: string, method: string, body?: unknown): string {
    const bodyStr = body ? JSON.stringify(body) : ''
    return `${method}:${url}:${bodyStr}`
  }

  private combineSignals(signals: AbortSignal[]): { signal: AbortSignal; cleanup: () => void } {
    if ('any' in AbortSignal && typeof AbortSignal.any === 'function') {
      return { signal: AbortSignal.any(signals), cleanup: () => {} }
    }
    const controller = new AbortController()
    const cleanups: Array<() => void> = []
    for (const src of signals) {
      if (src.aborted) {
        for (const fn of cleanups) fn()
        controller.abort(src.reason)
        return { signal: controller.signal, cleanup: () => {} }
      }
      const onAbort = () => controller.abort(src.reason)
      src.addEventListener('abort', onAbort, { once: true })
      cleanups.push(() => src.removeEventListener('abort', onAbort))
    }
    return {
      signal: controller.signal,
      cleanup: () => {
        for (const fn of cleanups) fn()
      },
    }
  }

  /** Shared request path behind request(): timeout, dedupe, tracing, error mapping. */
  private async doRequest<T>(url: string, options: RequestOptions & { headers: Record<string, string> }): Promise<T> {
    const method = options.method || 'GET'
    const cacheKey = this.getCacheKey(url, method, options.body)
    const shouldDedupe = method === 'GET' && !options.signal

    // Deduplicate concurrent GETs unless the caller supplied a per-request
    // signal; sharing a promise across independent AbortSignals would let one
    // caller cancel another's request.
    if (shouldDedupe && this.pendingRequests.has(cacheKey)) {
      return this.pendingRequests.get(cacheKey) as Promise<T>
    }

    const lifecycleController = new AbortController()
    this.activeControllers.add(lifecycleController)

    const timeoutController = new AbortController()
    let timedOut = false
    const timeoutId = setTimeout(
      () => {
        timedOut = true
        timeoutController.abort()
      },
      options.timeout || this.config.timeout || DEFAULT_TIMEOUT
    )

    const signals = [lifecycleController.signal, timeoutController.signal]
    if (options.signal) signals.push(options.signal)
    const combined = this.combineSignals(signals)

    // Create the request promise and cache it when eligible
    const requestPromise = (async () => {
      const trace = traceRequest(method, url, options.body)
      try {
        const response = await this.getFetch()(url, {
          cache: 'no-store',
          method,
          headers: { ...options.headers, 'X-Request-ID': trace.id, 'X-Gloski-Client': clientName() },
          body: options.body ? JSON.stringify(options.body) : undefined,
          signal: combined.signal,
        })

        // Keep the deadline until the body has been read too: a server can
        // answer headers quickly and then stall mid-response.
        if (lifecycleController.signal.aborted) {
          throw new GloskiError(0, 'Request cancelled')
        }
        this.handleOnline()

        if (response.status === 401) {
          this.callbacks.onUnauthorized?.()
          // Keep the master's own reason ("authentication required") when it gives one.
          const data = await response.json().catch(() => null)
          trace.done(401, data)
          throw new GloskiError(401, data?.error || 'Unauthorized')
        }

        if (!response.ok) {
          let errorText = `HTTP ${response.status}`
          let errorBody: unknown
          let errorCode: string | undefined
          let errorDetails: unknown
          try {
            const data = await response.json()
            errorBody = data
            errorText = data.error || data.message || errorText
            errorCode = typeof data.code === 'string' ? data.code : undefined
            errorDetails = data.data
          } catch {
            if (response.statusText) {
              errorText = `${response.status} ${response.statusText}`
            }
          }

          // Only use generic messages as fallback if device didn't provide one
          if (errorText === `HTTP ${response.status}`) {
            if (response.status === 404) {
              errorText = `Endpoint not found (404). Make sure you're connecting to a Gloski device.`
            } else if (response.status === 403) {
              errorText = 'Access denied'
            } else if (response.status >= 500) {
              errorText = `Server error (${response.status}). The device may be experiencing issues.`
            }
          }

          trace.done(response.status, errorBody)
          throw new GloskiError(response.status, errorText, errorCode, errorDetails)
        }

        const json = await response.json().catch(() => undefined)
        trace.done(response.status, json)
        if (json === undefined) {
          // A 200 that is not JSON is a proxy or login page, not the master.
          throw new GloskiError(response.status, `Unexpected response from the master (${response.status})`)
        }
        if (json !== null && typeof json === 'object' && json.success === false) {
          throw new GloskiError(response.status, json.error || 'Request failed', json.code)
        }
        // Unwrap the standard { success, data } envelope if present
        return json !== null && json.data !== undefined ? json.data : json
      } catch (error) {
        if (error instanceof GloskiError) throw error
        trace.fail(error)

        if (timedOut) {
          throw new GloskiError(0, 'Request timed out. The device may be slow or unreachable.')
        }
        if (
          lifecycleController.signal.aborted ||
          options.signal?.aborted ||
          (error instanceof Error && error.name === 'AbortError')
        ) {
          throw new GloskiError(0, 'Request cancelled')
        }

        this.handleOffline()
        const message = getErrorMessage(error)
        throw new GloskiError(0, message)
      } finally {
        clearTimeout(timeoutId)
        this.activeControllers.delete(lifecycleController)
        combined.cleanup()
        if (shouldDedupe) {
          this.pendingRequests.delete(cacheKey)
        }
      }
    })()

    if (shouldDedupe) {
      this.pendingRequests.set(cacheKey, requestPromise)
    }

    return requestPromise as Promise<T>
  }

  private handleOnline(): void {
    if (this.isDisconnected) {
      this.isDisconnected = false
      this.callbacks.onOnline?.()
    }
  }

  private handleOffline(): void {
    if (!this.isDisconnected) {
      this.isDisconnected = true
      this.callbacks.onOffline?.()
    }
  }
}
