import { JobListSkeleton, SearchInput } from '@/shared/components'
import { Button } from '@/ui/button'
import { Tabs, TabsList, TabsTrigger } from '@/ui/tabs'
import { RefreshCw } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useJobsActions, useJobsData } from '../context'
import { JobItem } from './JobItem'

type JobFilter = 'all' | 'running' | 'failed'

export function JobList() {
  const { jobs, loading } = useJobsData()
  const { refresh } = useJobsActions()
  const [filter, setFilter] = useState<JobFilter>('all')
  const [query, setQuery] = useState('')

  const visible = useMemo(() => {
    const q = query.trim().toLowerCase()
    return jobs.filter((job) => {
      if (filter === 'running' && job.status !== 'running' && job.status !== 'pending') return false
      if (filter === 'failed' && job.status !== 'failed' && job.status !== 'abandoned') return false
      if (!q) return true
      return job.command.toLowerCase().includes(q) || job.cwd?.toLowerCase().includes(q)
    })
  }, [jobs, filter, query])

  const runningCount = jobs.filter((j) => j.status === 'running' || j.status === 'pending').length
  const failedCount = jobs.filter((j) => j.status === 'failed' || j.status === 'abandoned').length

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2 w-full sm:w-auto">
          <Tabs value={filter} onValueChange={(v) => setFilter(v as JobFilter)} className="max-w-full">
            <TabsList className="max-w-full overflow-x-auto">
              <TabsTrigger value="all" className="text-xs px-2.5">
                All ({jobs.length})
              </TabsTrigger>
              <TabsTrigger value="running" className="text-xs px-2.5">
                Running ({runningCount})
              </TabsTrigger>
              <TabsTrigger value="failed" className="text-xs px-2.5">
                Failed ({failedCount})
              </TabsTrigger>
            </TabsList>
          </Tabs>
          <SearchInput value={query} onChange={setQuery} placeholder="Filter jobs…" className="w-full sm:w-52" />
        </div>
        <Button variant="ghost" size="icon-sm" onClick={() => void refresh()} aria-label="Refresh jobs" title="Refresh">
          <RefreshCw className={`h-4 w-4 ${loading ? 'animate-spin' : ''}`} />
        </Button>
      </div>

      {loading && jobs.length === 0 ? (
        <JobListSkeleton />
      ) : visible.length === 0 ? (
        <div className="rounded-lg border border-dashed py-8 text-center text-sm text-muted-foreground">
          {jobs.length === 0 ? 'No jobs run on this device yet' : 'No jobs match your filter'}
        </div>
      ) : (
        <div className="space-y-2">
          {visible.map((job) => (
            <JobItem key={job.id} job={job} />
          ))}
        </div>
      )}
    </div>
  )
}
