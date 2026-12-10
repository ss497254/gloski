import { afterAll, afterEach, expect, mock, test } from 'bun:test'
import { GlobalRegistrator } from '@happy-dom/global-registrator'
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import type { Job } from '@/shared/api'

GlobalRegistrator.register()
;(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true

const startJob = mock(async () => null)
const selectJob = mock(() => {})

mock.module('@/features/jobs/context', () => ({
  useJobsSelection: () => ({ selectedJob: null }),
  useJobsActions: () => ({
    selectJob,
    startJob,
    stopJob: mock(),
    deleteJob: mock(),
  }),
  useJobs: () => ({
    selectedJob: null,
    selectJob,
    startJob,
    stopJob: mock(),
    deleteJob: mock(),
  }),
}))
mock.module('@/shared/context', () => ({ useDevice: () => ({ deviceId: 'dev-1' }) }))

const { JobItem } = await import('@/features/jobs/components/JobItem')

const originalFetch = globalThis.fetch
let root: Root | null = null
let host: HTMLElement | null = null

function requests(): Array<[string, string, unknown]> {
  return (globalThis.fetch as ReturnType<typeof mock>).mock.calls.map((call) => {
    const [url, init] = call as [string, RequestInit]
    return [init?.method ?? 'GET', String(url), init?.body ? JSON.parse(init.body as string) : undefined]
  })
}

function job(extra: Partial<Job> = {}): Job {
  return {
    id: 'job-1',
    command: 'echo hi',
    cwd: '/srv',
    status: 'finished',
    created_at: '2026-11-29T10:00:00Z',
    ...extra,
  }
}

async function render(item: Job) {
  host = document.createElement('div')
  document.body.appendChild(host)
  root = createRoot(host)
  await act(async () => {
    root?.render(<JobItem job={item} />)
  })
  const button = host.querySelector('button[aria-label^="Re-run"]') as HTMLButtonElement
  await act(async () => {
    button.click()
    await Promise.resolve()
  })
}

afterEach(async () => {
  if (root) {
    await act(async () => {
      root?.unmount()
    })
  }
  root = null
  host?.remove()
  host = null
  globalThis.fetch = originalFetch
  startJob.mockClear()
  selectJob.mockClear()
})

afterAll(() => {
  GlobalRegistrator.unregister()
})

test('re-running a script job goes through the script run endpoint', async () => {
  globalThis.fetch = mock(() =>
    Promise.resolve(new Response(JSON.stringify({ data: { results: [{ device_id: 'dev-1', status: 'running' }] } })))
  ) as unknown as typeof fetch

  await render(job({ script_id: 'sc-1', run_kind: 'task' }))

  expect(startJob).not.toHaveBeenCalled()
  expect(requests()).toEqual([
    ['POST', '/api/scripts/sc-1/run', { device_ids: ['dev-1'], command: 'echo hi', cwd: '/srv' }],
  ])
})

test('re-running a service job restarts its target instead of starting a plain job', async () => {
  globalThis.fetch = mock(() =>
    Promise.resolve(new Response(JSON.stringify({ data: { status: 'restarting' } })))
  ) as unknown as typeof fetch

  await render(job({ script_id: 'sc-1', run_kind: 'service' }))

  expect(startJob).not.toHaveBeenCalled()
  expect(requests()).toEqual([['POST', '/api/scripts/sc-1/targets/dev-1/restart', undefined]])
})

test('an ad-hoc re-run never sends script_id or run_kind to the plain endpoint', async () => {
  globalThis.fetch = mock(() => new Response(null, { status: 204 })) as unknown as typeof fetch

  await render(job({ run_kind: 'adhoc' }))

  expect(requests()).toEqual([])
  expect(startJob).toHaveBeenCalledWith('echo hi', '/srv')
})
