import { afterAll, afterEach, expect, mock, test } from 'bun:test'
import { GlobalRegistrator } from '@happy-dom/global-registrator'
import { act, useEffect } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import type { DeviceClient } from '@/shared/lib/device-client'
import type { FileEntry } from '@/shared/api'
import { GloskiError } from '@/shared/api'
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

test('a failed file read surfaces its reason and can never be saved over the original', async () => {
  const read = mock(() => Promise.resolve({ data: null, error: new GloskiError(500, 'agent refused the read') }))
  const write = mock(() => Promise.resolve({ data: null, error: null }))
  const device = {
    getClient: () => ({ files: { read, write } }),
  } as unknown as DeviceClient
  const entry: FileEntry = {
    name: 'notes.txt',
    path: '/home/me/notes.txt',
    type: 'file',
    size: 10,
    modified: '2026-11-28T10:00:00Z',
    permissions: '-rw-r--r--',
  }

  host = document.createElement('div')
  document.body.appendChild(host)
  root = createRoot(host)
  await act(async () => {
    root?.render(<Harness device={device} />)
  })

  let loaded = true
  await act(async () => {
    loaded = (await latest?.handleEntrySelect(entry)) ?? true
  })

  expect(loaded).toBe(false)
  expect(latest?.fileContent).toBeNull()
  expect(latest?.fileError).toBe('agent refused the read')
  expect(latest?.isEditing).toBe(false)

  // Even if called directly, save must not run without loaded content.
  await act(async () => {
    await latest?.startEdit()
    await latest?.handleSave()
  })
  expect(write).not.toHaveBeenCalled()
  expect(latest?.isEditing).toBe(false)
})

test('changing devices clears the preview and ignores an old device read that finishes late', async () => {
  // Keep a selected-file read pending while the hook receives another device.
  let resolveReadResult: ((result: { data: { content: string; path: string }; error: null }) => void) | null = null
  const oldRead = new Promise<{ data: { content: string; path: string }; error: null }>((resolve) => {
    resolveReadResult = resolve
  })
  const oldWrite = mock(() => Promise.resolve({ data: null, error: null }))
  const newWrite = mock(() => Promise.resolve({ data: null, error: null }))
  const oldDevice = {
    id: 'old-device',
    getClient: () => ({ files: { read: () => oldRead, write: oldWrite } }),
  } as unknown as DeviceClient
  const newDevice = {
    id: 'new-device',
    getClient: () => ({
      files: {
        read: async () => ({ data: { content: 'new content', path: '/home/me/notes.txt' }, error: null }),
        write: newWrite,
      },
    }),
  } as unknown as DeviceClient
  const entry: FileEntry = {
    name: 'notes.txt',
    path: '/home/me/notes.txt',
    type: 'file',
    size: 10,
    modified: '2026-11-28T10:00:00Z',
    permissions: '-rw-r--r--',
  }

  host = document.createElement('div')
  document.body.appendChild(host)
  root = createRoot(host)
  await act(async () => {
    root?.render(<Harness device={oldDevice} />)
  })

  let pendingRead: Promise<boolean> | undefined
  await act(async () => {
    pendingRead = latest?.handleEntrySelect(entry)
    await Promise.resolve()
  })

  await act(async () => {
    root?.render(<Harness device={newDevice} />)
  })
  expect(latest?.selectedFile).toBeNull()
  expect(latest?.fileContent).toBeNull()
  expect(latest?.editedContent).toBe('')

  resolveReadResult?.({ data: { content: 'old content', path: entry.path }, error: null })
  await act(async () => {
    await pendingRead
    await Promise.resolve()
  })

  expect(latest?.selectedFile).toBeNull()
  expect(latest?.fileContent).toBeNull()
  expect(latest?.fileError).toBeNull()
  await act(async () => {
    await latest?.handleSave()
  })
  expect(oldWrite).not.toHaveBeenCalled()
  expect(newWrite).not.toHaveBeenCalled()
})
