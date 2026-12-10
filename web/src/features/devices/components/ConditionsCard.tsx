import { HealthActionButton, StatusMark, type StatusTone } from '@/shared/components'
import { formatRelativeTime } from '@/shared/lib/utils'
import { getDeviceConditions } from '@/shared/tower/client'
import type { DeviceCondition } from '@/shared/tower/types'
import { Card, CardHeader, CardTitle } from '@/ui/card'
import { Activity, Loader2 } from 'lucide-react'
import { useCallback, useEffect, useState } from 'react'

const toneByStatus: Record<DeviceCondition['status'], StatusTone> = {
  true: 'success',
  false: 'destructive',
  unknown: 'muted',
}

/**
 * The device's conditions, `kubectl describe node` style: one named
 * observation per row with its reason, message, since-when and fix
 * button. Refreshed when the device's connection status flips.
 */
export function ConditionsCard({
  deviceId,
  deviceStatus,
  onDiagnose,
}: {
  deviceId: string
  deviceStatus: string
  onDiagnose?: (deviceId: string) => void
}) {
  const [conditions, setConditions] = useState<DeviceCondition[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')

  const load = useCallback(async () => {
    try {
      setConditions(await getDeviceConditions(deviceId))
      setError('')
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not load conditions')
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
          <Activity className="size-4 text-muted-foreground" />
          Conditions
        </CardTitle>
        {loading && <Loader2 className="size-3.5 animate-spin text-muted-foreground" />}
      </CardHeader>
      <div className="divide-y divide-border/60">
        {error && <p className="px-4 py-3 text-xs text-destructive">{error}</p>}
        {!error &&
          conditions.map((cond) => (
            <div key={cond.type} className="flex flex-wrap items-start gap-3 px-4 py-2.5 text-xs">
              <StatusMark tone={toneByStatus[cond.status]} className="mt-0.5" />
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-baseline gap-x-2">
                  <span className="font-mono font-medium text-foreground">{cond.type}</span>
                  <span className="uppercase tracking-wider text-muted-foreground">{cond.status}</span>
                  <span className="font-mono text-muted-foreground">{cond.reason}</span>
                </div>
                <p className="text-muted-foreground">{cond.message}</p>
                <p className="mt-0.5 text-[10px] text-muted-foreground/70">
                  {cond.last_transition ? `since ${formatRelativeTime(cond.last_transition)} · ` : ''}
                  {cond.last_probe ? `probed ${formatRelativeTime(cond.last_probe)}` : ''}
                </p>
              </div>
              {cond.action && (
                <HealthActionButton action={cond.action} onDiagnose={onDiagnose} onDone={() => void load()} />
              )}
            </div>
          ))}
        {!error && !loading && conditions.length === 0 && (
          <p className="px-4 py-3 text-xs text-muted-foreground">No conditions reported.</p>
        )}
      </div>
    </Card>
  )
}
