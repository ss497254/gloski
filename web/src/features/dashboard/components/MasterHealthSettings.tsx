import { StatusMark } from '@/shared/components'
import { copyText } from '@/shared/lib/clipboard'
import { diagnosisAlertClass, statusTone } from '@/shared/lib/status'
import { cn, formatRelativeTime } from '@/shared/lib/utils'
import { useMasterHealth } from '@/shared/tower'
import type { SelfTestResult } from '@/shared/tower/types'
import { Alert, AlertDescription } from '@/ui/alert'
import { Button } from '@/ui/button'
import { Card } from '@/ui/card'
import { Spinner } from '@/ui/spinner'
import { ChevronDown, Copy, RefreshCw } from 'lucide-react'
import { useEffect } from 'react'
import { HealthLine } from './HealthLine'
import { countStatus, groupSections, sectionSummary, sectionTone } from './master-health-utils'

function verdict(result: SelfTestResult): string {
  switch (result.status) {
    case 'critical':
      return 'The master has a problem that needs attention.'
    case 'warning':
      return 'The master has a warning worth looking at.'
    default:
      return 'The master passed its self-test.'
  }
}

export function MasterHealthSettings({ embedded = false }: { embedded?: boolean }) {
  const { result, loading, error, refresh } = useMasterHealth()

  useEffect(() => {
    void refresh()
  }, [refresh])

  const copyReport = async () => {
    if (!result) return
    const lines = [
      `Gloski master self-test — ${result.generated_at}`,
      verdict(result),
      '',
      ...groupSections(result.lines).flatMap((section) => [
        `${section.name} — ${sectionSummary(section.lines)}`,
        ...section.lines.map((line) =>
          line.hidden_by
            ? `  [hidden] ${line.title}: caused by ${line.hidden_by}`
            : `  [${line.status}] ${line.title}: ${line.summary}${line.detail ? `\n      ${line.detail}` : ''}${line.advice ? `\n      What to do: ${line.advice}` : ''}`
        ),
        '',
      ]),
    ]
    await copyText(lines.join('\n'), 'Report copied', 'Could not copy the report')
  }

  return (
    <section className="space-y-4">
      {!embedded && (
        <div className="flex items-start justify-between gap-4">
          <div>
            <h2 className="text-base font-semibold text-foreground">Master health</h2>
            <p className="mt-1 text-sm text-muted-foreground">
              Read-only checks of the master itself. Nothing is changed here.
            </p>
          </div>
          <div className="flex shrink-0 gap-2">
            <Button variant="outline" size="sm" onClick={() => void copyReport()} disabled={!result}>
              <Copy className="mr-2 h-4 w-4" />
              Copy report
            </Button>
            <Button size="sm" onClick={() => void refresh()} disabled={loading}>
              {loading ? <Spinner /> : <RefreshCw className="mr-2 h-4 w-4" />}
              Run again
            </Button>
          </div>
        </div>
      )}

      {error && (
        <Alert variant="destructive">
          <AlertDescription>{error}</AlertDescription>
        </Alert>
      )}

      {result && (
        <Alert
          role={result.status === 'warning' || result.status === 'critical' ? 'alert' : 'status'}
          variant={result.status === 'critical' ? 'destructive' : result.status === 'warning' ? 'warning' : 'default'}
          className={cn('items-start', diagnosisAlertClass[result.status])}
        >
          <StatusMark tone={statusTone(result.status)} />
          <div className="min-w-0">
            <p className="text-sm font-medium text-foreground">{verdict(result)}</p>
            <p className="mt-0.5 text-xs text-muted-foreground">
              {countStatus(result.lines, 'warning')} warnings · {countStatus(result.lines, 'critical')} failed · updated{' '}
              {formatRelativeTime(result.generated_at)}
            </p>
          </div>
        </Alert>
      )}

      {result && (
        <div className="space-y-3">
          {groupSections(result.lines).map((section) => (
            <Card key={section.name} className="gap-0 overflow-hidden py-0">
              {/* Sections that need attention start open; passing ones stay one line until asked for. */}
              <details
                className="group"
                open={['destructive', 'warning'].includes(sectionTone(section.lines)) || undefined}
              >
                <summary className="flex cursor-pointer list-none items-center gap-2 px-4 py-2.5 hover:bg-accent/30 [&::-webkit-details-marker]:hidden">
                  <StatusMark tone={sectionTone(section.lines)} />
                  <h3 className="text-sm font-medium text-foreground">{section.name}</h3>
                  <span className="ml-auto text-[11px] text-muted-foreground">{sectionSummary(section.lines)}</span>
                  <ChevronDown className="size-4 text-muted-foreground transition-transform group-open:rotate-180" />
                </summary>
                <ul className="divide-y divide-border/70 border-t border-border">
                  {section.lines.map((line) => (
                    <HealthLine key={line.key} line={line} onDone={() => void refresh()} />
                  ))}
                </ul>
              </details>
            </Card>
          ))}
        </div>
      )}
    </section>
  )
}
