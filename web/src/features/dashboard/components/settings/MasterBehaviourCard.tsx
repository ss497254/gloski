import type { TowerSettingKey } from '@/shared/tower'
import { Button } from '@/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/ui/card'
import { Input } from '@/ui/input'
import { Label } from '@/ui/label'
import { NativeSelect, NativeSelectOption } from '@/ui/native-select'
import { Loader2, Save, Sliders } from 'lucide-react'
import { Switch } from '@/ui/switch'
import { Textarea } from '@/ui/textarea'
import type { SettingsForm } from '../../hooks/useSettingsForm'
import { PinnedNote } from './PinnedNote'

/** Live settings that the master applies immediately. */
export function MasterBehaviourCard({ form }: { form: SettingsForm }) {
  const {
    info,
    pinned,
    logLevel,
    setLogLevel,
    observability,
    setObservability,
    deviceTimeout,
    setDeviceTimeout,
    deployTimeout,
    setDeployTimeout,
    heartbeat,
    setHeartbeat,
    agentGrace,
    setAgentGrace,
    agentGrpcURL,
    setAgentGrpcURL,
    directTransfers,
    setDirectTransfers,
    sshKeyFile,
    setSSHKeyFile,
    origins,
    setOrigins,
    probes,
    setProbes,
    saving,
    handleSaveMaster,
  } = form
  if (!info) return null

  const pinnedNote = (key: TowerSettingKey) => <PinnedNote source={pinned[key]} />

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <Sliders className="h-4 w-4 text-muted-foreground" />
          Master Behaviour
        </CardTitle>
        <CardDescription>Live runtime configuration persisted in the master database across restarts.</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        <div className="grid gap-4 sm:grid-cols-3">
          <div className="space-y-1.5">
            <Label htmlFor="master-log-level">Log level</Label>
            <NativeSelect
              id="master-log-level"
              disabled={!!pinned.log_level}
              value={logLevel}
              onChange={(e) => setLogLevel(e.target.value as typeof logLevel)}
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
          The heartbeat must be shorter than the offline timeout. Connected agents keep their old heartbeat until they
          next connect.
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
            terminals) and exits; the master reinstalls it when it can and restarts its services. Keep it longer than a
            master restart takes.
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
            Leave blank to advertise the Tailscale address. Set this when Tailscale is not available and remote agents
            must reach a LAN or public address.
          </p>
          {pinnedNote('agent_grpc_url')}
          {info.agent_grpc_url_effective ? (
            <p className="text-xs text-muted-foreground">
              Agents will dial <code className="font-mono text-foreground">{info.agent_grpc_url_effective}</code>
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
            A copy between two devices first tries a direct connection from one device to the other and falls back to
            the master when they cannot reach each other. Turn this off to send every cross-device copy through the
            master.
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
            Key used to deploy and repair agents over SSH. Leave blank to offer ssh-agent and ~/.ssh keys, then key-less
            Tailscale SSH. Used from the next deploy or repair.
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
            Other origins allowed to make changes and open terminals, one per line. Leave blank to allow only this
            dashboard's own address; <code className="font-mono">*</code> turns the check off. Applies at once.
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
            Checks every device runs, as a JSON list. Each has a <code className="font-mono">kind</code> (tcp, http, dns
            or tls) and a <code className="font-mono">target</code>, and may set{' '}
            <code className="font-mono">interval</code>, <code className="font-mono">timeout</code>,{' '}
            <code className="font-mono">accepted</code> and <code className="font-mono">skip_verify</code>. Applies at
            once; results of removed probes are deleted.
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
  )
}
