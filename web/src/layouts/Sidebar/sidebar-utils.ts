import type { SelfTestResult } from '@/shared/tower/types'

export function masterHealthBadge(
  result: SelfTestResult | null
): { count: number; tone: 'warning' | 'destructive' } | null {
  if (!result) return null
  // A failure caused by a failed parent is not counted twice.
  const failed = result.lines.filter((line) => !line.hidden_by && line.status === 'critical').length
  const warnings = result.lines.filter((line) => !line.hidden_by && line.status === 'warning').length
  if (!failed && !warnings) return null
  return { count: failed + warnings, tone: failed ? 'destructive' : 'warning' }
}
