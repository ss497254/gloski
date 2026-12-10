import { deviceNavItems, devicePath, deviceTabFromPath } from '@/app/navigation'
import { useDeviceActions } from '@/features/devices/hooks/useDeviceActions'
import { StatusBadge, StatusDot } from '@/shared/components'
import { DeviceProvider } from '@/shared/context'
import { cn, formatUptime } from '@/shared/lib/utils'
import { useTower } from '@/shared/tower'
import { Badge } from '@/ui/badge'
import { Button } from '@/ui/button'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/ui/dropdown-menu'
import { Check, ChevronsUpDown, Loader2, Play, ShieldAlert, Stethoscope } from 'lucide-react'
import { lazy, Suspense, useEffect, useRef, useState } from 'react'
import { NavLink, Outlet, useLocation, useNavigate, useParams } from 'react-router-dom'

// Lazy: this layout is eager (every device page), but the dialog is opened
// rarely; importing it statically dragged the devices feature chunk into
// the entry preload.
const DiagnoseDialog = lazy(() =>
  import('@/shared/components/DiagnoseDialog').then((m) => ({ default: m.DiagnoseDialog }))
)

function DeviceWorkspaceHeader() {
  const { deviceId } = useParams<{ deviceId: string }>()
  const location = useLocation()
  const navigate = useNavigate()
  const { devices } = useTower()
  const device = devices.find((d) => d.id === deviceId)
  const { run, busy } = useDeviceActions(device, () => navigate('/devices'))
  const [diagnoseOpen, setDiagnoseOpen] = useState(false)
  const tabsRef = useRef<HTMLElement>(null)
  const activeTab = deviceTabFromPath(location.pathname)

  // On a narrow screen the tab row scrolls; keep the current tab in view after a jump from elsewhere.
  useEffect(() => {
    tabsRef.current?.querySelector('[aria-current="page"]')?.scrollIntoView({ block: 'nearest', inline: 'nearest' })
  }, [activeTab, deviceId])

  if (!device) return null

  const currentTab = activeTab
  const online = device.status === 'online'
  const stopped = device.deployment?.status === 'stopped'
  const statusKey = online ? 'online' : stopped ? 'stopped' : 'offline'
  const problem = !online && device.deployment?.status === 'failed' ? device.deployment.error : undefined
  const hostKeyChanged = problem?.includes('host key changed') ?? false

  return (
    <>
      <div className="shrink-0 border-b border-border bg-background px-4 md:px-6">
        <div className="flex flex-wrap items-center justify-between gap-2 py-2.5">
          {/* Left: Device Switcher + status */}
          <div className="flex min-w-0 items-center gap-2.5">
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button variant="outline" size="sm" className="h-8 gap-2 px-2.5 font-medium">
                  <StatusDot status={statusKey} />
                  <span className="max-w-44 truncate">{device.name}</span>
                  {device.master && (
                    <Badge
                      variant="outline"
                      className="border-primary/30 bg-primary/10 px-1 py-0 text-[9px] uppercase tracking-wider text-primary"
                    >
                      Master
                    </Badge>
                  )}
                  <ChevronsUpDown className="h-3.5 w-3.5 text-muted-foreground" />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="start" className="w-64">
                {devices.map((item) => {
                  const itemOnline = item.status === 'online'
                  const itemStopped = item.deployment?.status === 'stopped'
                  const itemStatus = itemOnline ? 'online' : itemStopped ? 'stopped' : 'offline'
                  return (
                    <DropdownMenuItem
                      key={item.id}
                      onClick={() => navigate(devicePath(item.id, currentTab))}
                      className="flex items-center justify-between gap-2"
                    >
                      <span className="flex min-w-0 items-center gap-2">
                        <StatusDot status={itemStatus} />
                        <span className="truncate font-medium">{item.name}</span>
                      </span>
                      {item.id === device.id ? (
                        <Check className="h-3.5 w-3.5 shrink-0 text-primary" />
                      ) : (
                        <span className="text-[11px] text-muted-foreground truncate max-w-20">
                          {item.platform || (itemOnline ? 'online' : 'offline')}
                        </span>
                      )}
                    </DropdownMenuItem>
                  )
                })}
              </DropdownMenuContent>
            </DropdownMenu>

            <span title={!online ? device.offline_reason || problem || 'Offline' : undefined}>
              <StatusBadge status={statusKey} label={online ? 'Online' : stopped ? 'Stopped' : 'Offline'} />
            </span>

            <span className="hidden lg:inline text-xs text-muted-foreground truncate">
              {[
                device.platform || undefined,
                online && device.stats?.uptime ? `up ${formatUptime(device.stats.uptime)}` : undefined,
              ]
                .filter(Boolean)
                .join(' · ')}
            </span>
          </div>

          {/* Right: Inline rescue CTA only when offline */}
          {!online && (
            <div className="flex items-center gap-1.5">
              {hostKeyChanged && (
                <Button size="sm" variant="outline" disabled={busy} onClick={() => void run('trust')}>
                  <ShieldAlert className="mr-1.5 h-3.5 w-3.5 text-warning" />
                  Trust key
                </Button>
              )}
              {device.managed && !hostKeyChanged && (
                <Button size="sm" variant="outline" disabled={busy} onClick={() => void run('start')}>
                  {busy ? (
                    <Loader2 className="mr-1.5 h-3.5 w-3.5 animate-spin" />
                  ) : (
                    <Play className="mr-1.5 h-3.5 w-3.5" />
                  )}
                  Start agent
                </Button>
              )}
              <Button size="sm" variant="ghost" onClick={() => setDiagnoseOpen(true)}>
                <Stethoscope className="mr-1.5 h-3.5 w-3.5" />
                Diagnose
              </Button>
            </div>
          )}
        </div>

        {/* One row of tabs; scrolls sideways on narrow screens instead of wrapping or truncating */}
        <nav
          ref={tabsRef}
          aria-label="Device sections"
          className="-mb-px flex overflow-x-auto [scrollbar-width:none] [&::-webkit-scrollbar]:hidden"
        >
          {deviceNavItems.map((tab) => (
            <NavLink
              key={tab.id}
              to={devicePath(device.id, tab.id)}
              end={tab.id === 'overview'}
              className={({ isActive }) =>
                cn(
                  'inline-flex shrink-0 items-center gap-1.5 border-b-2 px-3 py-2 text-sm font-medium whitespace-nowrap transition-colors',
                  isActive
                    ? 'border-primary text-foreground'
                    : 'border-transparent text-muted-foreground hover:text-foreground hover:border-border'
                )
              }
            >
              <tab.icon className="h-3.5 w-3.5 shrink-0" />
              {tab.name}
            </NavLink>
          ))}
        </nav>
      </div>

      {diagnoseOpen && (
        <Suspense fallback={null}>
          <DiagnoseDialog
            deviceId={device.id}
            deviceName={device.name}
            open={diagnoseOpen}
            onOpenChange={setDiagnoseOpen}
          />
        </Suspense>
      )}
    </>
  )
}

/**
 * Provides the current device to all routes under /devices/:deviceId.
 *
 * The key remounts the device subtree when the route changes device. Without
 * it React keeps the same page mounted across a switch, so terminals, jobs,
 * files and stats would keep state from the previous device.
 */
export function DeviceLayout() {
  const { deviceId } = useParams<{ deviceId: string }>()

  return (
    <DeviceProvider key={deviceId}>
      <div className="flex h-full flex-col overflow-hidden">
        <DeviceWorkspaceHeader />
        <div className="min-h-0 flex-1 overflow-hidden">
          <Outlet />
        </div>
      </div>
    </DeviceProvider>
  )
}
