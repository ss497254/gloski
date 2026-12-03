import type { LogEntry } from '@/shared/tower'
import { Badge } from '@/ui/badge'
import { formatLogTime, levelLabel, levelVariant } from '../lib/logs'

/** A small waterfall of spans for one trace, inspired by PocketBase's trace detail. */
export function LogTrace({ entries }: { entries: LogEntry[] }) {
  const spans = entries
    .filter((entry) => entry.kind === 'span')
    .sort((a, b) => new Date(a.time).getTime() - new Date(b.time).getTime() || a.id - b.id)
  if (spans.length === 0) {
    return <p className="p-6 text-sm text-muted-foreground">No spans for this trace yet.</p>
  }
  const maxMs = Math.max(1, ...spans.map((span) => Number(span.attrs?.ms ?? 0)))
  return (
    <div className="overflow-auto p-4 md:p-6">
      <div className="min-w-[420px] space-y-1">
        {spans.map((span) => {
          const ms = Number(span.attrs?.ms ?? 0)
          const op = String(span.attrs?.op ?? span.msg)
          const status = span.attrs?.status
          const error = span.attrs?.error
          return (
            <div key={span.id} className="rounded border bg-card p-2 text-xs">
              <div className="flex items-center gap-2">
                <Badge variant={levelVariant[span.level] ?? 'secondary'} className="text-[10px]">
                  {levelLabel[span.level] ?? span.level}
                </Badge>
                <span className="min-w-0 flex-1 truncate font-mono">{op}</span>
                <span className="shrink-0 tabular-nums text-muted-foreground">{ms} ms</span>
                {status !== undefined && <span className="shrink-0 text-muted-foreground">HTTP {String(status)}</span>}
              </div>
              <div className="mt-1 flex items-center gap-2">
                <span className="w-20 shrink-0 text-muted-foreground">{formatLogTime(span.time)}</span>
                <div className="h-2 flex-1 rounded bg-muted">
                  <div
                    className={span.level === 'error' ? 'h-2 rounded bg-destructive' : 'h-2 rounded bg-primary'}
                    style={{ width: `${Math.max(2, Math.round((ms / maxMs) * 100))}%` }}
                  />
                </div>
              </div>
              {error !== undefined && <p className="mt-1 break-all text-destructive">{String(error)}</p>}
              <p className="mt-1 truncate font-mono text-[10px] text-muted-foreground">
                span {span.span_id || '—'}
                {span.attrs?.parent_span_id ? ` ← ${String(span.attrs.parent_span_id)}` : ''}
              </p>
            </div>
          )
        })}
      </div>
    </div>
  )
}
