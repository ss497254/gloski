import { afterEach, expect, mock, test } from 'bun:test'
import { HttpClient } from '@/shared/api/http'
import { TerminalResource } from '@/shared/api/resources/terminal'

const originalFetch = globalThis.fetch

afterEach(() => {
  globalThis.fetch = originalFetch
})

function json(data: unknown): Response {
  return new Response(JSON.stringify({ success: true, data }), {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
  })
}

test('lists device-owned terminals and closes one for every browser', async () => {
  const calls: string[] = []
  globalThis.fetch = mock((url: string, init?: RequestInit) => {
    calls.push(`${init?.method ?? 'GET'} ${url}`)
    return Promise.resolve(
      url.includes('/terminals/')
        ? json(null)
        : json({ terminals: [{ id: 's1', title: 'Build', cwd: '/tmp', started_at: '2026-11-29T00:00:00Z' }] })
    )
  }) as typeof fetch

  const resource = new TerminalResource(new HttpClient({ url: 'http://localhost:8080' }))
  const listed = await resource.list()
  expect(listed.error).toBeNull()
  expect(listed.data?.[0]?.title).toBe('Build')

  const closed = await resource.close('s1')
  expect(closed.error).toBeNull()
  expect(calls[1]).toContain('POST')
  expect(calls[1]).toContain('/terminals/s1/close')
})
