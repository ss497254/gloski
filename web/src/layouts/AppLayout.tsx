import { useSettingsStore } from '@/shared/store/settings'
import { NavigationProgress, PageLoader, StatusDot } from '@/shared/components'
import { useTower } from '@/shared/tower'
import { Button } from '@/ui/button'
import { TooltipProvider } from '@/ui/tooltip'
import { AlertTriangle, Layers, Menu } from 'lucide-react'
import { Suspense } from 'react'
import { Outlet } from 'react-router-dom'
import { MobileSidebar, Sidebar } from './Sidebar'

export function AppLayout() {
  const toggleMobileSidebar = useSettingsStore((state) => state.toggleMobileSidebar)
  const { mode, connected, info, error } = useTower()

  const statusLabel =
    mode === 'tower'
      ? connected
        ? info?.name || 'Live'
        : 'Reconnecting…'
      : mode === 'standalone'
        ? 'Standalone'
        : error
          ? 'Master unreachable'
          : 'Connecting…'

  return (
    <TooltipProvider delayDuration={0}>
      <NavigationProgress />
      <div className="h-screen flex flex-col md:flex-row bg-background">
        {/* Mobile Header */}
        <header className="md:hidden flex items-center justify-between px-4 py-3 border-b bg-background shrink-0">
          <div className="flex items-center gap-2.5">
            <div className="flex h-8 w-8 items-center justify-center rounded-lg bg-primary text-primary-foreground">
              <Layers className="h-4 w-4" />
            </div>
            <div className="flex flex-col">
              <span className="font-semibold text-foreground leading-none">Gloski</span>
              <span className="flex items-center gap-1.5 text-[10px] text-muted-foreground leading-none mt-0.5">
                {mode === 'tower' && <StatusDot status={connected ? 'online' : 'connecting'} className="size-1.5" />}
                {statusLabel}
              </span>
            </div>
          </div>
          <Button
            id="app-mobile-menu-trigger"
            variant="ghost"
            size="icon"
            onClick={toggleMobileSidebar}
            aria-label="Open menu"
          >
            <Menu className="h-5 w-5" />
          </Button>
        </header>

        <Sidebar className="hidden md:flex" />
        <MobileSidebar />

        <main className="flex-1 overflow-hidden flex flex-col">
          {mode === 'loading' && error && (
            <div className="flex items-center gap-2 border-b bg-destructive/10 px-4 py-2 text-xs text-destructive">
              <AlertTriangle className="h-3.5 w-3.5 shrink-0" />
              <span className="min-w-0 truncate">Control tower unreachable: {error}. Retrying…</span>
            </div>
          )}
          <div className="flex-1 overflow-hidden">
            <Suspense fallback={<PageLoader />}>
              <Outlet />
            </Suspense>
          </div>
        </main>
      </div>
    </TooltipProvider>
  )
}
