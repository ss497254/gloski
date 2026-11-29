import { EventEmitter } from '../events'
import type { WebSocketConnectionOptions, WebSocketConnectionState } from '../types'

/**
 * Base event shape that all WebSocket connections must include
 */
export interface WebSocketConnectionEvents {
  open: []
  close: [event: CloseEvent]
  error: [error: Event | Error]
  reconnecting: [attempt: number]
  reconnected: []
}

const DEFAULT_MAX_RECONNECT_ATTEMPTS = 5
const DEFAULT_RECONNECT_DELAY = 1000
const DEFAULT_MAX_RECONNECT_DELAY = 30000

/**
 * Abstract base class for WebSocket connections with auto-reconnect.
 * Subclasses implement `handleMessage()` for protocol-specific parsing.
 */
export abstract class WebSocketConnection<
  Events extends WebSocketConnectionEvents & Record<keyof Events, unknown[]>,
> extends EventEmitter<Events> {
  protected ws: WebSocket | null = null
  private _state: WebSocketConnectionState = 'connecting'
  private reconnectAttempts = 0
  private reconnectTimer?: ReturnType<typeof setTimeout>
  private manualClose = false
  private isReconnectAttempt = false
  private _endedByServer = false
  protected readonly url: string

  protected readonly wsOptions: {
    autoReconnect: boolean
    maxReconnectAttempts: number
    reconnectDelay: number
    maxReconnectDelay: number
  }

  constructor(url: string, options: WebSocketConnectionOptions = {}) {
    super()
    this.url = url
    this.wsOptions = {
      autoReconnect: options.autoReconnect ?? true,
      maxReconnectAttempts: options.maxReconnectAttempts ?? DEFAULT_MAX_RECONNECT_ATTEMPTS,
      reconnectDelay: options.reconnectDelay ?? DEFAULT_RECONNECT_DELAY,
      maxReconnectDelay: options.maxReconnectDelay ?? DEFAULT_MAX_RECONNECT_DELAY,
    }
    this.setupWebSocket()
  }

  /** Current connection state */
  get state(): WebSocketConnectionState {
    return this._state
  }

  /** Check if the connection is open */
  get isOpen(): boolean {
    return this._state === 'open'
  }

  /** Check if the connection is connecting or reconnecting */
  get isConnecting(): boolean {
    return this._state === 'connecting' || this._state === 'reconnecting'
  }

  /** True when the server closed the session on purpose (e.g. a shell exited). */
  get endedByServer(): boolean {
    return this._endedByServer
  }

  /** Close the connection (disables auto-reconnect) */
  close(): void {
    this.manualClose = true
    this.clearReconnectTimer()
    if (this.ws) {
      const ws = this.ws
      // Drop the socket first so any close event from it cannot change the
      // state of a socket created by a later reconnect().
      this.ws = null
      ws.onopen = null
      ws.onclose = null
      ws.onerror = null
      ws.onmessage = null
      ws.close()
    }
    this._state = 'closed'
  }

  /** Manually trigger a reconnect */
  reconnect(): void {
    if (this._state === 'closed' || this._state === 'closing') {
      this.manualClose = false
      this._endedByServer = false
      this.reconnectAttempts = 0
      this.isReconnectAttempt = true
      this.setupWebSocket()
    }
  }

  /** Called to configure the WebSocket before connection (e.g., binaryType) */
  // eslint-disable-next-line @typescript-eslint/no-unused-vars
  protected configureWebSocket(_ws: WebSocket): void {
    // Override in subclass if needed
  }

  /** Called when a WebSocket message is received */
  protected abstract handleMessage(event: MessageEvent): void

  /** Called after connection opens successfully */
  protected onOpen(): void {
    // Override in subclass if needed
  }

  /** Emit a base event with proper typing */
  private emitBase<K extends keyof WebSocketConnectionEvents>(event: K, ...args: WebSocketConnectionEvents[K]): void {
    // Safe: subclass Events always extends WebSocketConnectionEvents
    this.emit(event as keyof Events, ...(args as unknown as Events[keyof Events]))
  }

  private setupWebSocket(): void {
    this._state = this.isReconnectAttempt ? 'reconnecting' : 'connecting'

    try {
      const ws = new WebSocket(this.url)
      this.ws = ws
      this.configureWebSocket(ws)
      // A socket we have already replaced (or closed) must not emit events.
      const isCurrent = () => this.ws === ws

      ws.onopen = () => {
        if (!isCurrent()) return
        this._state = 'open'
        this.reconnectAttempts = 0

        if (this.isReconnectAttempt) {
          this.emitBase('reconnected')
          this.isReconnectAttempt = false
        } else {
          this.emitBase('open')
        }

        this.onOpen()
      }

      ws.onclose = (event) => {
        if (!isCurrent()) return

        // A clean 1000 is the server ending the session (for a terminal, the
        // shell exited). Reconnecting would open a brand-new session under the
        // same id, so leave it closed. Set the flag before listeners run: a
        // terminal handler removes its tab on a server-ended session.
        if (event.code === 1000 && !this.manualClose) {
          this._endedByServer = true
          this.manualClose = true
          this._state = 'closed'
          this.emitBase('close', event)
          return
        }
        if (this.wsOptions.autoReconnect && !this.manualClose) {
          this.scheduleReconnect()
        } else {
          this._state = 'closed'
        }
        this.emitBase('close', event)
      }

      ws.onerror = (error) => {
        if (!isCurrent()) return
        this.emitBase('error', error)
      }

      ws.onmessage = (event) => {
        if (!isCurrent()) return
        this.handleMessage(event)
      }
    } catch (error) {
      this._state = 'closed'
      this.emitBase('error', error as Event)
    }
  }

  private scheduleReconnect(): void {
    if (this.manualClose || this._endedByServer) return
    if (this.reconnectAttempts >= this.wsOptions.maxReconnectAttempts) {
      this._state = 'closed'
      return
    }

    this._state = 'reconnecting'
    this.reconnectAttempts++

    const delay = Math.min(
      this.wsOptions.reconnectDelay * Math.pow(2, this.reconnectAttempts - 1),
      this.wsOptions.maxReconnectDelay
    )

    this.emitBase('reconnecting', this.reconnectAttempts)

    this.reconnectTimer = setTimeout(() => {
      this.isReconnectAttempt = true
      this.setupWebSocket()
    }, delay)
  }

  private clearReconnectTimer(): void {
    if (this.reconnectTimer) {
      clearTimeout(this.reconnectTimer)
      this.reconnectTimer = undefined
    }
  }
}
