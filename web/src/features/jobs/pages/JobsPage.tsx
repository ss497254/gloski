import { useDevice } from '@/shared/context'
import { Alert, AlertDescription } from '@/ui/alert'
import { CircleAlert } from 'lucide-react'
import { DeviceServicesSection, JobForm, JobList, JobLogs } from '../components'
import { JobsProvider, useJobs } from '../context'

function JobsContent() {
  const { deviceId } = useDevice()
  const { error, selectedJob } = useJobs()

  return (
    <div className="h-full overflow-auto p-4 md:p-6">
      <div className="space-y-4">
        {error && (
          <Alert variant="destructive">
            <CircleAlert />
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        )}

        <JobForm key={deviceId} />
        <DeviceServicesSection />

        <div className="grid gap-4 lg:grid-cols-12 items-start">
          <div className={selectedJob ? 'lg:col-span-5' : 'lg:col-span-12'}>
            <JobList />
          </div>
          {selectedJob && (
            <div className="order-first lg:order-last lg:col-span-7 lg:sticky lg:top-0">
              <JobLogs />
            </div>
          )}
        </div>
      </div>
    </div>
  )
}

export function JobsPage() {
  return (
    <JobsProvider>
      <JobsContent />
    </JobsProvider>
  )
}
