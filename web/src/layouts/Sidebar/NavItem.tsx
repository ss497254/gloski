import { NavLink } from 'react-router-dom'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/ui/tooltip'
import { cn } from '@/shared/lib/utils'
import type { LucideIcon } from 'lucide-react'

interface NavItemProps {
  to: string
  icon: LucideIcon
  label: string
  end?: boolean
  collapsed?: boolean
  badge?: number | null
  badgeTone?: 'default' | 'warning' | 'destructive'
}

const badgeTones = {
  default: 'bg-primary text-primary-foreground',
  warning: 'bg-warning/15 text-warning ring-1 ring-warning/30',
  destructive: 'bg-destructive/15 text-destructive ring-1 ring-destructive/30',
}

export function NavItem({ to, icon: Icon, label, end, collapsed, badge, badgeTone = 'default' }: NavItemProps) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <NavLink to={to} end={end}>
          {({ isActive, isPending }) => (
            <div
              className={cn(
                'flex items-center gap-3 rounded-lg px-3 py-2 text-sm font-medium transition-colors',
                'hover:bg-accent hover:text-accent-foreground',
                collapsed && 'justify-center px-2',
                isActive ? 'bg-accent text-accent-foreground' : 'text-muted-foreground',
                isPending && 'opacity-70'
              )}
            >
              <Icon className={cn('h-4 w-4 shrink-0', isPending && 'animate-pulse')} />
              {!collapsed && <span className="flex-1">{label}</span>}
              {!collapsed && badge != null && badge > 0 && (
                <span
                  className={cn(
                    'ml-auto flex h-5 min-w-5 items-center justify-center rounded-full px-1.5 text-xs tabular-nums',
                    badgeTones[badgeTone]
                  )}
                >
                  {badge > 99 ? '99+' : badge}
                </span>
              )}
            </div>
          )}
        </NavLink>
      </TooltipTrigger>
      {collapsed && <TooltipContent side="right">{label}</TooltipContent>}
    </Tooltip>
  )
}
