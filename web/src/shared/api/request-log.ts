const logLimit = 4000
const secretKey = /(token|password|secret|key|authorization|credential)/i
/** Reads and writes of file text: their bodies are file contents and are never printed. */
const fileContentPath = /\/files\/(read|write)(\?|$)/

/**
 * How many JSON nodes describeBody will walk before summarising the rest.
 * The trace runs on every response — including 10k-sample history payloads
 * on a poll tick — so describing must be cheaper than just logging the byte
 * count: past the budget, arrays and objects collapse to a shape summary
 * instead of a full redact+stringify clone.
 */
const describeNodeBudget = 200

function summarize(value: unknown, budget: { nodes: number }, seen = new WeakSet<object>()): unknown {
  if (budget.nodes-- <= 0) return '…'
  if (Array.isArray(value)) {
    if (seen.has(value)) return '[circular]'
    seen.add(value)
    if (value.length > 50) return `[${value.length} items]`
    return value.map((item) => summarize(item, budget, seen))
  }
  if (value !== null && typeof value === 'object') {
    if (seen.has(value)) return '[circular]'
    seen.add(value)
    const entries = Object.entries(value)
    if (entries.length > 50) return `{${entries.length} fields}`
    return Object.fromEntries(
      entries.map(([key, item]) => [
        key,
        secretKey.test(key) ? '[redacted]' : summarize(item, budget, seen),
      ])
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
    // Long strings are sliced without parsing: re-stringifying a parsed
    // copy only to truncate it was the expensive path.
    if (body.length > logLimit) return `${body.slice(0, logLimit)}…`
    try {
      value = JSON.parse(body)
    } catch {
      // Plain text: log it as-is.
    }
  }
  let text: string
  try {
    text = JSON.stringify(summarize(value, { nodes: describeNodeBudget }))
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
