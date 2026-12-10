import { afterAll, afterEach, expect, mock, test } from 'bun:test'
import { GlobalRegistrator } from '@happy-dom/global-registrator'
import { act, useEffect } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import type { DeviceClient } from '@/shared/lib/device-client'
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

test('discardTab drops a dirty tab without prompting, while closeTab asks first', async () => {
  const read = mock((path: string) => Promise.resolve({ data: { content: 'alpha', path }, error: null }))
  const device = {
    id: 'dev-1',
    getClient: () => ({ files: { read, write: mock() } }),
  } as unknown as DeviceClient
  const file = entry('dirty.txt')
  const originalConfirm = window.confirm

  try {
    await render(device)
    await act(async () => {
      await latest?.handleEntrySelect(file)
    })
    await act(async () => {
      latest?.startEdit()
    })
    await act(async () => {
      latest?.setEditedContent('changed')
    })
    expect(latest?.hasUnsavedChanges).toBe(true)

    let prompted = false
    window.confirm = () => {
      prompted = true
      return false
    }
    await act(async () => {
      latest?.closeTab(file.path)
    })
    expect(prompted).toBe(true)
    expect(latest?.tabs.length).toBe(1)

    prompted = false
    await act(async () => {
      latest?.discardTab(file.path)
    })
    expect(prompted).toBe(false)
    expect(latest?.tabs).toEqual([])
    expect(latest?.selectedFile).toBeNull()
  } finally {
    window.confirm = originalConfirm
  }
})

test('discardPaths closes a folder and every open child tab', async () => {
  const read = mock((path: string) => Promise.resolve({ data: { content: 'x', path }, error: null }))
  const device = {
    id: 'dev-1',
    getClient: () => ({ files: { read, write: mock() } }),
  } as unknown as DeviceClient
  const child = { ...entry('a.txt'), path: '/home/me/folder/a.txt' }
  const other = entry('other.txt')

  await render(device)
  await act(async () => {
    await latest?.handleEntrySelect(child)
    await latest?.handleEntrySelect(other)
  })
  expect(latest?.tabs).toHaveLength(2)

  await act(async () => {
    latest?.discardPaths(['/home/me/folder'])
  })
  expect(latest?.tabs.map((tab) => tab.path)).toEqual([other.path])
  expect(latest?.selectedFile?.path).toBe(other.path)
})

test('confirmDiscard asks only when an affected open file has unsaved edits', async () => {
  const read = mock((path: string) => Promise.resolve({ data: { content: 'alpha', path }, error: null }))
  const device = {
    id: 'dev-1',
    getClient: () => ({ files: { read, write: mock() } }),
  } as unknown as DeviceClient
  const file = entry('dirty.txt')
  const originalConfirm = window.confirm
  let asked = false

  try {
    await render(device)
    await act(async () => {
      await latest?.handleEntrySelect(file)
    })
    await act(async () => {
      latest?.startEdit()
    })
    await act(async () => {
      latest?.setEditedContent('changed')
    })
    expect(latest?.hasUnsavedChanges).toBe(true)
    window.confirm = () => {
      asked = true
      return false
    }

    expect(latest?.confirmDiscard([file.path])).toBe(false)
    expect(asked).toBe(true)
    asked = false
    expect(latest?.confirmDiscard(['/home/me/elsewhere'])).toBe(true)
    expect(asked).toBe(false)
  } finally {
    window.confirm = originalConfirm
  }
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
