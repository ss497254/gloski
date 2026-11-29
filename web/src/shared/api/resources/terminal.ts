import { safe } from '../errors'
import type { HttpClient } from '../http'
import type { Result, TerminalEvents, TerminalInfo, TerminalOptions } from '../types'
import { WebSocketConnection } from './base-ws'

/**
 * Terminal WebSocket connection with auto-reconnect
 */
export class TerminalConnection extends WebSocketConnection<TerminalEvents> {
  private lastSize: { cols: number; rows: number } | null = null
  private decoder = new TextDecoder()
  // Keys typed while a reconnect is in flight must reach the new shell.
  private pendingInput = ''

  constructor(url: string, options: TerminalOptions = {}) {
    super(url, {
      autoReconnect: options.autoReconnect,
      maxReconnectAttempts: options.maxReconnectAttempts,
      reconnectDelay: options.reconnectDelay,
    })
  }

  /** Send data to the terminal (user input) */
  write(data: string): void {
    if (this.ws?.readyState === WebSocket.OPEN) {
      this.ws.send(data)
      return
    }
    // Buffer keystrokes until the socket opens instead of dropping them.
    this.pendingInput = (this.pendingInput + data).slice(-32768)
  }

  /** Send a resize event to the terminal */
  resize(cols: number, rows: number): void {
    this.lastSize = { cols, rows }

    if (this.ws?.readyState === WebSocket.OPEN) {
      // Binary protocol: [0x01, cols_high, cols_low, rows_high, rows_low]
      const data = new Uint8Array(5)
      data[0] = 0x01
      data[1] = (cols >> 8) & 0xff
      data[2] = cols & 0xff
      data[3] = (rows >> 8) & 0xff
      data[4] = rows & 0xff
      this.ws.send(data)
    }
  }

  protected configureWebSocket(ws: WebSocket): void {
    ws.binaryType = 'arraybuffer'
  }

  protected onOpen(): void {
    if (this.pendingInput) {
      this.ws?.send(this.pendingInput)
      this.pendingInput = ''
    }
    // A new stream starts a new UTF-8 sequence; do not carry a partial
    // character over from the previous socket.
    this.decoder = new TextDecoder()
    if (this.lastSize) {
      this.resize(this.lastSize.cols, this.lastSize.rows)
    }
  }

  protected handleMessage(event: MessageEvent): void {
    let data: string
    if (event.data instanceof ArrayBuffer) {
      // Keep a trailing partial UTF-8 sequence for the next frame.
      data = this.decoder.decode(event.data, { stream: true })
    } else {
      data = event.data as string
    }
    this.emit('data', data)
  }
}

/** Terminal resource */
export class TerminalResource {
  private http: HttpClient

  constructor(http: HttpClient) {
    this.http = http
  }

  /** Get the WebSocket URL for a session; a session id attaches to a live PTY. */
  getWebSocketUrl(cwd?: string, sessionId?: string, title?: string): string {
    const params: Record<string, string> = {}
    if (cwd) {
      params.cwd = cwd
    }
    if (sessionId) {
      params.session = sessionId
    }
    if (title) {
      params.title = title
    }
    return this.http.buildWebSocketUrl('/terminal', params)
  }

  /** List PTY sessions alive on the device (shared by all browsers). */
  async list(): Promise<Result<TerminalInfo[]>> {
    return safe(
      this.http.request<{ terminals: TerminalInfo[] }>('/terminals').then((response) => response.terminals ?? [])
    )
  }

  /** Close a PTY session for every browser. */
  async close(sessionId: string): Promise<Result<null>> {
    return safe(
      this.http.request<null>(`/terminals/${encodeURIComponent(sessionId)}/close`, { method: 'POST' }).then(() => null)
    )
  }

  /** End a temporary session while the page unloads, when fetch may be cancelled. */
  closeBeacon(sessionId: string): boolean {
    if (typeof navigator === 'undefined' || typeof navigator.sendBeacon !== 'function') return false
    return navigator.sendBeacon(this.http.getFullUrl(`/terminals/${encodeURIComponent(sessionId)}/close`), '')
  }

  /** Create a managed terminal connection with auto-reconnect */
  connect(options: TerminalOptions = {}): TerminalConnection {
    const url = this.getWebSocketUrl(options.cwd, options.sessionId, options.title)
    return new TerminalConnection(url, options)
  }
}
