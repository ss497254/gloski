// Finds a Chromium for the UI scripts, which use playwright-core (no bundled browser).
import { existsSync, readdirSync } from 'node:fs'
import { homedir } from 'node:os'
import { join } from 'node:path'

/** Chromium from CHROME_PATH, or the newest one Playwright has downloaded on this machine. */
export function findChromium() {
  if (process.env.CHROME_PATH) return process.env.CHROME_PATH
  const cache = join(homedir(), '.cache', 'ms-playwright')
  if (!existsSync(cache)) return undefined
  const builds = readdirSync(cache)
    .filter((dir) => /^chromium-\d+$/.test(dir))
    .sort((a, b) => Number(b.split('-')[1]) - Number(a.split('-')[1]))
  for (const build of builds) {
    for (const sub of ['chrome-linux64/chrome', 'chrome-linux/chrome']) {
      const candidate = join(cache, build, sub)
      if (existsSync(candidate)) return candidate
    }
  }
  return undefined
}

/** The Chromium path, or exit with the command that installs one. */
export function requireChromium() {
  const path = findChromium()
  if (!path) {
    console.error('No Chromium found. Set CHROME_PATH, or run: bunx playwright-core install chromium')
    process.exit(2)
  }
  return path
}
