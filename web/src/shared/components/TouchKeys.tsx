import { cn } from '@/shared/lib/utils'

/** Keys a phone keyboard does not have. `seq` is what the shell receives. */
const KEYS: Array<{ label: string; seq: string; cursor?: 'A' | 'B' | 'C' | 'D'; name: string }> = [
  { label: 'esc', seq: '\x1b', name: 'Escape' },
  { label: 'tab', seq: '\t', name: 'Tab' },
  { label: '↑', seq: '\x1b[A', cursor: 'A', name: 'Up' },
  { label: '↓', seq: '\x1b[B', cursor: 'B', name: 'Down' },
  { label: '←', seq: '\x1b[D', cursor: 'D', name: 'Left' },
  { label: '→', seq: '\x1b[C', cursor: 'C', name: 'Right' },
  { label: '^C', seq: '\x03', name: 'Interrupt (Ctrl+C)' },
  { label: '^D', seq: '\x04', name: 'End of input (Ctrl+D)' },
  { label: '|', seq: '|', name: 'Pipe' },
  { label: '/', seq: '/', name: 'Slash' },
  { label: '-', seq: '-', name: 'Dash' },
  { label: '~', seq: '~', name: 'Tilde' },
]

interface TouchKeysProps {
  /** True while the next typed letter will be sent as Ctrl+letter. */
  ctrlArmed: boolean
  onToggleCtrl: () => void
  /** Sends bytes to the active terminal. `cursor` marks arrow keys so the caller can honour application cursor mode. */
  onSend: (seq: string, cursor?: 'A' | 'B' | 'C' | 'D') => void
}

/**
 * A row of terminal keys for touch screens, where the on-screen keyboard has no
 * Esc, Tab, Ctrl or arrows. It is hidden for mouse and trackpad users.
 */
export function TouchKeys({ ctrlArmed, onToggleCtrl, onSend }: TouchKeysProps) {
  const keyClass =
    'h-9 min-w-10 shrink-0 rounded-md border border-border bg-muted/40 px-2.5 font-mono text-xs text-foreground active:bg-accent'
  // Keep focus on the terminal (so the on-screen keyboard stays open), but send
  // the key from pointerdown because preventing its default can suppress click.
  const sendOnPointerDown = (event: React.PointerEvent, action: () => void) => {
    if (!event.isPrimary || event.button !== 0) return
    event.preventDefault()
    action()
  }

  return (
    <div
      role="toolbar"
      aria-label="Terminal keys"
      className="hidden shrink-0 gap-1.5 overflow-x-auto border-t border-border bg-background px-2 py-1.5 scrollbar-none [@media(pointer:coarse)]:flex"
    >
      <button
        type="button"
        aria-pressed={ctrlArmed}
        aria-label="Ctrl: applies to the next key you type"
        onPointerDown={(event) => sendOnPointerDown(event, onToggleCtrl)}
        onClick={(event) => {
          if (event.detail === 0) onToggleCtrl()
        }}
        className={cn(keyClass, ctrlArmed && 'border-primary bg-primary text-primary-foreground')}
      >
        ctrl
      </button>
      {KEYS.map((key) => (
        <button
          key={key.label}
          type="button"
          aria-label={key.name}
          onPointerDown={(event) => sendOnPointerDown(event, () => onSend(key.seq, key.cursor))}
          onClick={(event) => {
            if (event.detail === 0) onSend(key.seq, key.cursor)
          }}
          className={keyClass}
        >
          {key.label}
        </button>
      ))}
    </div>
  )
}
