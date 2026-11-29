// Opens one dashboard page in headless Chromium, runs a few steps on it like a
// user would, and reports what a person would notice: what is on the screen,
// errors in the console, and API calls that failed (with their trace ID).
// Run it through scripts/ui.sh, which points it at the scratch master.
//
//   bun scripts/ui-drive.mjs <base-url> <path> [--phone] [--out <dir>] [step...]
//
// {device} in the path or in a step is replaced by the first online device ID.
//
// Steps run in order. A selector is any Playwright selector: CSS, text=Run,
// role=button[name="Run"], [aria-label="Close"].
//   click=<selector>          click it
//   rightclick=<selector>     right-click it (for context menus)
//   fill=<selector>=<value>   type into an input (replaces its content)
//   type=<text>               type into whatever has focus (the terminal, an editor)
//   press=<key>               press a key: Enter, Escape, Control+a
//   wait=<ms>                 wait
//   waitfor=<selector>        wait until it is visible (10 s)
//   expect=<text>             fail unless the page shows this text
//   text=<selector>           print the text of the element
//   shot=<name>               save an extra screenshot now
//
// A final screenshot and the visible text of the page are always written.
// Exit code 1 when a step fails, the page throws, or the error boundary shows.
import { mkdirSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { chromium } from 'playwright-core'
import { requireChromium } from './chromium.mjs'

const args = process.argv.slice(2)
const phone = args.includes('--phone')
const outIndex = args.indexOf('--out')
const outDir = outIndex >= 0 ? args[outIndex + 1] : join(import.meta.dirname, '..', '.ui-check')
const rest = args.filter(
  (arg, index) => arg !== '--phone' && (outIndex < 0 || (index !== outIndex && index !== outIndex + 1))
)
const [baseArg, pathArg, ...steps] = rest
if (!baseArg || !pathArg) {
  console.error('usage: bun scripts/ui-drive.mjs <base-url> <path> [--phone] [--out <dir>] [step...]')
  process.exit(2)
}
const base = baseArg.replace(/\/+$/, '')

let deviceId = ''
if ([pathArg, ...steps].some((value) => value.includes('{device}'))) {
  const response = await fetch(`${base}/api/devices`)
  const devices = (await response.json()).data?.devices ?? []
  deviceId = (devices.find((device) => device.status === 'online') ?? devices[0])?.id ?? ''
  if (!deviceId) {
    console.error('The master has no devices, so {device} cannot be filled in.')
    process.exit(2)
  }
}
const fill = (value) => value.replaceAll('{device}', deviceId)

mkdirSync(outDir, { recursive: true })
const browser = await chromium.launch({ executablePath: requireChromium(), args: ['--no-sandbox'] })
const context = await browser.newContext(
  phone
    ? { viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true }
    : { viewport: { width: 1440, height: 900 } }
)
const page = await context.newPage()
page.setDefaultTimeout(10_000)

const problems = []
const notes = []
page.on('pageerror', (error) => problems.push(`uncaught error: ${error.message}`))
page.on('console', (message) => {
  // A failed request is reported below with its URL, which the console line lacks.
  if (message.type() === 'error' && !message.text().startsWith('Failed to load resource'))
    notes.push(`console error: ${message.text().slice(0, 300)}`)
})
page.on('response', (response) => {
  const url = new URL(response.url())
  if (response.status() < 400) return
  const trace = response.headers()['x-request-id']
  notes.push(
    `${response.status()} ${response.request().method()} ${url.pathname}${url.search}` +
      (trace ? `  trace=${trace}` : '')
  )
})

const prefix = phone ? 'drive-phone' : 'drive'
const shot = async (name) => {
  const file = join(outDir, `${prefix}-${name}.png`)
  await page.screenshot({ path: file })
  console.log(`screenshot: ${file}`)
}

async function run(step) {
  const cut = step.indexOf('=')
  const action = cut < 0 ? step : step.slice(0, cut)
  const value = cut < 0 ? '' : fill(step.slice(cut + 1))
  switch (action) {
    case 'click':
      return page.locator(value).first().click()
    case 'rightclick':
      return page.locator(value).first().click({ button: 'right' })
    case 'fill': {
      const split = value.lastIndexOf('=')
      if (split < 0) throw new Error('fill needs <selector>=<value>')
      return page
        .locator(value.slice(0, split))
        .first()
        .fill(value.slice(split + 1))
    }
    case 'type':
      return page.keyboard.type(value)
    case 'press':
      return page.keyboard.press(value)
    case 'wait':
      return page.waitForTimeout(Number(value))
    case 'waitfor':
      return page.locator(value).first().waitFor({ state: 'visible' })
    case 'expect':
      return page.getByText(value).first().waitFor({ state: 'visible' })
    case 'text':
      return console.log(`text of ${value}: ${(await page.locator(value).first().innerText()).trim()}`)
    case 'shot':
      return shot(value)
    default:
      throw new Error(`unknown step "${action}"`)
  }
}

const url = base + fill(pathArg)
console.log(`open ${url} (${phone ? 'phone 390x844' : 'desktop 1440x900'})`)
await page.goto(url, { waitUntil: 'networkidle' }).catch((error) => problems.push(`did not load: ${error.message}`))
// Lazy route chunks and the first stats sample arrive just after the network goes quiet.
await page.waitForTimeout(1200)

for (const step of steps) {
  try {
    await run(step)
    console.log(`ok    ${step}`)
  } catch (error) {
    console.log(`FAIL  ${step}`)
    problems.push(`step "${step}": ${error.message.split('\n')[0]}`)
    break
  }
}
// Let the result of the last step reach the screen.
await page.waitForTimeout(600)

const text = await page.evaluate(() => document.body.innerText)
if (text.includes('Something went wrong')) problems.push('the error boundary is showing')
await shot('final')
const textFile = join(outDir, `${prefix}-final.txt`)
writeFileSync(textFile, text)
console.log(`page text:  ${textFile}`)
console.log(`now at:     ${page.url()}`)
await browser.close()

for (const note of notes) console.log(`note  ${note}`)
for (const problem of problems) console.log(`FAIL  ${problem}`)
process.exit(problems.length > 0 ? 1 : 0)
