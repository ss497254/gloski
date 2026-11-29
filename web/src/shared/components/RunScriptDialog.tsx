import type { Script } from '@/shared/tower'
import { Alert, AlertDescription } from '@/ui/alert'
import { Button } from '@/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/ui/dialog'
import { Input } from '@/ui/input'
import { Label } from '@/ui/label'
import { AlertTriangle, Loader2, Play } from 'lucide-react'
import { useEffect, useState, type FormEvent } from 'react'

interface RunScriptDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  script: Script | null
  deviceIds: string[]
  targetLabel: string
  commandOverride?: string
  /** Returns whether the run was accepted; the dialog stays open on false so parameters can be corrected. */
  onConfirm: (params: Record<string, string>) => Promise<boolean>
}

export function RunScriptDialog({
  open,
  onOpenChange,
  script,
  deviceIds,
  targetLabel,
  commandOverride,
  onConfirm,
}: RunScriptDialogProps) {
  const [values, setValues] = useState<Record<string, string>>({})
  const [running, setRunning] = useState(false)

  useEffect(() => {
    if (!open || !script) return
    const next: Record<string, string> = {}
    for (const p of script.params ?? []) {
      next[p.name] = p.default ?? ''
    }
    setValues(next)
  }, [open, script])

  if (!script) return null

  const params = script.params ?? []
  const missingRequired = params.some((p) => p.required && !(values[p.name] ?? '').trim())
  const previewCommand = commandOverride?.trim() || script.command

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault()
    if (missingRequired) return
    setRunning(true)
    try {
      if (await onConfirm(values)) onOpenChange(false)
    } finally {
      setRunning(false)
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>Run {script.name}</DialogTitle>
          <DialogDescription>
            Target: {targetLabel} ({deviceIds.length} device{deviceIds.length === 1 ? '' : 's'})
          </DialogDescription>
        </DialogHeader>

        <form onSubmit={(e) => void handleSubmit(e)} className="space-y-4">
          {script.confirm_before_run && (
            <Alert variant="destructive">
              <AlertTriangle />
              <AlertDescription>
                This script requires confirmation before running across {targetLabel}.
              </AlertDescription>
            </Alert>
          )}

          <div className="rounded-md border bg-muted/40 px-3 py-2 font-mono text-xs break-all">{previewCommand}</div>

          {params.length > 0 && (
            <div className="space-y-3">
              <p className="text-xs text-muted-foreground">
                Parameters are passed safely as <code className="font-mono">$GLOSKI_PARAM_&lt;NAME&gt;</code>{' '}
                environment variables.
              </p>
              {params.map((p) => (
                <div key={p.name} className="space-y-1.5">
                  <Label htmlFor={`run-param-${p.name}`}>
                    {p.label || p.name}{' '}
                    <span className="font-mono text-xs text-muted-foreground">($GLOSKI_PARAM_{p.name})</span>
                    {p.required && <span className="text-destructive"> *</span>}
                  </Label>
                  <Input
                    id={`run-param-${p.name}`}
                    value={values[p.name] ?? ''}
                    onChange={(e) => setValues((prev) => ({ ...prev, [p.name]: e.target.value }))}
                    placeholder={p.default ? `Default: ${p.default}` : 'Enter value'}
                    required={p.required}
                  />
                </div>
              ))}
            </div>
          )}

          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button type="submit" disabled={running || missingRequired}>
              {running ? <Loader2 className="mr-2 h-4 w-4 animate-spin" /> : <Play className="mr-2 h-4 w-4" />}
              Run now
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
