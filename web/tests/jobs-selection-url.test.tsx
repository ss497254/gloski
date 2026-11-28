import { afterAll, afterEach, expect, mock, test } from 'bun:test'
import { GlobalRegistrator } from '@happy-dom/global-registrator'
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { MemoryRouter, useLocation, useNavigate } from 'react-router-dom'

GlobalRegistrator.register()
;(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true

const device = {
  getClient: () => ({
    jobs: {
      list: async () => ({ data: [], error: null }),
    },
  }),
}

mock.module('@/shared/context', () => ({
  useDevice: () => ({ deviceId: 'alpha', device }),
}))

const { JobsProvider, useJobs } = await import('@/features/jobs/context')

function Harness() {
  const { selectedJob, selectJob } = useJobs()
  const location = useLocation()
  const navigate = useNavigate()
  return (
    <>
      <span data-testid="selected">{selectedJob ?? 'none'}</span>
      <span data-testid="search">{location.search}</span>
      <button onClick={() => selectJob('job-2')}>select</button>
      <button onClick={() => navigate('/devices/alpha/jobs')}>drop</button>
    </>
  )
}

let root: Root | null = null
let host: HTMLElement | null = null

function text(testId: string): string {
  return host?.querySelector(`[data-testid="${testId}"]`)?.textContent ?? ''
}

async function render(entry: string) {
  if (!root) {
    host = document.createElement('div')
    document.body.appendChild(host)
    root = createRoot(host)
  }
  await act(async () => {
    root?.render(
      <MemoryRouter initialEntries={[entry]}>
        <JobsProvider>
          <Harness />
        </JobsProvider>
      </MemoryRouter>
    )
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
})

afterAll(() => {
  GlobalRegistrator.unregister()
})

test('selecting a job writes it to the URL and dropping it from the URL clears the selection', async () => {
  await render('/devices/alpha/jobs')
  expect(text('selected')).toBe('none')
  expect(text('search')).toBe('')

  const select = host?.querySelector('button')
  await act(async () => {
    select?.click()
    await Promise.resolve()
  })
  expect(text('selected')).toBe('job-2')
  expect(text('search')).toContain('job=job-2')

  const drop = host?.querySelectorAll('button')[1]
  await act(async () => {
    drop?.click()
    await Promise.resolve()
  })
  expect(text('selected')).toBe('none')
  expect(text('search')).toBe('')
})

test('a job id already in the URL is selected on first render', async () => {
  await render('/devices/alpha/jobs?job=job-9')
  expect(text('selected')).toBe('job-9')
  expect(text('search')).toContain('job=job-9')
})
