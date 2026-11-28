import { afterAll, afterEach, expect, mock, test } from 'bun:test'
import { GlobalRegistrator } from '@happy-dom/global-registrator'
import { act, useEffect } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import type { PinnedFolder, Result, PinnedFoldersResponse } from '@/shared/api'
import { pinnedFolderId } from '@/shared/api'
import type { DeviceClient } from '@/shared/lib/device'
import { usePinnedFolders } from '@/features/files/hooks/usePinnedFolders'

GlobalRegistrator.register()
;(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true

let latest: ReturnType<typeof usePinnedFolders> | null = null

function Harness({ device }: { device: DeviceClient }) {
  const value = usePinnedFolders(device)
  useEffect(() => {
    latest = value
  }, [value])
  return null
}

function folder(id: string, path: string): PinnedFolder {
  return {
    id: pinnedFolderId(id),
    path,
    name: path.split('/').pop() || path,
    created_at: '2026-11-28T10:00:00Z',
  }
}

let root: Root | null = null
let host: HTMLElement | null = null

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
})

afterAll(() => {
  GlobalRegistrator.unregister()
})

test('a slow pin response from the previous device cannot overwrite the current device', async () => {
  let resolveOld: (value: Result<PinnedFoldersResponse>) => void = () => {}
  const oldResponse = new Promise<Result<PinnedFoldersResponse>>((resolve) => {
    resolveOld = resolve
  })

  const oldDevice = {
    getClient: () => ({ files: { pinned: { list: () => oldResponse } } }),
  } as unknown as DeviceClient
  const newDevice = {
    getClient: () => ({
      files: {
        pinned: {
          list: mock(() =>
            Promise.resolve({
              data: { folders: [folder('new', '/new')], home_dir: '/home/new' },
              error: null,
            })
          ),
        },
      },
    }),
  } as unknown as DeviceClient

  host = document.createElement('div')
  document.body.appendChild(host)
  root = createRoot(host)
  await act(async () => {
    root?.render(<Harness device={oldDevice} />)
  })

  // Switch devices while the old request is still in flight.
  await act(async () => {
    root?.render(<Harness device={newDevice} />)
    await Promise.resolve()
  })
  expect(latest?.pinnedFolders.map((item) => item.id)).toEqual([pinnedFolderId('new')])
  expect(latest?.homeDir).toBe('/home/new')

  // The old device answers late; its folders must be ignored.
  await act(async () => {
    resolveOld({ data: { folders: [folder('old', '/old')], home_dir: '/home/old' }, error: null })
    await Promise.resolve()
  })
  expect(latest?.pinnedFolders.map((item) => item.id)).toEqual([pinnedFolderId('new')])
  expect(latest?.homeDir).toBe('/home/new')
})
