import { afterAll, afterEach, expect, mock, test } from 'bun:test'
import { GlobalRegistrator } from '@happy-dom/global-registrator'
import { act, useState } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { createMemoryRouter, RouterProvider } from 'react-router-dom'

GlobalRegistrator.register()
;(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true

const fleet = [
  { id: 'alpha', name: 'Alpha', status: 'online' },
  { id: 'beta', name: 'Beta', status: 'online' },
]

// The boundary only reads the fleet; rendering the real provider would start
// master requests that are irrelevant here.
mock.module('@/shared/tower', () => ({
  useTower: () => ({ mode: 'tower', devices: fleet, connected: true }),
}))

const { DeviceLayout } = await import('@/layouts/DeviceLayout')
const { useDevice } = await import('@/shared/context/DeviceContext')

/** Page-local state, the same shape terminals and jobs keep across a switch. */
function Probe() {
  const { deviceId } = useDevice()
  const [count, setCount] = useState(0)

  return (
    <div>
      <span data-testid="device">{deviceId}</span>
      <span data-testid="count">{count}</span>
      <button type="button" data-testid="increment" onClick={() => setCount((value) => value + 1)}>
        increment
      </button>
    </div>
  )
}

let root: Root | null = null
let host: HTMLElement | null = null

async function mount(path: string) {
  const router = createMemoryRouter(
    [
      {
        path: '/devices/:deviceId',
        element: <DeviceLayout />,
        children: [{ index: true, element: <Probe /> }],
      },
    ],
    { initialEntries: [path] }
  )

  host = document.createElement('div')
  document.body.appendChild(host)
  root = createRoot(host)
  await act(async () => {
    root?.render(<RouterProvider router={router} />)
  })

  return { host, router }
}

afterEach(async () => {
  if (root) {
    await act(async () => {
      root?.unmount()
    })
  }
  root = null
  host?.remove()
  host = null
})

afterAll(() => {
  GlobalRegistrator.unregister()
})

test('remounts the device subtree when the route switches device', async () => {
  const { host, router } = await mount('/devices/alpha')

  expect(host.querySelector('[data-testid="device"]')?.textContent).toBe('alpha')
  expect(host.querySelector('[data-testid="count"]')?.textContent).toBe('0')

  const button = host.querySelector('[data-testid="increment"]') as HTMLButtonElement | null
  if (!button) throw new Error('probe button missing')
  await act(async () => {
    button.click()
  })
  expect(host.querySelector('[data-testid="count"]')?.textContent).toBe('1')

  await act(async () => {
    await router.navigate('/devices/beta')
  })

  expect(host.querySelector('[data-testid="device"]')?.textContent).toBe('beta')
  expect(host.querySelector('[data-testid="count"]')?.textContent).toBe('0')
})

test('shows a plain not-found message for an unknown device in a known fleet', async () => {
  const { host } = await mount('/devices/missing')

  expect(host.textContent).toContain('Device not found.')
})
