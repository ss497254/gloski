/** An API failure: HTTP status (0 for network errors), the master's error code, and any detail payload. */
export class GloskiError extends Error {
  /** HTTP status code (0 for network errors) */
  readonly status: number
  /** Error code from device (if provided) */
  readonly code?: string
  /** The `data` field of the error body, when the master sent one (for example the conflicting names of a 409). */
  readonly details?: unknown

  constructor(status: number, message: string, code?: string, details?: unknown) {
    super(message)
    this.name = 'GloskiError'
    this.status = status
    this.code = code
    this.details = details

    // Maintains proper stack trace in V8 environments
    const ErrorWithCapture = Error as typeof Error & {
      captureStackTrace?: (error: Error, constructor?: object) => void
    }
    ErrorWithCapture.captureStackTrace?.(this, GloskiError)
  }

  /** Serialize to a plain object (used by JSON.stringify) */
  toJSON(): { name: string; status: number; message: string; code?: string } {
    return {
      name: this.name,
      status: this.status,
      message: this.message,
      ...(this.code !== undefined && { code: this.code }),
    }
  }
}

/** Await a promise into a Result instead of throwing; device resources return this shape. */
export async function safe<T>(promise: Promise<T>): Promise<import('./types').Result<T>> {
  try {
    return { data: await promise, error: null }
  } catch (error) {
    if (error instanceof GloskiError) return { data: null, error }
    return { data: null, error: new GloskiError(0, getErrorMessage(error)) }
  }
}

/** Take the data out of a Result, rethrowing its error for try/catch call sites. */
export function unwrap<T>(result: import('./types').Result<T>): T {
  if (result.error) throw result.error
  return result.data
}

/** User-facing message for an unknown thrown value, with the reach-the-master hint for fetch failures. */
export function getErrorMessage(error: unknown): string {
  if (error instanceof TypeError) {
    // Network errors (CORS, DNS, connection refused, etc.)
    if (error.message.includes('Failed to fetch')) {
      return 'Cannot reach the Gloski master. Check that it is running and that this address is correct.'
    }
    if (error.message.includes('NetworkError')) {
      return 'Network error: cannot reach the Gloski master. Check that it is running and that this address is correct.'
    }
    return `Network error: ${error.message}`
  }

  if (error instanceof Error) {
    if (error.name === 'AbortError') {
      return 'Request timed out. The master may be unreachable or the request took too long.'
    }
    return error.message
  }

  return 'An unexpected error occurred'
}
