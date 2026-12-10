import { useEffect } from 'react'
import { PageLayout } from '@/shared/components'
import { useSettingsStore } from '@/shared/store/settings'
import {
  AppearanceCard,
  MaintenanceCard,
  MasterBehaviourCard,
  StartupCard,
  TowerInfoCard,
} from '../components/settings'
import { useSettingsForm } from '../hooks/useSettingsForm'

export function SettingsPage() {
  const theme = useSettingsStore((s) => s.theme)
  const setTheme = useSettingsStore((s) => s.setTheme)
  const form = useSettingsForm()

  // Health actions deep-link to a field (`/settings#setting-<key>`):
  // scroll it into view and focus it when the hash arrives or changes.
  useEffect(() => {
    const jump = () => {
      const id = window.location.hash.slice(1)
      if (!id) return
      const el = document.getElementById(id)
      if (!el) return
      el.scrollIntoView({ behavior: 'smooth', block: 'center' })
      if (el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement || el instanceof HTMLSelectElement) {
        el.focus({ preventScroll: true })
      }
    }
    jump()
    window.addEventListener('hashchange', jump)
    return () => window.removeEventListener('hashchange', jump)
  }, [form.mode])

  return (
    <PageLayout title="Settings" description="Preferences, master behaviour, and runtime info">
      <div className="max-w-3xl space-y-6">
        <AppearanceCard theme={theme} setTheme={setTheme} />

        {form.mode === 'tower' && form.info && (
          <>
            <MasterBehaviourCard form={form} />
            <StartupCard form={form} />
            <MaintenanceCard form={form} />
          </>
        )}

        <TowerInfoCard form={form} />
      </div>
    </PageLayout>
  )
}
