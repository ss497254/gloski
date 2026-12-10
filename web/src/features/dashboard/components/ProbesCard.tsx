import { StatusMark } from '@/shared/components'
import { formatRelativeTime } from '@/shared/lib/utils'
import { statusTone } from '@/shared/lib/status'
import { listProbes, runProbe } from '@/shared/tower/client'
import type { ProbeSummary } from '@/shared/tower/types'
import { Button } from '@/ui/button'
import { Card, CardHeader, CardTitle } from '@/ui/card'
import { Radar } from 'lucide-react'
import { useCallback, useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { toast } from 'sonner'

/**
 * Configured fleet probes with each device's latest result. Run now
 * re-checks one probe on one device (or all of them) instead of waiting
 * for the next interval; editing happens in Settings → Probes.
 */
export function ProbesCard() {
  const [probes, setProbes] = useState<ProbeSummary[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState('')

  const load = useCallback(async () => {
    try {
      setProbes(await listProbes())
      setError('')
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not load probes')
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  const run = async (key: string, checkId: string, deviceIds?: string[]) => {
    setBusy(key)
    try {
      const results = await runProbe(checkId, deviceIds)
      const failed = results.filter((r) => r.error || (r.status && r.status !== 'ok'))
      if (failed.length > 0) {
        toast.warning(
          `${failed.length} of ${results.length} device(s) not healthy: ${failed[0].error || failed[0].summary || failed[0].status}`
        )
      } else {
        toast.success(`Probe healthy on ${results.length} device(s)`)
      }
      await load()
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Probe run failed')
    } finally {
      setBusy('')
    }
  }

  return (
    <Card className="gap-0 overflow-hidden py-0">
      <CardHeader className="flex flex-row items-center justify-between border-b border-border px-4 py-3">
        <CardTitle className="flex items-center gap-2 text-sm">
          <Radar className="size-4 text-muted-foreground" />
          Probes
        </CardTitle>
        <Link to="/settings#setting-probes" className="text-xs text-muted-foreground hover:text-foreground">
          Edit in Settings →
        </Link>
      </CardHeader>
      <div className="divide-y divide-border/60">
        {error && <p className="px-4 py-3 text-xs text-destructive">{error}</p>}
        {!loading && !error && probes.length === 0 && (
          <p className="px-4 py-3 text-xs text-muted-foreground">
            No probes configured. Add one in{' '}
            <Link to="/settings#setting-probes" className="underline underline-offset-2">
              Settings → Probes
            </Link>{' '}
            (for example a TCP check of a service port on every device).
          </p>
        )}
        {probes.map((probe) => (
          <div key={probe.id} className="px-4 py-3">
            <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
              <span className="font-mono text-xs font-medium text-foreground">
                {probe.kind} {probe.target}
              </span>
              <span className="text-[11px] text-muted-foreground">
                every {probe.interval} · timeout {probe.timeout}
                {probe.accepted?.length ? ` · accepts ${probe.accepted.join(', ')}` : ''}
                {probe.skip_verify ? ' · skip verify' : ''}
              </span>
              <Button
                size="sm"
                variant="outline"
                className="ml-auto"
                disabled={busy !== ''}
                onClick={() => void run(`all-${probe.id}`, probe.id)}
              >
                {busy === `all-${probe.id}` ? 'Running…' : 'Run on all devices'}
              </Button>
            </div>
            <div className="mt-2 space-y-1">
              {probe.devices.map((device) => (
                <div key={device.device_id} className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs">
                  <StatusMark
                    tone={device.status ? statusTone(device.status) : 'muted'}
                    className={device.stale ? 'opacity-50' : undefined}
                  />
                  <span className="font-medium text-foreground">{device.device_name}</span>
                  {!device.online && <span className="text-muted-foreground">offline</span>}
                  <span className="min-w-0 flex-1 truncate text-muted-foreground">
                    {device.summary || (device.online ? 'not run yet' : 'no result while offline')}
                    {device.ran_at ? ` · ${formatRelativeTime(device.ran_at)}` : ''}
                    {device.stale ? ' · stale' : ''}
                    {device.duration_ms ? ` · ${device.duration_ms}ms` : ''}
                  </span>
                  <Button
                    size="sm"
                    variant="ghost"
                    disabled={busy !== '' || !device.online}
                    title={device.online ? 'Run this probe on this device now' : 'Device is offline'}
                    onClick={() => void run(`${probe.id}-${device.device_id}`, probe.id, [device.device_id])}
                  >
                    Run now
                  </Button>
                </div>
              ))}
            </div>
          </div>
        ))}
      </div>
    </Card>
  )
}
