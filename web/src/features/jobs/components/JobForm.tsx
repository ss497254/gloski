import { RunScriptDialog } from '@/shared/components'
import { Badge } from '@/ui/badge'
import { Button } from '@/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/ui/card'
import { NativeSelect, NativeSelectOption } from '@/ui/native-select'
import { Tabs, TabsList, TabsTrigger } from '@/ui/tabs'
import { Textarea } from '@/ui/textarea'
import { RotateCcw, SlidersHorizontal } from 'lucide-react'
import { useJobRunner } from '../hooks/useJobRunner'
import type { RunMode } from '../lib/script-run'
import { JobFormActions } from './JobFormActions'
import { JobFormOptions } from './JobFormOptions'

/** The command runner on a device's Jobs tab. State and actions live in `useJobRunner`. */
export function JobForm() {
  const runner = useJobRunner()
  const {
    deviceId,
    command,
    setCommand,
    runMode,
    changeRunMode,
    optionsExpanded,
    toggleOptions,
    savedScripts,
    selectedScriptId,
    selectScript,
    hasSavedOverride,
    busy,
    run,
    resetOverride,
    pendingRun,
    clearPendingRun,
    confirmPendingRun,
  } = runner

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
          {
            <Tabs value={runMode} onValueChange={(v) => changeRunMode(v as RunMode)}>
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
          }
        </div>

        <div className="flex flex-wrap items-center gap-2 w-full sm:w-auto">
          {savedScripts.length > 0 && (
            <div className="w-full sm:w-56">
              <NativeSelect
                aria-label="Load saved script"
                value={selectedScriptId}
                onChange={(e) => selectScript(e.target.value)}
                className="h-8 text-xs"
              >
                <NativeSelectOption value="">New command</NativeSelectOption>
                {savedScripts.map((sc) => (
                  <NativeSelectOption key={sc.id} value={sc.id}>
                    {sc.name} ({sc.kind})
                  </NativeSelectOption>
                ))}
              </NativeSelect>
            </div>
          )}
          {hasSavedOverride && (
            <Button
              type="button"
              variant="ghost"
              size="sm"
              className="h-7 px-2 text-xs"
              onClick={() => void resetOverride()}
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
            onClick={toggleOptions}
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
            if (!busy && (e.metaKey || e.ctrlKey) && e.key === 'Enter' && runMode === 'once') {
              e.preventDefault()
              void run()
            }
          }}
          className="font-mono text-xs min-h-20"
        />

        {optionsExpanded && <JobFormOptions runner={runner} />}

        <div className="flex flex-wrap items-center justify-between gap-2">
          <span className="text-[11px] text-muted-foreground">
            {runMode === 'once' ? 'Ctrl/Cmd + Enter to run' : 'Runs as a master-managed script on this device'}
          </span>
          <JobFormActions runner={runner} />
        </div>
      </CardContent>

      <RunScriptDialog
        open={pendingRun !== null}
        onOpenChange={(open) => {
          if (!open) clearPendingRun()
        }}
        script={pendingRun?.script ?? null}
        deviceIds={[deviceId]}
        targetLabel="this device"
        commandOverride={pendingRun?.commandOverride}
        onConfirm={confirmPendingRun}
      />
    </Card>
  )
}
