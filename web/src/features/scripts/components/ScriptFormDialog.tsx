import {
  createScript,
  updateScript,
  type DisconnectOverride,
  type FleetDevice,
  type RestartPolicy,
  type SaveScriptRequest,
  type Script,
  type ScriptKind,
} from '@/shared/tower'
import { Alert, AlertDescription } from '@/ui/alert'
import { Button } from '@/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/ui/dialog'
import { Input } from '@/ui/input'
import { Label } from '@/ui/label'
import { NativeSelect, NativeSelectOption } from '@/ui/native-select'
import { Switch } from '@/ui/switch'
import { Textarea } from '@/ui/textarea'
import { CircleAlert, Loader2 } from 'lucide-react'
import { useEffect, useState, type FormEvent } from 'react'

interface ScriptFormDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  devices: FleetDevice[]
  editing?: Script | null
  onSaved: () => Promise<void>
}

export function ScriptFormDialog({ open, onOpenChange, devices, editing, onSaved }: ScriptFormDialogProps) {
  const [name, setName] = useState('')
  const [kind, setKind] = useState<ScriptKind>('service')
  const [command, setCommand] = useState('')
  const [cwd, setCwd] = useState('')
  const [stopCommand, setStopCommand] = useState('')
  const [schedule, setSchedule] = useState('')
  const [enabled, setEnabled] = useState(true)
  const [restartPolicy, setRestartPolicy] = useState<RestartPolicy>('on-failure')
  const [killOnAgentExit, setKillOnAgentExit] = useState(false)
  const [onDisconnect, setOnDisconnect] = useState<DisconnectOverride>('inherit')
  const [selectedDevices, setSelectedDevices] = useState<string[]>([])
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')

  useEffect(() => {
    if (!open) return
    setError('')
    if (editing) {
      setName(editing.name)
      setKind(editing.kind)
      setCommand(editing.command)
      setCwd(editing.cwd ?? '')
      setStopCommand(editing.stop_command ?? '')
      setSchedule(editing.schedule ?? '')
      setEnabled(editing.enabled)
      setRestartPolicy(editing.restart_policy)
      setKillOnAgentExit(editing.kill_on_agent_exit)
      setOnDisconnect(editing.on_disconnect)
      setSelectedDevices(editing.targets.map((t) => t.device_id))
    } else {
      setName('')
      setKind('service')
      setCommand('')
      setCwd('')
      setStopCommand('')
      setSchedule('')
      setEnabled(true)
      setRestartPolicy('on-failure')
      setKillOnAgentExit(false)
      setOnDisconnect('inherit')
      setSelectedDevices([])
    }
  }, [open, editing])

  const toggleDevice = (id: string) => {
    setSelectedDevices((prev) => (prev.includes(id) ? prev.filter((item) => item !== id) : [...prev, id]))
  }

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault()
    setError('')
    const payload: SaveScriptRequest = {
      name,
      kind,
      command,
      cwd: cwd.trim() || undefined,
      stop_command: stopCommand.trim() || undefined,
      schedule: kind === 'task' ? schedule.trim() || undefined : undefined,
      enabled,
      restart_policy: kind === 'service' ? restartPolicy : 'never',
      kill_on_agent_exit: killOnAgentExit,
      on_disconnect: onDisconnect,
      device_ids: selectedDevices,
    }
    setSaving(true)
    try {
      if (editing) {
        await updateScript(editing.id, payload)
      } else {
        await createScript(payload)
      }
      await onSaved()
      onOpenChange(false)
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to save script')
    } finally {
      setSaving(false)
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-2xl max-h-[90vh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{editing ? `Edit ${editing.name}` : 'New Script'}</DialogTitle>
          <DialogDescription>
            Define a shell script as a managed long-running service, one-off fleet task, or scheduled job.
          </DialogDescription>
        </DialogHeader>

        <form onSubmit={(e) => void handleSubmit(e)} className="space-y-4">
          {error && (
            <Alert variant="destructive">
              <CircleAlert />
              <AlertDescription>{error}</AlertDescription>
            </Alert>
          )}

          <div className="grid gap-4 sm:grid-cols-2">
            <div className="space-y-1.5">
              <Label htmlFor="script-name">Name</Label>
              <Input
                id="script-name"
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="e.g. caddy-proxy or nightly-backup"
                required
              />
            </div>

            <div className="space-y-1.5">
              <Label htmlFor="script-kind">Kind</Label>
              <NativeSelect
                id="script-kind"
                value={kind}
                onChange={(e) => {
                  const next = e.target.value as ScriptKind
                  setKind(next)
                  if (!editing) {
                    setKillOnAgentExit(next !== 'service')
                  }
                }}
              >
                <NativeSelectOption value="service">Managed service (kept running)</NativeSelectOption>
                <NativeSelectOption value="task">Task / scheduled script</NativeSelectOption>
              </NativeSelect>
            </div>
          </div>

          <div className="space-y-1.5">
            <Label htmlFor="script-command">Shell script / command</Label>
            <Textarea
              id="script-command"
              value={command}
              onChange={(e) => setCommand(e.target.value)}
              placeholder="exec ./my-server --port 8080"
              className="font-mono text-xs min-h-24"
              required
            />
          </div>

          <div className="grid gap-4 sm:grid-cols-2">
            <div className="space-y-1.5">
              <Label htmlFor="script-cwd">Working directory (optional)</Label>
              <Input id="script-cwd" value={cwd} onChange={(e) => setCwd(e.target.value)} placeholder="/opt/my-app" />
            </div>

            {kind === 'task' ? (
              <div className="space-y-1.5">
                <Label htmlFor="script-schedule">Schedule (optional)</Label>
                <Input
                  id="script-schedule"
                  value={schedule}
                  onChange={(e) => setSchedule(e.target.value)}
                  placeholder="e.g. 15m, @daily, or 0 3 * * *"
                />
              </div>
            ) : (
              <div className="space-y-1.5">
                <Label htmlFor="script-stop">Stop command (optional)</Label>
                <Input
                  id="script-stop"
                  value={stopCommand}
                  onChange={(e) => setStopCommand(e.target.value)}
                  placeholder="Default: SIGTERM → SIGKILL group"
                />
              </div>
            )}
          </div>

          {kind === 'service' && (
            <div className="grid gap-4 sm:grid-cols-2">
              <div className="space-y-1.5">
                <Label htmlFor="script-restart">Restart policy</Label>
                <NativeSelect
                  id="script-restart"
                  value={restartPolicy}
                  onChange={(e) => setRestartPolicy(e.target.value as RestartPolicy)}
                >
                  <NativeSelectOption value="on-failure">On failure (non-zero exit)</NativeSelectOption>
                  <NativeSelectOption value="always">Always</NativeSelectOption>
                  <NativeSelectOption value="never">Never</NativeSelectOption>
                </NativeSelect>
              </div>

              <div className="space-y-1.5">
                <Label htmlFor="script-disconnect">When device disconnects</Label>
                <NativeSelect
                  id="script-disconnect"
                  value={onDisconnect}
                  onChange={(e) => setOnDisconnect(e.target.value as DisconnectOverride)}
                >
                  <NativeSelectOption value="inherit">Use device policy</NativeSelectOption>
                  <NativeSelectOption value="keep_running">Keep running</NativeSelectOption>
                  <NativeSelectOption value="stop_after_grace">Stop after grace period</NativeSelectOption>
                </NativeSelect>
              </div>
            </div>
          )}

          <div className="flex flex-wrap items-center gap-6 rounded-md border p-3">
            <div className="flex items-center gap-2">
              <Switch id="script-enabled" checked={enabled} onCheckedChange={setEnabled} />
              <Label htmlFor="script-enabled">Enabled</Label>
            </div>
            <div className="flex items-center gap-2">
              <Switch
                id="script-kill-exit"
                checked={!killOnAgentExit}
                onCheckedChange={(v) => setKillOnAgentExit(!v)}
              />
              <Label htmlFor="script-kill-exit">Detached (survives agent restarts)</Label>
            </div>
          </div>

          <div className="space-y-2">
            <Label>Target devices</Label>
            {devices.length === 0 ? (
              <p className="text-xs text-muted-foreground">No enrolled devices available yet.</p>
            ) : (
              <div className="grid gap-2 sm:grid-cols-2">
                {devices.map((dev) => {
                  const checked = selectedDevices.includes(dev.id)
                  return (
                    <label
                      key={dev.id}
                      className="flex items-center gap-2 rounded-md border px-3 py-2 text-sm cursor-pointer hover:bg-muted/40"
                    >
                      <input
                        type="checkbox"
                        checked={checked}
                        onChange={() => toggleDevice(dev.id)}
                        className="h-4 w-4 accent-primary"
                      />
                      <span className="truncate font-medium">{dev.name}</span>
                      <span className="ml-auto text-xs text-muted-foreground">{dev.status}</span>
                    </label>
                  )
                })}
              </div>
            )}
          </div>

          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button type="submit" disabled={saving || !name.trim() || !command.trim()}>
              {saving && <Loader2 className="mr-2 h-4 w-4 animate-spin" />}
              {editing ? 'Save changes' : 'Create script'}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
