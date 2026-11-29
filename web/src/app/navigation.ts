import type { LucideIcon } from 'lucide-react'
import {
  Activity,
  Boxes,
  FolderOpen,
  LayoutDashboard,
  ListTodo,
  Logs,
  Radar,
  ScrollText,
  Settings,
  Terminal,
} from 'lucide-react'

export interface NavItem {
  id: string
  name: string
  icon: LucideIcon
  path: string
}

export const mainNavItems: NavItem[] = [
  {
    id: 'dashboard',
    name: 'Dashboard',
    icon: LayoutDashboard,
    path: '/',
  },
  {
    id: 'devices',
    name: 'Devices',
    icon: Radar,
    path: '/devices',
  },
  {
    id: 'scripts',
    name: 'Scripts',
    icon: ScrollText,
    path: '/scripts',
  },
  {
    id: 'health',
    name: 'Health',
    icon: Activity,
    path: '/health',
  },
  {
    id: 'logs',
    name: 'Logs',
    icon: Logs,
    path: '/logs',
  },
]

export type DeviceTab = 'overview' | 'terminal' | 'files' | 'jobs' | 'services' | 'containers' | 'settings'

export function devicePath(deviceId: string, tab: DeviceTab = 'overview'): string {
  const base = `/devices/${deviceId}`
  return tab === 'overview' ? base : `${base}/${tab}`
}

/** Which device tab the current path belongs to; used by both sidebars and the device header. */
export function deviceTabFromPath(pathname: string): DeviceTab {
  if (/\/devices\/[^/]+\/terminal(?:\/|$)/.test(pathname)) return 'terminal'
  if (/\/devices\/[^/]+\/files(?:\/|$)/.test(pathname)) return 'files'
  if (/\/devices\/[^/]+\/jobs(?:\/|$)/.test(pathname)) return 'jobs'
  if (/\/devices\/[^/]+\/services(?:\/|$)/.test(pathname)) return 'services'
  if (/\/devices\/[^/]+\/containers(?:\/|$)/.test(pathname)) return 'containers'
  if (/\/devices\/[^/]+\/settings(?:\/|$)/.test(pathname)) return 'settings'
  return 'overview'
}

export const settingsNavItem: NavItem = {
  id: 'settings',
  name: 'Settings',
  icon: Settings,
  path: '/settings',
}

export const deviceNavItems: Array<{ id: DeviceTab; name: string; icon: LucideIcon }> = [
  { id: 'overview', name: 'Overview', icon: Radar },
  { id: 'terminal', name: 'Terminal', icon: Terminal },
  { id: 'files', name: 'Files', icon: FolderOpen },
  { id: 'jobs', name: 'Jobs', icon: ListTodo },
  { id: 'services', name: 'Services', icon: Activity },
  { id: 'containers', name: 'Containers', icon: Boxes },
  { id: 'settings', name: 'Settings', icon: Settings },
]
