import { afterAll, afterEach, expect, test } from 'bun:test'
import { GlobalRegistrator } from '@happy-dom/global-registrator'
import { act, useEffect } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { usePinnedFolders } from '@/features/files/hooks/usePinnedFolders'

GlobalRegistrator.register()
;(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true

let latest: ReturnType<typeof usePinnedFolders> | null = null

function Harness({ deviceId }: { deviceId: string }) {
  const value = usePinnedFolders(deviceId)
  useEffect(() => {
    latest = value
  }, [value])
  return null
}

let root: Root | null = null
let host: HTMLElement | null = null

async function render(deviceId: string) {
  if (!root) {
    host = document.createElement('div')
    document.body.appendChild(host)
    root = createRoot(host)
  }
  await act(async () => {
    root?.render(<Harness deviceId={deviceId} />)
  })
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
  latest = null
  localStorage.clear()
})

afterAll(() => {
  GlobalRegistrator.unregister()
})

test('pins are kept per device and survive a remount', async () => {
  await render('device-a')
  await act(async () => {
    latest?.pinFolder('~/projects', 'projects')
    latest?.pinFolder('~/projects', 'projects')
  })
  expect(latest?.pinnedFolders.map((item) => item.path)).toEqual(['~/projects'])

  // Another device starts with its own, empty list.
  await render('device-b')
  expect(latest?.pinnedFolders).toEqual([])

  // Coming back to the first device shows its pin again.
  await render('device-a')
  expect(latest?.pinnedFolders.map((item) => item.path)).toEqual(['~/projects'])
})

test('unpinning removes only that folder', async () => {
  await render('device-a')
  await act(async () => {
    latest?.pinFolder('/etc', 'etc')
    latest?.pinFolder('/var/log', 'log')
  })
  const etc = latest?.pinnedFolders.find((item) => item.path === '/etc')
  await act(async () => {
    latest?.unpinFolder(etc?.id ?? '')
  })
  expect(latest?.pinnedFolders.map((item) => item.path)).toEqual(['/var/log'])
})

test('unreadable stored pins are ignored', async () => {
  localStorage.setItem('gloski-pinned-folders:device-a', '{not json')
  await render('device-a')
  expect(latest?.pinnedFolders).toEqual([])
})

test('reports when the browser cannot save a pin', async () => {
  await render('device-a')
  const storageDescriptor = Object.getOwnPropertyDescriptor(globalThis, 'localStorage')
  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true,
    value: {
      getItem: () => null,
      setItem: () => {
        throw new Error('storage unavailable')
      },
    },
  })
  try {
    let saved = true
    await act(async () => {
      saved = latest?.pinFolder('/tmp', 'tmp') ?? false
    })
    expect(saved).toBe(false)
    expect(latest?.pinnedFolders).toEqual([])
  } finally {
    if (storageDescriptor) Object.defineProperty(globalThis, 'localStorage', storageDescriptor)
    else Reflect.deleteProperty(globalThis, 'localStorage')
  }
})
