import { copyText } from '@/shared/lib/clipboard'
import { runProbe, runTowerMaintenance, trustDeviceHost } from '@/shared/tower/client'
import { useTower } from '@/shared/tower/TowerContext'
import type { HealthAction } from '@/shared/tower/types'
import { Button } from '@/ui/button'
import { Loader2 } from 'lucide-react'
import { useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { toast } from 'sonner'

interface HealthActionButtonProps {
  action: HealthAction
  /** Opens the diagnosis dialog for a device; pages own the dialog. */
  onDiagnose?: (deviceId: string) => void
  /** Called after an in-place action so the page can refresh its data. */
  onDone?: () => void | Promise<void>
  className?: string
}

/**
 * The button a health row offers instead of advice prose. Executes the
 * closed set of action kinds with existing tower client calls; device
 * lifecycle actions refresh the fleet so the row re-renders its new
 * state. Unknown kinds render disabled rather than guessing.
 */
export function HealthActionButton({ action, onDiagnose, onDone, className }: HealthActionButtonProps) {
  const navigate = useNavigate()
  const { devices, startDevice, refresh } = useTower()
  const [busy, setBusy] = useState(false)
  const deviceName = action.device_id ? (devices.find((d) => d.id === action.device_id)?.name ?? 'this device') : ''

  const run = async () => {
    setBusy(true)
    try {
      switch (action.kind) {
        case 'navigate':
        case 'open_logs':
          if (action.target) navigate(action.target)
          break
        case 'setting_edit':
          if (action.target) navigate(`/settings#setting-${action.target}`)
          break
        case 'copy_command':
          if (action.target) await copyText(action.target, `Copied: ${action.target}`, 'Could not copy the command')
          break
        case 'maintenance_run':
          await runTowerMaintenance()
          toast.success('Maintenance & backup finished')
          await onDone?.()
          break
        case 'device_diagnose':
          if (action.device_id && onDiagnose) onDiagnose(action.device_id)
          else if (action.device_id) navigate(`/devices/${action.device_id}`)
          break
        case 'device_start':
          if (!action.device_id) break
          await startDevice(action.device_id)
          toast.success('Agent installed and started')
          await refresh()
          await onDone?.()
          break
        case 'device_restart':
          if (!action.device_id) break
          if (!window.confirm(`Restart the agent on "${deviceName}"? Running jobs will end.`)) break
          await startDevice(action.device_id)
          toast.success('Agent restarted')
          await refresh()
          await onDone?.()
          break
        case 'probe_run': {
          if (!action.target) break
          const results = await runProbe(action.target, action.device_id ? [action.device_id] : undefined)
          const first = results[0]
          if (!first) toast.error('Probe did not run')
          else if (first.error) toast.error(first.error)
          else toast.success(`Probe ${first.status ?? 'done'}: ${first.summary ?? ''}`)
          await onDone?.()
          break
        }
        case 'device_trust':
          if (!action.device_id) break
          await trustDeviceHost(action.device_id)
          toast.success('New host key trusted and agent installed')
          await refresh()
          await onDone?.()
          break
        default:
          toast.error(`This fix cannot be run from here yet (${action.kind})`)
      }
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Action failed')
    } finally {
      setBusy(false)
    }
  }

  return (
    <Button
      type="button"
      size="sm"
      variant="outline"
      className={className}
      disabled={busy}
      onClick={() => void run()}
    >
      {busy && <Loader2 className="mr-1.5 h-3.5 w-3.5 animate-spin" />}
      {action.label}
    </Button>
  )
}
