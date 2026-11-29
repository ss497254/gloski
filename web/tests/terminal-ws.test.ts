import { afterEach, beforeEach, describe, expect, test } from 'bun:test'
import { TerminalConnection } from '@/shared/api/resources/terminal'

const originalWebSocket = globalThis.WebSocket
const sockets: FakeSocket[] = []

class FakeSocket {
  static OPEN = 1
  readyState = 0
  binaryType = ''
  onopen: (() => void) | null = null
  onclose: ((event: CloseEvent) => void) | null = null
  onerror: ((event: Event) => void) | null = null
  onmessage: ((event: MessageEvent) => void) | null = null
  sent: unknown[] = []

  constructor() {
    sockets.push(this)
  }

  send(data: unknown) {
    this.sent.push(data)
  }

  open() {
    this.readyState = 1
    this.onopen?.()
  }

  serverClose(code: number) {
    this.readyState = 3
    this.onclose?.({ code } as CloseEvent)
  }

  frame(data: ArrayBuffer) {
    this.onmessage?.({ data } as MessageEvent)
  }

  close() {
    this.readyState = 3
  }
}

beforeEach(() => {
  sockets.length = 0
  globalThis.WebSocket = FakeSocket as unknown as typeof WebSocket
})

afterEach(() => {
  globalThis.WebSocket = originalWebSocket
})

describe('TerminalConnection websocket lifecycle', () => {
  test('buffers keystrokes until open instead of dropping them', () => {
    const connection = new TerminalConnection('ws://test')
    connection.write('a')
    connection.write('b')
    expect(sockets[0].sent).toEqual([])

    sockets[0].open()
    expect(sockets[0].sent).toEqual(['ab'])
  })

  test('decodes a UTF-8 character split across binary frames', () => {
    const received: string[] = []
    const connection = new TerminalConnection('ws://test')
    connection.on('data', (data) => received.push(data))
    sockets[0].open()

    const bytes = new TextEncoder().encode('é✓').buffer
    sockets[0].frame(bytes.slice(0, 1))
    sockets[0].frame(bytes.slice(1, 3))
    sockets[0].frame(bytes.slice(3))
    expect(received.join('')).toBe('é✓')
  })

  test('a clean 1000 close ends the session without reconnecting', async () => {
    const connection = new TerminalConnection('ws://test', { autoReconnect: true, reconnectDelay: 5 })
    sockets[0].open()
    sockets[0].serverClose(1000)

    expect(connection.endedByServer).toBe(true)
    expect(connection.state).toBe('closed')
    await new Promise((resolve) => setTimeout(resolve, 30))
    expect(sockets.length).toBe(1)
  })

  test('close listeners see the server-ended flag before they run', () => {
    const seen: boolean[] = []
    const connection = new TerminalConnection('ws://test', { autoReconnect: true })
    connection.on('close', () => seen.push(connection.endedByServer))
    sockets[0].open()
    sockets[0].serverClose(1000)

    expect(seen).toEqual([true])
  })

  test('close() detaches handlers so the old socket cannot mark a reconnect disconnected', () => {
    const connection = new TerminalConnection('ws://test', { autoReconnect: false })
    const oldSocket = sockets[0]
    connection.close()
    connection.reconnect()
    sockets[1].open()

    // A stale close event from the discarded socket must be ignored.
    oldSocket.onclose?.({ code: 1006 } as CloseEvent)
    expect(connection.isOpen).toBe(true)
    expect(connection.state).toBe('open')
  })
})
