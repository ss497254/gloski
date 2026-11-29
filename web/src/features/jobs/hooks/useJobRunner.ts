import { useDevice } from '@/shared/context'
import {
  createScript,
  runScript,
  updateScriptTarget,
  useScriptLibrary,
  type DisconnectOverride,
  type RestartPolicy,
  type Script,
} from '@/shared/tower'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { toast } from 'sonner'
import { useJobs } from '../context'
import {
  applyService,
  createScriptFromForm,
  saveDeviceOverride,
  updateScriptFromForm,
  type ScriptFormValues,
} from '../lib/saved-script'
import { errorText, needsRunDialog, reportRunResult, scriptRunMode, type RunMode } from '../lib/script-run'

/** A saved task waiting on the run dialog (parameters or confirmation). */
interface PendingRun {
  script: Script
  commandOverride?: string
  cwdOverride?: string
  successMsg: string
}

/**
 * State and actions of the device command runner. One form serves three jobs:
 * running a new command, saving it as a task, service or schedule, and editing
 * a saved script (for every device, or as an override for this one).
 */
export function useJobRunner() {
  const { deviceId } = useDevice()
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
  const [pendingRun, setPendingRun] = useState<PendingRun | null>(null)
  // State updates are not a lock: a second Enter before the re-render could
  // otherwise start the same command twice or save the same script twice.
  const actionInFlight = useRef(false)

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
      const mode = scriptRunMode(sc)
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
  const loadedMode = loadedScript ? scriptRunMode(loadedScript) : null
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
    return reportRunResult(results, sc.name, { successMsg: options?.successMsg, onStarted: selectJob })
  }

  const runOrPromptSavedTask = async (
    sc: Script,
    options?: { commandOverride?: string; cwdOverride?: string; successMsg?: string }
  ) => {
    if (needsRunDialog(sc)) {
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

  const run = async () => {
    if (!command.trim() || actionInFlight.current) return
    actionInFlight.current = true
    setBusy(true)
    try {
      if (saveToLibrary && !loadedScript) {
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
        // Adopt the saved script before starting it: if the start fails, the
        // form still refers to the script instead of creating it again.
        applyScriptToForm(created)
        const results = await runScript(created.id, [deviceId])
        const first = results[0]
        if (!first || first.status !== 'running') {
          toast.error(first?.error || `Saved ${created.name}, but failed to start`)
          return
        }
        if (first.job_id) selectJob(first.job_id)
        toast.success(`Saved & started ${created.name}`)
        return
      }

      if (loadedScript) {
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
        detach: !killOnAgentExit,
        stop_command: stopCommand.trim() || undefined,
        on_disconnect: onDisconnect,
      })
      if (job) {
        toast.success('Script started')
      }
    } catch (err) {
      toast.error(errorText(err, 'Failed to run script'))
    } finally {
      actionInFlight.current = false
      setBusy(false)
    }
  }

  const saveOverrideAndRun = async () => {
    if (!loadedScript || !command.trim() || actionInFlight.current) return
    actionInFlight.current = true
    setBusy(true)
    try {
      const current = await saveDeviceOverride(loadedScript, deviceId, command, cwd)
      if (current.kind === 'service') {
        const outcome = await applyService(current.id, deviceId)
        toast.success(
          outcome === 'restarted'
            ? 'Saved device override & restarting service'
            : 'Saved device override & starting service'
        )
      } else {
        await runOrPromptSavedTask(current, { successMsg: 'Saved device override & started script' })
      }
    } catch (err) {
      toast.error(errorText(err, 'Failed to save device override'))
    } finally {
      actionInFlight.current = false
      setBusy(false)
    }
  }

  const saveScript = async (promoteOverrideToBase = false) => {
    if (!command.trim() || actionInFlight.current) return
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
    actionInFlight.current = true
    setBusy(true)
    try {
      const form: ScriptFormValues = {
        name: effectiveName,
        command,
        cwd,
        runMode,
        schedule,
        restartPolicy,
        killOnAgentExit,
        onDisconnect,
        stopCommand,
      }
      const saved = loadedScript
        ? await updateScriptFromForm(form, loadedScript, deviceId, {
            // Keep the shared command intact if this device has an override,
            // unless the user explicitly chose "Update base script".
            keepBase: hasSavedOverride && !promoteOverrideToBase,
            clearOverride: hasSavedOverride && promoteOverrideToBase,
          })
        : await createScriptFromForm(form, deviceId)

      // Adopt the saved script first, so a failed start cannot leave the form
      // looking new and make the next click create a duplicate.
      applyScriptToForm(saved)
      if (runMode === 'service') {
        const outcome = await applyService(saved.id, deviceId)
        toast.success(
          outcome === 'restarted' ? `Updated & restarting ${saved.name}` : `Saved & started service ${saved.name}`
        )
      } else {
        await runOrPromptSavedTask(saved, { successMsg: `Saved & ran ${saved.name}` })
      }
    } catch (err) {
      toast.error(errorText(err, 'Failed to save script'))
    } finally {
      actionInFlight.current = false
      setBusy(false)
    }
  }

  const resetOverride = async () => {
    if (!loadedScript) return
    setBusy(true)
    try {
      await updateScriptTarget(loadedScript.id, deviceId, { command_override: '', cwd_override: '' })
      setCommand(loadedScript.command)
      setCwd(loadedScript.cwd || '')
      toast.success('Reset to base script')
    } catch (err) {
      toast.error(errorText(err, 'Failed to reset override'))
    } finally {
      setBusy(false)
    }
  }

  const selectScript = (id: string) => applyScriptToForm(savedScripts.find((s) => s.id === id) ?? null)

  /** Switching mode on a new command picks that mode's usual defaults. */
  const changeRunMode = (next: RunMode) => {
    setRunMode(next)
    if (!loadedScript) setKillOnAgentExit(next !== 'service')
    if (next !== 'once') setShowOptions(true)
  }

  const confirmPendingRun = async (params: Record<string, string>): Promise<boolean> => {
    if (!pendingRun) return false
    try {
      return await executeSavedTaskRun(pendingRun.script, {
        params,
        commandOverride: pendingRun.commandOverride,
        cwdOverride: pendingRun.cwdOverride,
        successMsg: pendingRun.successMsg,
      })
    } catch (err) {
      toast.error(errorText(err, 'Failed to run script'))
      return false
    }
  }

  return {
    deviceId,
    // fields
    name,
    setName,
    command,
    setCommand,
    cwd,
    setCwd,
    runMode,
    changeRunMode,
    schedule,
    setSchedule,
    restartPolicy,
    setRestartPolicy,
    killOnAgentExit,
    setKillOnAgentExit,
    onDisconnect,
    setOnDisconnect,
    stopCommand,
    setStopCommand,
    saveToLibrary,
    setSaveToLibrary,
    optionsExpanded: showOptions || runMode !== 'once' || saveToLibrary || Boolean(loadedScript),
    toggleOptions: () => setShowOptions((v) => !v),
    // saved scripts
    savedScripts,
    selectedScriptId,
    selectScript,
    loadedScript,
    hasSavedOverride,
    scriptEdited,
    modeChanged,
    // actions
    busy,
    run,
    saveOverrideAndRun,
    saveScript,
    resetOverride,
    pendingRun,
    clearPendingRun: () => setPendingRun(null),
    confirmPendingRun,
  }
}

export type JobRunner = ReturnType<typeof useJobRunner>
