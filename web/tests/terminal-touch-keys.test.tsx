import { afterAll, afterEach, expect, test } from 'bun:test'
import { GlobalRegistrator } from '@happy-dom/global-registrator'
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { TouchKeys } from '@/features/terminal/components/TouchKeys'

GlobalRegistrator.register()
;(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true

let root: Root | null = null
let host: HTMLElement | null = null
let sent: string[] = []

async function render() {
  host = document.createElement('div')
  document.body.appendChild(host)
  root = createRoot(host)
  await act(async () => {
    root?.render(<TouchKeys ctrlArmed={false} onToggleCtrl={() => sent.push('ctrl')} onSend={(seq) => sent.push(seq)} />)
  })
}

async function cleanup() {
  if (root) {
    await act(async () => root?.unmount())
    root = null
  }
  host?.remove()
  host = null
  sent = []
}

afterEach(cleanup)
afterAll(() => GlobalRegistrator.unregister())

test('primary pointer activation sends once even if a compatibility click follows', async () => {
  await render()
  const escape = host?.querySelector<HTMLButtonElement>('button[aria-label="Escape"]')
  expect(escape).not.toBeNull()

  await act(async () => {
    escape?.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, button: 0, isPrimary: true }))
    escape?.dispatchEvent(new MouseEvent('click', { bubbles: true, detail: 1 }))
  })

  expect(sent).toEqual(['\x1b'])
})

test('secondary and non-primary pointer events do not send terminal input', async () => {
  await render()
  const interrupt = host?.querySelector<HTMLButtonElement>('button[aria-label="Interrupt (Ctrl+C)"]')
  expect(interrupt).not.toBeNull()

  await act(async () => {
    interrupt?.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, button: 2, isPrimary: true }))
    interrupt?.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, button: 0, isPrimary: false }))
  })

  expect(sent).toEqual([])
})

test('keyboard and assistive-technology click activation works', async () => {
  await render()
  const ctrl = host?.querySelector<HTMLButtonElement>('button[aria-label^="Ctrl:"]')
  const tab = host?.querySelector<HTMLButtonElement>('button[aria-label="Tab"]')
  expect(ctrl).not.toBeNull()
  expect(tab).not.toBeNull()

  await act(async () => {
    ctrl?.dispatchEvent(new MouseEvent('click', { bubbles: true, detail: 0 }))
    tab?.dispatchEvent(new MouseEvent('click', { bubbles: true, detail: 0 }))
  })

  expect(sent).toEqual(['ctrl', '\t'])
})
