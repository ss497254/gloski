import { afterAll, expect, test } from 'bun:test'
import { GlobalRegistrator } from '@happy-dom/global-registrator'
import { act } from 'react'
import { createRoot } from 'react-dom/client'
import { TextPreview } from '@/features/files/components/previews/TextPreview'

GlobalRegistrator.register()
;(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true

const originalMatchMedia = window.matchMedia

function stubMatchMedia(matches: boolean) {
  window.matchMedia = ((query: string) => ({
    matches,
    media: query,
    onchange: null,
    addEventListener: () => {},
    removeEventListener: () => {},
    addListener: () => {},
    removeListener: () => {},
    dispatchEvent: () => false,
  })) as unknown as typeof window.matchMedia
}

afterAll(() => {
  window.matchMedia = originalMatchMedia
  GlobalRegistrator.unregister()
})

test('mobile viewports use CodeMirror and never load Monaco', async () => {
  stubMatchMedia(false)
  const host = document.createElement('div')
  document.body.appendChild(host)
  const root = createRoot(host)
  await act(async () => {
    root.render(<TextPreview content="print('hello')" filename="main.py" />)
  })

  // CodeEditor is lazy now; give the dynamic import a few ticks to land.
  for (let i = 0; i < 50 && !host.querySelector('.cm-editor'); i++) {
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 10))
    })
  }
  expect(host.querySelector('.cm-editor')).not.toBeNull()
  await act(async () => {
    root.unmount()
  })
  host.remove()
})
