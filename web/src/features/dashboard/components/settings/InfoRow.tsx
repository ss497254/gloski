import type { ReactNode } from 'react'

/** One read-only label/value row; the last row in a card has no divider. */
export function InfoRow({
  label,
  last,
  gap = true,
  children,
}: {
  label: string
  last?: boolean
  gap?: boolean
  children: ReactNode
}) {
  return (
    <div
      className={`flex items-center justify-between py-1 ${gap ? 'gap-4' : ''} ${last ? '' : 'border-b border-border/60'}`}
    >
      <span className="text-muted-foreground">{label}</span>
      {children}
    </div>
  )
}
