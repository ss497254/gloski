import { afterAll, afterEach, expect, mock, test } from 'bun:test'
import { GlobalRegistrator } from '@happy-dom/global-registrator'
import { act, useEffect } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import type { DeviceClient } from '@/shared/lib/device'
import type { FileEntry } from '@/shared/api'
import { useFilePreview } from '@/features/files/hooks/useFilePreview'

GlobalRegistrator.register()
;(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true

let latest: ReturnType<typeof useFilePreview> | null = null

function Harness({ device }: { device: DeviceClient }) {
  const value = useFilePreview(device, () => {})
  useEffect(() => {
    latest = value
  }, [value])
  return null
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

function entry(name: string): FileEntry {
  return {
    name,
    path: `/home/me/${name}`,
    type: 'file',
    size: 10,
    modified: '2026-11-28T10:00:00Z',
    permissions: '-rw-r--r--',
  }
}

async function render(device: DeviceClient) {
  host = document.createElement('div')
  document.body.appendChild(host)
  root = createRoot(host)
  await act(async () => {
    root?.render(<Harness device={device} />)
  })
}

test('open as text reads an unknown file with the force flag', async () => {
  const read = mock((path: string) =>
    Promise.resolve({ data: { content: `content of ${path}`, path }, error: null })
  )
  const device = {
    id: 'dev-1',
    getClient: () => ({ files: { read, write: mock() } }),
  } as unknown as DeviceClient
  const file = entry('Caddyfile.unknown')

  await render(device)
  await act(async () => {
    latest?.openAsText(file)
    await Promise.resolve()
  })

  expect(read).toHaveBeenCalledWith(file.path, undefined, true)
  expect(latest?.fileContent).toBe(`content of ${file.path}`)
  expect(latest?.forceText).toBe(true)
})

test('each tab keeps its own content when switching', async () => {
  const read = mock((path: string) =>
    Promise.resolve({ data: { content: path.endsWith('a.txt') ? 'alpha' : 'beta', path }, error: null })
  )
  const device = {
    id: 'dev-1',
    getClient: () => ({ files: { read, write: mock() } }),
  } as unknown as DeviceClient
  const a = entry('a.txt')
  const b = entry('b.txt')

  await render(device)
  await act(async () => {
    await latest?.handleEntrySelect(a)
    await latest?.handleEntrySelect(b)
  })
  expect(latest?.fileContent).toBe('beta')
  expect(latest?.tabs.map((tab) => tab.name)).toEqual(['a.txt', 'b.txt'])

  await act(async () => {
    latest?.selectTab(a.path)
  })
  expect(latest?.fileContent).toBe('alpha')
  expect(latest?.selectedFile?.path).toBe(a.path)
})
