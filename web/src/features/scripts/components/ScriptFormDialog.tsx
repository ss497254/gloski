import {
  createScript,
  updateScript,
  type FleetDevice,
  type RestartPolicy,
  type SaveScriptRequest,
  type Script,
  type ScriptKind,
  type ScriptParam,
} from '@/shared/tower'
import { Alert, AlertDescription } from '@/ui/alert'
import { Button } from '@/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/ui/dialog'
import { Input } from '@/ui/input'
import { Label } from '@/ui/label'
import { NativeSelect, NativeSelectOption } from '@/ui/native-select'
import { Switch } from '@/ui/switch'
import { CircleAlert, Loader2, Plus, Trash2 } from 'lucide-react'
import { useEffect, useState, type FormEvent } from 'react'
import { ScriptCodeEditor } from './ScriptCodeEditor'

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
  const [timeoutSec, setTimeoutSec] = useState('')
  const [confirmBeforeRun, setConfirmBeforeRun] = useState(false)
  const [exclusive, setExclusive] = useState(false)
  const [params, setParams] = useState<ScriptParam[]>([])
  const [healthcheckCommand, setHealthcheckCommand] = useState('')
  const [healthcheckInterval, setHealthcheckInterval] = useState('')
  const [healthcheckFailures, setHealthcheckFailures] = useState('')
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
      setTimeoutSec(editing.timeout_sec > 0 ? String(editing.timeout_sec) : '')
      setConfirmBeforeRun(Boolean(editing.confirm_before_run))
      setExclusive(Boolean(editing.exclusive))
      setParams(editing.params ? editing.params.map((p) => ({ ...p })) : [])
      setHealthcheckCommand(editing.healthcheck_command ?? '')
      setHealthcheckInterval(editing.healthcheck_interval_sec > 0 ? String(editing.healthcheck_interval_sec) : '')
      setHealthcheckFailures(editing.healthcheck_failures > 0 ? String(editing.healthcheck_failures) : '')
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
      setTimeoutSec('')
      setConfirmBeforeRun(false)
      setExclusive(false)
      setParams([])
      setHealthcheckCommand('')
      setHealthcheckInterval('')
      setHealthcheckFailures('')
      setSelectedDevices([])
    }
  }, [open, editing])

  const toggleDevice = (id: string) => {
    setSelectedDevices((prev) => (prev.includes(id) ? prev.filter((item) => item !== id) : [...prev, id]))
  }

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault()
    setError('')
    const parsedTimeout = timeoutSec.trim() ? Number.parseInt(timeoutSec.trim(), 10) : 0
    if (Number.isNaN(parsedTimeout) || parsedTimeout < 0) {
      setError('Timeout must be 0 or a positive number of seconds.')
      return
    }
    const parsedHealthInterval = healthcheckInterval.trim()
      ? Number.parseInt(healthcheckInterval.trim(), 10)
      : 0
    const parsedHealthFailures = healthcheckFailures.trim()
      ? Number.parseInt(healthcheckFailures.trim(), 10)
      : 0
    // Healthcheck numbers only matter for a service that has one; the
    // server discards them otherwise, so do not block saving over them.
    if (kind === 'service' && healthcheckCommand.trim() !== '') {
      if (
        Number.isNaN(parsedHealthInterval) ||
        parsedHealthInterval < 0 ||
        (parsedHealthInterval > 0 && parsedHealthInterval < 10)
      ) {
        setError('Healthcheck interval must be blank (60s default) or at least 10 seconds.')
        return
      }
      if (Number.isNaN(parsedHealthFailures) || parsedHealthFailures < 0) {
        setError('Healthcheck failures must be 0 or a positive number.')
        return
      }
    }
    const payload: SaveScriptRequest = {
      name,
      kind,
      command,
      cwd: cwd.trim() || undefined,
      stop_command: stopCommand.trim() || undefined,
      schedule: kind === 'task' ? schedule.trim() || undefined : undefined,
      enabled,
      restart_policy: kind === 'service' ? restartPolicy : 'never',
      timeout_sec: kind === 'task' ? parsedTimeout : 0,
      confirm_before_run: kind === 'task' ? confirmBeforeRun : false,
      exclusive: kind === 'task' ? exclusive : false,
      params: kind === 'task' ? params.filter((p) => p.name.trim() !== '') : [],
      device_ids: selectedDevices,
      healthcheck_command: kind === 'service' ? healthcheckCommand.trim() || undefined : undefined,
      healthcheck_interval_sec: kind === 'service' ? parsedHealthInterval : undefined,
      healthcheck_failures: kind === 'service' ? parsedHealthFailures : undefined,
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
      <DialogContent className="max-w-4xl max-h-[90vh] overflow-y-auto">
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
                }}
              >
                <NativeSelectOption value="service">Managed service (kept running)</NativeSelectOption>
                <NativeSelectOption value="task">Task / scheduled script</NativeSelectOption>
              </NativeSelect>
            </div>
          </div>

          <div className="space-y-1.5">
            <Label>Shell script / command</Label>
            <ScriptCodeEditor
              id="script-command"
              value={command}
              onChange={setCommand}
              filename="script.sh"
              ariaLabel="Shell script command"
              className="h-72 overflow-hidden rounded-md border"
            />
            <p className="text-xs text-muted-foreground">
              Full shell script — set env, traps and setup here. Gloski runs it with <code className="font-mono">/bin/sh</code> and
              streams the output.
            </p>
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
            </div>
          )}

          {kind === 'service' && (
            <div className="space-y-2 rounded-md border p-3">
              <div className="space-y-1">
                <Label>Healthcheck script (optional)</Label>
                <p className="text-xs text-muted-foreground">
                  A separate script run on the device while the service runs — check open ports, files, memory,
                  anything. Exit 0 means healthy; the first output line is the reason shown. After the failure
                  threshold it restarts the service, unless the restart policy is Never.
                </p>
              </div>
              <ScriptCodeEditor
                id="script-healthcheck"
                value={healthcheckCommand}
                onChange={setHealthcheckCommand}
                filename="healthcheck.sh"
                ariaLabel="Healthcheck script editor"
                className="h-40 overflow-hidden rounded-md border"
              />
              <div className="grid gap-4 sm:grid-cols-2">
                <div className="space-y-1.5">
                  <Label htmlFor="script-health-interval">Check every (seconds)</Label>
                  <Input
                    id="script-health-interval"
                    type="number"
                    min={0}
                    value={healthcheckInterval}
                    onChange={(e) => setHealthcheckInterval(e.target.value)}
                    placeholder="60 (default)"
                  />
                </div>
                <div className="space-y-1.5">
                  <Label htmlFor="script-health-failures">Failures before restart</Label>
                  <Input
                    id="script-health-failures"
                    type="number"
                    min={0}
                    value={healthcheckFailures}
                    onChange={(e) => setHealthcheckFailures(e.target.value)}
                    placeholder="3 (default)"
                  />
                </div>
              </div>
            </div>
          )}

          <div className="flex flex-wrap items-center gap-6 rounded-md border p-3">
            <div className="flex items-center gap-2">
              <Switch id="script-enabled" checked={enabled} onCheckedChange={setEnabled} />
              <Label htmlFor="script-enabled">Enabled</Label>
            </div>
            {kind === 'task' && (
              <>
                <div className="flex items-center gap-2">
                  <Switch id="script-confirm" checked={confirmBeforeRun} onCheckedChange={setConfirmBeforeRun} />
                  <Label htmlFor="script-confirm">Confirm before run</Label>
                </div>
                <div className="flex items-center gap-2">
                  <Switch id="script-exclusive" checked={exclusive} onCheckedChange={setExclusive} />
                  <Label htmlFor="script-exclusive">Exclusive (1 task at a time on device)</Label>
                </div>
              </>
            )}
          </div>

          {kind === 'task' && (
            <div className="grid gap-4 sm:grid-cols-2">
              <div className="space-y-1.5">
                <Label htmlFor="script-timeout">Timeout (seconds, optional)</Label>
                <Input
                  id="script-timeout"
                  type="number"
                  min={0}
                  value={timeoutSec}
                  onChange={(e) => setTimeoutSec(e.target.value)}
                  placeholder="0 (no timeout)"
                />
              </div>
            </div>
          )}

          {kind === 'task' && (
            <div className="space-y-2 rounded-md border p-3">
              <div className="flex items-center justify-between gap-2">
                <div>
                  <Label>Parameters (optional)</Label>
                  <p className="text-xs text-muted-foreground">
                    Exposed to shell as <code className="font-mono">$GLOSKI_PARAM_&lt;NAME&gt;</code>
                  </p>
                </div>
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  onClick={() => setParams((prev) => [...prev, { name: '', label: '', default: '', required: false }])}
                >
                  <Plus className="mr-1 h-3.5 w-3.5" />
                  Add param
                </Button>
              </div>
              {params.map((param, idx) => (
                <div key={idx} className="grid gap-2 sm:grid-cols-[1fr_1fr_1fr_auto_auto] items-center">
                  <Input
                    value={param.name}
                    onChange={(e) =>
                      setParams((prev) =>
                        prev.map((item, i) =>
                          i === idx ? { ...item, name: e.target.value.toUpperCase().replace(/[^A-Z0-9_]/g, '') } : item
                        )
                      )
                    }
                    placeholder="NAME (e.g. PKG)"
                    className="font-mono text-xs"
                  />
                  <Input
                    value={param.label ?? ''}
                    onChange={(e) =>
                      setParams((prev) =>
                        prev.map((item, i) => (i === idx ? { ...item, label: e.target.value } : item))
                      )
                    }
                    placeholder="Label"
                    className="text-xs"
                  />
                  <Input
                    value={param.default ?? ''}
                    onChange={(e) =>
                      setParams((prev) =>
                        prev.map((item, i) => (i === idx ? { ...item, default: e.target.value } : item))
                      )
                    }
                    placeholder="Default value"
                    className="text-xs"
                  />
                  <Label className="flex items-center gap-1.5 text-xs whitespace-nowrap cursor-pointer">
                    <input
                      type="checkbox"
                      checked={Boolean(param.required)}
                      onChange={(e) =>
                        setParams((prev) =>
                          prev.map((item, i) => (i === idx ? { ...item, required: e.target.checked } : item))
                        )
                      }
                      className="h-3.5 w-3.5 accent-primary"
                    />
                    Required
                  </Label>
                  <Button
                    type="button"
                    size="icon-sm"
                    variant="ghost"
                    aria-label="Remove parameter"
                    onClick={() => setParams((prev) => prev.filter((_, i) => i !== idx))}
                  >
                    <Trash2 className="h-3.5 w-3.5 text-destructive" />
                  </Button>
                </div>
              ))}
            </div>
          )}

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
