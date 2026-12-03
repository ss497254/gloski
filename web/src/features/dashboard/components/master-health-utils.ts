import type { SelfTestLine } from '@/shared/tower/types'
import type { StatusTone } from '@/shared/lib/status'

export function groupSections(lines: SelfTestLine[]): Array<{ name: string; lines: SelfTestLine[] }> {
  const order: string[] = []
  const grouped = new Map<string, SelfTestLine[]>()
  for (const line of lines) {
    if (!grouped.has(line.section)) {
      grouped.set(line.section, [])
      order.push(line.section)
    }
    grouped.get(line.section)!.push(line)
  }
  return order.map((name) => ({ name, lines: grouped.get(name)! }))
}

/** Lines whose failure a failed parent explains do not count. */
function counted(lines: SelfTestLine[]): SelfTestLine[] {
  return lines.filter((line) => !line.hidden_by)
}

export function countStatus(lines: SelfTestLine[], status: SelfTestLine['status']): number {
  return counted(lines).filter((line) => line.status === status).length
}

export function sectionSummary(lines: SelfTestLine[]): string {
  const failed = countStatus(lines, 'critical')
  const warnings = countStatus(lines, 'warning')
  if (failed) return `${failed} failed`
  if (warnings) return `${warnings} to check`
  if (counted(lines).every((line) => line.status === 'skipped')) return 'skipped'
  return 'all clear'
}

export function sectionTone(lines: SelfTestLine[]): StatusTone {
  const visible = counted(lines)
  if (visible.some((line) => line.status === 'critical')) return 'destructive'
  if (visible.some((line) => line.status === 'warning')) return 'warning'
  if (visible.every((line) => line.status === 'skipped')) return 'muted'
  return 'success'
}
