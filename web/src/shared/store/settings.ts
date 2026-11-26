import { create } from 'zustand'
import { createJSONStorage, persist } from 'zustand/middleware'

type Theme = 'light' | 'dark' | 'system'

interface SettingsState {
  theme: Theme
  setTheme: (theme: Theme) => void
  toggleTheme: () => void
  sidebarCollapsed: boolean
  toggleSidebar: () => void
  mobileSidebarOpen: boolean
  setMobileSidebarOpen: (open: boolean) => void
  toggleMobileSidebar: () => void
}

function isValidTheme(value: unknown): value is Theme {
  return value === 'light' || value === 'dark' || value === 'system'
}

export const useSettingsStore = create<SettingsState>()(
  persist(
    (set, get) => ({
      theme: 'dark',
      setTheme: (theme) => {
        set({ theme })
        applyTheme(theme)
      },
      toggleTheme: () => {
        const next = isDarkTheme(get().theme) ? 'light' : 'dark'
        set({ theme: next })
        applyTheme(next)
      },
      sidebarCollapsed: false,
      toggleSidebar: () => set((state) => ({ sidebarCollapsed: !state.sidebarCollapsed })),
      mobileSidebarOpen: false,
      setMobileSidebarOpen: (open) => set({ mobileSidebarOpen: open }),
      toggleMobileSidebar: () => set((state) => ({ mobileSidebarOpen: !state.mobileSidebarOpen })),
    }),
    {
      name: 'gloski-settings',
      version: 1,
      storage: createJSONStorage(() => ({
        getItem: (name) => (typeof localStorage !== 'undefined' ? localStorage.getItem(name) : null),
        setItem: (name, value) => {
          if (typeof localStorage !== 'undefined') localStorage.setItem(name, value)
        },
        removeItem: (name) => {
          if (typeof localStorage !== 'undefined') localStorage.removeItem(name)
        },
      })),
      partialize: (state) => ({
        theme: state.theme,
        sidebarCollapsed: state.sidebarCollapsed,
      }),
      migrate: (persisted) => {
        const record = persisted && typeof persisted === 'object' ? (persisted as Record<string, unknown>) : {}
        return {
          theme: isValidTheme(record.theme) ? record.theme : 'dark',
          sidebarCollapsed: Boolean(record.sidebarCollapsed),
        }
      },
      onRehydrateStorage: () => (state) => {
        applyTheme(state?.theme ?? 'dark')
      },
    }
  )
)

export function isDarkTheme(theme: Theme): boolean {
  if (theme === 'system') {
    return window.matchMedia('(prefers-color-scheme: dark)').matches
  }
  return theme === 'dark'
}

function applyTheme(theme: Theme) {
  if (typeof document === 'undefined') return
  document.documentElement.classList.toggle('dark', isDarkTheme(theme))
}

if (typeof window !== 'undefined') {
  applyTheme(useSettingsStore.getState().theme)

  const media = window.matchMedia('(prefers-color-scheme: dark)')
  media.addEventListener('change', () => {
    const current = useSettingsStore.getState().theme
    if (current === 'system') applyTheme('system')
  })
}
