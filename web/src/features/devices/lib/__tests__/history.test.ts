import { describe, expect, test } from 'bun:test'
import type { SystemStats } from '@/shared/api'
import type { MetricSample } from '@/shared/tower'
import { chartCeiling, chartTimeRange, fillGaps, mergeLivePoints, pointsForMetric } from '../history'

const sample = (metric: string, value: number, ts: string): MetricSample => ({
  device_id: 'dev',
  metric,
  value,
  ts,
})

describe('pointsForMetric', () => {
  const samples = [
    sample('cpu', 10, '2026-11-23T10:00:00Z'),
    sample('memory', 60, '2026-11-23T10:00:00Z'),
    sample('cpu', 20, '2026-11-23T10:05:00Z'),
  ]

  test('keeps only the requested series in order', () => {
    expect(pointsForMetric(samples, 'cpu')).toEqual([
      { ts: '2026-11-23T10:00:00Z', value: 10 },
      { ts: '2026-11-23T10:05:00Z', value: 20 },
    ])
  })

  test('returns an empty series for an unknown metric', () => {
    expect(pointsForMetric(samples, 'swap')).toEqual([])
  })
})

describe('chartTimeRange', () => {
  const anchor = Date.parse('2026-11-29T11:00:00Z')

  test('ends at the anchor and spans the selected range', () => {
    expect(chartTimeRange('5m', anchor)).toEqual({ min: anchor - 5 * 60_000, max: anchor })
    expect(chartTimeRange('30m', anchor)).toEqual({ min: anchor - 30 * 60_000, max: anchor })
    expect(chartTimeRange('1h', anchor)).toEqual({ min: anchor - 60 * 60_000, max: anchor })
  })
})

describe('fillGaps', () => {
  const fiveMinutes = 5 * 60 * 1000

  test('keeps a dense series unchanged', () => {
    const points = [
      { ts: '2026-11-23T10:00:00Z', value: 1 },
      { ts: '2026-11-23T10:05:00Z', value: 2 },
    ]
    expect(fillGaps(points, fiveMinutes, 100)).toEqual(points)
  })

  test('marks a long gap with a null point and caps the result', () => {
    const points = [
      { ts: '2026-11-23T10:00:00Z', value: 1 },
      { ts: '2026-11-23T10:30:00Z', value: 2 },
    ]
    const filled = fillGaps(points, fiveMinutes, 2)
    expect(filled).toHaveLength(2)
    expect(filled[0].value).toBeNull()
    expect(filled[1].value).toBe(2)
  })
})

describe('chartCeiling', () => {
  test('never drops below the floor', () => {
    expect(chartCeiling([], 100)).toBe(100)
  })

  test('rounds the peak up to a multiple of the floor', () => {
    expect(chartCeiling([{ ts: 'now', value: 250 }], 100)).toBe(300)
  })
})

describe('mergeLivePoints', () => {
  const mkStats = (cpu: number): SystemStats => ({
    hostname: 'box',
    platform: 'linux',
    uptime: 100,
    boot_time: 1000,
    cpu: { cores: 2, model_name: 'x86', usage_percent: cpu, user: cpu, system: 0, idle: 100 - cpu, iowait: 0 },
    memory: { total: 100, used: 50, free: 50, available: 50, cached: 0, buffers: 0, used_percent: 50 },
    swap: { total: 0, used: 0, free: 0, used_percent: 0 },
    disks: [],
    network: { interfaces: [], total_rx: 0, total_tx: 0, rx_rate: 0, tx_rate: 0 },
    load_avg: { load1: 0.1, load5: 0.1, load15: 0.1 },
    processes: 10,
    goroutines: 5,
  })

  const db = [
    { ts: '2026-11-28T09:50:00Z', value: 5 }, // older than 1h -> never shown
    { ts: '2026-11-28T10:15:00Z', value: 10 }, // inside 1h
    { ts: '2026-11-28T10:40:00Z', value: 20 }, // inside 30m
    { ts: '2026-11-28T10:57:00Z', value: 30 }, // inside 5m
  ]
  const live = [
    { ts: '2026-11-28T10:56:00Z', stats: mkStats(25) }, // older than lastDbMs -> dropped
    { ts: '2026-11-28T11:00:00Z', stats: mkStats(40) },
    { ts: '2026-11-28T11:00:02Z', stats: mkStats(50) },
  ]
  const nowMs = Date.parse('2026-11-28T11:00:02Z')

  test('5m range filters DB points to the last 5 minutes and appends newer live samples', () => {
    expect(mergeLivePoints(db, live, (s) => s.cpu.usage_percent, '5m', nowMs)).toEqual([
      { ts: '2026-11-28T10:57:00Z', value: 30 },
      { ts: '2026-11-28T11:00:00Z', value: 40 },
      { ts: '2026-11-28T11:00:02Z', value: 50 },
    ])
  })

  test('30m range keeps last 30 minutes of DB points and deduplicates overlap against lastDbMs', () => {
    expect(mergeLivePoints(db, live, (s) => s.cpu.usage_percent, '30m', nowMs)).toEqual([
      { ts: '2026-11-28T10:40:00Z', value: 20 },
      { ts: '2026-11-28T10:57:00Z', value: 30 },
      { ts: '2026-11-28T11:00:00Z', value: 40 },
      { ts: '2026-11-28T11:00:02Z', value: 50 },
    ])
  })

  test('1h range keeps up to 1 hour of DB history plus strictly newer live samples', () => {
    expect(mergeLivePoints(db, live, (s) => s.cpu.usage_percent, '1h', nowMs)).toEqual([
      { ts: '2026-11-28T10:15:00Z', value: 10 },
      { ts: '2026-11-28T10:40:00Z', value: 20 },
      { ts: '2026-11-28T10:57:00Z', value: 30 },
      { ts: '2026-11-28T11:00:00Z', value: 40 },
      { ts: '2026-11-28T11:00:02Z', value: 50 },
    ])
  })
})
