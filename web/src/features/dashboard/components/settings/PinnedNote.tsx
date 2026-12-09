import { Lock } from 'lucide-react'

/** Says where a setting is fixed when the config file or environment sets it. */
export function PinnedNote({ source }: { source?: string }) {
  if (!source) return null
  const where = source.startsWith('GLOSKI_') ? `the ${source} environment variable` : source
  return (
    <p className="flex items-center gap-1.5 text-xs text-muted-foreground">
      <Lock className="h-3 w-3 shrink-0" />
      <span>Set in {where}. Change or remove it there and restart the master to edit it here.</span>
    </p>
  )
}
