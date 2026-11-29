export interface TimestampedChartPoint {
  x: number
  y: number | null
}

/** Convert timestamped values to Chart.js points without flattening elapsed time. */
export function timestampedChartPoints(points: Array<{ ts: string; value: unknown }>): TimestampedChartPoint[] {
  const result: TimestampedChartPoint[] = []
  for (const point of points) {
    const x = Date.parse(point.ts)
    if (!Number.isFinite(x)) continue
    result.push({
      x,
      y: typeof point.value === 'number' && Number.isFinite(point.value) ? point.value : null,
    })
  }
  return result
}
