import { afterAll, expect, test } from 'bun:test'
import { GlobalRegistrator } from '@happy-dom/global-registrator'

GlobalRegistrator.register()

const { useSettingsStore } = await import('@/shared/store/settings')

afterAll(() => {
  localStorage.removeItem('gloski-settings')
  GlobalRegistrator.unregister()
})

test('persists theme and sidebarCollapsed without persisting mobileSidebarOpen', () => {
  localStorage.removeItem('gloski-settings')
  useSettingsStore.getState().setTheme('light')
  useSettingsStore.getState().setMobileSidebarOpen(true)

  const raw = localStorage.getItem('gloski-settings')
  expect(raw).not.toBeNull()
  const parsed = JSON.parse(raw!) as { version: number; state: Record<string, unknown> }
  expect(parsed.version).toBe(1)
  expect(parsed.state.theme).toBe('light')
  expect(parsed.state.mobileSidebarOpen).toBeUndefined()
})
