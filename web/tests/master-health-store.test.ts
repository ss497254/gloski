import { afterEach, beforeEach, describe, expect, test } from 'bun:test'
import { useMasterHealthStore } from '@/shared/tower/health'

const originalFetch = globalThis.fetch
let shouldFail = false

const sampleResult = {
  status: 'ok' as const,
  generated_at: '2026-11-25T10:00:00Z',
  lines: [],
}

describe('useMasterHealthStore', () => {
  beforeEach(() => {
    shouldFail = false
    useMasterHealthStore.getState().reset()
    globalThis.fetch = (async () => {
      if (shouldFail) {
        return new Response(JSON.stringify({ success: false, error: 'master unreachable' }), {
          status: 502,
          headers: { 'Content-Type': 'application/json' },
        })
      }
      return new Response(JSON.stringify({ success: true, data: sampleResult }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      })
    }) as typeof globalThis.fetch
  })

  afterEach(() => {
    globalThis.fetch = originalFetch
  })

  test('records plain error on self-test failure and clears it on retry', async () => {
    shouldFail = true
    const failed = await useMasterHealthStore.getState().refresh()
    expect(failed).toBeNull()
    expect(useMasterHealthStore.getState().loading).toBe(false)
    expect(useMasterHealthStore.getState().error).toBe('master unreachable')

    shouldFail = false
    const ok = await useMasterHealthStore.getState().refresh()
    expect(ok).toEqual(sampleResult)
    expect(useMasterHealthStore.getState().error).toBeNull()
    expect(useMasterHealthStore.getState().result).toEqual(sampleResult)
  })
})
