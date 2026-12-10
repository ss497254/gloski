import { StatusMark } from '@/shared/components'
import { formatRelativeTime } from '@/shared/lib/utils'
import { checkDeviceAccess, getDeviceAccess } from '@/shared/tower/client'
import type { AccessReport } from '@/shared/tower/types'
import { Alert, AlertDescription } from '@/ui/alert'
import { Button } from '@/ui/button'
import { Card } from '@/ui/card'
import { Spinner } from '@/ui/spinner'
import { ChevronDown, KeyRound } from 'lucide-react'
import { useCallback, useEffect, useState } from 'react'
import { HealthLine } from './HealthLine'
import { sectionSummary, sectionTone } from './master-health-utils'

/**
 * SSH access to every deployed device: reachable, how the master logs in,
 * root or not, and whether the install directory is writable. It runs only
 * when asked, because it logs in to every device; the last result is kept.
 */
export function DeviceAccess({ onDiagnose }: { onDiagnose?: (deviceId: string) => void }) {
  const [report, setReport] = useState<AccessReport | null>(null)
  const [checking, setChecking] = useState(false)
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    getDeviceAccess()
      .then(setReport)
      .catch((err: unknown) => setError(err instanceof Error ? err.message : 'Could not load the access check'))
  }, [])

  const check = useCallback(async () => {
    setChecking(true)
    setError(null)
    try {
      setReport(await checkDeviceAccess())
    } catch (err) {
      setError(err instanceof Error ? err.message : 'The access check failed')
    } finally {
      setChecking(false)
    }
  }, [])

  const masterFailing = (report?.master ?? []).filter(
    (line) => !line.hidden_by && (line.status === 'warning' || line.status === 'critical')
  )

  return (
    <section className="space-y-3">
      <div className="flex items-start justify-between gap-4">
        <div>
          <h2 className="text-base font-semibold text-foreground">SSH access</h2>
          <p className="mt-1 text-sm text-muted-foreground">
            Whether the master can log in to each deployed device to install, restart or update its agent.
            {report?.checked_at ? ` Checked ${formatRelativeTime(report.checked_at)}.` : ' Not checked yet.'}
          </p>
        </div>
        <Button size="sm" variant="outline" className="shrink-0" disabled={checking} onClick={() => void check()}>
          {checking ? <Spinner /> : <KeyRound className="mr-2 h-4 w-4" />}
          Check SSH access
        </Button>
      </div>

      {error && (
        <Alert variant="destructive">
          <AlertDescription>{error}</AlertDescription>
        </Alert>
      )}

      {masterFailing.length > 0 && (
        <Card className="gap-0 overflow-hidden py-0">
          <ul className="divide-y divide-border/70">
            {masterFailing.map((line) => (
              <HealthLine key={line.key} line={line} onDiagnose={onDiagnose} />
            ))}
          </ul>
        </Card>
      )}

      {report && report.devices.length === 0 && <p className="text-sm text-muted-foreground">No devices yet.</p>}

      {report?.devices.map((device) => {
        const lines =
          device.checks.length > 0
            ? device.checks
            : [
                {
                  key: 'ssh',
                  section: device.device,
                  title: 'SSH access',
                  status: 'skipped' as const,
                  summary: 'Not checked yet. Press Check SSH access.',
                },
              ]
        // When every failure here is caused by a failed check on the master
        // (Tailscale down), say so instead of looking clear.
        const blockedBy = lines.find((line) => line.hidden_by)?.hidden_by
        const ownTone = sectionTone(lines)
        const blocked = !!blockedBy && ownTone !== 'destructive' && ownTone !== 'warning'
        const tone = blocked ? 'warning' : ownTone
        return (
          <Card key={device.device_id} className="gap-0 overflow-hidden py-0">
            <details className="group" open={['destructive', 'warning'].includes(tone) || undefined}>
              <summary className="flex cursor-pointer list-none items-center gap-2 px-4 py-2.5 hover:bg-accent/30 [&::-webkit-details-marker]:hidden">
                <StatusMark tone={tone} />
                <h3 className="truncate text-sm font-medium text-foreground">{device.device}</h3>
                <span className="ml-auto shrink-0 text-[11px] text-muted-foreground">
                  {blocked ? `blocked by ` : sectionSummary(lines)}
                  {device.checked_at && ` · ${formatRelativeTime(device.checked_at)}`}
                </span>
                <ChevronDown className="size-4 shrink-0 text-muted-foreground transition-transform group-open:rotate-180" />
              </summary>
              <ul className="divide-y divide-border/70 border-t border-border">
                {lines.map((line) => (
                  <HealthLine key={line.key} line={line} onDiagnose={onDiagnose} />
                ))}
              </ul>
            </details>
          </Card>
        )
      })}
    </section>
  )
}
