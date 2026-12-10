let injected = false

/**
 * Load the Nerd Font stylesheet (terminal glyphs) on first terminal use.
 * It used to be a render-blocking <link> in index.html — an external DNS/TLS
 * fetch on every page load, and a hang risk for an offline homelab — for
 * glyphs only terminals ever paint.
 */
export function ensureNerdFontStylesheet(): void {
  if (injected || typeof document === 'undefined') return
  injected = true
  const link = document.createElement('link')
  link.rel = 'stylesheet'
  link.href = 'https://www.nerdfonts.com/assets/css/webfont.css'
  document.head.appendChild(link)
}
