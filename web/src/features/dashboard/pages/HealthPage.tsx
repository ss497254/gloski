import { PageLayout } from '@/layouts'
import { EmptyState } from '@/shared/components'
import { useMasterHealth, useTower } from '@/shared/tower'
import { getDashboard } from '@/shared/tower/client'
import type { DashboardSummary } from '@/shared/tower/types'
import { Button } from '@/ui/button'
import { Card } from '@/ui/card'
import { Skeleton } from '@/ui/skeleton'
import { Copy, RefreshCw, Server } from 'lucide-react'
import { useCallback, useEffect, useState } from 'react'
import { toast } from 'sonner'
import { FleetCheckMatrix, FleetHealth, MasterHealthSettings } from '../components'

export function HealthPage() {
  const { mode, info } = useTower()
  const { refresh: refreshMaster } = useMasterHealth()
  const [summary, setSummary] = useState<DashboardSummary | null>(null)
  const [loading, setLoading] = useState(true)
  const [showAllIssues, setShowAllIssues] = useState(false)

  const load = useCallback(async () => {
    void refreshMaster()
    try {
      setSummary(await getDashboard())
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Failed to load fleet diagnostics')
    } finally {
      setLoading(false)
    }
  }, [refreshMaster])

  useEffect(() => {
    if (mode !== 'tower') return
    void load()
  }, [mode, load])

  const copyReport = async () => {
    if (!summary) return
    const lines = [
      `Gloski report${info?.name ? ` — ${info.name}` : ''}`,
      `Generated: ${summary.generated_at}`,
      `Devices: ${summary.online} online, ${summary.offline} offline`,
      `Issues: ${summary.issues.length}`,
      '',
      ...summary.issues.flatMap((issue) => [
        `- [${issue.severity}] ${issue.title}: ${issue.detail}`,
        ...(issue.advice ? [`  Advice: ${issue.advice}`] : []),
      ]),
    ]
    try {
      await navigator.clipboard.writeText(lines.join('\n'))
      toast.success('Fleet report copied')
    } catch {
      toast.error('Could not copy the report')
    }
  }

  if (mode === 'standalone') {
    return (
      <PageLayout title="Health & Diagnostics" description="No control tower detected">
        <Card className="gap-0 py-0">
          <EmptyState
            icon={Server}
            title="Master not available"
            description="Open the dashboard served by the Gloski master to inspect fleet diagnostics."
          />
        </Card>
      </PageLayout>
    )
  }

  return (
    <PageLayout
      title="Health & Diagnostics"
      description="Master self-test and per-device check matrix"
      actions={
        <div className="flex items-center gap-2">
          <Button variant="outline" size="sm" onClick={() => void copyReport()} disabled={!summary}>
            <Copy className="mr-2 h-4 w-4" />
            Copy report
          </Button>
          <Button size="sm" onClick={() => void load()}>
            <RefreshCw className="mr-2 h-4 w-4" />
            Refresh all
          </Button>
        </div>
      }
    >
      <div className="space-y-6">
        <MasterHealthSettings embedded />

        {loading && !summary ? (
          <Skeleton className="h-40 w-full" />
        ) : (
          summary && (
            <>
              <FleetHealth
                summary={summary}
                expanded={showAllIssues}
                onToggleExpanded={() => setShowAllIssues((v) => !v)}
              />
              {summary.check_matrix && <FleetCheckMatrix matrix={summary.check_matrix} />}
            </>
          )
        )}
      </div>
    </PageLayout>
  )
}
