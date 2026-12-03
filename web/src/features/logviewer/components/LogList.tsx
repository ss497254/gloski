import { cn } from '@/shared/lib/utils'
import type { LogEntry } from '@/shared/tower'
import { Badge } from '@/ui/badge'
import { Spinner } from '@/ui/spinner'
import { useVirtualizer } from '@tanstack/react-virtual'
import { useEffect, useRef } from 'react'
import { formatLogTime, inlineAttrs, levelLabel, levelVariant, logOrigin } from '../lib/logs'

interface LogListProps {
  entries: LogEntry[]
  deviceNames: Map<string, string>
  hasOlder: boolean
  loadingOlder: boolean
  onLoadOlder: () => void
  onSelect: (entry: LogEntry) => void
}

/**
 * The log lines, newest first. Only the rows on screen are in the DOM
 * (TanStack Virtual), so thousands of loaded lines stay smooth; scrolling near
 * the end asks for older ones.
 */
export function LogList({ entries, deviceNames, hasOlder, loadingOlder, onLoadOlder, onSelect }: LogListProps) {
  const scrollRef = useRef<HTMLDivElement>(null)
  const virtualizer = useVirtualizer({
    count: entries.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => 36,
    overscan: 20,
    // Keyed by id so measured heights survive new lines arriving on top.
    getItemKey: (index) => entries[index].id,
  })
  const rows = virtualizer.getVirtualItems()
  const lastIndex = rows.length > 0 ? rows[rows.length - 1].index : -1

  useEffect(() => {
    if (hasOlder && !loadingOlder && lastIndex >= entries.length - 30) onLoadOlder()
  }, [hasOlder, loadingOlder, lastIndex, entries.length, onLoadOlder])

  const now = new Date()
  return (
    <div ref={scrollRef} className="h-full overflow-auto" data-testid="log-list">
      <div className="relative w-full" style={{ height: virtualizer.getTotalSize() }}>
        {rows.map((row) => {
          const entry = entries[row.index]
          const attrs = inlineAttrs(entry.attrs)
          return (
            <button
              key={row.key}
              ref={virtualizer.measureElement}
              data-index={row.index}
              type="button"
              onClick={() => onSelect(entry)}
              style={{ transform: `translateY(${row.start}px)` }}
              className={cn(
                'absolute left-0 top-0 w-full border-b px-4 py-1.5 text-left font-mono text-xs md:px-6',
                'grid grid-cols-[auto_auto_1fr] items-baseline gap-x-3 gap-y-0.5 md:grid-cols-[9.5rem_3.5rem_11rem_1fr]',
                'hover:bg-accent/60 focus-visible:bg-accent focus-visible:outline-none',
                entry.level === 'error' && 'bg-destructive/5',
                entry.level === 'warn' && 'bg-warning/5'
              )}
            >
              <span className="text-muted-foreground whitespace-nowrap" title={new Date(entry.time).toLocaleString()}>
                {formatLogTime(entry.time, now)}
              </span>
              <Badge variant={levelVariant[entry.level] ?? 'secondary'} className="justify-self-start text-[10px]">
                {levelLabel[entry.level] ?? entry.level}
              </Badge>
              <span className="truncate text-muted-foreground">{logOrigin(entry, deviceNames)}</span>
              {/* On a phone the message takes its own line under the three labels. */}
              <span className="col-span-3 min-w-0 truncate md:col-span-1">
                {entry.code && <span className="mr-2 font-mono text-warning">{entry.code}</span>}
                <span className="text-foreground">{entry.msg}</span>
                {attrs && <span className="ml-3 text-muted-foreground">{attrs}</span>}
              </span>
            </button>
          )
        })}
      </div>
      {loadingOlder && (
        <div className="flex items-center justify-center gap-2 py-3 text-xs text-muted-foreground">
          <Spinner className="size-3" /> Loading older lines
        </div>
      )}
      {!hasOlder && entries.length > 0 && (
        <p className="py-3 text-center text-xs text-muted-foreground">No older lines. Logs are kept for 7 days.</p>
      )}
    </div>
  )
}
