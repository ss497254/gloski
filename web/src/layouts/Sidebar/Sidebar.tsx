import { devicePath, mainNavItems, settingsNavItem, type DeviceTab } from '@/app/navigation'
import { StatusDot } from '@/shared/components'
import { isDarkTheme, useSettingsStore } from '@/shared/store/settings'
import { cn } from '@/shared/lib/utils'
import { useMasterHealth, useTower } from '@/shared/tower'
import type { FleetDevice } from '@/shared/tower/types'
import { ChevronLeft, ChevronRight, Layers, Moon, Sun, X } from 'lucide-react'
import { useEffect, type ReactNode } from 'react'
import { NavLink, useLocation, useParams } from 'react-router-dom'
import { Button } from '@/ui/button'
import { Dialog, DialogContent, DialogTitle } from '@/ui/dialog'
import { NavItem } from './NavItem'
import { masterHealthBadge } from './sidebar-utils'

function getStatusColor(status: string) {
  switch (status) {
    case 'online':
      return 'bg-success'
    case 'connecting':
      return 'bg-warning animate-pulse'
    case 'offline':
      return 'bg-muted-foreground/40'
    case 'unauthorized':
      return 'bg-destructive'
    default:
      return 'bg-muted-foreground/40'
  }
}

function currentDeviceTab(pathname: string): DeviceTab {
  if (/\/devices\/[^/]+\/terminal(?:\/|$)/.test(pathname)) return 'terminal'
  if (/\/devices\/[^/]+\/files(?:\/|$)/.test(pathname)) return 'files'
  if (/\/devices\/[^/]+\/jobs(?:\/|$)/.test(pathname)) return 'jobs'
  if (/\/devices\/[^/]+\/settings(?:\/|$)/.test(pathname)) return 'settings'
  return 'overview'
}

/** Small-caps label with a hairline, the way SMDWin groups its navigation. */
function SectionLabel({ children, collapsed }: { children: ReactNode; collapsed: boolean }) {
  if (collapsed) return <div className="my-3 border-t border-border/70" />
  return (
    <div className="mb-1.5 mt-1 flex items-center gap-2 px-3">
      <span className="text-[10px] font-semibold uppercase tracking-[0.14em] text-muted-foreground/70">{children}</span>
      <span className="h-px flex-1 bg-border/70" />
    </div>
  )
}

function useMasterHealthBadge() {
  const { result } = useMasterHealth(true)
  return masterHealthBadge(result)
}

function SidebarDeviceLink({
  device,
  tab,
  active,
  collapsed,
}: {
  device: FleetDevice
  tab: DeviceTab
  active: boolean
  collapsed: boolean
}) {
  return (
    <NavLink to={devicePath(device.id, tab)} title={device.name}>
      <div
        className={cn(
          'flex items-center gap-2 rounded-lg px-3 py-1.5 text-sm transition-colors',
          'hover:bg-accent hover:text-accent-foreground',
          collapsed && 'justify-center px-2',
          active ? 'bg-accent text-accent-foreground font-medium' : 'text-muted-foreground'
        )}
      >
        <span className={cn('h-2 w-2 rounded-full shrink-0', getStatusColor(device.status))} />
        {!collapsed && <span className="truncate">{device.name}</span>}
      </div>
    </NavLink>
  )
}

function ThemeToggle({ collapsed }: { collapsed: boolean }) {
  const theme = useSettingsStore((s) => s.theme)
  const toggleTheme = useSettingsStore((s) => s.toggleTheme)
  const isDark = isDarkTheme(theme)

  return (
    <Button
      variant="ghost"
      onClick={toggleTheme}
      className={cn(
        'h-auto w-full justify-start gap-3 px-3 py-2 text-sm font-medium text-muted-foreground hover:text-accent-foreground',
        collapsed && 'justify-center px-2'
      )}
      title={isDark ? 'Switch to light theme' : 'Switch to dark theme'}
    >
      {isDark ? <Sun className="h-4 w-4 shrink-0" /> : <Moon className="h-4 w-4 shrink-0" />}
      {!collapsed && <span>{isDark ? 'Light mode' : 'Dark mode'}</span>}
    </Button>
  )
}

function SidebarContent({ collapsed }: { collapsed: boolean }) {
  const { deviceId } = useParams()
  const location = useLocation()
  const { devices } = useTower()
  const healthBadge = useMasterHealthBadge()
  const activeTab = currentDeviceTab(location.pathname)

  return (
    <>
      <nav className="flex-1 overflow-y-auto px-3 py-3">
        <SectionLabel collapsed={collapsed}>Fleet</SectionLabel>
        <div className="space-y-1">
          {mainNavItems.map((item) => (
            <NavItem
              key={item.id}
              to={item.path}
              icon={item.icon}
              label={item.name}
              end={item.path === '/'}
              collapsed={collapsed}
              badge={item.id === 'health' ? (healthBadge?.count ?? null) : null}
              badgeTone={item.id === 'health' ? healthBadge?.tone : undefined}
            />
          ))}
        </div>

        {devices.length > 0 && (
          <div className="mt-5">
            <SectionLabel collapsed={collapsed}>Devices</SectionLabel>
            <div className="space-y-0.5">
              {devices.slice(0, 8).map((device) => (
                <SidebarDeviceLink
                  key={device.id}
                  device={device}
                  tab={deviceId ? activeTab : 'overview'}
                  active={device.id === deviceId}
                  collapsed={collapsed}
                />
              ))}
              {devices.length > 8 && !collapsed && (
                <NavLink
                  to="/devices"
                  className="flex items-center gap-2 rounded-lg px-3 py-1.5 text-xs text-muted-foreground hover:text-foreground transition-colors"
                >
                  +{devices.length - 8} more
                </NavLink>
              )}
            </div>
          </div>
        )}
      </nav>

      <div className="border-t p-3 bg-background/30 space-y-1">
        <ThemeToggle collapsed={collapsed} />
        <NavItem
          to={settingsNavItem.path}
          icon={settingsNavItem.icon}
          label={settingsNavItem.name}
          collapsed={collapsed}
        />
      </div>
    </>
  )
}

function Brand({ collapsed }: { collapsed: boolean }) {
  const { mode, connected, info } = useTower()
  const statusLabel =
    mode === 'loading'
      ? 'Connecting…'
      : mode === 'standalone'
        ? 'Standalone'
        : connected
          ? info?.name || 'Live'
          : 'Reconnecting…'

  return (
    <NavLink to="/" className="flex items-center gap-2.5 min-w-0">
      <div className="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg bg-primary text-primary-foreground">
        <Layers className="h-4 w-4" />
      </div>
      {!collapsed && (
        <div className="flex flex-col min-w-0">
          <span className="font-semibold leading-none">Gloski</span>
          <span className="flex items-center gap-1.5 text-[10px] text-muted-foreground leading-none mt-1 truncate">
            {mode === 'tower' && <StatusDot status={connected ? 'online' : 'connecting'} className="size-1.5" />}
            <span className="truncate">{statusLabel}</span>
          </span>
        </div>
      )}
    </NavLink>
  )
}

export function Sidebar({ className }: { className?: string }) {
  const sidebarCollapsed = useSettingsStore((s) => s.sidebarCollapsed)
  const toggleSidebar = useSettingsStore((s) => s.toggleSidebar)

  return (
    <aside
      className={cn(
        'relative flex flex-col border-r border-border bg-sidebar text-sidebar-foreground transition-all duration-200',
        sidebarCollapsed ? 'w-16' : 'w-60',
        className
      )}
    >
      <div className="h-16 flex items-center justify-between px-3 border-b border-border">
        <Brand collapsed={sidebarCollapsed} />
        {!sidebarCollapsed && (
          <Button variant="ghost" size="icon-sm" onClick={toggleSidebar} aria-label="Collapse sidebar">
            <ChevronLeft className="h-4 w-4" />
          </Button>
        )}
      </div>

      <SidebarContent collapsed={sidebarCollapsed} />

      {sidebarCollapsed && (
        <Button
          variant="outline"
          size="icon-sm"
          onClick={toggleSidebar}
          aria-label="Expand sidebar"
          className="absolute -right-3 top-5 size-6 rounded-full bg-background shadow-sm"
        >
          <ChevronRight className="h-3.5 w-3.5" />
        </Button>
      )}
    </aside>
  )
}

export function MobileSidebar() {
  const location = useLocation()
  const mobileSidebarOpen = useSettingsStore((s) => s.mobileSidebarOpen)
  const setMobileSidebarOpen = useSettingsStore((s) => s.setMobileSidebarOpen)

  useEffect(() => {
    setMobileSidebarOpen(false)
  }, [location.pathname, setMobileSidebarOpen])

  useEffect(() => {
    document.body.style.overflow = mobileSidebarOpen ? 'hidden' : ''
    return () => {
      document.body.style.overflow = ''
    }
  }, [mobileSidebarOpen])

  return (
    <Dialog open={mobileSidebarOpen} onOpenChange={setMobileSidebarOpen}>
      <DialogContent
        showCloseButton={false}
        aria-describedby={undefined}
        onCloseAutoFocus={(event) => {
          event.preventDefault()
          document.getElementById('app-mobile-menu-trigger')?.focus()
        }}
        className="fixed inset-y-0 left-0 top-0 flex h-dvh w-72 max-w-[85vw] translate-x-0 translate-y-0 flex-col gap-0 rounded-none border-y-0 border-l-0 bg-sidebar p-0 text-sidebar-foreground shadow-xl md:hidden"
      >
        <div className="flex h-14 items-center justify-between border-b border-border px-4">
          <DialogTitle className="sr-only">Main navigation</DialogTitle>
          <Brand collapsed={false} />
          <Button variant="ghost" size="icon-sm" onClick={() => setMobileSidebarOpen(false)} aria-label="Close menu">
            <X className="h-5 w-5" />
          </Button>
        </div>
        <SidebarContent collapsed={false} />
      </DialogContent>
    </Dialog>
  )
}
