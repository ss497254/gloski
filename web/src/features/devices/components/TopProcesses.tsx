import { unwrap, type ProcessInfo } from '@/shared/api'
import { useDevice } from '@/shared/context'
import { cn, formatBytes } from '@/shared/lib/utils'
import { Card, CardHeader, CardTitle } from '@/ui/card'
import { Tabs, TabsList, TabsTrigger } from '@/ui/tabs'
import { ListTree } from 'lucide-react'
import { useEffect, useState } from 'react'

type ProcessSort = 'cpu' | 'memory'

const REFRESH_MS = 5000
const ROWS = 8

/** The busiest processes on the device, so a high CPU or memory reading can be traced to its cause. */
export function TopProcesses({ online }: { online: boolean }) {
  const { device } = useDevice()
  const [sort, setSort] = useState<ProcessSort>('cpu')
  const [processes, setProcesses] = useState<ProcessInfo[]>([])
  const [error, setError] = useState('')

  useEffect(() => {
    if (!online) return
    let cancelled = false
    const load = async () => {
      try {
        const list = unwrap(await device.getClient().system.getProcesses(ROWS, sort))
        if (cancelled) return
        setProcesses(list)
        setError('')
      } catch (err) {
        if (!cancelled) setError(err instanceof Error ? err.message : 'Could not read processes')
      }
    }
    void load()
    const timer = setInterval(() => void load(), REFRESH_MS)
    return () => {
      cancelled = true
      clearInterval(timer)
    }
  }, [device, online, sort])

  return (
    <Card className="gap-0 overflow-hidden py-0">
      <CardHeader className="flex flex-row items-center justify-between gap-2 border-b border-border px-4 py-2.5">
        <CardTitle className="flex items-center gap-2 text-sm">
          <ListTree className="size-4 text-muted-foreground" />
          Top processes
        </CardTitle>
        <Tabs value={sort} onValueChange={(value) => setSort(value as ProcessSort)}>
          <TabsList>
            <TabsTrigger value="cpu" className="px-2.5 text-xs">
              CPU
            </TabsTrigger>
            <TabsTrigger value="memory" className="px-2.5 text-xs">
              Memory
            </TabsTrigger>
          </TabsList>
        </Tabs>
      </CardHeader>

      {!online ? (
        <p className="px-4 py-4 text-xs text-muted-foreground">Processes can be read once the device is back online.</p>
      ) : error && processes.length === 0 ? (
        <p className="px-4 py-4 text-xs text-destructive break-words">{error}</p>
      ) : processes.length === 0 ? (
        <p className="px-4 py-4 text-xs text-muted-foreground">Reading processes…</p>
      ) : (
        <div className="divide-y divide-border/60 text-xs">
          <div className="grid grid-cols-12 gap-3 px-4 py-1.5 text-[10px] uppercase tracking-wider text-muted-foreground">
            <span className="col-span-6 sm:col-span-5">Process</span>
            <span className="hidden sm:block sm:col-span-2">User</span>
            <span className="col-span-2 text-right">CPU</span>
            <span className="col-span-2 text-right">Memory</span>
            <span className="col-span-2 sm:col-span-1 text-right">PID</span>
          </div>
          {processes.map((proc) => (
            <div key={proc.pid} className="grid grid-cols-12 items-center gap-3 px-4 py-2 font-mono">
              <div className="col-span-6 sm:col-span-5 min-w-0" title={proc.command || proc.name}>
                <p className="truncate font-medium text-foreground">{proc.name}</p>
                <p className="truncate text-[10px] text-muted-foreground">{proc.command || proc.name}</p>
              </div>
              <span className="hidden sm:block sm:col-span-2 truncate text-muted-foreground">{proc.user}</span>
              <span
                className={cn(
                  'col-span-2 text-right tabular-nums',
                  proc.cpu > 80 ? 'text-destructive' : proc.cpu > 40 ? 'text-warning' : 'text-foreground'
                )}
              >
                {proc.cpu.toFixed(1)}%
              </span>
              <span className="col-span-2 text-right tabular-nums text-foreground">{formatBytes(proc.rss)}</span>
              <span className="col-span-2 sm:col-span-1 text-right tabular-nums text-muted-foreground">{proc.pid}</span>
            </div>
          ))}
        </div>
      )}
    </Card>
  )
}
