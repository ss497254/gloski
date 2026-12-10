import { PageLayout } from '@/shared/components'
import { copyText } from '@/shared/lib/clipboard'
import { useDashboardSummary, useMasterHealth, useTower } from '@/shared/tower'
import { Button } from '@/ui/button'
import { Skeleton } from '@/ui/skeleton'
import { Copy, RefreshCw } from 'lucide-react'
import { useEffect, useState } from 'react'
import { toast } from 'sonner'
import { DeviceAccess, FleetCheckMatrix, FleetHealth, MasterHealthSettings, ProbesCard } from '../components'
import { DiagnoseDialog } from '@/shared/components/DiagnoseDialog'

export function HealthPage() {
  const { mode, info, devices } = useTower()
  const { refresh: refreshMaster } = useMasterHealth()
  const { summary, loading, error, refresh } = useDashboardSummary({ enabled: mode === 'tower' })
  const [showAllIssues, setShowAllIssues] = useState(false)
  const [diagnoseId, setDiagnoseId] = useState<string | null>(null)

  const load = async () => {
    void refreshMaster()
    await refresh(true)
  }
  const diagnoseName = devices.find((d) => d.id === diagnoseId)?.name ?? 'device'

  useEffect(() => {
    if (error) toast.error(error)
  }, [error])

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
    await copyText(lines.join('\n'), 'Fleet report copied', 'Could not copy the report')
  }

  return (
    <PageLayout
      title="Health & Diagnostics"
      description="Fleet checks per device, then the master self-test"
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
        {loading && !summary ? (
          <Skeleton className="h-40 w-full" />
        ) : (
          summary && (
            <>
              <FleetHealth
                summary={summary}
                expanded={showAllIssues}
                onToggleExpanded={() => setShowAllIssues((v) => !v)}
                onDiagnose={setDiagnoseId}
                onDone={load}
              />
              {summary.check_matrix && (
                <FleetCheckMatrix matrix={summary.check_matrix} onDiagnose={setDiagnoseId} onDone={load} />
              )}
            </>
          )
        )}

        <ProbesCard />

        <MasterHealthSettings embedded />

        {mode === 'tower' && <DeviceAccess onDiagnose={setDiagnoseId} />}
      </div>
      <DiagnoseDialog
        deviceId={diagnoseId ?? ''}
        deviceName={diagnoseName}
        open={diagnoseId !== null}
        onOpenChange={(open) => {
          if (!open) setDiagnoseId(null)
        }}
      />
    </PageLayout>
  )
}
