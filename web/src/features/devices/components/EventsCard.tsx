import { HealthActionButton, StatusMark } from '@/shared/components'
import { formatRelativeTime } from '@/shared/lib/utils'
import { getDeviceEvents } from '@/shared/tower/client'
import type { DeviceEvent } from '@/shared/tower/types'
import { Card, CardHeader, CardTitle } from '@/ui/card'
import { History, Loader2, RefreshCw } from 'lucide-react'
import { useCallback, useEffect, useState } from 'react'
import { Button } from '@/ui/button'

/**
 * The device's event timeline (actions, failed tasks, deploys, failing
 * checks), newest first — the `kubectl describe` Events tail. Warning
 * events carry the fix button their reason needs.
 */
export function EventsCard({
  deviceId,
  deviceStatus,
  onDiagnose,
}: {
  deviceId: string
  deviceStatus: string
  onDiagnose?: (deviceId: string) => void
}) {
  const [events, setEvents] = useState<DeviceEvent[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')

  const load = useCallback(async () => {
    setLoading(true)
    try {
      setEvents(await getDeviceEvents(deviceId))
      setError('')
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not load events')
    } finally {
      setLoading(false)
    }
  }, [deviceId])

  useEffect(() => {
    void load()
  }, [load, deviceStatus])

  return (
    <Card className="gap-0 overflow-hidden py-0">
      <CardHeader className="flex flex-row items-center justify-between border-b border-border px-4 py-3">
        <CardTitle className="flex items-center gap-2 text-sm">
          <History className="size-4 text-muted-foreground" />
          Events
        </CardTitle>
        <Button variant="ghost" size="sm" onClick={() => void load()} disabled={loading}>
          {loading ? <Loader2 className="size-3.5 animate-spin" /> : <RefreshCw className="size-3.5" />}
          Refresh
        </Button>
      </CardHeader>
      <div className="divide-y divide-border/60">
        {error && <p className="px-4 py-3 text-xs text-destructive">{error}</p>}
        {!error &&
          events.map((event, index) => (
            <div key={`${event.reason}-${event.last_at}-${index}`} className="flex items-start gap-3 px-4 py-2.5 text-xs">
              <StatusMark tone={event.type === 'Warning' ? 'warning' : 'info'} className="mt-0.5" />
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-baseline gap-x-2">
                  <span className="font-medium text-foreground">{event.type}</span>
                  <span className="font-mono text-muted-foreground">{event.reason}</span>
                  {event.count > 1 && <span className="text-muted-foreground">×{event.count}</span>}
                </div>
                <p className="break-words text-muted-foreground">{event.message}</p>
                <p className="mt-0.5 text-[10px] text-muted-foreground/70">
                  {formatRelativeTime(event.last_at)} · {event.source}
                </p>
              </div>
              {event.action && (
                <HealthActionButton action={event.action} onDiagnose={onDiagnose} onDone={() => void load()} />
              )}
            </div>
          ))}
        {!error && !loading && events.length === 0 && (
          <p className="px-4 py-3 text-xs text-muted-foreground">No events recorded for this device yet.</p>
        )}
      </div>
    </Card>
  )
}
