import { afterAll, afterEach, expect, mock, test } from 'bun:test'
import { GlobalRegistrator } from '@happy-dom/global-registrator'
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'

GlobalRegistrator.register()
;(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true

const connections: Array<{
  options: { cwd?: string; sessionId?: string }
  on: mock.Mock<(...args: unknown[]) => void>
  write: mock.Mock<(data: string) => void>
  resize: mock.Mock<(cols: number, rows: number) => void>
  close: mock.Mock<() => void>
}> = []
const closeSessions = mock((sessionId: string) => {
  void sessionId
})
const closeBeacons = mock((sessionId: string) => {
  void sessionId
  return true
})

const connect = mock((options: { cwd?: string; sessionId?: string }) => {
  const handlers = new Map<string, Array<(...args: unknown[]) => void>>()
  const connection = {
    options,
    on: mock((event: string, handler: (...args: unknown[]) => void) => {
      handlers.set(event, [...(handlers.get(event) ?? []), handler])
    }),
    write: mock((data: string) => {
      void data
    }),
    resize: mock((cols: number, rows: number) => {
      void cols
      void rows
    }),
    close: mock(() => {}),
    emit(event: string, ...args: unknown[]) {
      for (const handler of handlers.get(event) ?? []) handler(...args)
    },
  }
  connections.push(connection)
  return connection
})

const client = { terminal: { connect, close: closeSessions, closeBeacon: closeBeacons } }

class FakeTerminal {
  cols = 80
  rows = 24
  options: { theme: unknown } = { theme: null }
  modes = { applicationCursorKeysMode: false }
  write = mock((data: string) => {
    void data
  })
  writeln = mock((line: string) => {
    void line
  })
  focus = mock(() => {})
  dispose = mock(() => {})
  loadAddon() {}
  open() {}
  onData() {}
  onResize() {}
}

mock.module('@xterm/xterm', () => ({ Terminal: FakeTerminal }))
mock.module('@xterm/addon-fit', () => ({ FitAddon: class { fit() {} } }))
mock.module('@xterm/addon-web-links', () => ({ WebLinksAddon: class {} }))
mock.module('@xterm/xterm/css/xterm.css', () => ({}))
mock.module('@/shared/context', () => ({
  useDevice: () => ({ deviceId: 'alpha', device: { getClient: () => client } }),
}))
mock.module('@/shared/tower', () => ({
  useTower: () => ({ devices: [{ id: 'alpha', name: 'Alpha', status: 'online' }] }),
}))

const { TerminalDrawer } = await import('@/features/files/components/TerminalDrawer')

let root: Root | null = null
let host: HTMLElement | null = null

async function render(onClose: () => void) {
  host = document.createElement('div')
  document.body.appendChild(host)
  root = createRoot(host)
  await act(async () => {
    root?.render(<TerminalDrawer cwd="/tmp/build" sessionId="temp-1" onClose={onClose} />)
  })
}

async function cleanup() {
  if (root) await act(async () => root?.unmount())
  root = null
  host?.remove()
  host = null
}

afterEach(async () => {
  await cleanup()
  connections.length = 0
  connect.mockClear()
  closeSessions.mockClear()
  closeBeacons.mockClear()
})

afterAll(() => GlobalRegistrator.unregister())

test('attaches a one-off session in the chosen folder', async () => {
  await render(() => {})
  expect(connect).toHaveBeenCalledTimes(1)
  expect(connections[0].options.sessionId).toBe('temp-1')
  expect(connections[0].options.cwd).toBe('/tmp/build')
  expect(host?.querySelector('[aria-label="Terminal drawer"]')).not.toBeNull()
})

test('ends the session when the browser page unloads', async () => {
  await render(() => {})
  await act(async () => window.dispatchEvent(new Event('pagehide')))
  expect(closeBeacons).toHaveBeenCalledWith('temp-1')
})

test('ends the session when the drawer unmounts', async () => {
  await render(() => {})
  await cleanup()
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 0))
  })
  expect(closeSessions).toHaveBeenCalledWith('temp-1')
})

test('the close button asks the parent to dismiss the drawer and ends the session', async () => {
  let closed = 0
  await render(() => {
    closed++
  })
  const button = host?.querySelector<HTMLButtonElement>('button[aria-label="Close terminal"]')
  expect(button).not.toBeNull()
  await act(async () => button?.click())
  expect(closed).toBe(1)

  await cleanup()
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 0))
  })
  expect(closeSessions).toHaveBeenCalledWith('temp-1')
})
