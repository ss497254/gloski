import { diagnoseDevice } from '@/shared/tower/client'
import { HealthActionButton, StatusMark } from '@/shared/components'
import { copyText } from '@/shared/lib/clipboard'
import { diagnosisAlertClass, statusTone } from '@/shared/lib/status'
import { cn } from '@/shared/lib/utils'
import type { Diagnosis, DiagnosisStep } from '@/shared/tower/types'
import { Alert, AlertDescription } from '@/ui/alert'
import { Button } from '@/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/ui/dialog'
import { Spinner } from '@/ui/spinner'
import { Copy, RefreshCw } from 'lucide-react'
import { useCallback, useEffect, useState } from 'react'

function StepRow({
  step,
  showAdvice,
  onActed,
}: {
  step: DiagnosisStep
  showAdvice: boolean
  onActed?: () => void | Promise<void>
}) {
  return (
    <li className={cn('flex gap-3 py-2.5', step.status === 'skipped' && 'opacity-60')}>
      <StatusMark tone={statusTone(step.status)} className="mt-0.5" />
      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-baseline gap-x-2">
          <span className="text-sm font-medium text-foreground">{step.title}</span>
          <span className="text-[10px] uppercase tracking-wider text-muted-foreground">{step.status}</span>
        </div>
        <p className="text-sm text-muted-foreground">{step.summary}</p>
        {step.detail && (
          <pre className="mt-1 max-h-28 overflow-auto whitespace-pre-wrap break-words rounded bg-muted/50 px-2 py-1 font-mono text-[11px] text-muted-foreground">
            {step.detail}
          </pre>
        )}
        {showAdvice && step.advice && <p className="mt-1 text-xs text-foreground/80">{step.advice}</p>}
        {step.action && (
          <div className="mt-1.5">
            <HealthActionButton action={step.action} onDone={onActed} />
          </div>
        )}
      </div>
    </li>
  )
}

interface DiagnoseDialogProps {
  deviceId: string
  deviceName: string
  open: boolean
  onOpenChange: (open: boolean) => void
}

export function DiagnoseDialog({ deviceId, deviceName, open, onOpenChange }: DiagnoseDialogProps) {
  const [loading, setLoading] = useState(false)
  const [result, setResult] = useState<Diagnosis | null>(null)
  const [error, setError] = useState<string | null>(null)

  const run = useCallback(async () => {
    setLoading(true)
    setError(null)
    try {
      setResult(await diagnoseDevice(deviceId))
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Diagnosis failed')
    } finally {
      setLoading(false)
    }
  }, [deviceId])

  useEffect(() => {
    if (!open) return
    setResult(null)
    void run()
  }, [open, run])

  const copyReport = async () => {
    if (!result) return
    const lines = [
      `Diagnosis for ${result.device}`,
      `${result.status}: ${result.headline}`,
      ...(result.advice ? [result.advice] : []),
      `Generated: ${result.generated_at}`,
      '',
      'Steps:',
      ...result.steps.map(
        (step) => `[${step.status}] ${step.title}: ${step.summary}${step.detail ? `\n    ${step.detail}` : ''}`
      ),
    ]
    await copyText(lines.join('\n'), 'Report copied', 'Could not copy the report')
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>Diagnose {deviceName}</DialogTitle>
          <DialogDescription>
            Walks the chain from the master to the agent and stops at the first broken link.
          </DialogDescription>
        </DialogHeader>

        {loading && (
          <Alert role="status" className="text-sm text-muted-foreground">
            <Spinner />
            <AlertDescription>Checking Tailscale, SSH and the agent…</AlertDescription>
          </Alert>
        )}

        {error && !loading && (
          <Alert variant="destructive">
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        )}

        {result && !loading && (
          <div className="space-y-4">
            <Alert
              role={result.status === 'warning' || result.status === 'critical' ? 'alert' : 'status'}
              variant={
                result.status === 'critical' ? 'destructive' : result.status === 'warning' ? 'warning' : 'default'
              }
              className={cn('items-start', diagnosisAlertClass[result.status])}
            >
              <StatusMark tone={statusTone(result.status)} className="mt-0.5 size-5" />
              <div className="min-w-0">
                <p className="text-sm font-medium text-foreground">{result.headline}</p>
                {result.advice && <p className="mt-1 text-sm text-muted-foreground">{result.advice}</p>}
              </div>
            </Alert>

            <ul className="divide-y divide-border/70 rounded-md border border-border">
              {result.steps.map((step) => (
                <StepRow
                  key={step.key}
                  step={step}
                  showAdvice={step.summary !== result.headline}
                  onActed={() => void run()}
                />
              ))}
            </ul>
          </div>
        )}

        <DialogFooter>
          <Button variant="ghost" onClick={() => void copyReport()} disabled={!result}>
            <Copy className="mr-2 h-4 w-4" />
            Copy report
          </Button>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            Close
          </Button>
          <Button onClick={() => void run()} disabled={loading}>
            <RefreshCw className={cn('mr-2 h-4 w-4', loading && 'animate-spin')} />
            Run again
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
