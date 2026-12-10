import { DeployDeviceDialog, EmptyState, PageLayout, SearchInput } from '@/shared/components'
import { useMediaQuery } from '@/shared/hooks/use-media-query'
import { cn } from '@/shared/lib/utils'
import { useTower } from '@/shared/tower'
import { Alert, AlertDescription } from '@/ui/alert'
import { Button } from '@/ui/button'
import { Card } from '@/ui/card'
import { NativeSelect, NativeSelectOption } from '@/ui/native-select'
import { Skeleton } from '@/ui/skeleton'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/ui/table'
import { Tabs, TabsList, TabsTrigger } from '@/ui/tabs'
import { CircleAlert, Plus, RefreshCw, Wifi } from 'lucide-react'
import { useEffect, useMemo, useState } from 'react'
import { DeviceMobileCard, DeviceRow } from '../components/device-list-items'
import { sortDevices, type DeviceSort } from '../lib/table'

// Render one layout at a time; both variants mount a DiagnoseDialog per device.
const DESKTOP_QUERY = '(min-width: 768px)'

export function DevicesPage() {
  const { mode, info, devices, error, refresh, subscribeTopic } = useTower()
  const isDesktop = useMediaQuery(DESKTOP_QUERY, true)
  const [deployOpen, setDeployOpen] = useState(false)

  useEffect(() => {
    if (mode !== 'tower' || !subscribeTopic) return
    return subscribeTopic('fleet:stats', () => {})
  }, [mode, subscribeTopic])
  const [refreshing, setRefreshing] = useState(false)
  const [search, setSearch] = useState('')
  const [statusFilter, setStatusFilter] = useState<'all' | 'online' | 'offline'>('all')
  const [sort, setSort] = useState<DeviceSort>('name')

  const filtered = useMemo(() => {
    const query = search.trim().toLowerCase()
    const matching = devices.filter((device) => {
      if (statusFilter === 'online' && device.status !== 'online') return false
      if (statusFilter === 'offline' && device.status === 'online') return false
      if (!query) return true
      return (
        device.name.toLowerCase().includes(query) ||
        device.hostname?.toLowerCase().includes(query) ||
        device.platform?.toLowerCase().includes(query)
      )
    })
    return sortDevices(matching, sort)
  }, [devices, search, statusFilter, sort])

  if (mode === 'loading') {
    return (
      <PageLayout title="Devices" description="Connecting to the control tower…">
        <Card className="gap-0 py-0 p-4">
          {[0, 1, 2].map((index) => (
            <Skeleton key={index} className="mb-2 h-12 w-full last:mb-0" />
          ))}
        </Card>
      </PageLayout>
    )
  }

  const online = devices.filter((device) => device.status === 'online').length
  const deployDisabled = !info?.deploy_available

  return (
    <PageLayout
      title="Devices"
      description={`${online} of ${devices.length} online${info?.name ? ` · ${info.name}` : ''}`}
      actions={
        <div className="flex items-center gap-2">
          <Button
            variant="outline"
            size="sm"
            onClick={async () => {
              setRefreshing(true)
              try {
                await refresh()
              } finally {
                setRefreshing(false)
              }
            }}
          >
            <RefreshCw className={cn('mr-2 h-4 w-4', refreshing && 'animate-spin')} />
            Refresh
          </Button>
          <Button
            size="sm"
            onClick={() => setDeployOpen(true)}
            disabled={deployDisabled}
            title={deployDisabled ? "The master has no agent builds; run 'make build'" : undefined}
          >
            <Plus className="mr-2 h-4 w-4" />
            Deploy agent
          </Button>
        </div>
      }
    >
      {error && (
        <Alert variant="destructive" className="mb-4">
          <CircleAlert />
          <AlertDescription>{error}</AlertDescription>
        </Alert>
      )}

      {devices.length === 0 ? (
        <Card className="gap-0 py-0">
          <EmptyState
            icon={Wifi}
            title="No devices yet"
            description="Deploy gloski-agent to a machine on your tailnet. The master installs it over SSH and keeps it running from then on."
            action={
              <Button onClick={() => setDeployOpen(true)} disabled={deployDisabled}>
                <Plus className="mr-2 h-4 w-4" />
                Deploy your first agent
              </Button>
            }
          />
        </Card>
      ) : (
        <div className="space-y-3">
          {/* Search & filter bar */}
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-2 w-full sm:w-auto">
              <SearchInput
                value={search}
                onChange={setSearch}
                placeholder="Filter devices…"
                className="w-full sm:w-64"
              />
              <Tabs
                value={statusFilter}
                onValueChange={(value) => setStatusFilter(value as 'all' | 'online' | 'offline')}
                className="max-w-full"
              >
                <TabsList className="max-w-full overflow-x-auto">
                  <TabsTrigger value="all">All ({devices.length})</TabsTrigger>
                  <TabsTrigger value="online">Online ({online})</TabsTrigger>
                  <TabsTrigger value="offline">Offline ({devices.length - online})</TabsTrigger>
                </TabsList>
              </Tabs>
            </div>
            <div className="flex items-center gap-2">
              <span className="text-xs text-muted-foreground">Sort</span>
              <NativeSelect value={sort} onChange={(e) => setSort(e.target.value as DeviceSort)} className="w-32 h-8">
                <NativeSelectOption value="name">Name</NativeSelectOption>
                <NativeSelectOption value="status">Status</NativeSelectOption>
                <NativeSelectOption value="uptime">Uptime</NativeSelectOption>
                <NativeSelectOption value="seen">Last seen</NativeSelectOption>
              </NativeSelect>
            </div>
          </div>

          {!isDesktop && (
            <div className="space-y-3 md:hidden">
              {filtered.length === 0 ? (
                <Card className="p-6 text-center text-sm text-muted-foreground">No devices match your filter.</Card>
              ) : (
                filtered.map((device) => <DeviceMobileCard key={device.id} device={device} />)
              )}
            </div>
          )}

          {isDesktop && (
            <Card className="hidden md:block gap-0 overflow-hidden py-0">
              <div className="overflow-auto">
                <Table className="min-w-[820px]">
                  <TableHeader className="bg-muted/50 hover:bg-muted/50">
                    <TableRow>
                      <TableHead className="px-4 py-2.5 text-[11px] uppercase tracking-wider text-muted-foreground">
                        Device
                      </TableHead>
                      <TableHead className="px-4 py-2.5 text-[11px] uppercase tracking-wider text-muted-foreground">
                        Status
                      </TableHead>
                      <TableHead className="px-4 py-2.5 text-[11px] uppercase tracking-wider text-muted-foreground">
                        Usage
                      </TableHead>
                      <TableHead className="px-4 py-2.5 text-[11px] uppercase tracking-wider text-muted-foreground">
                        Network
                      </TableHead>
                      <TableHead className="px-4 py-2.5 text-[11px] uppercase tracking-wider text-muted-foreground">
                        Uptime / Seen
                      </TableHead>
                      <TableHead className="px-4 py-2.5 text-right text-[11px] uppercase tracking-wider text-muted-foreground">
                        Actions
                      </TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {filtered.length === 0 ? (
                      <TableRow>
                        <TableCell colSpan={6} className="px-4 py-8 text-center text-sm text-muted-foreground">
                          No devices match your filter.
                        </TableCell>
                      </TableRow>
                    ) : (
                      filtered.map((device) => <DeviceRow key={device.id} device={device} />)
                    )}
                  </TableBody>
                </Table>
              </div>
            </Card>
          )}
        </div>
      )}

      <DeployDeviceDialog open={deployOpen} onOpenChange={setDeployOpen} onDeployed={refresh} />
    </PageLayout>
  )
}
