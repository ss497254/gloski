import { useDevice } from '@/shared/context'
import { useTowerOptional } from '@/shared/tower'
import { Alert, AlertDescription } from '@/ui/alert'
import { CircleAlert } from 'lucide-react'
import { DeviceServicesSection, JobForm, JobList, JobLogs } from '../components'
import { JobsProvider, useJobsData, useJobsSelection } from '../context'

function JobsContent() {
  const { deviceId } = useDevice()
  const { error } = useJobsData()
  const { selectedJob } = useJobsSelection()
  const fleetDevice = useTowerOptional()?.devices.find((d) => d.id === deviceId)
  const offline = Boolean(fleetDevice && fleetDevice.status !== 'online')

  return (
    <div className="h-full overflow-auto p-4 md:p-6">
      <div className="space-y-4">
        {error && (
          <Alert variant="destructive">
            <CircleAlert />
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        )}

        {offline && (
          <Alert role="status">
            <CircleAlert />
            <AlertDescription>
              {fleetDevice?.name} is offline, so nothing can be started on it right now. Past jobs and their logs are
              still available below.
            </AlertDescription>
          </Alert>
        )}

        {/* A disabled fieldset turns off every control in the runner while the device is unreachable. */}
        <fieldset disabled={offline} className={offline ? 'min-w-0 opacity-60' : 'min-w-0'}>
          <JobForm key={deviceId} />
        </fieldset>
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
