import type { TerminalConnection } from '@/shared/api'
import { EmptyState, StatusDot } from '@/shared/components'
import { useDevice } from '@/shared/context'
import { cn } from '@/shared/lib/utils'
import { useTower } from '@/shared/tower'
import { Badge } from '@/ui/badge'
import { Button } from '@/ui/button'
import { FitAddon } from '@xterm/addon-fit'
import { WebLinksAddon } from '@xterm/addon-web-links'
import { Terminal, type ITerminalInitOnlyOptions, type ITerminalOptions } from '@xterm/xterm'
import '@xterm/xterm/css/xterm.css'
import { Plus, RefreshCw, Terminal as TerminalIcon, WifiOff, X } from 'lucide-react'
import { useCallback, useEffect, useRef, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { toast } from 'sonner'
import { TouchKeys } from '../components/TouchKeys'
import { ctrlByte } from '../lib/ctrl-key'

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

type TabStatus = 'connecting' | 'connected' | 'reconnecting' | 'disconnected' | 'idle'

const SESSION_REFRESH_MS = 5000

export function TerminalPage() {
  const { device, deviceId } = useDevice()
  const { mode, devices } = useTower()
  const fleetDevice = devices.find((d) => d.id === deviceId)
  const isOnline = fleetDevice?.status === 'online'
  const [searchParams] = useSearchParams()
  const initialCwd = searchParams.get('cwd') || ''

  // Sessions are owned by the device, not by this browser. Tabs are a local
  // view of the live PTYs reported by the agent.
  const [tabs, setTabs] = useState<TerminalTab[]>([])
  const [activeTab, setActiveTab] = useState('')
  const [statuses, setStatuses] = useState<Record<string, TabStatus>>({})

  const terminalRefs = useRef<Map<string, HTMLDivElement>>(new Map())
  const instancesRef = useRef<Map<string, TerminalInstance>>(new Map())
  const viewportRef = useRef<HTMLDivElement>(null)
  // Sticky Ctrl from the touch key row: the next typed letter is sent as Ctrl+letter.
  const [ctrlArmed, setCtrlArmed] = useState(false)
  const ctrlArmedRef = useRef(false)
  const armCtrl = useCallback((armed: boolean) => {
    ctrlArmedRef.current = armed
    setCtrlArmed(armed)
  }, [])
  const refreshRef = useRef<() => void>(() => {})
  const seenRemote = useRef<Set<string>>(new Set())
  const tabsRef = useRef<TerminalTab[]>([])

  useEffect(() => {
    tabsRef.current = tabs
  }, [tabs])

  const refreshSessions = useCallback(async () => {
    if (!deviceId) return
    const result = await device.getClient().terminal.list()
    if (result.error) return
    const sessions = result.data
    const remote = new Map(sessions.map((session) => [session.id, session]))
    sessions.forEach((session) => seenRemote.current.add(session.id))

    // Keep locally created tabs until the agent reports them; drop only
    // sessions that were once remote and have since been closed.
    let next = tabsRef.current
      .filter((tab) => !seenRemote.current.has(tab.id) || remote.has(tab.id))
      .map((tab) => {
        const session = remote.get(tab.id)
        return session ? { ...tab, title: session.title || tab.title, cwd: session.cwd || tab.cwd } : tab
      })
    for (const session of sessions) {
      if (!next.some((tab) => tab.id === session.id)) {
        next = [...next, { id: session.id, title: session.title || 'Terminal', cwd: session.cwd }]
      }
    }
    // A brand-new device starts with one terminal; everything after that
    // comes from the device so all browsers see the same sessions.
    if (next.length === 0) {
      next = [{ id: crypto.randomUUID(), title: 'Terminal 1', cwd: initialCwd }]
    }
    tabsRef.current = next
    setTabs(next)
    setActiveTab((current) => (next.some((tab) => tab.id === current) ? current : next[0].id))
  }, [device, deviceId, initialCwd])

  useEffect(() => {
    refreshRef.current = () => void refreshSessions()
  }, [refreshSessions])

  useEffect(() => {
    if (!isOnline) return
    refreshRef.current()
    const interval = window.setInterval(() => refreshRef.current(), SESSION_REFRESH_MS)
    const onFocus = () => refreshRef.current()
    window.addEventListener('focus', onFocus)
    return () => {
      window.clearInterval(interval)
      window.removeEventListener('focus', onFocus)
    }
  }, [isOnline, deviceId])

  const attachConnection = useCallback(
    (tab: TerminalTab, term: Terminal) => {
      const connection = device.getClient().terminal.connect({
        cwd: tab.cwd,
        sessionId: tab.id,
        title: tab.title,
        autoReconnect: true,
        maxReconnectAttempts: 5,
        reconnectDelay: 1000,
      })

      connection.on('open', () => {
        setStatuses((prev) => ({ ...prev, [tab.id]: 'connected' }))
        connection.resize(term.cols, term.rows)
      })
      connection.on('data', (data: string) => term.write(data))
      connection.on('close', () => {
        setStatuses((prev) => ({ ...prev, [tab.id]: 'disconnected' }))
        term.writeln('')
        term.writeln('\x1b[31mConnection closed\x1b[0m')
        refreshRef.current()
      })
      connection.on('error', () => {
        setStatuses((prev) => ({ ...prev, [tab.id]: 'disconnected' }))
        term.writeln('\x1b[31mConnection error\x1b[0m')
      })
      connection.on('reconnecting', (attempt: number) => {
        setStatuses((prev) => ({ ...prev, [tab.id]: 'reconnecting' }))
        term.writeln(`\x1b[33mReconnecting (attempt ${attempt})...\x1b[0m`)
      })
      connection.on('reconnected', () => {
        setStatuses((prev) => ({ ...prev, [tab.id]: 'connected' }))
        term.writeln('\x1b[32mReconnected!\x1b[0m')
      })

      return connection
    },
    [device]
  )

  const createTerminalInstance = useCallback(
    (tabId: string, container: HTMLDivElement, tab: TerminalTab) => {
      const term = new Terminal(getTerminalConfig())
      const fitAddon = new FitAddon()
      const webLinksAddon = new WebLinksAddon()
      term.loadAddon(fitAddon)
      term.loadAddon(webLinksAddon)
      term.open(container)
      fitAddon.fit()

      const connection = attachConnection(tab, term)
      term.onData((data) => {
        // Ctrl stays armed until a key it can combine with arrives.
        const combined = ctrlArmedRef.current ? ctrlByte(data) : null
        if (combined !== null) armCtrl(false)
        instancesRef.current.get(tabId)?.connection?.write(combined ?? data)
      })
      term.onResize(({ cols, rows }) => instancesRef.current.get(tabId)?.connection?.resize(cols, rows))
      instancesRef.current.set(tabId, { terminal: term, fitAddon, connection })
    },
    [attachConnection, armCtrl]
  )

  const sendTouchKey = useCallback(
    (seq: string, cursor?: 'A' | 'B' | 'C' | 'D') => {
      const instance = instancesRef.current.get(activeTab)
      if (!instance) return
      // Full-screen programs such as vim and less switch arrows to "application" sequences.
      const combined = ctrlArmedRef.current ? ctrlByte(seq) : null
      const plain = cursor && instance.terminal.modes.applicationCursorKeysMode ? `\x1bO${cursor}` : seq
      instance.connection?.write(combined ?? plain)
      if (combined !== null) armCtrl(false)
      instance.terminal.focus()
    },
    [activeTab, armCtrl]
  )

  const reconnectTab = useCallback(
    (tabId: string) => {
      const instance = instancesRef.current.get(tabId)
      const tab = tabs.find((item) => item.id === tabId)
      if (!instance) return
      instance.connection?.close()
      setStatuses((prev) => ({ ...prev, [tabId]: 'connecting' }))
      instance.terminal.writeln('\x1b[36mReconnecting terminal…\x1b[0m')
      if (tab) instance.connection = attachConnection(tab, instance.terminal)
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

  useEffect(() => {
    if (isOnline) return
    const tabIds = Array.from(instancesRef.current.keys())
    tabIds.forEach((tabId) => destroyTerminalInstance(tabId))
    terminalRefs.current.clear()
  }, [isOnline, destroyTerminalInstance])

  useEffect(() => {
    if (!isOnline) return
    const container = terminalRefs.current.get(activeTab)
    if (!container) return
    const instance = instancesRef.current.get(activeTab)
    if (instance) {
      instance.fitAddon.fit()
      instance.terminal.focus()
      return
    }
    const tab = tabs.find((item) => item.id === activeTab)
    if (tab) createTerminalInstance(activeTab, container, tab)
  }, [activeTab, tabs, isOnline, createTerminalInstance])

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
    const observer = viewport && typeof ResizeObserver !== 'undefined' ? new ResizeObserver(handleResize) : null
    if (viewport && observer) observer.observe(viewport)
    return () => {
      window.removeEventListener('resize', handleResize)
      observer?.disconnect()
    }
  }, [activeTab])

  useEffect(() => {
    const instances = instancesRef.current
    return () => {
      // Dropping a viewer does not end the PTY; it stays on the device.
      instances.forEach((_, tabId) => destroyTerminalInstance(tabId))
    }
  }, [destroyTerminalInstance])

  useEffect(() => {
    const observer = new MutationObserver(() => {
      const isDark = document.documentElement.classList.contains('dark')
      const newTheme = getTerminalTheme(isDark)
      instancesRef.current.forEach((instance) => {
        instance.terminal.options.theme = newTheme
      })
    })
    observer.observe(document.documentElement, { attributes: true, attributeFilter: ['class'] })
    return () => observer.disconnect()
  }, [])

  const addTab = useCallback(() => {
    const tab: TerminalTab = {
      id: crypto.randomUUID(),
      title: `Terminal ${tabs.length + 1}`,
      cwd: initialCwd,
    }
    setTabs((prev) => {
      tabsRef.current = [...prev, tab]
      return tabsRef.current
    })
    setActiveTab(tab.id)
  }, [tabs.length, initialCwd])

  const closeTab = useCallback(
    async (tabId: string, event: React.MouseEvent) => {
      event.stopPropagation()
      const tab = tabs.find((item) => item.id === tabId)
      if (!tab) return
      if (!window.confirm(`Close ${tab.title}? It will end for every browser attached.`)) return
      const result = await device.getClient().terminal.close(tabId)
      if (result.error) {
        toast.error(result.error.message)
        return
      }
      destroyTerminalInstance(tabId)
      terminalRefs.current.delete(tabId)
      const remaining = tabsRef.current.filter((item) => item.id !== tabId)
      tabsRef.current = remaining
      setTabs(remaining)
      setActiveTab((current) => (current === tabId ? (remaining[0]?.id ?? '') : current))
    },
    [tabs, device, destroyTerminalInstance]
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
          title={`${fleetDevice.name} is offline`}
          description={
            fleetDevice.offline_reason ||
            'Start or diagnose the agent from the device bar above to open a terminal session.'
          }
        />
      </div>
    )
  }

  return (
    <div className="h-full flex flex-col bg-background">
      <div className="terminal-tab-bar flex items-center bg-muted/40 border-b">
        <div
          role="tablist"
          aria-label="Terminal sessions"
          className="min-w-0 flex-1 flex items-center h-full overflow-x-auto"
        >
          {tabs.map((tab) => {
            const tabStatus = tab.id === activeTab ? (statuses[tab.id] ?? 'connecting') : (statuses[tab.id] ?? 'idle')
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
                    setActiveTab(tabs[nextIndex].id)
                    document.getElementById(`terminal-tab-${tabs[nextIndex].id}`)?.focus()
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
                <button
                  type="button"
                  onClick={(event) => void closeTab(tab.id, event)}
                  className="mr-1 rounded p-2 transition-colors hover:bg-muted-foreground/20 hover:text-foreground md:p-1"
                  aria-label={`Close ${tab.title}`}
                  title="Close for everyone"
                >
                  <X className="h-3.5 w-3.5" />
                </button>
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

      <div ref={viewportRef} className="terminal-viewport flex-1 relative overflow-hidden">
        {tabs.length === 0 ? (
          <div className="flex h-full flex-col items-center justify-center gap-3 text-sm text-muted-foreground">
            <TerminalIcon className="h-8 w-8" />
            No terminal sessions.
            <Button variant="outline" size="sm" onClick={addTab}>
              <Plus className="mr-1 h-4 w-4" />
              New terminal
            </Button>
          </div>
        ) : (
          tabs.map((tab) => (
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
          ))
        )}
      </div>

      {tabs.length > 0 && (
        <TouchKeys ctrlArmed={ctrlArmed} onToggleCtrl={() => armCtrl(!ctrlArmedRef.current)} onSend={sendTouchKey} />
      )}
    </div>
  )
}
