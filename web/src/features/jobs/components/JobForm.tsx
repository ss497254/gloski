import { RunScriptDialog } from '@/shared/components'
import { useDevice } from '@/shared/context'
import {
  createScript,
  restartScriptTarget,
  runScript,
  startScriptTarget,
  updateScript,
  updateScriptTarget,
  useScriptLibrary,
  useTowerOptional,
  type DisconnectOverride,
  type RestartPolicy,
  type Script,
} from '@/shared/tower'
import { Badge } from '@/ui/badge'
import { Button } from '@/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/ui/card'
import { Input } from '@/ui/input'
import { Label } from '@/ui/label'
import { NativeSelect, NativeSelectOption } from '@/ui/native-select'
import { Switch } from '@/ui/switch'
import { Tabs, TabsList, TabsTrigger } from '@/ui/tabs'
import { Textarea } from '@/ui/textarea'
import { Loader2, Play, RotateCcw, Save, SlidersHorizontal } from 'lucide-react'
import { useCallback, useEffect, useMemo, useState } from 'react'
import { toast } from 'sonner'
import { useJobs } from '../context'

type RunMode = 'once' | 'service' | 'schedule'

export function JobForm() {
  const { deviceId } = useDevice()
  const tower = useTowerOptional()
  const isTower = tower?.mode === 'tower'
  const { startJob, selectJob, draftScript, loadScriptIntoRunner } = useJobs()

  const { scripts: savedScripts, upsertScript } = useScriptLibrary()
  const [selectedScriptId, setSelectedScriptId] = useState<string>('')

  const [name, setName] = useState('')
  const [command, setCommand] = useState('')
  const [cwd, setCwd] = useState('')
  const [runMode, setRunMode] = useState<RunMode>('once')
  const [saveToLibrary, setSaveToLibrary] = useState(false)
  const [showOptions, setShowOptions] = useState(false)

  const [schedule, setSchedule] = useState('')
  const [restartPolicy, setRestartPolicy] = useState<RestartPolicy>('on-failure')
  const [killOnAgentExit, setKillOnAgentExit] = useState(true)
  const [onDisconnect, setOnDisconnect] = useState<DisconnectOverride>('inherit')
  const [stopCommand, setStopCommand] = useState('')
  const [busy, setBusy] = useState(false)
  const [pendingRun, setPendingRun] = useState<{
    script: Script
    commandOverride?: string
    cwdOverride?: string
    successMsg: string
  } | null>(null)

  const applyScriptToForm = useCallback(
    (sc: Script | null) => {
      if (!sc) {
        setSelectedScriptId('')
        setName('')
        setCommand('')
        setCwd('')
        setRunMode('once')
        setSaveToLibrary(false)
        setSchedule('')
        setRestartPolicy('on-failure')
        setKillOnAgentExit(true)
        setOnDisconnect('inherit')
        setStopCommand('')
        return
      }
      const target = sc.targets.find((t) => t.device_id === deviceId)
      const mode: RunMode = sc.kind === 'service' ? 'service' : sc.schedule ? 'schedule' : 'once'
      upsertScript(sc)
      setSelectedScriptId(sc.id)
      setName(sc.name)
      setCommand(target?.command_override || sc.command)
      setCwd(target?.cwd_override || sc.cwd || '')
      setRunMode(mode)
      setSaveToLibrary(true)
      setSchedule(sc.schedule || '')
      setRestartPolicy(sc.restart_policy)
      setKillOnAgentExit(sc.kill_on_agent_exit)
      setOnDisconnect(sc.on_disconnect)
      setStopCommand(sc.stop_command || '')
      if (mode !== 'once' || Boolean(target?.cwd_override || sc.cwd)) {
        setShowOptions(true)
      }
    },
    [deviceId, upsertScript]
  )

  useEffect(() => {
    if (!draftScript) return
    applyScriptToForm(draftScript)
    loadScriptIntoRunner(null)
  }, [draftScript, applyScriptToForm, loadScriptIntoRunner])

  const loadedScript = useMemo(
    () => savedScripts.find((s) => s.id === selectedScriptId) ?? null,
    [savedScripts, selectedScriptId]
  )
  const target = useMemo(
    () => loadedScript?.targets.find((t) => t.device_id === deviceId) ?? null,
    [loadedScript, deviceId]
  )
  const hasSavedOverride = Boolean(target?.command_override || target?.cwd_override)

  const baseOrOverrideCmd = target?.command_override || loadedScript?.command || ''
  const baseOrOverrideCwd = target?.cwd_override || loadedScript?.cwd || ''
  const loadedMode: RunMode | null = loadedScript
    ? loadedScript.kind === 'service'
      ? 'service'
      : loadedScript.schedule
        ? 'schedule'
        : 'once'
    : null
  const modeChanged = Boolean(loadedMode && runMode !== loadedMode)
  const scriptEdited = Boolean(
    loadedScript && (command.trim() !== baseOrOverrideCmd.trim() || cwd.trim() !== baseOrOverrideCwd.trim())
  )

  const executeSavedTaskRun = async (
    sc: Script,
    options?: {
      params?: Record<string, string>
      commandOverride?: string
      cwdOverride?: string
      successMsg?: string
    }
  ) => {
    const results = await runScript(sc.id, {
      device_ids: [deviceId],
      command: options?.commandOverride,
      cwd: options?.cwdOverride,
      params: options?.params,
    })
    const first = results[0]
    if (!first) {
      toast.error(`Failed to run ${sc.name}`)
      return false
    }
    if (first.status === 'skipped') {
      toast.warning(first.error || `Skipped ${sc.name}`)
      return false
    }
    if (first.status !== 'running') {
      toast.error(first.error || `Failed to run ${sc.name}`)
      return false
    }
    if (first.job_id) selectJob(first.job_id)
    toast.success(options?.successMsg || `Triggered ${sc.name}`)
    return true
  }

  const runOrPromptSavedTask = async (
    sc: Script,
    options?: { commandOverride?: string; cwdOverride?: string; successMsg?: string }
  ) => {
    if (sc.confirm_before_run || (sc.params?.length ?? 0) > 0) {
      setPendingRun({
        script: sc,
        commandOverride: options?.commandOverride,
        cwdOverride: options?.cwdOverride,
        successMsg: options?.successMsg || `Triggered ${sc.name}`,
      })
      return
    }
    await executeSavedTaskRun(sc, options)
  }

  const handleRunAdhocOrOnce = async () => {
    if (!command.trim()) return
    setBusy(true)
    try {
      if (isTower && saveToLibrary && !loadedScript) {
        if (!name.trim()) {
          setShowOptions(true)
          toast.error('Enter a script name to save it to the library')
          return
        }
        const created = await createScript({
          name: name.trim(),
          kind: 'task',
          command: command.trim(),
          cwd: cwd.trim() || undefined,
          enabled: true,
          kill_on_agent_exit: killOnAgentExit,
          on_disconnect: onDisconnect,
          device_ids: [deviceId],
        })
        const results = await runScript(created.id, [deviceId])
        const first = results[0]
        if (!first || first.status !== 'running') {
          toast.error(first?.error || `Saved ${created.name}, but failed to start`)
          applyScriptToForm(created)
          return
        }
        if (first.job_id) selectJob(first.job_id)
        applyScriptToForm(created)
        toast.success(`Saved & started ${created.name}`)
        return
      }

      if (isTower && loadedScript) {
        const editedCmd = command.trim() !== loadedScript.command.trim() ? command.trim() : undefined
        const editedCwd = cwd.trim() !== (loadedScript.cwd || '').trim() ? cwd.trim() : undefined
        await runOrPromptSavedTask(loadedScript, {
          commandOverride: editedCmd,
          cwdOverride: editedCwd,
          successMsg: 'Script started',
        })
        return
      }

      const job = await startJob(command, cwd.trim() || undefined, {
        run_kind: 'adhoc',
        detach: !killOnAgentExit,
        stop_command: stopCommand.trim() || undefined,
        on_disconnect: onDisconnect,
      })
      if (job) {
        toast.success('Script started')
      }
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Failed to run script')
    } finally {
      setBusy(false)
    }
  }

  const handleSaveOverrideAndRun = async () => {
    if (!loadedScript || !command.trim()) return
    setBusy(true)
    try {
      let current = loadedScript
      if (!target) {
        current = await updateScript(loadedScript.id, {
          name: loadedScript.name,
          kind: loadedScript.kind,
          command: loadedScript.command,
          cwd: loadedScript.cwd,
          stop_command: loadedScript.stop_command,
          schedule: loadedScript.schedule,
          enabled: loadedScript.enabled,
          restart_policy: loadedScript.restart_policy,
          kill_on_agent_exit: loadedScript.kill_on_agent_exit,
          on_disconnect: loadedScript.on_disconnect,
          timeout_sec: loadedScript.timeout_sec,
          confirm_before_run: loadedScript.confirm_before_run,
          exclusive: loadedScript.exclusive,
          params: loadedScript.params,
          device_ids: [...loadedScript.targets.map((t) => t.device_id), deviceId],
        })
      }
      const cmdOverride = command.trim() === current.command.trim() ? '' : command.trim()
      const cwdOverride = cwd.trim() === (current.cwd || '').trim() ? '' : cwd.trim()
      await updateScriptTarget(current.id, deviceId, {
        command_override: cmdOverride,
        cwd_override: cwdOverride,
      })

      if (current.kind === 'service') {
        const isActive =
          target && (target.status === 'running' || target.status === 'backoff' || target.status === 'restarting')
        if (isActive) {
          await restartScriptTarget(current.id, deviceId)
          toast.success('Saved device override & restarting service')
        } else {
          await startScriptTarget(current.id, deviceId)
          toast.success('Saved device override & starting service')
        }
      } else {
        await runOrPromptSavedTask(current, { successMsg: 'Saved device override & started script' })
      }
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Failed to save device override')
    } finally {
      setBusy(false)
    }
  }

  const handleSaveScriptMode = async (promoteOverrideToBase = false) => {
    if (!command.trim()) return
    const effectiveName = name.trim() || loadedScript?.name || ''
    if (!effectiveName) {
      setShowOptions(true)
      toast.error('Enter a script name')
      return
    }
    if (runMode === 'schedule' && !schedule.trim()) {
      toast.error('Enter a schedule (e.g. 15m, @daily, or 0 3 * * *)')
      return
    }
    setBusy(true)
    try {
      let saved: Script
      if (loadedScript) {
        const deviceIds = loadedScript.targets.some((t) => t.device_id === deviceId)
          ? loadedScript.targets.map((t) => t.device_id)
          : [...loadedScript.targets.map((t) => t.device_id), deviceId]
        // Keep the shared base command/cwd intact if this device has an override,
        // unless the user explicitly chose "Update base script".
        const preserveBase = hasSavedOverride && !promoteOverrideToBase
        saved = await updateScript(loadedScript.id, {
          name: effectiveName,
          kind: runMode === 'service' ? 'service' : 'task',
          command: preserveBase ? loadedScript.command : command.trim(),
          cwd: preserveBase ? loadedScript.cwd : cwd.trim() || undefined,
          stop_command: stopCommand.trim() || undefined,
          schedule: runMode === 'schedule' ? schedule.trim() : undefined,
          enabled: true,
          restart_policy: runMode === 'service' ? restartPolicy : 'never',
          kill_on_agent_exit: killOnAgentExit,
          on_disconnect: onDisconnect,
          timeout_sec: runMode === 'service' ? 0 : loadedScript.timeout_sec,
          confirm_before_run: runMode === 'service' ? false : loadedScript.confirm_before_run,
          exclusive: runMode === 'service' ? false : loadedScript.exclusive,
          params: runMode === 'service' ? [] : loadedScript.params,
          device_ids: deviceIds,
        })
        if (promoteOverrideToBase && hasSavedOverride) {
          saved = {
            ...saved,
            targets: saved.targets.map((t) =>
              t.device_id === deviceId ? { ...t, command_override: '', cwd_override: '' } : t
            ),
          }
          await updateScriptTarget(saved.id, deviceId, { command_override: '', cwd_override: '' })
        }
      } else {
        saved = await createScript({
          name: effectiveName,
          kind: runMode === 'service' ? 'service' : 'task',
          command: command.trim(),
          cwd: cwd.trim() || undefined,
          stop_command: stopCommand.trim() || undefined,
          schedule: runMode === 'schedule' ? schedule.trim() : undefined,
          enabled: true,
          restart_policy: runMode === 'service' ? restartPolicy : 'never',
          kill_on_agent_exit: killOnAgentExit,
          on_disconnect: onDisconnect,
          device_ids: [deviceId],
        })
      }

      if (runMode === 'service') {
        const curTarget = saved.targets.find((t) => t.device_id === deviceId)
        if (curTarget && (curTarget.status === 'running' || curTarget.status === 'backoff')) {
          await restartScriptTarget(saved.id, deviceId)
          toast.success(`Updated & restarting ${saved.name}`)
        } else {
          await startScriptTarget(saved.id, deviceId)
          toast.success(`Saved & started service ${saved.name}`)
        }
      } else {
        await runOrPromptSavedTask(saved, { successMsg: `Saved & ran ${saved.name}` })
      }
      applyScriptToForm(saved)
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Failed to save script')
    } finally {
      setBusy(false)
    }
  }

  const handleResetOverride = async () => {
    if (!loadedScript) return
    setBusy(true)
    try {
      await updateScriptTarget(loadedScript.id, deviceId, { command_override: '', cwd_override: '' })
      setCommand(loadedScript.command)
      setCwd(loadedScript.cwd || '')
      toast.success('Reset to base script')
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Failed to reset override')
    } finally {
      setBusy(false)
    }
  }

  const optionsExpanded = showOptions || runMode !== 'once' || saveToLibrary || Boolean(loadedScript)

  return (
    <Card className="gap-0 py-0">
      <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-2 border-b border-border/70 px-4 py-3 space-y-0">
        <div className="flex flex-wrap items-center gap-2">
          <CardTitle className="text-sm">Run script</CardTitle>
          {hasSavedOverride && (
            <Badge variant="info" className="text-[10px]">
              Device override
            </Badge>
          )}
          {isTower && (
            <Tabs
              value={runMode}
              onValueChange={(v) => {
                const nextMode = v as RunMode
                setRunMode(nextMode)
                if (!loadedScript) {
                  setKillOnAgentExit(nextMode !== 'service')
                }
                if (nextMode !== 'once') setShowOptions(true)
              }}
            >
              <TabsList>
                <TabsTrigger value="once" className="px-2.5 text-xs">
                  Run once
                </TabsTrigger>
                <TabsTrigger value="service" className="px-2.5 text-xs">
                  Service
                </TabsTrigger>
                <TabsTrigger value="schedule" className="px-2.5 text-xs">
                  Schedule
                </TabsTrigger>
              </TabsList>
            </Tabs>
          )}
        </div>

        <div className="flex flex-wrap items-center gap-2 w-full sm:w-auto">
          {isTower && savedScripts.length > 0 && (
            <NativeSelect
              aria-label="Load saved script"
              value={selectedScriptId}
              onChange={(e) => {
                const next = savedScripts.find((s) => s.id === e.target.value) ?? null
                applyScriptToForm(next)
              }}
              className="h-7 text-xs w-full sm:w-auto sm:min-w-44"
            >
              <NativeSelectOption value="">Quick script (ad-hoc)</NativeSelectOption>
              {savedScripts.map((sc) => (
                <NativeSelectOption key={sc.id} value={sc.id}>
                  {sc.name} ({sc.kind})
                </NativeSelectOption>
              ))}
            </NativeSelect>
          )}
          {hasSavedOverride && (
            <Button
              type="button"
              variant="ghost"
              size="sm"
              className="h-7 px-2 text-xs"
              onClick={() => void handleResetOverride()}
              disabled={busy}
            >
              <RotateCcw className="h-3 w-3 mr-1" />
              Reset
            </Button>
          )}
          <Button
            type="button"
            variant={optionsExpanded ? 'secondary' : 'ghost'}
            size="sm"
            className="h-7 px-2 text-xs"
            onClick={() => setShowOptions((v) => !v)}
          >
            <SlidersHorizontal className="h-3.5 w-3.5 mr-1" />
            Options
          </Button>
        </div>
      </CardHeader>

      <CardContent className="p-4 space-y-3">
        <Textarea
          aria-label="Shell script"
          placeholder={'Type a command or multi-line shell script (Ctrl+Enter to run)…'}
          value={command}
          onChange={(e) => setCommand(e.target.value)}
          onKeyDown={(e) => {
            if ((e.metaKey || e.ctrlKey) && e.key === 'Enter' && runMode === 'once') {
              e.preventDefault()
              void handleRunAdhocOrOnce()
            }
          }}
          className="font-mono text-xs min-h-20"
        />

        {optionsExpanded && (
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

              {isTower && (runMode !== 'once' || saveToLibrary || loadedScript) && (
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

              {isTower && runMode === 'schedule' && (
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

            {isTower && runMode === 'service' && (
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
              {isTower && runMode === 'once' && !loadedScript && (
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
        )}

        <div className="flex flex-wrap items-center justify-between gap-2">
          <span className="text-[11px] text-muted-foreground">
            {runMode === 'once' ? 'Ctrl/Cmd + Enter to run' : 'Runs as a master-managed script on this device'}
          </span>

          <div className="flex flex-wrap items-center gap-2">
            {loadedScript && scriptEdited && !modeChanged && isTower ? (
              <>
                {runMode === 'once' && (
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    disabled={busy || !command.trim()}
                    onClick={() => void handleRunAdhocOrOnce()}
                  >
                    <Play className="h-3.5 w-3.5 mr-1.5" />
                    Run once with edits
                  </Button>
                )}
                <Button
                  type="button"
                  size="sm"
                  disabled={busy || !command.trim()}
                  onClick={() => void handleSaveOverrideAndRun()}
                >
                  {busy ? (
                    <Loader2 className="h-3.5 w-3.5 mr-1.5 animate-spin" />
                  ) : (
                    <Save className="h-3.5 w-3.5 mr-1.5" />
                  )}
                  {runMode === 'service' ? 'Save device override & apply' : 'Save override & run'}
                </Button>
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  disabled={busy || !command.trim()}
                  onClick={() => void handleSaveScriptMode(true)}
                >
                  Update base script
                </Button>
              </>
            ) : runMode === 'once' ? (
              <Button
                type="button"
                size="sm"
                disabled={busy || !command.trim()}
                onClick={() => void handleRunAdhocOrOnce()}
              >
                {busy ? (
                  <Loader2 className="h-3.5 w-3.5 mr-1.5 animate-spin" />
                ) : (
                  <Play className="h-3.5 w-3.5 mr-1.5" />
                )}
                {saveToLibrary && !loadedScript ? 'Save & Run' : 'Run'}
              </Button>
            ) : (
              <Button
                type="button"
                size="sm"
                disabled={busy || !command.trim()}
                onClick={() => void handleSaveScriptMode()}
              >
                {busy ? (
                  <Loader2 className="h-3.5 w-3.5 mr-1.5 animate-spin" />
                ) : (
                  <Play className="h-3.5 w-3.5 mr-1.5" />
                )}
                {runMode === 'service' ? 'Save & Start Service' : 'Save Schedule & Run'}
              </Button>
            )}
          </div>
        </div>
      </CardContent>

      <RunScriptDialog
        open={pendingRun !== null}
        onOpenChange={(open) => {
          if (!open) setPendingRun(null)
        }}
        script={pendingRun?.script ?? null}
        deviceIds={[deviceId]}
        targetLabel="this device"
        commandOverride={pendingRun?.commandOverride}
        onConfirm={async (params) => {
          if (!pendingRun) return
          try {
            await executeSavedTaskRun(pendingRun.script, {
              params,
              commandOverride: pendingRun.commandOverride,
              cwdOverride: pendingRun.cwdOverride,
              successMsg: pendingRun.successMsg,
            })
          } catch (err) {
            toast.error(err instanceof Error ? err.message : 'Failed to run script')
          }
        }}
      />
    </Card>
  )
}
