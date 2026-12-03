import { GloskiError, getErrorMessage } from './errors'
import { traceRequest } from './request-log'
import type { GloskiClientConfig, HealthResponse, Middleware, MiddlewareNext, MiddlewareRequest } from './types'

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
  private middlewares: Middleware[] = []

  constructor(config: GloskiClientConfig, callbacks: ClientCallbacks = {}) {
    this.config = config
    this.callbacks = callbacks
    this.apiPrefix = config.apiPrefix ?? DEFAULT_API_PREFIX
    this.customFetch = config.fetch
  }

  /**
   * Add a request middleware
   */
  use(middleware: Middleware): void {
    this.middlewares.push(middleware)
  }

  /**
   * Get the fetch function (custom or globalThis.fetch)
   */
  getFetch(): typeof globalThis.fetch {
    return this.customFetch ?? globalThis.fetch
  }

  /**
   * Dispose the HTTP client, abort in-flight requests, and clear pending requests
   */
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

  /**
   * Build full endpoint path with API prefix
   */
  private buildEndpoint(path: string): string {
    // If path already starts with the prefix, don't add it again
    if (path.startsWith(this.apiPrefix)) {
      return path
    }
    return `${this.apiPrefix}${path}`
  }

  /**
   * Get the full URL for an endpoint
   */
  getFullUrl(endpoint: string): string {
    return this.buildAuthUrl(endpoint)
  }

  /**
   * GET request
   */
  async get<T>(endpoint: string, options?: RequestOptions): Promise<T> {
    return this.request<T>(endpoint, { ...options, method: 'GET' })
  }

  /**
   * POST request
   */
  async post<T>(endpoint: string, body: unknown, options?: RequestOptions): Promise<T> {
    return this.request<T>(endpoint, { ...options, method: 'POST', body })
  }

  /**
   * PUT request
   */
  async put<T>(endpoint: string, body: unknown, options?: RequestOptions): Promise<T> {
    return this.request<T>(endpoint, { ...options, method: 'PUT', body })
  }

  /**
   * DELETE request
   */
  async delete<T>(endpoint: string, options?: RequestOptions): Promise<T> {
    return this.request<T>(endpoint, { ...options, method: 'DELETE' })
  }

  /**
   * Make an authenticated API request
   */
  async request<T>(endpoint: string, options: RequestOptions = {}): Promise<T> {
    const fullEndpoint = this.buildEndpoint(endpoint)
    const url = `${this.config.url}${fullEndpoint}`
    const headers: Record<string, string> = {
      'Content-Type': 'application/json',
      ...options.headers,
    }

    // Add authentication header
    if (this.config.apiKey) {
      headers['X-API-Key'] = this.config.apiKey
    } else if (this.config.token) {
      headers['Authorization'] = `Bearer ${this.config.token}`
    }

    return this.doRequest<T>(url, {
      ...options,
      headers,
    })
  }

  /**
   * Make an unauthenticated API request (for health check, etc.)
   */
  async requestNoAuth<T>(endpoint: string, options: RequestOptions = {}): Promise<T> {
    const fullEndpoint = this.buildEndpoint(endpoint)
    const url = `${this.config.url}${fullEndpoint}`
    const headers: Record<string, string> = {
      'Content-Type': 'application/json',
      ...options.headers,
    }

    return this.doRequest<T>(
      url,
      {
        ...options,
        headers,
      },
      false
    )
  }

  /**
   * Upload a file using multipart/form-data
   */
  async upload<T>(endpoint: string, formData: FormData): Promise<T> {
    const fullEndpoint = this.buildEndpoint(endpoint)
    const url = `${this.config.url}${fullEndpoint}`
    const headers: Record<string, string> = {}

    // Add authentication header
    if (this.config.apiKey) {
      headers['X-API-Key'] = this.config.apiKey
    } else if (this.config.token) {
      headers['Authorization'] = `Bearer ${this.config.token}`
    }

    const lifecycleController = new AbortController()
    this.activeControllers.add(lifecycleController)
    // No time limit: a large file over a slow link legitimately takes minutes or hours.
    const trace = traceRequest('POST', url, formData)
    headers['X-Request-ID'] = trace.id

    try {
      const middlewareRequest: MiddlewareRequest = {
        url,
        method: 'POST',
        headers,
        body: formData,
        signal: lifecycleController.signal,
      }
      const response = await this.executeWithMiddleware(middlewareRequest)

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

  /**
   * Upload a file with progress tracking using XMLHttpRequest.
   * Falls back to regular upload() if XMLHttpRequest is not available.
   */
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

      // Add authentication header
      if (this.config.apiKey) {
        xhr.setRequestHeader('X-API-Key', this.config.apiKey)
      } else if (this.config.token) {
        xhr.setRequestHeader('Authorization', `Bearer ${this.config.token}`)
      }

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

  /**
   * Build an authenticated URL for downloads, WebSockets, etc.
   */
  buildAuthUrl(endpoint: string, params: Record<string, string> = {}): string {
    const fullEndpoint = this.buildEndpoint(endpoint)
    const url = new URL(this.config.url)

    // Ensure there's a slash between the old path and the new one
    // The URL object will automatically handle the formatting
    url.pathname = `${url.pathname}/${fullEndpoint}`.replace(/\/+/g, '/')

    // Add auth param
    if (this.config.apiKey) {
      url.searchParams.set('api_key', this.config.apiKey)
    } else if (this.config.token) {
      url.searchParams.set('token', this.config.token)
    }

    // Add additional params
    for (const [key, value] of Object.entries(params)) {
      url.searchParams.set(key, value)
    }

    return url.toString()
  }

  /**
   * Build a WebSocket URL with authentication
   */
  buildWebSocketUrl(endpoint: string, params: Record<string, string> = {}): string {
    const httpUrl = this.buildAuthUrl(endpoint, params)
    return httpUrl.replace(/^http/, 'ws')
  }

  /**
   * Build a middleware chain that ends with the given handler
   */
  private buildMiddlewareChain(finalHandler: MiddlewareNext): MiddlewareNext {
    let handler = finalHandler
    for (let i = this.middlewares.length - 1; i >= 0; i--) {
      const mw = this.middlewares[i]
      const next = handler
      handler = (req) => mw(req, next)
    }
    return handler
  }

  /**
   * Execute a fetch call through the middleware chain
   */
  private async executeWithMiddleware(request: MiddlewareRequest): Promise<Response> {
    const fetchFn = this.getFetch()
    const finalHandler: MiddlewareNext = (req) =>
      fetchFn(req.url, {
        cache: 'no-store',
        method: req.method,
        headers: req.headers,
        body: req.body,
        signal: req.signal,
      })

    const chain = this.buildMiddlewareChain(finalHandler)
    return chain(request)
  }

  /**
   * Generate cache key for request deduplication
   */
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

  /**
   * Internal request method
   */
  private async doRequest<T>(
    url: string,
    options: RequestOptions & { headers: Record<string, string> },
    handleAuthErrors = true
  ): Promise<T> {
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
        const middlewareRequest: MiddlewareRequest = {
          url,
          method,
          headers: { ...options.headers, 'X-Request-ID': trace.id, 'X-Gloski-Client': clientName() },
          body: options.body ? JSON.stringify(options.body) : undefined,
          signal: combined.signal,
        }
        const response = await this.executeWithMiddleware(middlewareRequest)

        // Keep the deadline until the body has been read too: a server can
        // answer headers quickly and then stall mid-response.
        if (lifecycleController.signal.aborted) {
          throw new GloskiError(0, 'Request cancelled')
        }
        this.handleOnline()

        if (response.status === 401 && handleAuthErrors) {
          this.callbacks.onUnauthorized?.()
          // Keep the master's own reason ("authentication required") when it gives one.
          const data = await response.json().catch(() => null)
          trace.done(401, data)
          throw new GloskiError(401, data?.error || 'Unauthorized')
        }

        if (!response.ok) {
          let errorMessage = `HTTP ${response.status}`
          let errorBody: unknown
          let errorCode: string | undefined
          let errorDetails: unknown
          try {
            const data = await response.json()
            errorBody = data
            errorMessage = data.error || data.message || errorMessage
            errorCode = typeof data.code === 'string' ? data.code : undefined
            errorDetails = data.data
          } catch {
            if (response.statusText) {
              errorMessage = `${response.status} ${response.statusText}`
            }
          }

          // Only use generic messages as fallback if device didn't provide one
          if (errorMessage === `HTTP ${response.status}`) {
            if (response.status === 404) {
              errorMessage = `Endpoint not found (404). Make sure you're connecting to a Gloski device.`
            } else if (response.status === 403) {
              errorMessage = 'Access denied'
            } else if (response.status >= 500) {
              errorMessage = `Server error (${response.status}). The device may be experiencing issues.`
            }
          }

          trace.done(response.status, errorBody)
          throw new GloskiError(response.status, errorMessage, errorCode, errorDetails)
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

  /**
   * Handle device coming back online
   */
  private handleOnline(): void {
    if (this.isDisconnected) {
      this.isDisconnected = false
      this.callbacks.onOnline?.()
    }
  }

  /**
   * Handle device going offline
   */
  private handleOffline(): void {
    if (!this.isDisconnected) {
      this.isDisconnected = true
      this.callbacks.onOffline?.()
    }
  }
}

/**
 * Make a standalone health check request (no client needed)
 */
export async function checkHealth(
  url: string,
  timeout = 5000,
  apiPrefix = DEFAULT_API_PREFIX
): Promise<HealthResponse> {
  const controller = new AbortController()
  const timeoutId = setTimeout(() => controller.abort(), timeout)

  try {
    const response = await fetch(`${url}${apiPrefix}/health`, {
      method: 'GET',
      headers: { 'Content-Type': 'application/json' },
      signal: controller.signal,
    })

    clearTimeout(timeoutId)

    if (!response.ok) {
      throw new GloskiError(response.status, `HTTP ${response.status}`)
    }

    return response.json()
  } catch (error) {
    clearTimeout(timeoutId)

    if (error instanceof GloskiError) throw error

    const message = getErrorMessage(error)
    throw new GloskiError(0, message)
  }
}
