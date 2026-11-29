import { afterAll, afterEach, expect, test } from 'bun:test'
import { GlobalRegistrator } from '@happy-dom/global-registrator'
import { act, useState } from 'react'
import { createRoot, type Root } from 'react-dom/client'

GlobalRegistrator.register()
;(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true

const { DeployDeviceDialog } = await import('@/shared/components/DeployDeviceDialog')

const originalFetch = globalThis.fetch
let pollCalls = 0
let resolveDeploy = false

function jsonResponse(data: unknown, status = 200) {
  return new Response(JSON.stringify({ success: true, data }), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

let root: Root | null = null
let host: HTMLElement | null = null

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
  localStorage.removeItem('gloski-ssh-user')
  pollCalls = 0
  resolveDeploy = false
})

afterAll(() => {
  GlobalRegistrator.unregister()
})

test('does not restart deployment polling when parent re-renders with new inline callbacks', async () => {
  globalThis.fetch = (async (input: RequestInfo | URL) => {
    const url = String(input)
    if (url.endsWith('/api/tailnet/peers')) {
      return jsonResponse({
        available: true,
        peers: [
          { hostname: 'alpha', dns_name: 'alpha.ts.net', ips: ['100.64.0.1'], os: 'linux', online: true, self: false },
        ],
      })
    }
    if (url.endsWith('/api/devices/deploy')) {
      return jsonResponse({ id: 'dep-1', name: 'alpha', status: 'starting' })
    }
    if (url.endsWith('/api/deployments/dep-1')) {
      pollCalls += 1
      return jsonResponse({
        id: 'dep-1',
        name: 'alpha',
        status: resolveDeploy ? 'running' : 'starting',
      })
    }
    return new Response('not found', { status: 404 })
  }) as typeof globalThis.fetch

  let deployedCount = 0
  let closed = false

  function Wrapper() {
    const [, setTick] = useState(0)
    return (
      <div>
        <button type="button" data-testid="rerender" onClick={() => setTick((t) => t + 1)}>
          rerender
        </button>
        <DeployDeviceDialog
          open={true}
          onOpenChange={(open) => {
            if (!open) closed = true
          }}
          onDeployed={() => {
            deployedCount += 1
          }}
        />
      </div>
    )
  }

  localStorage.setItem('gloski-ssh-user', 'root')
  host = document.createElement('div')
  document.body.appendChild(host)
  root = createRoot(host)

  await act(async () => {
    root?.render(<Wrapper />)
  })

  // Wait for bootstrap tailnet peer fetch to finish enabling the submit button
  let submitBtn: HTMLButtonElement | null = null
  for (let i = 0; i < 40; i++) {
    await act(async () => {
      await new Promise((r) => setTimeout(r, 15))
    })
    submitBtn = document.body.querySelector('button[type="submit"]') as HTMLButtonElement | null
    if (submitBtn && !submitBtn.disabled) break
  }
  if (!submitBtn) throw new Error('deploy submit button missing')
  expect(submitBtn.disabled).toBe(false)

  resolveDeploy = true
  await act(async () => {
    submitBtn.click()
  })

  const rerenderBtn = host.querySelector('[data-testid="rerender"]') as HTMLButtonElement
  // Trigger multiple parent re-renders with fresh inline callbacks while the
  // 700ms initial poll timer is pending.
  for (let i = 0; i < 3; i++) {
    await new Promise((r) => setTimeout(r, 150))
    await act(async () => {
      rerenderBtn.click()
    })
  }

  // Wait past the initial 700ms timer window (3 * 150ms = 450ms elapsed so far).
  await act(async () => {
    await new Promise((r) => setTimeout(r, 350))
  })

  expect(pollCalls).toBe(1)
  expect(deployedCount).toBe(1)
  expect(closed).toBe(true)
})

test('keeps the tailnet failure reason when discovery throws', async () => {
  globalThis.fetch = (async (input: RequestInfo | URL) => {
    if (String(input).endsWith('/api/tailnet/peers')) throw new Error('tailscale down')
    return new Response('not found', { status: 404 })
  }) as typeof globalThis.fetch

  host = document.createElement('div')
  document.body.appendChild(host)
  root = createRoot(host)
  await act(async () => {
    root?.render(<DeployDeviceDialog open={true} onOpenChange={() => {}} onDeployed={() => {}} />)
  })
  for (let i = 0; i < 40; i++) {
    await act(async () => {
      await new Promise((r) => setTimeout(r, 15))
    })
    if (document.body.textContent?.includes('tailscale down')) break
  }

  expect(document.body.textContent).toContain('Tailnet discovery unavailable')
  expect(document.body.textContent).toContain('tailscale down')
})

test('one failed status poll does not mark a deployment as failed', async () => {
  let polls = 0
  globalThis.fetch = (async (input: RequestInfo | URL) => {
    const url = String(input)
    if (url.endsWith('/api/tailnet/peers')) {
      return jsonResponse({
        available: true,
        peers: [
          { hostname: 'beta', dns_name: 'beta.ts.net', ips: ['100.64.0.2'], os: 'linux', online: true, self: false },
        ],
      })
    }
    if (url.endsWith('/api/devices/deploy')) return jsonResponse({ id: 'dep-2', name: 'beta', status: 'starting' })
    if (url.endsWith('/api/deployments/dep-2')) {
      polls += 1
      if (polls === 1) throw new Error('Failed to fetch')
      return jsonResponse({ id: 'dep-2', name: 'beta', status: 'running' })
    }
    return new Response('not found', { status: 404 })
  }) as typeof globalThis.fetch

  let deployedCount = 0
  let closed = false
  localStorage.setItem('gloski-ssh-user', 'root')
  host = document.createElement('div')
  document.body.appendChild(host)
  root = createRoot(host)
  await act(async () => {
    root?.render(
      <DeployDeviceDialog
        open={true}
        onOpenChange={(open) => {
          if (!open) closed = true
        }}
        onDeployed={() => {
          deployedCount += 1
        }}
      />
    )
  })

  let submitBtn: HTMLButtonElement | null = null
  for (let i = 0; i < 40; i++) {
    await act(async () => {
      await new Promise((r) => setTimeout(r, 15))
    })
    submitBtn = document.body.querySelector('button[type="submit"]') as HTMLButtonElement | null
    if (submitBtn && !submitBtn.disabled) break
  }
  if (!submitBtn) throw new Error('deploy submit button missing')
  await act(async () => {
    submitBtn?.click()
  })

  for (let i = 0; i < 60; i++) {
    await act(async () => {
      await new Promise((r) => setTimeout(r, 40))
    })
    if (deployedCount > 0) break
  }

  expect(polls).toBeGreaterThanOrEqual(2)
  expect(deployedCount).toBe(1)
  expect(closed).toBe(true)
  expect(document.body.textContent).not.toContain('Failed to fetch')
})
