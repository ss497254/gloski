import { expect, test } from 'bun:test'
import { timestampedChartPoints } from '@/shared/lib/chart'

test('chart points preserve elapsed time between irregular samples', () => {
  const points = timestampedChartPoints([
    { ts: '2026-11-29T10:00:00Z', value: 10 },
    { ts: '2026-11-29T10:00:02Z', value: 20 },
    { ts: '2026-11-29T10:00:12Z', value: 30 },
  ])

  expect(points).toEqual([
    { x: Date.parse('2026-11-29T10:00:00Z'), y: 10 },
    { x: Date.parse('2026-11-29T10:00:02Z'), y: 20 },
    { x: Date.parse('2026-11-29T10:00:12Z'), y: 30 },
  ])
  expect(points[2].x - points[1].x).toBe(10_000)
  expect(points[1].x - points[0].x).toBe(2_000)
})

test('chart points preserve gaps and skip invalid timestamps', () => {
  expect(
    timestampedChartPoints([
      { ts: '2026-11-29T10:00:00Z', value: 10 },
      { ts: 'not a timestamp', value: 20 },
      { ts: '2026-11-29T10:00:40Z', value: null },
    ])
  ).toEqual([
    { x: Date.parse('2026-11-29T10:00:00Z'), y: 10 },
    { x: Date.parse('2026-11-29T10:00:40Z'), y: null },
  ])
})
