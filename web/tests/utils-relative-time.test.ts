import { expect, test } from 'bun:test'
import { formatRelativeTime, formatTimeUntil } from '@/shared/lib/utils'

const at = (offsetMs: number) => new Date(Date.now() + offsetMs).toISOString()

test('formatTimeUntil counts down future times', () => {
  expect(formatTimeUntil(at(90_000))).toBe('in 1m')
  expect(formatTimeUntil(at(3.5 * 3_600_000))).toBe('in 3h')
  expect(formatTimeUntil(at(2.5 * 86_400_000))).toBe('in 2d')
})

test('formatTimeUntil falls back to ago wording for past times', () => {
  expect(formatTimeUntil(at(-3.5 * 3_600_000))).toBe(formatRelativeTime(at(-3.5 * 3_600_000)))
  expect(formatTimeUntil(at(-3.5 * 3_600_000))).toBe('3h ago')
})
