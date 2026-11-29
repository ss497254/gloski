import type { LogEntry } from '@/shared/tower'
import { Badge } from '@/ui/badge'
import { Button } from '@/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/ui/dialog'
import { Copy, Radar, Waypoints } from 'lucide-react'
import { toast } from 'sonner'
import { detailText, levelLabel, levelVariant } from '../lib/logs'

interface LogDetailProps {
  entry: LogEntry | null
  origin: string
  onClose: () => void
  onShowTrace: (trace: string) => void
  onShowDevice: (deviceId: string) => void
}

/** Everything recorded for one line, with shortcuts to the rest of its story. */
export function LogDetail({ entry, origin, onClose, onShowTrace, onShowDevice }: LogDetailProps) {
  const copy = async () => {
    if (!entry) return
    try {
      await navigator.clipboard.writeText(JSON.stringify(entry, null, 2))
      toast.success('Log line copied')
    } catch {
      toast.error('Could not copy to the clipboard')
    }
  }

  const attrs = Object.entries(entry?.attrs ?? {})
  return (
    <Dialog open={entry !== null} onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-h-[85dvh] overflow-y-auto sm:max-w-2xl">
        {entry && (
          <>
            <DialogHeader>
              <DialogTitle className="flex items-center gap-2 text-left break-words">
                <Badge variant={levelVariant[entry.level] ?? 'secondary'}>
                  {levelLabel[entry.level] ?? entry.level}
                </Badge>
                <span className="min-w-0">{entry.msg}</span>
              </DialogTitle>
              <DialogDescription className="text-left">
                {new Date(entry.time).toLocaleString()} · {origin}
              </DialogDescription>
            </DialogHeader>

            <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-2 text-sm">
              {entry.trace && (
                <>
                  <dt className="text-muted-foreground">trace</dt>
                  <dd className="font-mono text-xs break-all">{entry.trace}</dd>
                </>
              )}
              {entry.device_id && (
                <>
                  <dt className="text-muted-foreground">device</dt>
                  <dd className="font-mono text-xs break-all">{entry.device_id}</dd>
                </>
              )}
              {attrs.map(([key, value]) => (
                <div key={key} className="contents">
                  <dt className="text-muted-foreground">{key}</dt>
                  <dd className="min-w-0">
                    <pre className="font-mono text-xs whitespace-pre-wrap break-all">{detailText(value)}</pre>
                  </dd>
                </div>
              ))}
            </dl>

            <DialogFooter className="gap-2 sm:justify-start">
              {entry.trace && (
                <Button
                  variant="outline"
                  size="sm"
                  onClick={() => onShowTrace(entry.trace!)}
                  title="Every line this request caused, on the master and on the device"
                >
                  <Waypoints /> Show whole trace
                </Button>
              )}
              {entry.device_id && (
                <Button variant="outline" size="sm" onClick={() => onShowDevice(entry.device_id!)}>
                  <Radar /> Only this device
                </Button>
              )}
              <Button variant="ghost" size="sm" onClick={() => void copy()}>
                <Copy /> Copy
              </Button>
            </DialogFooter>
          </>
        )}
      </DialogContent>
    </Dialog>
  )
}
