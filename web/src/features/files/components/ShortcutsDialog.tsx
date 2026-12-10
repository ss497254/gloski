import { Button } from '@/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/ui/dialog'

const SHORTCUTS: Array<[string, string]> = [
  ['↑ / ↓', 'Move the cursor (in grid view, by row)'],
  ['Shift + ↑ / ↓', 'Extend the selection from the anchor (can shrink back)'],
  ['Shift + Home / End', 'Extend the selection to the first/last item'],
  ['PageUp / PageDown', 'Move by a page'],
  ['Home / End', 'First / last item'],
  ['Type letters', 'Jump to the next item with that name prefix'],
  ['Space', 'Toggle the checkbox of the cursor item'],
  ['Enter', 'Open a folder / preview a file'],
  ['Ctrl/Cmd + click', 'Toggle an item’s checkbox'],
  ['Shift + click', 'Select the range from the anchor'],
  ['Ctrl/Cmd + A', 'Select all'],
  ['Ctrl/Cmd + C / X / V', 'Copy / cut the selection, paste into this folder'],
  ['F2', 'Rename the cursor item'],
  ['Delete', 'Delete the selection (or cursor item) after confirming'],
  ['Backspace or Alt + ↑', 'Go to the parent folder'],
  ['Escape', 'Clear the selection, or close the preview'],
  ['Tab (split view)', 'Switch the active pane'],
  ['F5 / F6 (split view)', 'Copy / move the selection to the other pane'],
  ['?', 'This dialog'],
]

interface ShortcutsDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
}

/** Keyboard shortcuts for the file list, opened with ?. */
export function ShortcutsDialog({ open, onOpenChange }: ShortcutsDialogProps) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>Keyboard shortcuts</DialogTitle>
          <DialogDescription>
            For the focused file pane. The split view shortcuts work only while it is open.
          </DialogDescription>
        </DialogHeader>
        <div className="max-h-[50vh] space-y-2 overflow-y-auto pr-1">
          {SHORTCUTS.map(([keys, action]) => (
            <div key={keys} className="flex items-baseline gap-3 text-sm">
              <span className="w-44 shrink-0 font-mono text-xs text-muted-foreground">{keys}</span>
              <span className="min-w-0 flex-1">{action}</span>
            </div>
          ))}
        </div>
        <DialogFooter>
          <Button onClick={() => onOpenChange(false)}>Close</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
