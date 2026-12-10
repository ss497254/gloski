import { afterAll, afterEach, expect, test } from 'bun:test'
import { GlobalRegistrator } from '@happy-dom/global-registrator'
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import type { DeviceClient } from '@/shared/lib/device-client'

GlobalRegistrator.register()
;(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true

const files = {
  list: async () => ({ data: { path: '~', entries: [] }, error: null }),
}

function fakeDevice(id: string): DeviceClient {
  return { id, getClient: () => ({ files }) } as unknown as DeviceClient
}

const { FilesPaneProvider } = await import('@/features/files/context/FilesContext')
const { useFilesActions, useFilesUi } = await import('@/features/files/context/contexts')

/** Probe inside a pane: shows its selection size and can check two items. */
function Probe({ label }: { label: string }) {
  const { selectedPaths } = useFilesUi()
  const { toggleSelection } = useFilesActions()
  return (
    <div>
      <span data-label={label}>{selectedPaths.size}</span>
      <button
        aria-label={`select in ${label}`}
        onClick={() => {
          toggleSelection('/secret')
          toggleSelection('/other')
        }}
      >
        select
      </button>
    </div>
  )
}

function paneTree(paneId: 'main' | 'split', deviceId: string, label: string) {
  return (
    <FilesPaneProvider
      paneId={paneId}
      device={fakeDevice(deviceId)}
      path="~"
      setPath={() => {}}
      pinnedFolders={[]}
      pinFolder={() => true}
      unpinFolder={() => true}
    >
      <Probe label={label} />
    </FilesPaneProvider>
  )
}

let root: Root | null = null
let host: HTMLElement | null = null

async function render(node: React.ReactNode) {
  if (!root) {
    host = document.createElement('div')
    document.body.appendChild(host)
    root = createRoot(host)
  }
  await act(async () => {
    root?.render(node)
  })
}

function selectionSize(label: string): number {
  return Number(host?.querySelector(`[data-label="${label}"]`)?.textContent ?? '-1')
}

async function clickSelect(label: string) {
  const button = host?.querySelector<HTMLButtonElement>(`button[aria-label="select in ${label}"]`)
  expect(button).not.toBeNull()
  await act(async () => button?.click())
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

test('does not carry a file selection across a remount for another device', async () => {
  await render(<div key="alpha">{paneTree('main', 'alpha', 'alpha')}</div>)
  await clickSelect('alpha')
  expect(selectionSize('alpha')).toBe(2)

  // DeviceLayout keys the subtree by device, so a device switch remounts it.
  await render(<div key="beta">{paneTree('main', 'beta', 'beta')}</div>)
  expect(selectionSize('beta')).toBe(0)
})

test('each pane keeps its own selection', async () => {
  await render(
    <div>
      {paneTree('main', 'alpha', 'main')}
      {paneTree('split', 'beta', 'split')}
    </div>
  )
  await clickSelect('main')
  expect(selectionSize('main')).toBe(2)
  expect(selectionSize('split')).toBe(0)

  await clickSelect('split')
  expect(selectionSize('split')).toBe(2)
})
