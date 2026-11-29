import { Button } from '@/ui/button'
import { Loader2, Play, Save } from 'lucide-react'
import type { JobRunner } from '../hooks/useJobRunner'

/**
 * The runner's buttons. Which ones show depends on what is in the form: a new
 * command, a saved script, or a saved script that was edited for this device.
 */
export function JobFormActions({ runner }: { runner: JobRunner }) {
  const {
    busy,
    command,
    runMode,
    saveToLibrary,
    loadedScript,
    scriptEdited,
    modeChanged,
    run,
    saveOverrideAndRun,
    saveScript,
  } = runner

  return (
    <div className="flex flex-wrap items-center gap-2">
      {loadedScript && scriptEdited && !modeChanged ? (
        <>
          {runMode === 'once' && (
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={busy || !command.trim()}
              onClick={() => void run()}
            >
              <Play className="h-3.5 w-3.5 mr-1.5" />
              Run once with edits
            </Button>
          )}
          <Button type="button" size="sm" disabled={busy || !command.trim()} onClick={() => void saveOverrideAndRun()}>
            {busy ? <Loader2 className="h-3.5 w-3.5 mr-1.5 animate-spin" /> : <Save className="h-3.5 w-3.5 mr-1.5" />}
            {runMode === 'service' ? 'Save device override & apply' : 'Save override & run'}
          </Button>
          <Button
            type="button"
            variant="ghost"
            size="sm"
            disabled={busy || !command.trim()}
            onClick={() => void saveScript(true)}
          >
            Update base script
          </Button>
        </>
      ) : runMode === 'once' ? (
        <Button type="button" size="sm" disabled={busy || !command.trim()} onClick={() => void run()}>
          {busy ? <Loader2 className="h-3.5 w-3.5 mr-1.5 animate-spin" /> : <Play className="h-3.5 w-3.5 mr-1.5" />}
          {saveToLibrary && !loadedScript ? 'Save & Run' : 'Run'}
        </Button>
      ) : (
        <Button type="button" size="sm" disabled={busy || !command.trim()} onClick={() => void saveScript()}>
          {busy ? <Loader2 className="h-3.5 w-3.5 mr-1.5 animate-spin" /> : <Play className="h-3.5 w-3.5 mr-1.5" />}
          {runMode === 'service' ? 'Save & Start Service' : 'Save Schedule & Run'}
        </Button>
      )}
    </div>
  )
}
