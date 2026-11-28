import { PageLayout } from '@/shared/components'
import { formatRelativeTime } from '@/shared/lib/utils'
import { useSettingsStore } from '@/shared/store/settings'
import { useTower, type TowerLogLevel } from '@/shared/tower'
import { runTowerMaintenance, updateTowerSettings } from '@/shared/tower/client'
import { Badge } from '@/ui/badge'
import { Button } from '@/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/ui/card'
import { Input } from '@/ui/input'
import { Label } from '@/ui/label'
import { NativeSelect, NativeSelectOption } from '@/ui/native-select'
import { ToggleGroup, ToggleGroupItem } from '@/ui/toggle-group'
import { Database, ExternalLink, Github, Loader2, Monitor, Moon, Save, Server, Sliders, Sun } from 'lucide-react'
import { useEffect, useState } from 'react'
import { Navigate, useSearchParams } from 'react-router-dom'
import { toast } from 'sonner'

declare const __APP_VERSION__: string

const themes = [
  { id: 'light', label: 'Light', icon: Sun },
  { id: 'dark', label: 'Dark', icon: Moon },
  { id: 'system', label: 'System', icon: Monitor },
] as const

export function SettingsPage() {
  const [searchParams] = useSearchParams()
  const theme = useSettingsStore((s) => s.theme)
  const setTheme = useSettingsStore((s) => s.setTheme)
  const { mode, info, connected, refresh } = useTower()

  const [logLevel, setLogLevel] = useState<TowerLogLevel>(info?.log_level ?? 'info')
  const [deviceTimeout, setDeviceTimeout] = useState(String(info?.device_timeout ?? 30))
  const [deployTimeout, setDeployTimeout] = useState(String(info?.deploy_timeout ?? 120))
  const [saving, setSaving] = useState(false)
  const [runningMaint, setRunningMaint] = useState(false)

  useEffect(() => {
    if (!info) return
    if (info.log_level) setLogLevel(info.log_level)
    if (info.device_timeout !== undefined) setDeviceTimeout(String(info.device_timeout))
    if (info.deploy_timeout !== undefined) setDeployTimeout(String(info.deploy_timeout))
  }, [info])

  if (searchParams.get('tab') === 'health') {
    return <Navigate to="/health" replace />
  }

  const handleSaveMaster = async () => {
    const devTimeout = Number.parseInt(deviceTimeout, 10)
    const depTimeout = Number.parseInt(deployTimeout, 10)
    if (!Number.isFinite(devTimeout) || devTimeout < 5 || devTimeout > 86400) {
      toast.error('Device offline timeout must be between 5 and 86400 seconds')
      return
    }
    if (!Number.isFinite(depTimeout) || depTimeout < 10 || depTimeout > 3600) {
      toast.error('SSH deploy timeout must be between 10 and 3600 seconds')
      return
    }
    setSaving(true)
    try {
      await updateTowerSettings({
        log_level: logLevel,
        device_timeout: devTimeout,
        deploy_timeout: depTimeout,
      })
      await refresh()
      toast.success('Master settings updated')
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Failed to update master settings')
    } finally {
      setSaving(false)
    }
  }

  const handleMaintenance = async () => {
    setRunningMaint(true)
    try {
      await runTowerMaintenance()
      await refresh()
      toast.success('Maintenance & backup completed')
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Maintenance failed')
    } finally {
      setRunningMaint(false)
    }
  }

  return (
    <PageLayout title="Settings" description="Preferences, master behaviour, and runtime info">
      <div className="max-w-3xl space-y-6">
        <Card>
          <CardHeader>
            <CardTitle>Appearance</CardTitle>
            <CardDescription>Choose how Gloski looks on this browser</CardDescription>
          </CardHeader>
          <CardContent>
            <ToggleGroup
              type="single"
              variant="outline"
              spacing={3}
              value={theme}
              onValueChange={(value) => {
                if (value) setTheme(value as typeof theme)
              }}
              className="w-full"
            >
              {themes.map((t) => (
                <ToggleGroupItem
                  key={t.id}
                  value={t.id}
                  aria-label={`${t.label} theme`}
                  className="flex h-auto flex-1 flex-col gap-2 rounded-lg px-4 py-4 data-[state=on]:border-primary data-[state=on]:bg-accent data-[state=on]:text-accent-foreground"
                >
                  <t.icon className="h-5 w-5" />
                  <span className="text-sm font-medium">{t.label}</span>
                </ToggleGroupItem>
              ))}
            </ToggleGroup>
          </CardContent>
        </Card>

        {mode === 'tower' && info && (
          <>
            <Card>
              <CardHeader>
                <CardTitle className="flex items-center gap-2">
                  <Sliders className="h-4 w-4 text-muted-foreground" />
                  Master Behaviour
                </CardTitle>
                <CardDescription>
                  Live runtime configuration persisted in the master database across restarts.
                </CardDescription>
              </CardHeader>
              <CardContent className="space-y-4">
                <div className="grid gap-4 sm:grid-cols-3">
                  <div className="space-y-1.5">
                    <Label htmlFor="master-log-level">Log level</Label>
                    <NativeSelect
                      id="master-log-level"
                      value={logLevel}
                      onChange={(e) => setLogLevel(e.target.value as TowerLogLevel)}
                    >
                      <NativeSelectOption value="debug">debug (includes read requests)</NativeSelectOption>
                      <NativeSelectOption value="info">info (default)</NativeSelectOption>
                      <NativeSelectOption value="warn">warn</NativeSelectOption>
                      <NativeSelectOption value="error">error</NativeSelectOption>
                    </NativeSelect>
                  </div>

                  <div className="space-y-1.5">
                    <Label htmlFor="master-device-timeout">Offline timeout (sec)</Label>
                    <Input
                      id="master-device-timeout"
                      type="number"
                      min={5}
                      max={86400}
                      value={deviceTimeout}
                      onChange={(e) => setDeviceTimeout(e.target.value)}
                    />
                  </div>

                  <div className="space-y-1.5">
                    <Label htmlFor="master-deploy-timeout">SSH deploy timeout (sec)</Label>
                    <Input
                      id="master-deploy-timeout"
                      type="number"
                      min={10}
                      max={3600}
                      value={deployTimeout}
                      onChange={(e) => setDeployTimeout(e.target.value)}
                    />
                  </div>
                </div>

                <div className="flex justify-end">
                  <Button size="sm" disabled={saving} onClick={() => void handleSaveMaster()}>
                    {saving ? <Loader2 className="mr-2 h-4 w-4 animate-spin" /> : <Save className="mr-2 h-4 w-4" />}
                    Save master settings
                  </Button>
                </div>
              </CardContent>
            </Card>

            <Card>
              <CardHeader>
                <CardTitle className="flex items-center gap-2">
                  <Database className="h-4 w-4 text-muted-foreground" />
                  Maintenance & Backups
                </CardTitle>
                <CardDescription>
                  Prunes expired jobs, thins old metric samples, and writes a snapshot to the master backups folder.
                </CardDescription>
              </CardHeader>
              <CardContent className="flex flex-wrap items-center justify-between gap-4">
                <div className="text-xs text-muted-foreground">
                  {info.last_maintenance_at ? (
                    <>
                      Last run {formatRelativeTime(info.last_maintenance_at)}
                      {info.last_maintenance_error && (
                        <span className="ml-2 text-destructive">({info.last_maintenance_error})</span>
                      )}
                    </>
                  ) : (
                    'Runs automatically 1 minute after startup and every 24 hours.'
                  )}
                </div>
                <Button variant="outline" size="sm" disabled={runningMaint} onClick={() => void handleMaintenance()}>
                  {runningMaint && <Loader2 className="mr-2 h-4 w-4 animate-spin" />}
                  Run maintenance & backup now
                </Button>
              </CardContent>
            </Card>
          </>
        )}

        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <Server className="h-4 w-4 text-muted-foreground" />
              Control Tower Info
            </CardTitle>
            <CardDescription>Startup flags and embedded agent builds</CardDescription>
          </CardHeader>
          <CardContent className="space-y-3 text-sm">
            <div className="flex items-center justify-between py-1 border-b border-border/60">
              <span className="text-muted-foreground">Web UI version</span>
              <Badge variant="outline">{__APP_VERSION__}</Badge>
            </div>
            {info && (
              <>
                <div className="flex items-center justify-between py-1 border-b border-border/60">
                  <span className="text-muted-foreground">Tower name</span>
                  <span className="font-medium">{info.name || 'gloski'}</span>
                </div>
                <div className="flex items-center justify-between py-1 border-b border-border/60">
                  <span className="text-muted-foreground">Master version</span>
                  <span className="font-mono text-xs">{info.version || __APP_VERSION__}</span>
                </div>
                <div className="flex items-center justify-between py-1 border-b border-border/60">
                  <span className="text-muted-foreground">Event stream</span>
                  <Badge variant={connected ? 'success' : 'secondary'}>
                    {connected ? 'Connected' : 'Reconnecting'}
                  </Badge>
                </div>
                <div className="flex items-center justify-between py-1 border-b border-border/60">
                  <span className="text-muted-foreground">Tailscale discovery</span>
                  <Badge variant={info.tailscale_available ? 'success' : 'secondary'}>
                    {info.tailscale_available ? 'Active' : 'Unavailable'}
                  </Badge>
                </div>
                <div className="flex items-center justify-between py-1 border-b border-border/60">
                  <span className="text-muted-foreground">Heartbeat interval</span>
                  <span className="font-mono text-xs">{info.heartbeat_interval}s</span>
                </div>
                <div className="flex items-center justify-between gap-4 py-1 border-b border-border/60">
                  <span className="text-muted-foreground">Embedded agent builds</span>
                  <div className="flex flex-wrap justify-end gap-1">
                    {info.agent_builds.length > 0 ? (
                      info.agent_builds.map((arch) => (
                        <Badge key={arch} variant="secondary" className="font-mono text-[11px]">
                          {arch}
                        </Badge>
                      ))
                    ) : (
                      <span className="text-xs text-warning">None (run make build)</span>
                    )}
                  </div>
                </div>
              </>
            )}
            <div className="pt-1">
              <a
                href="https://github.com/ss497254/gloski"
                target="_blank"
                rel="noopener noreferrer"
                className="inline-flex items-center gap-2 text-xs text-muted-foreground hover:text-foreground transition-colors"
              >
                <Github className="h-4 w-4" />
                <span>ss497254/gloski</span>
                <ExternalLink className="h-3.5 w-3.5" />
              </a>
            </div>
          </CardContent>
        </Card>
      </div>
    </PageLayout>
  )
}
