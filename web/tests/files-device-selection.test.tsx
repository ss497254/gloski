import { afterAll, afterEach, expect, mock, test } from 'bun:test'
import { GlobalRegistrator } from '@happy-dom/global-registrator'
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { MemoryRouter } from 'react-router-dom'

GlobalRegistrator.register()
;(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true

const files = {
  list: async () => ({ data: { path: '/', entries: [] }, error: null }),
  pinned: {
    list: async () => ({ data: { folders: [], home_dir: '/' }, error: null }),
  },
}

const device = { getClient: () => ({ files }) }

// DeviceProvider is what normally supplies this; the files provider only
// needs a client with an empty directory for this boundary test. The device
// object stays stable so the pinned-folders effect does not rerun each render.
mock.module('@/shared/context', () => ({
  useDevice: () => ({ deviceId: 'alpha', device }),
}))

const { FilesProvider } = await import('@/features/files/context')
const { useFilesStore } = await import('@/features/files/stores/files')

let root: Root | null = null
let host: HTMLElement | null = null

function tree(deviceId: string) {
  return (
    <MemoryRouter initialEntries={['/devices/alpha/files?path=%7E']}>
      <FilesProvider key={deviceId}>
        <div>files</div>
      </FilesProvider>
    </MemoryRouter>
  )
}

async function render(deviceId: string) {
  if (!root) {
    host = document.createElement('div')
    document.body.appendChild(host)
    root = createRoot(host)
  }
  await act(async () => {
    root?.render(tree(deviceId))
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
  useFilesStore.getState().clearSelection()
})

afterAll(() => {
  GlobalRegistrator.unregister()
})

test('does not carry a file selection across a remount for another device', async () => {
  await render('alpha')
  await act(async () => {
    useFilesStore.getState().selectAll(['/secret', '/other'])
  })
  expect(useFilesStore.getState().selectedPaths.size).toBe(2)

  // DeviceLayout keys this provider by device, so a device switch remounts it.
  await render('beta')
  expect(useFilesStore.getState().selectedPaths.size).toBe(0)
})
