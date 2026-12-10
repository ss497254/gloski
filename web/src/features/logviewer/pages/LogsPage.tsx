import { EmptyState, PageLayout, SearchInput } from '@/shared/components'
import { useTower, type LogEntry } from '@/shared/tower'
import { Alert, AlertDescription } from '@/ui/alert'
import { Badge } from '@/ui/badge'
import { Button } from '@/ui/button'
import { NativeSelect, NativeSelectOption } from '@/ui/native-select'
import { Skeleton } from '@/ui/skeleton'
import { CircleAlert, Pause, Play, RefreshCw, ScrollText, X } from 'lucide-react'
import { useCallback, useEffect, useMemo, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { LogActivity } from '../components/LogActivity'
import { LogDetail } from '../components/LogDetail'
import { LogList } from '../components/LogList'
import { LogTrace } from '../components/LogTrace'
import { useLogs, type LogFilters } from '../hooks/useLogs'
import { logOrigin, sortByTime } from '../lib/logs'

const SEARCH_DELAY_MS = 300
const filterKeys = ['q', 'level', 'device', 'source', 'trace', 'kind', 'code'] as const
type FilterKey = (typeof filterKeys)[number]

/**
 * Every log line from the master and the agents in one list. Filters live in
 * the URL, so `/logs?trace=<id>` or `/logs?device=<id>` can be linked to.
 */
export function LogsPage() {
  const { devices } = useTower()
  const [params, setParams] = useSearchParams()
  const [live, setLive] = useState(true)
  const [selected, setSelected] = useState<LogEntry | null>(null)

  const filters: LogFilters = useMemo(
    () => ({
      q: params.get('q') ?? '',
      // "Actions and failures" is the useful default; debug is one click away.
      level: params.get('level') ?? 'info',
      device: params.get('device') ?? '',
      source: params.get('source') ?? '',
      trace: params.get('trace') ?? '',
      kind: params.get('kind') ?? '',
      code: params.get('code') ?? '',
    }),
    [params]
  )
  const { entries, loading, loadingOlder, hasOlder, error, refresh, loadOlder } = useLogs(filters, live)

  // The search box is typed into freely and applied after a short pause.
  const [search, setSearch] = useState(() => params.get('q') ?? '')

  const setFilter = useCallback(
    (changes: Partial<Record<FilterKey, string>>, replaceAll = false) => {
      if (replaceAll) setSearch(changes.q ?? '')
      setParams(
        (current) => {
          const next = replaceAll ? new URLSearchParams() : new URLSearchParams(current)
          for (const [key, value] of Object.entries(changes)) {
            if (value) next.set(key, value)
            else next.delete(key)
          }
          return next
        },
        { replace: true }
      )
    },
    [setParams]
  )

  useEffect(() => {
    if (search === (filters.q ?? '')) return
    const timer = setTimeout(() => setFilter({ q: search }), SEARCH_DELAY_MS)
    return () => clearTimeout(timer)
  }, [search, filters.q, setFilter])

  const shown = useMemo(() => sortByTime(entries), [entries])
  const deviceNames = useMemo(() => new Map(devices.map((device) => [device.id, device.name])), [devices])
  // Codes offered in the filter are the ones seen in the loaded lines, plus the
  // one in the URL, so the list never names a code that matches nothing.
  const codes = useMemo(() => {
    const seen = new Set(entries.map((entry) => entry.code).filter((code): code is string => !!code))
    if (filters.code) seen.add(filters.code)
    return [...seen].sort()
  }, [entries, filters.code])
  const filtered = filterKeys.some((key) => params.has(key))
  const view = params.get('view') ?? 'lines'
  const setView = (next: string) =>
    setParams(
      (current) => {
        const p = new URLSearchParams(current)
        p.set('view', next)
        return p
      },
      { replace: true }
    )
  // LogList's infinite-scroll effect depends on this callback's identity;
  // a fresh closure on every render re-triggers loadOlder constantly.
  const handleLoadOlder = useCallback(() => void loadOlder(), [loadOlder])

  return (
    <PageLayout
      title="Logs"
      description="What the master and every agent did, newest first. Open a line to follow its trace."
      noPadding
      className="flex flex-col overflow-hidden"
      actions={
        <>
          <Button
            variant={live ? 'secondary' : 'outline'}
            size="sm"
            onClick={() => setLive((on) => !on)}
            title={live ? 'New lines appear every few seconds' : 'The list only changes when you refresh'}
          >
            {live ? <Pause /> : <Play />}
            {live ? 'Live' : 'Paused'}
          </Button>
          <Button variant="outline" size="sm" onClick={() => void refresh()}>
            <RefreshCw /> <span className="hidden sm:inline">Refresh</span>
          </Button>
          <div className="flex gap-1">
            {(['lines', 'trace', 'metrics'] as const).map((item) => (
              <Button
                key={item}
                variant={view === item ? 'secondary' : 'outline'}
                size="sm"
                onClick={() => setView(item)}
              >
                {item === 'lines' ? 'Lines' : item === 'trace' ? 'Trace' : 'Metrics'}
              </Button>
            ))}
          </div>
        </>
      }
    >
      <div className="flex shrink-0 flex-wrap items-center gap-2 border-b px-4 py-2 md:px-6">
        <SearchInput
          value={search}
          onChange={setSearch}
          placeholder="Search messages and details"
          className="w-full sm:w-72"
        />
        <div className="w-full sm:w-52">
          <NativeSelect
            aria-label="Lowest level"
            value={filters.level}
            onChange={(e) => setFilter({ level: e.target.value })}
          >
            <NativeSelectOption value="debug">All levels</NativeSelectOption>
            <NativeSelectOption value="info">Info and above</NativeSelectOption>
            <NativeSelectOption value="warn">Warnings and errors</NativeSelectOption>
            <NativeSelectOption value="error">Errors only</NativeSelectOption>
          </NativeSelect>
        </div>
        <div className="w-full sm:w-52">
          <NativeSelect
            aria-label="Device"
            value={filters.device}
            onChange={(e) => setFilter({ device: e.target.value })}
          >
            <NativeSelectOption value="">All devices</NativeSelectOption>
            {devices.map((device) => (
              <NativeSelectOption key={device.id} value={device.id}>
                {device.name}
              </NativeSelectOption>
            ))}
          </NativeSelect>
        </div>
        <div className="w-full sm:w-52">
          <NativeSelect
            aria-label="Written by"
            value={filters.source}
            onChange={(e) => setFilter({ source: e.target.value })}
          >
            <NativeSelectOption value="">Master and agents</NativeSelectOption>
            <NativeSelectOption value="master">Master only</NativeSelectOption>
            <NativeSelectOption value="agent">Agents only</NativeSelectOption>
          </NativeSelect>
        </div>
        <div className="w-full sm:w-44">
          <NativeSelect aria-label="Kind" value={filters.kind} onChange={(e) => setFilter({ kind: e.target.value })}>
            <NativeSelectOption value="">Logs and spans</NativeSelectOption>
            <NativeSelectOption value="log">Logs only</NativeSelectOption>
            <NativeSelectOption value="span">Spans only</NativeSelectOption>
          </NativeSelect>
        </div>
        {codes.length > 0 && (
          <div className="w-full sm:w-52">
            <NativeSelect
              aria-label="Error code"
              value={filters.code}
              onChange={(e) => setFilter({ code: e.target.value, level: e.target.value ? 'debug' : filters.level })}
            >
              <NativeSelectOption value="">Any error code</NativeSelectOption>
              {codes.map((code) => (
                <NativeSelectOption key={code} value={code}>
                  {code}
                </NativeSelectOption>
              ))}
            </NativeSelect>
          </div>
        )}
        {filters.trace && (
          <Badge variant="info" className="gap-1 font-mono">
            trace {filters.trace.slice(0, 8)}
            <button type="button" aria-label="Stop following this trace" onClick={() => setFilter({ trace: '' })}>
              <X className="size-3" />
            </button>
          </Badge>
        )}
        {filters.code && (
          <Badge variant="warning" className="gap-1 font-mono">
            code {filters.code}
            <button type="button" aria-label="Show every error code" onClick={() => setFilter({ code: '' })}>
              <X className="size-3" />
            </button>
          </Badge>
        )}
        {filtered && (
          <Button variant="ghost" size="sm" onClick={() => setFilter({}, true)}>
            Clear filters
          </Button>
        )}
      </div>

      {error && entries.length > 0 && (
        <Alert variant="destructive" className="mx-4 mt-2 md:mx-6">
          <CircleAlert />
          <AlertDescription>{error}</AlertDescription>
        </Alert>
      )}

      <div className="min-h-0 flex-1">
        {loading ? (
          <div className="space-y-2 p-4 md:p-6">
            {Array.from({ length: 8 }, (_, index) => (
              <Skeleton key={index} className="h-6 w-full" />
            ))}
          </div>
        ) : error && entries.length === 0 ? (
          <EmptyState icon={ScrollText} variant="error" title="Logs could not be loaded" description={error} />
        ) : entries.length === 0 ? (
          <EmptyState
            icon={ScrollText}
            title="No log lines match"
            description={
              filtered
                ? 'Nothing was logged for these filters in the last 7 days. Try a lower level or clear the filters.'
                : 'Nothing has been logged yet.'
            }
          />
        ) : view === 'trace' ? (
          <LogTrace entries={shown} />
        ) : view === 'metrics' ? (
          <LogActivity entries={shown} />
        ) : (
          <LogList
            entries={shown}
            deviceNames={deviceNames}
            hasOlder={hasOlder}
            loadingOlder={loadingOlder}
            onLoadOlder={handleLoadOlder}
            onSelect={setSelected}
          />
        )}
      </div>

      <LogDetail
        entry={selected}
        origin={selected ? logOrigin(selected, deviceNames) : ''}
        onClose={() => setSelected(null)}
        onShowTrace={(trace) => {
          // A trace is short and spans levels and devices, so drop the other filters.
          setFilter({ trace, level: 'debug' }, true)
          setSelected(null)
        }}
        onShowDevice={(device) => {
          setFilter({ device })
          setSelected(null)
        }}
        onShowCode={(code) => {
          // Failures with one code are rare and often warnings: show every level.
          setFilter({ code, level: 'debug' })
          setSelected(null)
        }}
      />
    </PageLayout>
  )
}
