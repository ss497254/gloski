import { useMemo, memo, Component, type ReactNode } from 'react'
import { Line } from 'react-chartjs-2'
import { Chart as ChartJS, LinearScale, PointElement, LineElement, Filler, type ChartOptions } from 'chart.js'
import { Card } from '@/ui/card'
import { timestampedChartPoints } from '@/shared/lib/chart'
import { cn } from '@/shared/lib/utils'

// Registration is deferred to first render (ensureChartReady below): a
// top-level register() is a module side effect that stops Rollup from
// tree-shaking this module out of the entry graph when eager layouts import
// only StatusDot from the shared barrel — chart.js is ~200KB of the preload.
let chartReady = false
function ensureChartReady() {
  if (chartReady) return
  chartReady = true
  ChartJS.register(LinearScale, PointElement, LineElement, Filler)
  ensureThemeObserver()
}

let themeObserverStarted = false
function ensureThemeObserver() {
  if (themeObserverStarted || typeof document === 'undefined') return
  themeObserverStarted = true
  updateCachedThemeColor()
  new MutationObserver(() => updateCachedThemeColor()).observe(document.documentElement, {
    attributes: true,
    attributeFilter: ['class'],
  })
}

// ============================================================================
// Types
// ============================================================================

interface DataPoint {
  // null marks a gap where no sample was recorded.
  [key: string]: string | number | null
}

interface MetricsChartProps {
  title: string
  data: DataPoint[]
  dataKey: string
  color: string
  unit?: string
  formatValue?: (value: number) => string
  max?: number
  icon?: ReactNode
  currentValue?: number | null
  subtitle?: ReactNode
  headerExtra?: ReactNode
  neutralTone?: boolean
  loading?: boolean
  timeRange: { min: number; max: number }
  className?: string
}

// ============================================================================
// Utilities & Helpers
// ============================================================================

const COLOR_CACHE = new Map<string, string>()

function hslToRgba(hsl: string, alpha: number): string {
  const cacheKey = `${hsl}-${alpha}`
  if (COLOR_CACHE.has(cacheKey)) return COLOR_CACHE.get(cacheKey)!

  const match = hsl.match(/hsl\((\d+),\s*(\d+)%,\s*(\d+)%\)/)
  if (!match) return `rgba(100, 100, 100, ${alpha})`

  const h = parseInt(match[1])
  const s = parseInt(match[2]) / 100
  const l = parseInt(match[3]) / 100
  const c = (1 - Math.abs(2 * l - 1)) * s
  const x = c * (1 - Math.abs(((h / 60) % 2) - 1))
  const m = l - c / 2

  let r = 0,
    g = 0,
    b = 0
  if (h < 60) {
    r = c
    g = x
    b = 0
  } else if (h < 120) {
    r = x
    g = c
    b = 0
  } else if (h < 180) {
    r = 0
    g = c
    b = x
  } else if (h < 240) {
    r = 0
    g = x
    b = c
  } else if (h < 300) {
    r = x
    g = 0
    b = c
  } else {
    r = c
    g = 0
    b = x
  }

  const result = `rgba(${Math.round((r + m) * 255)}, ${Math.round((g + m) * 255)}, ${Math.round((b + m) * 255)}, ${alpha})`
  COLOR_CACHE.set(cacheKey, result)
  return result
}

function isValidNumber(value: unknown): value is number {
  return typeof value === 'number' && isFinite(value)
}

function getColorClass(value: number | null, max: number): string {
  if (value === null) return 'text-muted-foreground'
  const percent = (value / max) * 100
  if (percent >= 90) return 'text-destructive dark:text-destructive'
  if (percent >= 70) return 'text-warning dark:text-warning'
  return 'text-success dark:text-success'
}

// Cache theme color to avoid reading DOM on every chart tick
let cachedThemeColor = 'rgba(128, 128, 128, 0.6)'
function updateCachedThemeColor() {
  if (typeof document === 'undefined') return
  const isDark = document.documentElement.classList.contains('dark')
  cachedThemeColor = isDark ? 'rgba(255, 255, 255, 0.6)' : 'rgba(0, 0, 0, 0.6)'
}
function getThemeAwareColor(): string {
  return cachedThemeColor
}

// ============================================================================
// Error Boundary
// ============================================================================

class ChartErrorBoundary extends Component<{ children: ReactNode }, { hasError: boolean }> {
  state = { hasError: false }

  static getDerivedStateFromError() {
    return { hasError: true }
  }

  render() {
    if (this.state.hasError) {
      return (
        <div className="h-48 w-full flex flex-col items-center justify-center text-muted-foreground border border-dashed rounded-lg">
          <div className="text-4xl mb-2">⚠️</div>
          <p className="text-sm">Chart failed to render</p>
        </div>
      )
    }
    return this.props.children
  }
}

// ============================================================================
// Main Component
// ============================================================================

export const MetricsChart = memo(function MetricsChart({
  title,
  data,
  dataKey,
  color,
  unit = '%',
  formatValue,
  max = 100,
  icon,
  currentValue,
  subtitle,
  headerExtra,
  neutralTone = false,
  loading = false,
  timeRange,
  className,
}: MetricsChartProps) {
  ensureChartReady()
  // Calculate statistics
  const stats = useMemo(() => {
    if (data.length === 0) {
      return { current: null, min: null, max: null, avg: null }
    }

    let min = Infinity,
      max = -Infinity,
      sum = 0,
      current = 0,
      validCount = 0

    for (let i = 0; i < data.length; i++) {
      const value = data[i][dataKey] as number
      if (isValidNumber(value)) {
        if (value < min) min = value
        if (value > max) max = value
        sum += value
        validCount++
        current = value
      }
    }

    if (validCount === 0) {
      return { current: null, min: null, max: null, avg: null }
    }

    return {
      current,
      min: min === Infinity ? 0 : min,
      max: max === -Infinity ? 0 : max,
      avg: sum / validCount,
    }
  }, [data, dataKey])

  // Prepare chart data
  const chartData = useMemo(() => {
    const values = timestampedChartPoints(
      data.flatMap((point) => (typeof point.ts === 'string' ? [{ ts: point.ts, value: point[dataKey] }] : []))
    )

    return {
      datasets: [
        {
          spanGaps: false,
          data: values,
          parsing: false as const,
          borderColor: color,
          backgroundColor: hslToRgba(color, 0.15),
          borderWidth: 2,
          fill: true,
          tension: 0.4,
          pointRadius: 0,
        },
      ],
    }
  }, [data, dataKey, color])

  // Chart options
  const options = useMemo<ChartOptions<'line'>>(
    () => ({
      responsive: true,
      maintainAspectRatio: false,
      animation: false,
      plugins: {
        legend: { display: false },
        tooltip: { enabled: false },
      },
      scales: {
        x: {
          type: 'linear',
          min: timeRange.min,
          max: timeRange.max,
          display: false,
        },
        y: {
          display: true,
          min: 0,
          max,
          grid: { display: false },
          border: { display: false },
          ticks: {
            count: 5,
            font: { size: 10 },
            color: () => getThemeAwareColor(),
            callback: (tickValue) => {
              const value = Number(tickValue)
              return formatValue ? formatValue(value) : `${value}${unit}`
            },
          },
        },
      },
    }),
    [max, formatValue, unit, timeRange]
  )

  // Format display values
  const liveValue = currentValue !== undefined ? currentValue : stats.current
  const format = (value: number) => (formatValue ? formatValue(value) : `${value.toFixed(1)}${unit}`)
  const displayValue = liveValue === null ? '—' : format(liveValue)
  const colorClass = neutralTone ? 'text-foreground' : getColorClass(liveValue, max)

  return (
    <Card className={cn('min-w-0 gap-0 p-4', className)}>
      {/* Header */}
      <div className="mb-3 flex items-start justify-between gap-3">
        <div className="flex min-w-0 items-center gap-2">
          {icon && <div className="shrink-0 rounded-md bg-muted/60 p-1.5 text-muted-foreground">{icon}</div>}
          <div className="min-w-0">
            <h3 className="text-sm font-medium text-foreground">{title}</h3>
            {subtitle ? (
              <p className="mt-0.5 truncate text-[11px] font-mono text-muted-foreground">{subtitle}</p>
            ) : (
              stats.avg !== null && (
                <p className="mt-0.5 text-[11px] font-mono text-muted-foreground">Avg: {format(stats.avg)}</p>
              )
            )}
          </div>
        </div>

        <div className="shrink-0 text-right">
          <div className={cn('text-2xl font-semibold tabular-nums tracking-tight', colorClass)}>
            {loading ? <div className="h-7 w-20 animate-pulse rounded bg-muted" /> : displayValue}
          </div>
          {stats.min !== null && stats.max !== null && !loading && (
            <p className="mt-0.5 text-[11px] font-mono text-muted-foreground">
              {stats.avg !== null && subtitle ? `avg ${format(stats.avg)} · ` : ''}
              {format(stats.min)} – {format(stats.max)}
            </p>
          )}
        </div>
      </div>

      {headerExtra && <div className="mb-3">{headerExtra}</div>}

      {/* Chart */}
      <div className="h-28 w-full sm:h-40" role="img" aria-label={`${title} chart showing ${displayValue}`}>
        {loading ? (
          <div className="h-full w-full animate-pulse rounded-lg bg-muted" />
        ) : data.length === 0 ? (
          <div className="flex h-full w-full items-center justify-center rounded-lg border border-dashed border-border/60 text-xs text-muted-foreground">
            Waiting for history samples…
          </div>
        ) : (
          <ChartErrorBoundary>
            <Line data={chartData} options={options} />
          </ChartErrorBoundary>
        )}
      </div>
    </Card>
  )
})
