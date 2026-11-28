import { EmptyState, StatusDot } from '@/shared/components'
import { useDevice } from '@/shared/context'
import { cn } from '@/shared/lib/utils'
import { useTower } from '@/shared/tower'
import { Badge } from '@/ui/badge'
import { Button } from '@/ui/button'
import type { TerminalConnection } from '@/shared/api'
import { FitAddon } from '@xterm/addon-fit'
import { WebLinksAddon } from '@xterm/addon-web-links'
import { Terminal, type ITerminalInitOnlyOptions, type ITerminalOptions } from '@xterm/xterm'
import '@xterm/xterm/css/xterm.css'
import { Plus, RefreshCw, Terminal as TerminalIcon, WifiOff, X } from 'lucide-react'
import { useCallback, useEffect, useRef, useState } from 'react'
import { useSearchParams } from 'react-router-dom'

interface TerminalTab {
  id: string
  title: string
  cwd?: string
}

interface TerminalInstance {
  terminal: Terminal
  fitAddon: FitAddon
  connection: TerminalConnection | null
}

function getTerminalTheme(isDarkMode: boolean) {
  if (isDarkMode) {
    // Dark theme - optimized for readability
    return {
      background: '#0a0a0a',
      foreground: '#e0e0e0',
      cursor: '#3b82f6',
      cursorAccent: '#1a1a1a',
      selectionBackground: '#3b82f6' + '40', // 25% opacity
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
  } else {
    // Light theme - optimized for readability on light background
    return {
      background: '#ffffff',
      foreground: '#1f2937',
      cursor: '#2563eb',
      cursorAccent: '#ffffff',
      selectionBackground: '#2563eb' + '30', // 20% opacity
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
}

function getTerminalConfig(): ITerminalOptions & ITerminalInitOnlyOptions {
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

type TabStatus = 'connecting' | 'connected' | 'reconnecting' | 'disconnected'

function terminalTabsKey(deviceId: string): string {
  return `gloski-terminal-tabs:${deviceId}`
}

/** Tabs use random ids so a refresh reattaches to its own PTY, never another tab's. */
function loadTabs(deviceId: string, cwd: string): TerminalTab[] {
  try {
    const raw = sessionStorage.getItem(terminalTabsKey(deviceId))
    if (raw) {
      const parsed = JSON.parse(raw) as TerminalTab[]
      const valid = parsed.filter(
        (tab) => typeof tab?.id === 'string' && tab.id.length > 0 && typeof tab.title === 'string'
      )
      if (valid.length > 0) return valid
    }
  } catch {
    // Fall through to a fresh session.
  }
  return [{ id: crypto.randomUUID(), title: 'Terminal 1', cwd }]
}

export function TerminalPage() {
  const { device, deviceId } = useDevice()
  const { mode, devices } = useTower()
  const fleetDevice = devices.find((d) => d.id === deviceId)
  const isOnline = fleetDevice?.status === 'online'
  const [searchParams] = useSearchParams()
  const initialCwd = searchParams.get('cwd') || ''

  const [tabs, setTabs] = useState<TerminalTab[]>(() => loadTabs(deviceId, initialCwd))
  const [activeTab, setActiveTab] = useState(() => tabs[0]?.id ?? '')
  const [statuses, setStatuses] = useState<Record<string, TabStatus>>(() =>
    Object.fromEntries(tabs.map((tab) => [tab.id, 'connecting' as TabStatus]))
  )

  useEffect(() => {
    if (!deviceId) return
    try {
      sessionStorage.setItem(terminalTabsKey(deviceId), JSON.stringify(tabs))
    } catch {
      // Storage can be disabled; sessions then live only until refresh.
    }
  }, [deviceId, tabs])

  const terminalRefs = useRef<Map<string, HTMLDivElement>>(new Map())
  const instancesRef = useRef<Map<string, TerminalInstance>>(new Map())
  const viewportRef = useRef<HTMLDivElement>(null)

  const attachConnection = useCallback(
    (tabId: string, term: Terminal, cwd?: string) => {
      const connection = device.getClient().terminal.connect({
        cwd,
        sessionId: tabId,
        autoReconnect: true,
        maxReconnectAttempts: 5,
        reconnectDelay: 1000,
      })

      connection.on('open', () => {
        setStatuses((prev) => ({ ...prev, [tabId]: 'connected' }))
        connection.resize(term.cols, term.rows)
      })

      connection.on('data', (data: string) => {
        term.write(data)
      })

      connection.on('close', () => {
        setStatuses((prev) => ({ ...prev, [tabId]: 'disconnected' }))
        term.writeln('')
        term.writeln('\x1b[31mConnection closed\x1b[0m')
      })

      connection.on('error', () => {
        setStatuses((prev) => ({ ...prev, [tabId]: 'disconnected' }))
        term.writeln('\x1b[31mConnection error\x1b[0m')
      })

      connection.on('reconnecting', (attempt: number) => {
        setStatuses((prev) => ({ ...prev, [tabId]: 'reconnecting' }))
        term.writeln(`\x1b[33mReconnecting (attempt ${attempt})...\x1b[0m`)
      })

      connection.on('reconnected', () => {
        setStatuses((prev) => ({ ...prev, [tabId]: 'connected' }))
        term.writeln('\x1b[32mReconnected!\x1b[0m')
      })

      return connection
    },
    [device]
  )

  const createTerminalInstance = useCallback(
    (tabId: string, container: HTMLDivElement, cwd?: string) => {
      const term = new Terminal(getTerminalConfig())

      const fitAddon = new FitAddon()
      const webLinksAddon = new WebLinksAddon()

      term.loadAddon(fitAddon)
      term.loadAddon(webLinksAddon)
      term.open(container)
      fitAddon.fit()

      const connection = attachConnection(tabId, term, cwd)

      term.onData((data) => {
        instancesRef.current.get(tabId)?.connection?.write(data)
      })

      term.onResize(({ cols, rows }) => {
        instancesRef.current.get(tabId)?.connection?.resize(cols, rows)
      })

      instancesRef.current.set(tabId, { terminal: term, fitAddon, connection })
    },
    [attachConnection]
  )

  const reconnectTab = useCallback(
    (tabId: string) => {
      const instance = instancesRef.current.get(tabId)
      const tab = tabs.find((t) => t.id === tabId)
      if (!instance) return
      instance.connection?.close()
      setStatuses((prev) => ({ ...prev, [tabId]: 'connecting' }))
      instance.terminal.writeln('\x1b[36mReconnecting terminal…\x1b[0m')
      instance.connection = attachConnection(tabId, instance.terminal, tab?.cwd)
    },
    [attachConnection, tabs]
  )

  const destroyTerminalInstance = useCallback((tabId: string) => {
    const instance = instancesRef.current.get(tabId)
    if (instance) {
      instance.connection?.close()
      instance.terminal.dispose()
      instancesRef.current.delete(tabId)
    }
  }, [])

  // Destroy terminal instances when device goes offline so returning online
  // cleanly creates fresh xterm + WebSocket instances inside the newly mounted panels.
  useEffect(() => {
    if (isOnline) return
    const instances = instancesRef.current
    const tabIds = Array.from(instances.keys())
    tabIds.forEach((tabId) => destroyTerminalInstance(tabId))
    terminalRefs.current.clear()
  }, [isOnline, destroyTerminalInstance])

  // Handle tab changes and terminal creation
  useEffect(() => {
    if (!isOnline) return
    const container = terminalRefs.current.get(activeTab)
    if (!container) return

    // Check if instance already exists
    if (instancesRef.current.has(activeTab)) {
      // Just fit the existing terminal
      const instance = instancesRef.current.get(activeTab)
      instance?.fitAddon.fit()
      instance?.terminal.focus()
      return
    }

    // Create new terminal instance
    const tab = tabs.find((t) => t.id === activeTab)
    createTerminalInstance(activeTab, container, tab?.cwd)
  }, [activeTab, tabs, isOnline, createTerminalInstance])

  // Handle window and container resize (e.g. sidebar collapse or mobile keyboard)
  useEffect(() => {
    const handleResize = () => {
      const instance = instancesRef.current.get(activeTab)
      if (instance) {
        instance.fitAddon.fit()
        instance.connection?.resize(instance.terminal.cols, instance.terminal.rows)
      }
    }

    window.addEventListener('resize', handleResize)
    const viewport = viewportRef.current
    const observer = viewport && typeof ResizeObserver !== 'undefined' ? new ResizeObserver(() => handleResize()) : null
    if (viewport && observer) {
      observer.observe(viewport)
    }
    return () => {
      window.removeEventListener('resize', handleResize)
      observer?.disconnect()
    }
  }, [activeTab])

  // Cleanup on unmount
  useEffect(() => {
    const instances = instancesRef.current
    return () => {
      instances.forEach((_, tabId) => destroyTerminalInstance(tabId))
    }
  }, [destroyTerminalInstance])

  // Update terminal theme when dark/light mode toggles
  useEffect(() => {
    const observer = new MutationObserver((mutations) => {
      for (const mutation of mutations) {
        if (mutation.attributeName === 'class') {
          const isDark = document.documentElement.classList.contains('dark')
          const newTheme = getTerminalTheme(isDark)
          instancesRef.current.forEach((instance) => {
            instance.terminal.options.theme = newTheme
          })
        }
      }
    })

    observer.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ['class'],
    })

    return () => observer.disconnect()
  }, [])

  const addTab = useCallback(() => {
    const newId = crypto.randomUUID()
    setTabs((prev) => [...prev, { id: newId, title: `Terminal ${prev.length + 1}` }])
    setActiveTab(newId)
  }, [])

  const closeTab = useCallback(
    (tabId: string, e: React.MouseEvent) => {
      e.stopPropagation()
      if (tabs.length === 1) return // Don't close last tab.

      const remainingTabs = tabs.filter((tab) => tab.id !== tabId)
      destroyTerminalInstance(tabId)
      terminalRefs.current.delete(tabId)
      setTabs(remainingTabs)
      if (activeTab === tabId) setActiveTab(remainingTabs[remainingTabs.length - 1].id)
    },
    [activeTab, destroyTerminalInstance, tabs]
  )

  const activeStatus = statuses[activeTab] ?? 'connecting'

  if (mode === 'loading' || !fleetDevice) {
    return (
      <div className="flex h-full items-center justify-center p-6 text-sm text-muted-foreground">
        Connecting to device…
      </div>
    )
  }

  if (!isOnline) {
    return (
      <div className="flex h-full items-center justify-center p-6">
        <EmptyState
          icon={WifiOff}
          title={`${fleetDevice?.name ?? 'Device'} is offline`}
          description={
            fleetDevice?.offline_reason ||
            'Start or diagnose the agent from the device bar above to open a terminal session.'
          }
        />
      </div>
    )
  }

  return (
    <div className="h-full flex flex-col bg-background">
      {/* Tab bar */}
      <div className="terminal-tab-bar flex items-center bg-muted/40 border-b">
        <div
          role="tablist"
          aria-label="Terminal sessions"
          className="min-w-0 flex-1 flex items-center h-full overflow-x-auto"
        >
          {tabs.map((tab) => {
            const tabStatus = statuses[tab.id] ?? 'connecting'
            return (
              <div key={tab.id} className="flex h-full items-center border-r border-border">
                <button
                  id={`terminal-tab-${tab.id}`}
                  type="button"
                  role="tab"
                  aria-selected={activeTab === tab.id}
                  aria-controls={`terminal-panel-${tab.id}`}
                  tabIndex={activeTab === tab.id ? 0 : -1}
                  onClick={() => setActiveTab(tab.id)}
                  onKeyDown={(event) => {
                    const currentIndex = tabs.findIndex((item) => item.id === tab.id)
                    let nextIndex = currentIndex
                    if (event.key === 'ArrowRight') nextIndex = (currentIndex + 1) % tabs.length
                    else if (event.key === 'ArrowLeft') nextIndex = (currentIndex - 1 + tabs.length) % tabs.length
                    else if (event.key === 'Home') nextIndex = 0
                    else if (event.key === 'End') nextIndex = tabs.length - 1
                    else return

                    event.preventDefault()
                    const nextTab = tabs[nextIndex]
                    setActiveTab(nextTab.id)
                    document.getElementById(`terminal-tab-${nextTab.id}`)?.focus()
                  }}
                  className={cn(
                    'flex items-center gap-2 px-4 h-9 text-sm transition-colors',
                    activeTab === tab.id
                      ? 'bg-background text-foreground font-medium'
                      : 'text-muted-foreground hover:text-foreground hover:bg-accent/30'
                  )}
                >
                  <StatusDot
                    status={
                      tabStatus === 'connected' ? 'online' : tabStatus === 'reconnecting' ? 'connecting' : 'offline'
                    }
                    className="size-1.5"
                  />
                  <TerminalIcon className="h-3.5 w-3.5" />
                  <span className="truncate max-w-32">{tab.title}</span>
                </button>
                {tabs.length > 1 && (
                  <button
                    type="button"
                    onClick={(e) => closeTab(tab.id, e)}
                    className="mr-1 p-1 rounded transition-colors hover:bg-muted-foreground/20 hover:text-foreground"
                    aria-label={`Close ${tab.title}`}
                  >
                    <X className="h-3.5 w-3.5" />
                  </button>
                )}
              </div>
            )
          })}
          <Button variant="ghost" size="icon-sm" onClick={addTab} className="mx-1" aria-label="Add terminal">
            <Plus className="h-4 w-4" />
          </Button>
        </div>

        <div className="flex items-center gap-2 px-3 shrink-0">
          <Badge
            variant={
              activeStatus === 'connected' ? 'success' : activeStatus === 'disconnected' ? 'destructive' : 'secondary'
            }
            className="text-[10px]"
          >
            {activeStatus}
          </Badge>
          {activeStatus === 'disconnected' && (
            <Button variant="outline" size="sm" className="h-7 px-2 text-xs" onClick={() => reconnectTab(activeTab)}>
              <RefreshCw className="mr-1 h-3 w-3" />
              Reconnect
            </Button>
          )}
        </div>
      </div>

      {/* Terminal containers */}
      <div ref={viewportRef} className="terminal-viewport flex-1 relative overflow-hidden">
        {tabs.map((tab) => (
          <div
            key={tab.id}
            id={`terminal-panel-${tab.id}`}
            role="tabpanel"
            aria-labelledby={`terminal-tab-${tab.id}`}
            aria-hidden={activeTab !== tab.id}
            ref={(el) => {
              if (el) terminalRefs.current.set(tab.id, el)
              else terminalRefs.current.delete(tab.id)
            }}
            className={cn('absolute inset-0 p-1', activeTab === tab.id ? 'visible' : 'invisible')}
          />
        ))}
      </div>
    </div>
  )
}
