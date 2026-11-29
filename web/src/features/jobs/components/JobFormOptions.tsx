import type { DisconnectOverride, RestartPolicy } from '@/shared/tower'
import { Input } from '@/ui/input'
import { Label } from '@/ui/label'
import { NativeSelect, NativeSelectOption } from '@/ui/native-select'
import { Switch } from '@/ui/switch'
import type { JobRunner } from '../hooks/useJobRunner'

/** Working directory, script name, schedule and service settings of the command runner. */
export function JobFormOptions({ runner }: { runner: JobRunner }) {
  const {
    cwd,
    setCwd,
    name,
    setName,
    runMode,
    schedule,
    setSchedule,
    restartPolicy,
    setRestartPolicy,
    onDisconnect,
    setOnDisconnect,
    stopCommand,
    setStopCommand,
    saveToLibrary,
    setSaveToLibrary,
    killOnAgentExit,
    setKillOnAgentExit,
    loadedScript,
  } = runner

  return (
    <div className="space-y-3 rounded-md border bg-muted/20 p-3">
      <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
        <div className="space-y-1">
          <Label htmlFor="job-cwd" className="text-xs text-muted-foreground">
            Working directory
          </Label>
          <Input
            id="job-cwd"
            placeholder="/opt/app"
            value={cwd}
            onChange={(e) => setCwd(e.target.value)}
            className="h-8 text-xs"
          />
        </div>

        {(runMode !== 'once' || saveToLibrary || loadedScript) && (
          <div className="space-y-1">
            <Label htmlFor="job-script-name" className="text-xs text-muted-foreground">
              Script name
            </Label>
            <Input
              id="job-script-name"
              placeholder="e.g. api-worker"
              value={name}
              onChange={(e) => setName(e.target.value)}
              disabled={Boolean(loadedScript)}
              className="h-8 text-xs"
            />
          </div>
        )}

        {runMode === 'schedule' && (
          <div className="space-y-1">
            <Label htmlFor="job-schedule" className="text-xs text-muted-foreground">
              Schedule
            </Label>
            <Input
              id="job-schedule"
              placeholder="15m, @daily, or 0 3 * * *"
              value={schedule}
              onChange={(e) => setSchedule(e.target.value)}
              className="h-8 text-xs"
            />
          </div>
        )}
      </div>

      {runMode === 'service' && (
        <div className="grid gap-3 sm:grid-cols-3">
          <div className="space-y-1">
            <Label htmlFor="job-restart-policy" className="text-xs text-muted-foreground">
              Restart policy
            </Label>
            <NativeSelect
              id="job-restart-policy"
              value={restartPolicy}
              onChange={(e) => setRestartPolicy(e.target.value as RestartPolicy)}
              className="h-8 text-xs"
            >
              <NativeSelectOption value="on-failure">On failure</NativeSelectOption>
              <NativeSelectOption value="always">Always</NativeSelectOption>
              <NativeSelectOption value="never">Never</NativeSelectOption>
            </NativeSelect>
          </div>

          <div className="space-y-1">
            <Label htmlFor="job-disconnect-policy" className="text-xs text-muted-foreground">
              On disconnect
            </Label>
            <NativeSelect
              id="job-disconnect-policy"
              value={onDisconnect}
              onChange={(e) => setOnDisconnect(e.target.value as DisconnectOverride)}
              className="h-8 text-xs"
            >
              <NativeSelectOption value="inherit">Use device policy</NativeSelectOption>
              <NativeSelectOption value="keep_running">Keep running</NativeSelectOption>
              <NativeSelectOption value="stop_after_grace">Stop after grace</NativeSelectOption>
            </NativeSelect>
          </div>

          <div className="space-y-1">
            <Label htmlFor="job-stop-cmd" className="text-xs text-muted-foreground">
              Stop command
            </Label>
            <Input
              id="job-stop-cmd"
              placeholder="Default: SIGTERM → SIGKILL"
              value={stopCommand}
              onChange={(e) => setStopCommand(e.target.value)}
              className="h-8 text-xs"
            />
          </div>
        </div>
      )}

      <div className="flex flex-wrap items-center gap-5 pt-1">
        {runMode === 'once' && !loadedScript && (
          <div className="flex items-center gap-2">
            <Switch id="job-save-lib" checked={saveToLibrary} onCheckedChange={setSaveToLibrary} />
            <Label htmlFor="job-save-lib" className="text-xs">
              Save to script library
            </Label>
          </div>
        )}
        <div className="flex items-center gap-2">
          <Switch id="job-detach" checked={!killOnAgentExit} onCheckedChange={(v) => setKillOnAgentExit(!v)} />
          <Label htmlFor="job-detach" className="text-xs">
            Detached (survives agent restart)
          </Label>
        </div>
      </div>
    </div>
  )
}
