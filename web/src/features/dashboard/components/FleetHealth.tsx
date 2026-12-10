import { devicePath } from '@/app/navigation'
import { HealthActionButton, StatusMark } from '@/shared/components'
import { copyText } from '@/shared/lib/clipboard'
import { toneSolid } from '@/shared/lib/status'
import { cn, formatRelativeTime } from '@/shared/lib/utils'
import type { DashboardIssue, DashboardSummary } from '@/shared/tower/types'
import { Badge } from '@/ui/badge'
import { Button } from '@/ui/button'
import { Card } from '@/ui/card'
import { ArrowUpRight, CheckCircle2, Copy } from 'lucide-react'
import { Link } from 'react-router-dom'
import { verdictCopy } from './fleet-health-utils'

function extraLine(label: string, value?: string): string {
  return value ? `${label}: ${value}` : ''
}

async function copyIssue(issue: DashboardIssue) {
  const extra = issue.evidence
    ? [
        extraLine('Configured master URL', issue.evidence.master_url),
        issue.evidence.agent_alive === undefined ? '' : `Agent process alive: ${issue.evidence.agent_alive}`,
        extraLine('Agent dial error', issue.evidence.dial_error),
        extraLine('Collection error', issue.evidence.collect_error),
        issue.evidence.log_tail ? `Agent log tail:\n${issue.evidence.log_tail}` : '',
      ]
        .filter(Boolean)
        .join('\n')
    : ''
  const text = [issue.title, issue.detail, issue.advice ? `Advice: ${issue.advice}` : '', extra]
    .filter(Boolean)
    .join('\n\n')
  await copyText(text, 'Item copied', 'Could not copy the item')
}

/** Unified fleet verdict & issues card. */
export function FleetHealth({ summary, expanded, onToggleExpanded, onDiagnose, onDone }: FleetHealthProps) {
  const issues = summary.issues
  const visible = expanded ? issues : issues.slice(0, 8)
  const copy = verdictCopy(summary.verdict)

  return (
    <Card className="gap-0 overflow-hidden py-0">
      <div className="flex flex-wrap items-center gap-x-6 gap-y-2 border-b border-border px-4 py-3.5">
        <div className="min-w-48">
          <div className="flex items-center gap-2">
            <h2 className="text-sm font-semibold text-foreground">{copy.title}</h2>
            {issues.length > 0 && (
              <Badge variant="secondary" className="px-1.5 py-0 text-[10px] tabular-nums">
                {issues.length}
              </Badge>
            )}
          </div>
          <p className="mt-0.5 text-xs text-muted-foreground">{copy.hint}</p>
        </div>

        <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted-foreground">
          {(
            [
              ['ok', 'OK', 'success'],
              ['warning', 'to check', 'warning'],
              ['critical', 'critical', 'destructive'],
              ['unknown', 'unknown', 'muted'],
            ] as const
          ).map(([key, label, tone]) => (
            <span key={key} className="flex items-center gap-1.5">
              <span className={cn('size-2 rounded-full', toneSolid[tone])} />
              <span className="tabular-nums text-foreground/80">{summary.verdict?.[key] ?? 0}</span>
              {label}
            </span>
          ))}
        </div>

        <p className="ml-auto text-[11px] text-muted-foreground">Updated {formatRelativeTime(summary.generated_at)}</p>
      </div>

      <div className="divide-y divide-border/70">
        {issues.length === 0 ? (
          <div className="flex items-center gap-3 px-4 py-3.5 text-sm text-muted-foreground">
            <CheckCircle2 className="size-4 text-success" />
            {summary.verdict?.unknown
              ? `Nothing failed. ${summary.verdict.unknown} result${summary.verdict.unknown === 1 ? '' : 's'} not checked yet.`
              : 'Every device answered its last check.'}
          </div>
        ) : (
          visible.map((issue) => {
            const target =
              issue.action?.kind === 'navigate' || issue.action?.kind === 'open_logs'
                ? (issue.action.target ?? '/devices')
                : issue.device_id
                  ? devicePath(issue.device_id)
                  : '/devices'
            const tone = issue.severity === 'error' ? 'destructive' : issue.severity === 'info' ? 'info' : 'warning'
            return (
              <div
                key={issue.id}
                className="group flex items-start gap-3 px-4 py-3 text-sm transition-colors hover:bg-muted/50"
              >
                <StatusMark tone={tone} className="mt-0.5" />
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-start gap-x-3 gap-y-1">
                    <Link
                      to={target}
                      title={`${issue.title}: ${issue.detail}${issue.advice ? ` — ${issue.advice}` : ''}`}
                      className="min-w-0 flex-1 basis-48"
                    >
                      <p className="font-medium text-foreground">{issue.title}</p>
                      <p className="truncate text-xs text-muted-foreground">{issue.detail}</p>
                      {(issue.reason || issue.since) && (
                        <p className="mt-0.5 font-mono text-[10px] text-muted-foreground">
                          {issue.reason}
                          {issue.reason && issue.since ? ' · ' : ''}
                          {issue.since ? `since ${formatRelativeTime(issue.since)}` : ''}
                        </p>
                      )}
                      {issue.advice && <p className="mt-1 text-xs text-foreground/80">→ {issue.advice}</p>}
                    </Link>
                    <div className="flex shrink-0 items-center gap-2">
                      <button
                        type="button"
                        title="Copy this item"
                        aria-label={`Copy ${issue.title}`}
                        onClick={() => void copyIssue(issue)}
                        className="rounded p-2 text-muted-foreground hover:bg-muted hover:text-foreground sm:p-1"
                      >
                        <Copy className="size-3.5" />
                      </button>
                      {issue.action ? (
                        <HealthActionButton action={issue.action} onDiagnose={onDiagnose} onDone={onDone} />
                      ) : (
                        <Link
                          to={target}
                          className="flex items-center gap-1 text-xs text-muted-foreground transition-colors group-hover:text-primary"
                        >
                          Open
                          <ArrowUpRight className="size-3.5" />
                        </Link>
                      )}
                    </div>
                  </div>
                  {issue.evidence && (
                    <details className="mt-1 text-xs text-muted-foreground">
                      <summary className="cursor-pointer select-none text-foreground/80">Agent's own error</summary>
                      <div className="mt-1 space-y-1">
                        {issue.evidence.master_url && <p>Agent configured master URL: {issue.evidence.master_url}</p>}
                        {issue.evidence.agent_alive !== undefined && (
                          <p>Agent process alive: {String(issue.evidence.agent_alive)}</p>
                        )}
                        {issue.evidence.dial_error && <p>{issue.evidence.dial_error}</p>}
                        {issue.evidence.collect_error && <p>{issue.evidence.collect_error}</p>}
                        {issue.evidence.log_tail && (
                          <pre className="max-h-40 overflow-auto whitespace-pre-wrap rounded bg-muted/40 p-2 text-[11px]">
                            {issue.evidence.log_tail}
                          </pre>
                        )}
                      </div>
                    </details>
                  )}
                </div>
              </div>
            )
          })
        )}
      </div>

      {issues.length > 8 && (
        <Button
          variant="ghost"
          className="w-full justify-start rounded-none border-t border-border text-xs text-muted-foreground hover:text-foreground"
          onClick={onToggleExpanded}
        >
          {expanded ? 'Show fewer' : `+${issues.length - 8} more`}
        </Button>
      )}
    </Card>
  )
}

interface FleetHealthProps {
  summary: DashboardSummary
  expanded: boolean
  onToggleExpanded: () => void
  onDiagnose?: (deviceId: string) => void
  onDone?: () => void | Promise<void>
}
