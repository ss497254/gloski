import { detailText, formatLogTime, inlineAttrs, mergeNewest, sortByTime } from '@/features/logviewer/lib/logs'
import type { LogEntry } from '@/shared/tower'
import { describe, expect, test } from 'bun:test'

const line = (id: number): LogEntry => ({
  id,
  time: '2026-11-29T10:00:00Z',
  level: 'info',
  source: 'master',
  msg: `m${id}`,
})
const ids = (entries: LogEntry[]) => entries.map((entry) => entry.id)

describe('mergeNewest', () => {
  test('puts only the new lines on top', () => {
    const shown = [line(5), line(4), line(3)]
    expect(ids(mergeNewest(shown, [line(7), line(6), line(5), line(4)], 4))).toEqual([7, 6, 5, 4, 3])
  })

  test('keeps the same list when nothing is new, so nothing re-renders', () => {
    const shown = [line(5), line(4)]
    expect(mergeNewest(shown, [line(5), line(4)], 4)).toBe(shown)
  })

  test('restarts from the fresh page when lines were skipped in between', () => {
    const shown = [line(5), line(4)]
    expect(ids(mergeNewest(shown, [line(20), line(19), line(18)], 3))).toEqual([20, 19, 18])
  })

  test('a short fresh page cannot hide a gap, so it is merged', () => {
    expect(ids(mergeNewest([line(5)], [line(7), line(6)], 3))).toEqual([7, 6, 5])
  })
})

describe('log line formatting', () => {
  test('shows the date only for lines from another day', () => {
    const now = new Date(2026, 10, 29, 12, 0, 0)
    expect(formatLogTime(new Date(2026, 10, 29, 9, 5, 7, 42).toISOString(), now)).toBe('09:05:07.042')
    expect(formatLogTime(new Date(2026, 10, 28, 9, 5, 7, 42).toISOString(), now)).toContain('09:05:07.042')
    expect(formatLogTime(new Date(2026, 10, 28, 9, 5, 7, 42).toISOString(), now)).not.toBe('09:05:07.042')
  })

  test('keeps request and response bodies out of the one-line summary', () => {
    expect(inlineAttrs({ kind: 'run_job', ms: 12, req: '{"command":"ls"}' })).toBe('kind=run_job  ms=12')
  })

  test('pretty-prints embedded JSON and leaves cut-off bodies alone', () => {
    expect(detailText('{"a":1}')).toBe('{\n  "a": 1\n}')
    expect(detailText('{"a":1')).toBe('{"a":1')
    expect(detailText(3)).toBe('3')
  })
})

test('sortByTime orders by when a line was written, not when it arrived', () => {
  const at = (id: number, time: string): LogEntry => ({ ...line(id), time })
  // The agent's line (id 3) arrived last but was written between the two master lines.
  const arrived = [at(3, '2026-11-29T10:00:00.5Z'), at(2, '2026-11-29T10:00:01Z'), at(1, '2026-11-29T10:00:00Z')]
  expect(ids(sortByTime(arrived))).toEqual([2, 3, 1])
})
