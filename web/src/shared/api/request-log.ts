const logLimit = 4000
const secretKey = /(token|password|secret|key|authorization|credential)/i
/** Reads and writes of file text: their bodies are file contents and are never printed. */
const fileContentPath = /\/files\/(read|write)(\?|$)/

/** Hide credentials wherever they appear in a logged JSON value. */
function redact(value: unknown, seen = new WeakSet<object>()): unknown {
  if (Array.isArray(value)) {
    if (seen.has(value)) return '[circular]'
    seen.add(value)
    return value.map((item) => redact(item, seen))
  }
  if (value !== null && typeof value === 'object') {
    if (seen.has(value)) return '[circular]'
    seen.add(value)
    return Object.fromEntries(
      Object.entries(value).map(([key, item]) => [key, secretKey.test(key) ? '[redacted]' : redact(item, seen)])
    )
  }
  return value
}

/** One short line describing a body; uploads and binary data are not printed. */
export function describeBody(body: unknown): string {
  if (body === undefined || body === null) return '-'
  if (typeof FormData !== 'undefined' && body instanceof FormData) return '<form-data>'
  if (body instanceof Blob || body instanceof ArrayBuffer) return '<binary>'
  let value = body
  if (typeof body === 'string') {
    try {
      value = JSON.parse(body)
    } catch {
      // Plain text: log it as-is.
    }
  }
  let text: string
  try {
    text = JSON.stringify(redact(value))
  } catch {
    text = '<unserializable>'
  }
  return text.length > logLimit ? `${text.slice(0, logLimit)}…` : text
}

function newRequestId(): string {
  return globalThis.crypto?.randomUUID?.() ?? `${Date.now().toString(36)}-${Math.random().toString(36).slice(2)}`
}

export interface RequestTrace {
  /** Sent as `X-Request-ID`; the master logs the same id as `trace` on its `api` line. */
  id: string
  /** Log the response line. Failures (status outside 2xx) are logged as warnings. */
  done: (status: number, payload?: unknown) => void
  /** Log a request that never got a response. */
  fail: (error: unknown) => void
}

/**
 * Start the console trace for one API call. Every call the dashboard makes goes
 * through here, so the browser console and the master log can be matched line
 * for line by request id.
 */
export function traceRequest(method: string, url: string, body?: unknown): RequestTrace {
  const id = newRequestId()
  const label = `${id} ${method} ${url}`
  const quiet = fileContentPath.test(url)
  const show = (value: unknown) =>
    quiet && value !== undefined && value !== null ? '<file content>' : describeBody(value)
  const started = performance.now()
  const elapsed = () => `${Math.round(performance.now() - started)}ms`

  console.debug(`[gloski] -> ${label}`, show(body))
  return {
    id,
    done: (status, payload) => {
      const ok = status >= 200 && status < 300
      const line = `[gloski] <- ${label} ${status} ${elapsed()}`
      // Error payloads carry the reason and never file contents, so they are always shown.
      if (ok) console.debug(line, show(payload))
      else console.warn(line, describeBody(payload))
    },
    fail: (error) => console.warn(`[gloski] !! ${label} ${elapsed()}`, error),
  }
}
