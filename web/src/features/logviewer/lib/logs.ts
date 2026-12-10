import type { LogEntry, LogLevel } from '@/shared/tower'

/** Lines fetched per request; a full page means older lines may exist. */
export const LOG_PAGE_SIZE = 200

/** Hard cap on retained lines: paging older stops here rather than growing
 * the session's memory (and sort/filter cost) without bound. */
export const MAX_LOG_ENTRIES = 5000

/**
 * Puts a fresh "newest" page in front of the lines already shown. Lines are
 * ordered newest first and ids only grow, so anything above the current top id
 * is new. If the fresh page is full and does not reach the current top, lines
 * were skipped in between; the list restarts from the fresh page rather than
 * showing a hole.
 */
export function mergeNewest(current: LogEntry[], fresh: LogEntry[], pageSize = LOG_PAGE_SIZE): LogEntry[] {
  if (current.length === 0) return fresh.slice(0, MAX_LOG_ENTRIES)
  const topId = current[0].id
  const added = fresh.filter((entry) => entry.id > topId)
  if (added.length === 0) return current
  if (added.length === fresh.length && fresh.length >= pageSize) return fresh.slice(0, MAX_LOG_ENTRIES)
  return [...added, ...current].slice(0, MAX_LOG_ENTRIES)
}

export const levelLabel: Record<LogLevel, string> = {
  debug: 'DEBUG',
  info: 'INFO',
  warn: 'WARN',
  error: 'ERROR',
}

/** Badge variant per level, matching the status colours used elsewhere. */
export const levelVariant: Record<LogLevel, 'secondary' | 'info' | 'warning' | 'destructive'> = {
  debug: 'secondary',
  info: 'info',
  warn: 'warning',
  error: 'destructive',
}

const pad = (value: number, width = 2) => String(value).padStart(width, '0')

/** Local clock time with milliseconds; the date is added for lines not from today. */
export function formatLogTime(iso: string, now = new Date()): string {
  const date = new Date(iso)
  if (Number.isNaN(date.getTime())) return iso
  const clock = `${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}.${pad(date.getMilliseconds(), 3)}`
  if (date.toDateString() === now.toDateString()) return clock
  return `${date.toLocaleDateString(undefined, { month: 'short', day: 'numeric' })} ${clock}`
}

/** Attribute values as short text. Strings are shown as they are, everything else as JSON. */
export function attrText(value: unknown): string {
  return typeof value === 'string' ? value : JSON.stringify(value)
}

// Request and response bodies are long; they belong in the detail view only.
const hiddenInline = new Set(['req', 'res'])

/** The `key=value` summary shown after the message on one line. */
export function inlineAttrs(attrs: LogEntry['attrs']): string {
  if (!attrs) return ''
  return (
    Object.entries(attrs)
      // An empty value (a job's blank `error`) says nothing on one line.
      .filter(([key, value]) => !hiddenInline.has(key) && value !== '')
      .map(([key, value]) => `${key}=${attrText(value)}`)
      .join('  ')
  )
}

/** A value for the detail view: embedded JSON (the `req`/`res` bodies) is pretty-printed. */
export function detailText(value: unknown): string {
  if (typeof value !== 'string') return JSON.stringify(value, null, 2)
  const trimmed = value.trim()
  if (trimmed.startsWith('{') || trimmed.startsWith('[')) {
    try {
      return JSON.stringify(JSON.parse(trimmed), null, 2)
    } catch {
      // Capped bodies are cut mid-JSON; show them as they are.
    }
  }
  return value
}

/** Where a line came from: the device it is about, and which process wrote it. */
export function logOrigin(entry: LogEntry, deviceNames: Map<string, string>): string {
  const device = entry.device_id ? (deviceNames.get(entry.device_id) ?? entry.device_id.slice(0, 8)) : ''
  if (entry.source === 'agent') return device || 'agent'
  return device ? `master → ${device}` : 'master'
}

/**
 * Newest first by the time a line was written. Lines are stored in arrival
 * order and an agent's lines arrive in batches a moment late, so arrival order
 * alone would show a device's work after the master's reply to it.
 */
export function sortByTime(entries: LogEntry[]): LogEntry[] {
  return [...entries].sort((a, b) => Date.parse(b.time) - Date.parse(a.time) || b.id - a.id)
}
