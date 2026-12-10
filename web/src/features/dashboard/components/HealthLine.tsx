import { HealthActionButton, StatusMark } from '@/shared/components'
import { statusTone } from '@/shared/lib/status'
import { cn } from '@/shared/lib/utils'
import type { SelfTestLine } from '@/shared/tower/types'
import { CircleDashed } from 'lucide-react'

/**
 * One health check. A failure explained by a failed parent (hidden_by) is
 * shown muted and short, so the person fixes the root cause first.
 */
export function HealthLine({
  line,
  onDiagnose,
  onDone,
}: {
  line: SelfTestLine
  onDiagnose?: (deviceId: string) => void
  onDone?: () => void | Promise<void>
}) {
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
      <StatusMark tone={statusTone(line.status)} />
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
        {line.action && (line.status === 'warning' || line.status === 'critical') && (
          <div className="mt-1.5">
            <HealthActionButton action={line.action} onDiagnose={onDiagnose} onDone={onDone} />
          </div>
        )}
        {line.detail && (
          <pre className="mt-1 max-h-32 overflow-auto whitespace-pre-wrap break-words rounded bg-muted/50 px-2 py-1 font-mono text-[11px] text-muted-foreground">
            {line.detail}
          </pre>
        )}
      </div>
    </li>
  )
}
