import type { TerminalConnection } from '@/shared/api'
import { EmptyState, TouchKeys } from '@/shared/components'
import type { DeviceClient } from '@/shared/lib/device-client'
import { ctrlByte } from '@/shared/lib/ctrl-key'
import { ensureNerdFontStylesheet } from '@/shared/lib/nerd-font'
import { getTerminalConfig, getTerminalTheme } from '@/shared/lib/terminal-options'
import { useTower } from '@/shared/tower'
import { Badge } from '@/ui/badge'
import { Button } from '@/ui/button'
import { FitAddon } from '@xterm/addon-fit'
import { WebLinksAddon } from '@xterm/addon-web-links'
import { Terminal } from '@xterm/xterm'
import '@xterm/xterm/css/xterm.css'
import { Terminal as TerminalIcon, WifiOff, X } from 'lucide-react'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'

interface TerminalDrawerProps {
  /** Directory the shell starts in. */
  cwd: string
  /** One-off session id; the PTY is ended when this drawer goes away. */
  sessionId: string
  onClose: () => void
  /** The pane's device: the second pane's drawer must not use the main device. */
  device: DeviceClient
}

type DrawerStatus = 'connecting' | 'connected' | 'reconnecting' | 'disconnected'

interface DrawerInstance {
  terminal: Terminal
  fitAddon: FitAddon
  connection: TerminalConnection
}

const MIN_HEIGHT = 140

/**
 * VSCode-style bottom panel for the "Open in Terminal" file action. Unlike the
 * Terminal page, its PTY is temporary: no tab, URL or browser state is kept and
 * the session ends as soon as the drawer closes.
 */
export function TerminalDrawer({ cwd, sessionId, onClose, device }: TerminalDrawerProps) {
  ensureNerdFontStylesheet()
  const deviceId = device.id
  const { devices } = useTower()
  const client = useMemo(() => device.getClient(), [device])
  const fleetDevice = devices.find((item) => item.id === deviceId)
  const isOnline = fleetDevice?.status === 'online'

  const [status, setStatus] = useState<DrawerStatus>('connecting')
  const [ctrlArmed, setCtrlArmed] = useState(false)
  const ctrlArmedRef = useRef(false)
  const [height, setHeight] = useState(() => Math.round(Math.min(window.innerHeight * 0.4, 420)))
  const [maxHeight, setMaxHeight] = useState(() => Math.round(window.innerHeight * 0.8))
  const [dragging, setDragging] = useState(false)
  // The cap comes from the space above the status bar, not the drawer's own
  // height, or dragging upward would keep shrinking the limit.
  const currentHeight = Math.min(height, maxHeight)

  const containerRef = useRef<HTMLDivElement>(null)
  const viewportRef = useRef<HTMLDivElement>(null)
  const instanceRef = useRef<DrawerInstance | null>(null)
  const generationRef = useRef(0)

  const armCtrl = useCallback((armed: boolean) => {
    ctrlArmedRef.current = armed
    setCtrlArmed(armed)
  }, [])

  useEffect(() => {
    if (!isOnline) return
    const container = viewportRef.current?.querySelector<HTMLDivElement>('[data-terminal-surface]')
    if (!container) return
    generationRef.current++

    const terminal = new Terminal(getTerminalConfig())
    const fitAddon = new FitAddon()
    terminal.loadAddon(fitAddon)
    terminal.loadAddon(new WebLinksAddon())
    terminal.open(container)
    fitAddon.fit()

    const connection = client.terminal.connect({
      cwd,
      sessionId,
      title: `Files: ${cwd}`,
      autoReconnect: true,
      maxReconnectAttempts: 5,
      reconnectDelay: 1000,
    })
    instanceRef.current = { terminal, fitAddon, connection }

    connection.on('open', () => {
      setStatus('connected')
      connection.resize(terminal.cols, terminal.rows)
    })
    connection.on('data', (data: string) => terminal.write(data))
    connection.on('close', () => {
      setStatus('disconnected')
      terminal.writeln('\r\n\x1b[31mConnection closed\x1b[0m')
    })
    connection.on('error', () => {
      setStatus('disconnected')
      terminal.writeln('\r\n\x1b[31mConnection error\x1b[0m')
    })
    connection.on('reconnecting', () => setStatus('reconnecting'))
    connection.on('reconnected', () => {
      setStatus('connected')
      terminal.writeln('\r\n\x1b[32mReconnected\x1b[0m')
    })

    terminal.onData((data) => {
      const combined = ctrlArmedRef.current ? ctrlByte(data) : null
      if (combined !== null) armCtrl(false)
      instanceRef.current?.connection.write(combined ?? data)
    })
    terminal.onResize(({ cols, rows }) => instanceRef.current?.connection.resize(cols, rows))

    return () => {
      connection.close()
      terminal.dispose()
      instanceRef.current = null
    }
  }, [client, cwd, sessionId, isOnline, armCtrl])

  // Ending the drawer ends the PTY. Defer by a tick so React StrictMode's
  // mount/unmount/mount pass does not close a session that is attaching again.
  // A closed browser tab cannot rely on fetch; end the temporary PTY on unload.
  useEffect(() => {
    const endOnUnload = () => client.terminal.closeBeacon(sessionId)
    window.addEventListener('pagehide', endOnUnload)
    return () => window.removeEventListener('pagehide', endOnUnload)
  }, [client, sessionId])

  useEffect(() => {
    const generations = generationRef
    return () => {
      const generationAtClose = generations.current
      window.setTimeout(() => {
        if (generations.current === generationAtClose) void client.terminal.close(sessionId)
      }, 0)
    }
  }, [client, sessionId])

  useEffect(() => {
    // Coalesced like TerminalPage: one fit per frame during a window/drag
    // resize, and the agent is only told when the size actually changed.
    let frame = 0
    let lastCols = -1
    let lastRows = -1
    const fit = () => {
      frame = 0
      const instance = instanceRef.current
      if (!instance) return
      instance.fitAddon.fit()
      if (instance.terminal.cols !== lastCols || instance.terminal.rows !== lastRows) {
        lastCols = instance.terminal.cols
        lastRows = instance.terminal.rows
        instance.connection.resize(lastCols, lastRows)
      }
    }
    const schedule = () => {
      if (frame === 0) frame = requestAnimationFrame(fit)
    }
    window.addEventListener('resize', schedule)
    const viewport = viewportRef.current
    const observer = viewport && typeof ResizeObserver !== 'undefined' ? new ResizeObserver(schedule) : null
    if (viewport && observer) observer.observe(viewport)
    return () => {
      window.removeEventListener('resize', schedule)
      observer?.disconnect()
      if (frame !== 0) cancelAnimationFrame(frame)
    }
  }, [isOnline])

  useEffect(() => {
    const observer = new MutationObserver(() => {
      const theme = getTerminalTheme(document.documentElement.classList.contains('dark'))
      if (instanceRef.current) instanceRef.current.terminal.options.theme = theme
    })
    observer.observe(document.documentElement, { attributes: true, attributeFilter: ['class'] })
    return () => observer.disconnect()
  }, [])

  useEffect(() => {
    const available = containerRef.current?.parentElement
    const update = () => {
      const total = available?.getBoundingClientRect().height ?? window.innerHeight
      setMaxHeight(Math.max(MIN_HEIGHT, Math.round(total * 0.8)))
    }
    const observer = available && typeof ResizeObserver !== 'undefined' ? new ResizeObserver(update) : null
    if (available && observer) observer.observe(available)
    window.addEventListener('resize', update)
    return () => {
      observer?.disconnect()
      window.removeEventListener('resize', update)
    }
  }, [])

  useEffect(() => {
    if (!dragging) return
    const previousCursor = document.body.style.cursor
    const previousUserSelect = document.body.style.userSelect
    document.body.style.cursor = 'ns-resize'
    document.body.style.userSelect = 'none'
    return () => {
      document.body.style.cursor = previousCursor
      document.body.style.userSelect = previousUserSelect
    }
  }, [dragging])

  const sendTouchKey = useCallback(
    (seq: string, cursor?: 'A' | 'B' | 'C' | 'D') => {
      const instance = instanceRef.current
      if (!instance) return
      const combined = ctrlArmedRef.current ? ctrlByte(seq) : null
      const plain = cursor && instance.terminal.modes.applicationCursorKeysMode ? `\x1bO${cursor}` : seq
      instance.connection.write(combined ?? plain)
      if (combined !== null) armCtrl(false)
      instance.terminal.focus()
    },
    [armCtrl]
  )

  const handlePointerDown = (event: React.PointerEvent<HTMLDivElement>) => {
    event.preventDefault()
    event.currentTarget.setPointerCapture(event.pointerId)
    setDragging(true)
  }

  const handlePointerMove = (event: React.PointerEvent<HTMLDivElement>) => {
    if (!dragging || !containerRef.current) return
    const rect = containerRef.current.getBoundingClientRect()
    const next = rect.bottom - event.clientY
    setHeight(Math.min(Math.max(next, MIN_HEIGHT), maxHeight))
  }

  const handleKeyDown = (event: React.KeyboardEvent<HTMLDivElement>) => {
    let next = currentHeight
    if (event.key === 'ArrowUp') next += event.shiftKey ? 40 : 20
    else if (event.key === 'ArrowDown') next -= event.shiftKey ? 40 : 20
    else if (event.key === 'Home') next = maxHeight
    else if (event.key === 'End') next = MIN_HEIGHT
    else return
    event.preventDefault()
    setHeight(Math.min(Math.max(next, MIN_HEIGHT), maxHeight))
  }

  return (
    <div
      ref={containerRef}
      style={{ height: currentHeight }}
      className="flex shrink-0 flex-col border-t bg-background"
      aria-label="Terminal drawer"
    >
      <div
        role="separator"
        aria-label="Resize terminal drawer"
        aria-orientation="horizontal"
        aria-valuemin={MIN_HEIGHT}
        aria-valuemax={maxHeight}
        aria-valuenow={Math.round(currentHeight)}
        tabIndex={0}
        className={`h-1.5 shrink-0 cursor-ns-resize border-b bg-border transition-colors hover:bg-primary ${
          dragging ? 'bg-primary' : ''
        }`}
        onPointerDown={handlePointerDown}
        onPointerMove={handlePointerMove}
        onPointerUp={() => setDragging(false)}
        onPointerCancel={() => setDragging(false)}
        onKeyDown={handleKeyDown}
      />
      <div className="flex h-9 shrink-0 items-center gap-2 border-b bg-muted/40 px-3">
        <TerminalIcon className="size-3.5 shrink-0 text-muted-foreground" />
        <span className="min-w-0 flex-1 truncate font-mono text-xs text-muted-foreground" title={cwd}>
          {cwd}
        </span>
        <Badge
          variant={
            isOnline && status === 'connected'
              ? 'success'
              : !isOnline || status === 'disconnected'
                ? 'destructive'
                : 'secondary'
          }
          className="text-[10px] capitalize"
        >
          {isOnline ? status : 'offline'}
        </Badge>
        <Button
          variant="ghost"
          size="icon-sm"
          onClick={onClose}
          aria-label="Close terminal"
          title="Close terminal and end this session"
        >
          <X className="size-4" />
        </Button>
      </div>
      <div ref={viewportRef} className="relative min-h-0 flex-1 overflow-hidden">
        {isOnline ? (
          <div data-terminal-surface className="absolute inset-0 p-1" />
        ) : (
          <EmptyState
            icon={WifiOff}
            title={`${fleetDevice?.name ?? deviceId} is offline`}
            description={fleetDevice?.offline_reason || 'Start the agent to open a terminal here.'}
            className="h-full"
          />
        )}
      </div>
      {isOnline && (
        <TouchKeys ctrlArmed={ctrlArmed} onToggleCtrl={() => armCtrl(!ctrlArmedRef.current)} onSend={sendTouchKey} />
      )}
    </div>
  )
}
