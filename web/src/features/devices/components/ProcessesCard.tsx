import { formatBytes } from '@/shared/lib/utils'
import { listDeviceProcesses, runDeviceJob } from '@/shared/tower/client'
import type { DeviceProcess } from '@/shared/tower/types'
import { Button } from '@/ui/button'
import { Card, CardHeader, CardTitle } from '@/ui/card'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/ui/alert-dialog'
import { NativeSelect, NativeSelectOption } from '@/ui/native-select'
import { Cpu, Loader2, RefreshCw } from 'lucide-react'
import { useCallback, useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { toast } from 'sonner'
import { devicePath } from '@/app/navigation'

type ProcessSort = 'cpu' | 'memory' | 'pid'

/**
 * Top processes on the device (the agent's existing process list), with
 * a Kill button per row. Kill runs `kill <pid>` as an ordinary job after
 * re-verifying pid+name+user, so a reused PID cannot be hit by mistake
 * and the outcome is visible in the job log.
 */
export function ProcessesCard({ deviceId, online }: { deviceId: string; online: boolean }) {
  const [sort, setSort] = useState<ProcessSort>('cpu')
  const [rows, setRows] = useState<DeviceProcess[]>([])
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')
  const [killTarget, setKillTarget] = useState<DeviceProcess | null>(null)
  const [killing, setKilling] = useState(false)

  const load = useCallback(async () => {
    if (!online) return
    setLoading(true)
    try {
      setRows(await listDeviceProcesses(deviceId, sort))
      setError('')
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not load processes')
      setRows([])
    } finally {
      setLoading(false)
    }
  }, [deviceId, sort, online])

  useEffect(() => {
    void load()
  }, [load])

  const confirmKill = async () => {
    if (!killTarget) return
    setKilling(true)
    try {
      // Re-verify immediately before acting: a reused PID must not be killed.
      const fresh = await listDeviceProcesses(deviceId, sort)
      const current = fresh.find((p) => p.pid === killTarget.pid)
      if (!current || current.name !== killTarget.name || current.user !== killTarget.user) {
        setRows(fresh)
        setKillTarget(null)
        toast.error('That process changed since you opened this row — the list was refreshed, nothing was killed.')
        return
      }
      await runDeviceJob(deviceId, `kill ${killTarget.pid}`)
      toast.success(`Kill job started for ${killTarget.name} (${killTarget.pid}) — watch it in Jobs`)
      setKillTarget(null)
      window.setTimeout(() => void load(), 1000)
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Could not start the kill job')
    } finally {
      setKilling(false)
    }
  }

  return (
    <Card id="processes" className="gap-0 overflow-hidden py-0">
      <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-2 border-b border-border px-4 py-3">
        <CardTitle className="flex items-center gap-2 text-sm">
          <Cpu className="size-4 text-muted-foreground" />
          Top processes
        </CardTitle>
        <div className="flex items-center gap-2">
          <NativeSelect
            size="sm"
            aria-label="Process sort"
            value={sort}
            onChange={(e) => setSort(e.target.value as ProcessSort)}
            className="h-7 w-28 text-xs"
          >
            <NativeSelectOption value="cpu">CPU</NativeSelectOption>
            <NativeSelectOption value="memory">Memory</NativeSelectOption>
            <NativeSelectOption value="pid">PID</NativeSelectOption>
          </NativeSelect>
          <Button variant="ghost" size="sm" onClick={() => void load()} disabled={!online || loading}>
            {loading ? <Loader2 className="size-3.5 animate-spin" /> : <RefreshCw className="size-3.5" />}
            Refresh
          </Button>
          <Link to={devicePath(deviceId, 'jobs')} className="text-xs text-muted-foreground hover:text-foreground">
            Jobs →
          </Link>
        </div>
      </CardHeader>
      <div className="divide-y divide-border/60">
        {!online && (
          <p className="px-4 py-3 text-xs text-muted-foreground">
            Processes cannot be read while the device is offline. Start the agent to use this list.
          </p>
        )}
        {online && error && <p className="px-4 py-3 text-xs text-destructive">{error}</p>}
        {online &&
          rows.map((proc) => (
            <div key={proc.pid} className="flex flex-wrap items-center gap-3 px-4 py-2 text-xs">
              <span className="w-14 shrink-0 font-mono text-muted-foreground">{proc.pid}</span>
              <div className="min-w-0 flex-1">
                <p className="truncate font-medium text-foreground" title={proc.command || proc.name}>
                  {proc.name}
                </p>
                <p className="truncate font-mono text-[10px] text-muted-foreground">
                  {proc.user} · {proc.state} · RSS {formatBytes(proc.rss)}
                  {proc.command && proc.command !== proc.name ? ` · ${proc.command}` : ''}
                </p>
              </div>
              <span className="w-16 shrink-0 text-right font-mono tabular-nums">{proc.cpu.toFixed(1)}% cpu</span>
              <span className="w-16 shrink-0 text-right font-mono tabular-nums">{proc.memory.toFixed(1)}% mem</span>
              <Button
                variant="ghost"
                size="sm"
                className="shrink-0 text-destructive hover:text-destructive"
                onClick={() => setKillTarget(proc)}
              >
                Kill
              </Button>
            </div>
          ))}
        {online && !loading && !error && rows.length === 0 && (
          <p className="px-4 py-3 text-xs text-muted-foreground">No processes reported.</p>
        )}
      </div>

      <AlertDialog open={killTarget !== null} onOpenChange={(open) => !open && setKillTarget(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Kill {killTarget?.name}?</AlertDialogTitle>
            <AlertDialogDescription>
              This runs <code className="font-mono">kill {killTarget?.pid}</code> as a job on the device
              {killTarget ? ` (${killTarget.user}, ${killTarget.cpu.toFixed(1)}% CPU)` : ''}. The process re-check
              happens right before it runs; the outcome is in the job log.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={killing}>Cancel</AlertDialogCancel>
            <AlertDialogAction
              disabled={killing}
              className="bg-destructive text-destructive-foreground hover:bg-destructive/90"
              onClick={(e) => {
                e.preventDefault()
                void confirmKill()
              }}
            >
              {killing && <Loader2 className="mr-1.5 size-3.5 animate-spin" />}
              Kill process
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </Card>
  )
}
