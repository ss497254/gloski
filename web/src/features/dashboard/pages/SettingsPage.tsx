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
