// Walks every dashboard page at desktop and phone size against a running
// master, saves a screenshot of each, and fails on layout breakage that unit
// tests cannot see. Run it through scripts/ui-check.sh, which starts a scratch
// master first; or point it at any master:
//
//   bun scripts/ui-check.mjs http://127.0.0.1:8080 [output-dir]
//
// It checks, per page and size:
//   - the page renders without an uncaught error or the error boundary
//   - no API call is answered 404 (the dashboard is calling a route the master lacks)
//   - nothing sticks out past the right edge of the screen
//   - the device tab bar stays on one row
import { mkdirSync } from 'node:fs'
import { join } from 'node:path'
import { chromium } from 'playwright-core'
import { requireChromium } from './chromium.mjs'

const base = (process.argv[2] ?? 'http://127.0.0.1:8080').replace(/\/+$/, '')
const outDir = process.argv[3] ?? join(import.meta.dirname, '..', '.ui-check')

const sizes = [
  { name: 'desktop', viewport: { width: 1440, height: 900 } },
  { name: 'phone', viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true },
]

async function firstDeviceId() {
  const response = await fetch(`${base}/api/devices`)
  if (!response.ok) throw new Error(`GET /api/devices answered ${response.status}; is ${base} a Gloski master?`)
  const devices = (await response.json()).data?.devices ?? []
  const online = devices.find((device) => device.status === 'online') ?? devices[0]
  if (!online) throw new Error('The master has no devices yet; wait for its local agent to connect.')
  return online.id
}

/** Runs in the page: layout facts that must hold on every screen. */
function inspectLayout() {
  const viewportWidth = window.innerWidth
  const problems = []

  for (const element of document.querySelectorAll('body *')) {
    const box = element.getBoundingClientRect()
    if (box.width === 0 || box.height === 0 || box.right <= viewportWidth + 2 || box.left >= viewportWidth) continue
    // Content inside a sideways scroller or a clipped box is allowed to be wider than the screen.
    let parent = element.parentElement
    let contained = false
    while (parent) {
      const overflow = getComputedStyle(parent).overflowX
      if (overflow !== 'visible' && parent.getBoundingClientRect().right <= viewportWidth + 2) {
        contained = true
        break
      }
      parent = parent.parentElement
    }
    if (!contained) {
      const text = (element.textContent ?? '').trim().slice(0, 30)
      problems.push(
        `<${element.tagName.toLowerCase()}> "${text}" reaches ${Math.round(box.right)}px on a ${viewportWidth}px screen`
      )
      if (problems.length >= 3) break
    }
  }

  const tabs = [...document.querySelectorAll('nav[aria-label="Device sections"] a')]
  if (tabs.length > 0 && new Set(tabs.map((tab) => Math.round(tab.getBoundingClientRect().top))).size > 1) {
    problems.push('the device tab bar wraps onto more than one row')
  }
  if (document.body.innerText.includes('Something went wrong')) problems.push('the error boundary is showing')
  return problems
}

const executablePath = requireChromium()

const deviceId = await firstDeviceId()
const pages = [
  ['dashboard', '/'],
  ['devices', '/devices'],
  ['scripts', '/scripts'],
  ['health', '/health'],
  ['logs', '/logs'],
  ['settings', '/settings'],
  ['device-overview', `/devices/${deviceId}`],
  ['device-terminal', `/devices/${deviceId}/terminal`],
  ['device-files', `/devices/${deviceId}/files`],
  ['device-jobs', `/devices/${deviceId}/jobs`],
  ['device-services', `/devices/${deviceId}/services`],
  ['device-containers', `/devices/${deviceId}/containers`],
  ['device-settings', `/devices/${deviceId}/settings`],
]

mkdirSync(outDir, { recursive: true })
const browser = await chromium.launch({ executablePath, args: ['--no-sandbox'] })
const failures = []

for (const size of sizes) {
  const { name: sizeName, ...contextOptions } = size
  const context = await browser.newContext(contextOptions)
  const page = await context.newPage()
  let problems = []
  page.on('pageerror', (error) => problems.push(`uncaught error: ${error.message}`))
  page.on('response', (response) => {
    const path = new URL(response.url()).pathname
    if (path.startsWith('/api/') && response.status() === 404) problems.push(`404 from ${path}`)
  })

  for (const [name, path] of pages) {
    problems = []
    await page
      .goto(base + path, { waitUntil: 'networkidle' })
      .catch((error) => problems.push(`did not load: ${error.message}`))
    // Lazy route chunks and the first stats sample arrive just after the network goes quiet.
    await page.waitForTimeout(1200)
    problems.push(...(await page.evaluate(inspectLayout)))
    await page.screenshot({ path: join(outDir, `${sizeName}-${name}.png`) })

    const label = `${sizeName.padEnd(7)} ${name}`
    if (problems.length === 0) {
      console.log(`ok    ${label}`)
    } else {
      console.log(`FAIL  ${label}`)
      for (const problem of problems) console.log(`        ${problem}`)
      failures.push(label)
    }
  }
  await context.close()
}

await browser.close()
console.log(`\nScreenshots: ${outDir}`)
if (failures.length > 0) {
  console.log(`${failures.length} of ${pages.length * sizes.length} page checks failed.`)
  process.exit(1)
}
console.log(`All ${pages.length * sizes.length} page checks passed.`)
