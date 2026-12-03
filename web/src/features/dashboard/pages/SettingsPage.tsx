import { PageLayout } from '@/shared/components'
import { formatRelativeTime } from '@/shared/lib/utils'
import { useSettingsStore } from '@/shared/store/settings'
import {
  useTower,
  type ProbeDefinition,
  type TowerLogLevel,
  type TowerSettingKey,
  type TowerSettingsPatch,
} from '@/shared/tower'
import { runTowerMaintenance, updateTowerSettings } from '@/shared/tower/client'
import { Badge } from '@/ui/badge'
import { Button } from '@/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/ui/card'
import { Input } from '@/ui/input'
import { Label } from '@/ui/label'
import { Switch } from '@/ui/switch'
import { NativeSelect, NativeSelectOption } from '@/ui/native-select'
import { Textarea } from '@/ui/textarea'
import { ToggleGroup, ToggleGroupItem } from '@/ui/toggle-group'
import { Database, ExternalLink, Github, Loader2, Lock, Monitor, Moon, Save, Server, Sliders, Sun } from 'lucide-react'
import { useEffect, useState } from 'react'
import { toast } from 'sonner'

declare const __APP_VERSION__: string

const themes = [
  { id: 'light', label: 'Light', icon: Sun },
  { id: 'dark', label: 'Dark', icon: Moon },
  { id: 'system', label: 'System', icon: Monitor },
] as const

export function SettingsPage() {
  const theme = useSettingsStore((s) => s.theme)
  const setTheme = useSettingsStore((s) => s.setTheme)
  const { mode, info, connected, refresh } = useTower()

  const [logLevel, setLogLevel] = useState<TowerLogLevel>(info?.log_level ?? 'info')
  const [observability, setObservability] = useState<'full' | 'normal' | 'lean'>(info?.observability_level ?? 'full')
  const [deviceTimeout, setDeviceTimeout] = useState(String(info?.device_timeout ?? 30))
  const [deployTimeout, setDeployTimeout] = useState(String(info?.deploy_timeout ?? 120))
  const [agentGrpcURL, setAgentGrpcURL] = useState(info?.agent_grpc_url ?? '')
  const [agentGrace, setAgentGrace] = useState(String((info?.agent_grace ?? 300) / 60))
  const [heartbeat, setHeartbeat] = useState(String(info?.heartbeat_interval ?? 10))
  const [sshKeyFile, setSSHKeyFile] = useState(info?.ssh_key_file ?? '')
  const [origins, setOrigins] = useState((info?.allowed_origins ?? []).join('\n'))
  const [probes, setProbes] = useState(probesText(info?.probes))
  const [directTransfers, setDirectTransfers] = useState(info?.direct_transfers ?? true)
  const [saving, setSaving] = useState(false)
  const [runningMaint, setRunningMaint] = useState(false)

  useEffect(() => {
    if (!info) return
    if (info.log_level) setLogLevel(info.log_level)
    if (info.observability_level) setObservability(info.observability_level)
    if (info.device_timeout !== undefined) setDeviceTimeout(String(info.device_timeout))
    if (info.deploy_timeout !== undefined) setDeployTimeout(String(info.deploy_timeout))
    setAgentGrpcURL(info.agent_grpc_url ?? '')
    if (info.agent_grace !== undefined) setAgentGrace(String(info.agent_grace / 60))
    if (info.heartbeat_interval !== undefined) setHeartbeat(String(info.heartbeat_interval))
    setSSHKeyFile(info.ssh_key_file ?? '')
    setOrigins((info.allowed_origins ?? []).join('\n'))
    setProbes(probesText(info.probes))
    setDirectTransfers(info.direct_transfers ?? true)
  }, [info])

  const pinned = info?.pinned ?? {}
  const pinnedNote = (key: TowerSettingKey) => <PinnedNote source={pinned[key]} />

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
    const graceSec = Math.round(Number.parseFloat(agentGrace) * 60)
    if (!Number.isFinite(graceSec) || graceSec < 60 || graceSec > 86400) {
      toast.error('Agent grace period must be between 1 and 1440 minutes')
      return
    }
    const heartbeatSec = Number.parseInt(heartbeat, 10)
    if (!pinned.heartbeat_interval && (!Number.isFinite(heartbeatSec) || heartbeatSec < 2 || heartbeatSec > 300)) {
      toast.error('Heartbeat interval must be between 2 and 300 seconds')
      return
    }
    let probeList: ProbeDefinition[] = []
    if (!pinned.probes && probes.trim()) {
      try {
        const parsed: unknown = JSON.parse(probes)
        if (!Array.isArray(parsed)) throw new Error('not a list')
        probeList = parsed as ProbeDefinition[]
      } catch {
        toast.error('Probes must be a JSON list, for example [{"kind": "http", "target": "http://10.0.0.5"}]')
        return
      }
    }
    const trimmedAgentURL = agentGrpcURL.trim()
    if (trimmedAgentURL) {
      try {
        const parsed = new URL(trimmedAgentURL)
        if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') throw new Error('scheme')
      } catch {
        toast.error('Agent URL must start with http:// or https://, for example http://10.0.0.4:9090')
        return
      }
    }
    setSaving(true)
    try {
      const all: TowerSettingsPatch = {
        log_level: logLevel,
        observability_level: observability,
        device_timeout: devTimeout,
        deploy_timeout: depTimeout,
        agent_grpc_url: trimmedAgentURL,
        agent_grace: graceSec,
        heartbeat_interval: heartbeatSec,
        ssh_key_file: sshKeyFile.trim(),
        allowed_origins: origins
          .split(/[\s,]+/)
          .map((origin) => origin.trim())
          .filter(Boolean),
        probes: probeList,
        direct_transfers: directTransfers,
      }
      // Send only what changed. A setting fixed by the config file or
      // environment cannot be changed here, and the master refuses a save
      // that includes one.
      const current = info as unknown as Record<string, unknown>
      const patch = Object.fromEntries(
        Object.entries(all).filter(
          ([key, value]) =>
            !pinned[key as TowerSettingKey] &&
            JSON.stringify(value) !==
              JSON.stringify(current[key] ?? (Array.isArray(value) ? [] : typeof value === 'string' ? '' : undefined))
        )
      ) as TowerSettingsPatch
      if (Object.keys(patch).length === 0) {
        toast.info('Nothing to save')
        return
      }
      await updateTowerSettings(patch)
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
                      disabled={!!pinned.log_level}
                      value={logLevel}
                      onChange={(e) => setLogLevel(e.target.value as TowerLogLevel)}
                    >
                      <NativeSelectOption value="debug">debug (includes read requests)</NativeSelectOption>
                      <NativeSelectOption value="info">info (default)</NativeSelectOption>
                      <NativeSelectOption value="warn">warn</NativeSelectOption>
                      <NativeSelectOption value="error">error</NativeSelectOption>
                    </NativeSelect>
                    {pinnedNote('log_level')}
                  </div>

                  <div className="space-y-1.5">
                    <Label htmlFor="master-observability">Observability</Label>
                    <NativeSelect
                      id="master-observability"
                      disabled={!!pinned.observability_level}
                      value={observability}
                      onChange={(e) => setObservability(e.target.value as typeof observability)}
                    >
                      <NativeSelectOption value="full">full (all requests, spans, headers)</NativeSelectOption>
                      <NativeSelectOption value="normal">normal (actions and failures)</NativeSelectOption>
                      <NativeSelectOption value="lean">lean (minimal)</NativeSelectOption>
                    </NativeSelect>
                    {pinnedNote('observability_level')}
                  </div>

                  <div className="space-y-1.5">
                    <Label htmlFor="master-device-timeout">Offline timeout (sec)</Label>
                    <Input
                      id="master-device-timeout"
                      disabled={!!pinned.device_timeout}
                      type="number"
                      min={5}
                      max={86400}
                      value={deviceTimeout}
                      onChange={(e) => setDeviceTimeout(e.target.value)}
                    />
                    {pinnedNote('device_timeout')}
                  </div>

                  <div className="space-y-1.5">
                    <Label htmlFor="master-deploy-timeout">SSH deploy timeout (sec)</Label>
                    <Input
                      id="master-deploy-timeout"
                      disabled={!!pinned.deploy_timeout}
                      type="number"
                      min={10}
                      max={3600}
                      value={deployTimeout}
                      onChange={(e) => setDeployTimeout(e.target.value)}
                    />
                    {pinnedNote('deploy_timeout')}
                  </div>

                  <div className="space-y-1.5">
                    <Label htmlFor="master-heartbeat">Heartbeat interval (sec)</Label>
                    <Input
                      id="master-heartbeat"
                      disabled={!!pinned.heartbeat_interval}
                      type="number"
                      min={2}
                      max={300}
                      value={heartbeat}
                      onChange={(e) => setHeartbeat(e.target.value)}
                    />
                    {pinnedNote('heartbeat_interval')}
                  </div>
                </div>
                <p className="text-xs text-muted-foreground">
                  The heartbeat must be shorter than the offline timeout. Connected agents keep their old heartbeat
                  until they next connect.
                </p>

                <div className="space-y-1.5">
                  <Label htmlFor="master-agent-grace">Agent grace period (min)</Label>
                  <Input
                    id="master-agent-grace"
                    disabled={!!pinned.agent_grace}
                    type="number"
                    min={1}
                    max={1440}
                    value={agentGrace}
                    onChange={(e) => setAgentGrace(e.target.value)}
                    className="sm:max-w-40"
                  />
                  {pinnedNote('agent_grace')}
                  <p className="text-xs text-muted-foreground">
                    If an agent cannot reach the master for this long, it stops everything it started (jobs, services,
                    terminals) and exits; the master reinstalls it when it can and restarts its services. Keep it longer
                    than a master restart takes.
                  </p>
                </div>

                <div className="space-y-1.5">
                  <Label htmlFor="master-agent-url">Remote agent URL override</Label>
                  <Input
                    id="master-agent-url"
                    disabled={!!pinned.agent_grpc_url}
                    placeholder="http://10.0.0.4:9090"
                    value={agentGrpcURL}
                    onChange={(e) => setAgentGrpcURL(e.target.value)}
                  />
                  <p className="text-xs text-muted-foreground">
                    Leave blank to advertise the Tailscale address. Set this when Tailscale is not available and remote
                    agents must reach a LAN or public address.
                  </p>
                  {pinnedNote('agent_grpc_url')}
                  {info.agent_grpc_url_effective ? (
                    <p className="text-xs text-muted-foreground">
                      Agents will dial{' '}
                      <code className="font-mono text-foreground">{info.agent_grpc_url_effective}</code>
                    </p>
                  ) : (
                    info.agent_grpc_url_error && <p className="text-xs text-warning">{info.agent_grpc_url_error}</p>
                  )}
                </div>

                <div className="space-y-1.5">
                  <div className="flex items-center gap-3">
                    <Switch
                      id="master-direct-transfers"
                      checked={directTransfers}
                      onCheckedChange={setDirectTransfers}
                      disabled={!!pinned.direct_transfers}
                    />
                    <Label htmlFor="master-direct-transfers">Direct device-to-device transfers</Label>
                  </div>
                  {pinnedNote('direct_transfers')}
                  <p className="text-xs text-muted-foreground">
                    A copy between two devices first tries a direct connection from one device to the other and falls
                    back to the master when they cannot reach each other. Turn this off to send every cross-device copy
                    through the master.
                  </p>
                </div>

                <div className="space-y-1.5">
                  <Label htmlFor="master-ssh-key">SSH key file</Label>
                  <Input
                    id="master-ssh-key"
                    disabled={!!pinned.ssh_key_file}
                    placeholder="/root/.ssh/id_ed25519"
                    value={sshKeyFile}
                    onChange={(e) => setSSHKeyFile(e.target.value)}
                  />
                  {pinnedNote('ssh_key_file')}
                  <p className="text-xs text-muted-foreground">
                    Key used to deploy and repair agents over SSH. Leave blank to offer ssh-agent and ~/.ssh keys, then
                    key-less Tailscale SSH. Used from the next deploy or repair.
                  </p>
                </div>

                <div className="space-y-1.5">
                  <Label htmlFor="master-origins">Allowed origins</Label>
                  <Textarea
                    id="master-origins"
                    disabled={!!pinned.allowed_origins}
                    rows={2}
                    placeholder="https://gloski.example.lan"
                    value={origins}
                    onChange={(e) => setOrigins(e.target.value)}
                    className="font-mono text-xs"
                  />
                  {pinnedNote('allowed_origins')}
                  <p className="text-xs text-muted-foreground">
                    Other origins allowed to make changes and open terminals, one per line. Leave blank to allow only
                    this dashboard's own address; <code className="font-mono">*</code> turns the check off. Applies at
                    once.
                  </p>
                </div>

                <div className="space-y-1.5">
                  <Label htmlFor="master-probes">Probes</Label>
                  <Textarea
                    id="master-probes"
                    disabled={!!pinned.probes}
                    rows={4}
                    placeholder='[{"kind": "tcp", "target": "10.0.0.5:22"}]'
                    value={probes}
                    onChange={(e) => setProbes(e.target.value)}
                    className="font-mono text-xs"
                  />
                  {pinnedNote('probes')}
                  <p className="text-xs text-muted-foreground">
                    Checks every device runs, as a JSON list. Each has a <code className="font-mono">kind</code> (tcp,
                    http, dns or tls) and a <code className="font-mono">target</code>, and may set{' '}
                    <code className="font-mono">interval</code>, <code className="font-mono">timeout</code>,{' '}
                    <code className="font-mono">accepted</code> and <code className="font-mono">skip_verify</code>.
                    Applies at once; results of removed probes are deleted.
                  </p>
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
                  <Server className="h-4 w-4 text-muted-foreground" />
                  Startup & Network
                </CardTitle>
                <CardDescription>Read-only values loaded when the master started</CardDescription>
              </CardHeader>
              <CardContent className="space-y-3 text-sm">
                <div className="flex items-center justify-between gap-4 border-b border-border/60 py-1">
                  <span className="text-muted-foreground">Dashboard address</span>
                  <span className="font-mono text-xs">{info.listen_addr ?? `:${info.port}`}</span>
                </div>
                <div className="flex items-center justify-between gap-4 border-b border-border/60 py-1">
                  <span className="text-muted-foreground">Data directory</span>
                  <span className="font-mono text-xs">{info.data_dir ?? 'Unknown'}</span>
                </div>
                <div className="flex items-center justify-between gap-4 border-b border-border/60 py-1">
                  <span className="text-muted-foreground">Config file</span>
                  <span className="font-mono text-xs">{info.config_file || '(built-in defaults)'}</span>
                </div>
                <div className="flex items-center justify-between gap-4 border-b border-border/60 py-1">
                  <span className="text-muted-foreground">Remote agent port</span>
                  <span className="font-mono text-xs">{info.agent_grpc_port ?? 9090}</span>
                </div>
                <div className="flex items-center justify-between gap-4 border-b border-border/60 py-1">
                  <span className="text-muted-foreground">Local agent</span>
                  <Badge variant={info.local_agent ? 'success' : 'secondary'}>
                    {info.local_agent ? 'Enabled' : 'Disabled'}
                  </Badge>
                </div>
                <div className="flex items-center justify-between gap-4 py-1">
                  <span className="text-muted-foreground">Dashboard source</span>
                  <Badge variant={info.web_source === 'embedded' ? 'success' : 'secondary'}>
                    {info.web_source === 'embedded' ? 'Embedded in binary' : info.web_source || 'Not found'}
                  </Badge>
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

/** Says where a setting is fixed when the config file or environment sets it. */
function PinnedNote({ source }: { source?: string }) {
  if (!source) return null
  const where = source.startsWith('GLOSKI_') ? `the ${source} environment variable` : source
  return (
    <p className="flex items-center gap-1.5 text-xs text-muted-foreground">
      <Lock className="h-3 w-3 shrink-0" />
      <span>Set in {where}. Change or remove it there and restart the master to edit it here.</span>
    </p>
  )
}

function probesText(probes?: ProbeDefinition[]): string {
  return probes && probes.length > 0 ? JSON.stringify(probes, null, 2) : ''
}
