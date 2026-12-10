import type { LogEntry } from '@/shared/tower'
import { Badge } from '@/ui/badge'

const LEVELS = ['debug', 'info', 'warn', 'error'] as const

/** A compact read-out of the loaded lines: PocketBase-style totals, without a chart dependency. */
export function LogActivity({ entries }: { entries: LogEntry[] }) {
  const counts = Object.fromEntries(LEVELS.map((level) => [level, 0])) as Record<(typeof LEVELS)[number], number>
  let spans = 0
  const hourly = new Map<string, number>()
  for (const entry of entries) {
    counts[entry.level] = (counts[entry.level] ?? 0) + 1
    if (entry.kind === 'span') spans += 1
    const time = new Date(entry.time)
    if (!Number.isNaN(time.getTime())) {
      const bucket = `${time.toISOString().slice(0, 13)}:00`
      hourly.set(bucket, (hourly.get(bucket) ?? 0) + 1)
    }
  }
  const maxHour = Math.max(1, ...hourly.values())
  const busiest = [...hourly.entries()]
    .sort((a, b) => b[1] - a[1] || b[0].localeCompare(a[0]))
    .slice(0, 12)
    .reverse()

  return (
    <div className="space-y-4 p-4 md:p-6">
      <div className="flex flex-wrap items-center gap-2 text-sm">
        <span className="text-muted-foreground">{entries.length} lines shown</span>
        <span className="text-muted-foreground">· {spans} spans</span>
        {LEVELS.map((level) => (
          <Badge key={level} variant={level === 'error' ? 'destructive' : level === 'warn' ? 'warning' : 'secondary'}>
            {level} {counts[level]}
          </Badge>
        ))}
      </div>
      {busiest.length > 0 && (
        <div className="rounded border bg-card p-3">
          <p className="mb-2 text-xs text-muted-foreground">Lines per hour (loaded page)</p>
          <div className="flex h-24 items-end gap-1">
            {busiest.map(([hour, count]) => (
              <div key={hour} className="flex min-w-0 flex-1 flex-col items-center gap-1" title={`${hour}: ${count}`}>
                <div
                  className="w-full rounded-t bg-primary"
                  style={{ height: `${Math.max(4, (count / maxHour) * 88)}px` }}
                />
                <span className="w-full truncate text-center text-[9px] text-muted-foreground">
                  {hour.slice(11, 13)}
                </span>
              </div>
            ))}
          </div>
        </div>
      )}
    </div>
  )
}
