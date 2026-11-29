import type { ITerminalInitOnlyOptions, ITerminalOptions } from '@xterm/xterm'

export function getTerminalTheme(isDarkMode: boolean) {
  if (isDarkMode) {
    return {
      background: '#0a0a0a',
      foreground: '#e0e0e0',
      cursor: '#3b82f6',
      cursorAccent: '#1a1a1a',
      selectionBackground: '#3b82f6' + '40',
      black: '#4b5563',
      red: '#ff6b6b',
      green: '#51cf66',
      yellow: '#ffd43b',
      blue: '#4dabf7',
      magenta: '#da77f2',
      cyan: '#22d3ee',
      white: '#d0d0d0',
      brightBlack: '#808080',
      brightRed: '#ff8787',
      brightGreen: '#69db7c',
      brightYellow: '#ffec99',
      brightBlue: '#74c0fc',
      brightMagenta: '#e599f7',
      brightCyan: '#4dd0e1',
      brightWhite: '#f8f8f8',
    }
  }
  return {
    background: '#ffffff',
    foreground: '#1f2937',
    cursor: '#2563eb',
    cursorAccent: '#ffffff',
    selectionBackground: '#2563eb' + '30',
    black: '#1f2937',
    red: '#dc2626',
    green: '#16a34a',
    yellow: '#d97706',
    blue: '#2563eb',
    magenta: '#9333ea',
    cyan: '#0891b2',
    white: '#e5e7eb',
    brightBlack: '#6b7280',
    brightRed: '#ef4444',
    brightGreen: '#22c55e',
    brightYellow: '#eab308',
    brightBlue: '#3b82f6',
    brightMagenta: '#a855f7',
    brightCyan: '#06b6d4',
    brightWhite: '#f3f4f6',
  }
}

export function getTerminalConfig(): ITerminalOptions & ITerminalInitOnlyOptions {
  const isCompact = typeof window !== 'undefined' && window.innerWidth < 640
  return {
    cursorBlink: true,
    fontSize: isCompact ? 12 : 14,
    fontWeight: '500',
    fontFamily: 'NerdFontsSymbols Nerd Font, Menlo, Monaco, "Courier New", monospace',
    theme: getTerminalTheme(document.documentElement.classList.contains('dark')),
    allowProposedApi: true,
  }
}
