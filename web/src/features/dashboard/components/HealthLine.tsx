import { cn } from '@/shared/lib/utils'
import type { DiagnosisStatus, SelfTestLine } from '@/shared/tower/types'
import { AlertTriangle, CheckCircle2, CircleDashed, XCircle } from 'lucide-react'

export function StatusIcon({ status }: { status: DiagnosisStatus }) {
  switch (status) {
    case 'ok':
      return <CheckCircle2 className="h-4 w-4 shrink-0 text-success" />
    case 'warning':
      return <AlertTriangle className="h-4 w-4 shrink-0 text-warning" />
    case 'critical':
      return <XCircle className="h-4 w-4 shrink-0 text-destructive" />
    default:
      return <CircleDashed className="h-4 w-4 shrink-0 text-muted-foreground/60" />
  }
}

/**
 * One health check. A failure explained by a failed parent (hidden_by) is
 * shown muted and short, so the person fixes the root cause first.
 */
export function HealthLine({ line }: { line: SelfTestLine }) {
  if (line.hidden_by) {
    return (
      <li className="flex gap-3 px-4 py-2 opacity-60">
        <CircleDashed className="h-4 w-4 shrink-0 text-muted-foreground/60" />
        <p className="min-w-0 text-sm text-muted-foreground">
          <span className="font-medium text-foreground">{line.title}</span>: fails because of{' '}
          <code className="font-mono text-xs">{line.hidden_by}</code> above; fix that first.
        </p>
      </li>
    )
  }
  return (
    <li className={cn('flex gap-3 px-4 py-3', line.status === 'skipped' && 'opacity-60')}>
      <StatusIcon status={line.status} />
      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-baseline gap-x-2">
          <span className="text-sm font-medium text-foreground">{line.title}</span>
          <span className="text-[10px] uppercase tracking-wider text-muted-foreground">{line.status}</span>
          {line.code && (line.status === 'warning' || line.status === 'critical') && (
            <code className="font-mono text-[10px] text-muted-foreground">{line.code}</code>
          )}
        </div>
        <p className="text-sm text-muted-foreground">{line.summary}</p>
        {line.advice && <p className="mt-0.5 text-sm text-foreground">What to do: {line.advice}</p>}
        {line.detail && (
          <pre className="mt-1 max-h-32 overflow-auto whitespace-pre-wrap break-words rounded bg-muted/50 px-2 py-1 font-mono text-[11px] text-muted-foreground">
            {line.detail}
          </pre>
        )}
      </div>
    </li>
  )
}
