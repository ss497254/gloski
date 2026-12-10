import { expect, test } from 'bun:test'
import { healthStatusText } from '@/shared/lib/status'

const base = {
  healthcheckCommand: 'test -f /tmp/ok',
  healthcheckFailuresThreshold: 0,
  healthFailures: 0,
  lastHealthAt: undefined as string | undefined,
}

test('no healthcheck configured shows nothing', () => {
  expect(healthStatusText({ ...base, healthcheckCommand: undefined })).toBeNull()
  expect(healthStatusText({ ...base, healthcheckCommand: '' })).toBeNull()
})

test('failures show progress against the threshold, defaulting to 3', () => {
  expect(healthStatusText({ ...base, healthFailures: 2 })).toEqual({
    text: 'health failing (2/3)',
    failing: true,
  })
  expect(
    healthStatusText({ ...base, healthFailures: 4, healthcheckFailuresThreshold: 5 })?.text
  ).toBe('health failing (4/5)')
})

test('a recorded error with no counted failures is unknown, not healthy', () => {
  expect(
    healthStatusText({ ...base, healthError: 'healthcheck not supported by this agent', lastHealthAt: new Date().toISOString() })
  ).toEqual({ text: 'health unknown', failing: false })
})

test('a clean check says when it was checked', () => {
  const view = healthStatusText({ ...base, lastHealthAt: new Date(Date.now() - 3_600_000).toISOString() })
  expect(view?.failing).toBe(false)
  expect(view?.text).toContain('health ok')
  expect(view?.text).toContain('checked')
})

test('a failure that restarted the service reads as restarted, not unknown', () => {
  const restarted = healthStatusText({
    ...base,
    healthFailures: 0,
    healthError: 'port 8080 closed',
    lastHealthAt: '2026-12-10T09:00:00Z',
    lastRunAt: '2026-12-10T09:00:05Z',
  })
  expect(restarted).toEqual({ text: 'restarted after health failure', failing: false })
})

test('never checked yet', () => {
  expect(healthStatusText(base)).toEqual({ text: 'health not checked yet', failing: false })
})
