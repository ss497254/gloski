import { afterAll, afterEach, expect, test } from 'bun:test'
import { GlobalRegistrator } from '@happy-dom/global-registrator'
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import type { Script } from '@/shared/tower'

GlobalRegistrator.register()
;(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true

const { RunScriptDialog } = await import('@/shared/components/RunScriptDialog')

let root: Root | null = null
let host: HTMLElement | null = null

afterEach(async () => {
  if (root) await act(async () => root?.unmount())
  root = null
  host?.remove()
  host = null
})

afterAll(() => GlobalRegistrator.unregister())

const script = {
  id: 's1',
  name: 'update',
  command: 'echo $GLOSKI_PARAM_target',
  params: [{ name: 'target', label: 'Target', required: false }],
} as unknown as Script

test('keeps the dialog open when the run is refused', async () => {
  const closes: boolean[] = []
  let confirmed = 0
  host = document.createElement('div')
  document.body.appendChild(host)
  root = createRoot(host)
  await act(async () => {
    root?.render(
      <RunScriptDialog
        open
        onOpenChange={(open) => closes.push(open)}
        script={script}
        deviceIds={['dev-1']}
        targetLabel="this device"
        onConfirm={async () => {
          confirmed++
          return false
        }}
      />
    )
  })

  // Radix renders the dialog in a portal, not inside the mount host.
  const form = document.body.querySelector('form')
  expect(form).not.toBeNull()
  await act(async () => {
    form!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
  })

  expect(confirmed).toBe(1)
  expect(closes).toEqual([])
})

test('closes the dialog when the run starts', async () => {
  const closes: boolean[] = []
  host = document.createElement('div')
  document.body.appendChild(host)
  root = createRoot(host)
  await act(async () => {
    root?.render(
      <RunScriptDialog
        open
        onOpenChange={(open) => closes.push(open)}
        script={script}
        deviceIds={['dev-1']}
        targetLabel="this device"
        onConfirm={async () => true}
      />
    )
  })

  // Radix renders the dialog in a portal, not inside the mount host.
  const form = document.body.querySelector('form')
  await act(async () => {
    form!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
  })

  expect(closes).toEqual([false])
})
