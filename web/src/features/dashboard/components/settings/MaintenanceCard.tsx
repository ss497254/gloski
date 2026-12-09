import { Database, Loader2 } from 'lucide-react'
import { Button } from '@/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/ui/card'
import { formatRelativeTime } from '@/shared/lib/utils'
import type { SettingsForm } from '../../hooks/useSettingsForm'

export function MaintenanceCard({ form }: { form: SettingsForm }) {
  const { info, runningMaint, handleMaintenance } = form
  if (!info) return null

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <Database className="h-4 w-4 text-muted-foreground" />
          Maintenance & Backups
        </CardTitle>
        <CardDescription>
          Prunes expired jobs, thins old metric samples, and writes a snapshot to the master backups folder.
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-wrap items-center justify-between gap-4">
        <div className="text-xs text-muted-foreground">
          {info.last_maintenance_at ? (
            <>
              Last run {formatRelativeTime(info.last_maintenance_at)}
              {info.last_maintenance_error && (
                <span className="ml-2 text-destructive">({info.last_maintenance_error})</span>
              )}
            </>
          ) : (
            'Runs automatically 1 minute after startup and every 24 hours.'
          )}
        </div>
        <Button variant="outline" size="sm" disabled={runningMaint} onClick={() => void handleMaintenance()}>
          {runningMaint && <Loader2 className="mr-2 h-4 w-4 animate-spin" />}
          Run maintenance & backup now
        </Button>
      </CardContent>
    </Card>
  )
}
