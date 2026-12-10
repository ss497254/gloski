import { safe } from '../errors'
import type { HttpClient, RequestOptions } from '../http'
import type { Job, JobId, JobLogPage, JobsResponse, Result, StartJobOptions } from '../types'

/**
 * Job management resource. Jobs are script executions on the device; log
 * output is read with the byte-addressed `getLogPage` (tail pagination),
 * which is what the dashboard's live log stream polls.
 */
export class JobsResource {
  private http: HttpClient

  constructor(http: HttpClient) {
    this.http = http
  }

  async list(options?: RequestOptions): Promise<Result<Job[]>> {
    return safe(this.http.request<JobsResponse>('/jobs', options).then((response) => response.jobs))
  }

  async start(
    command: string,
    cwd?: string,
    jobOptions?: StartJobOptions,
    options?: RequestOptions
  ): Promise<Result<Job>> {
    return safe(
      this.http.request<Job>('/jobs', {
        ...options,
        method: 'POST',
        body: { command, cwd, ...jobOptions },
      })
    )
  }

  /** Byte-addressed job logs; defaults to the latest tail. */
  async getLogPage(
    id: JobId,
    params?: { mode?: 'tail' | 'before' | 'after'; offset?: number; limit?: number },
    options?: RequestOptions
  ): Promise<Result<JobLogPage>> {
    const query = new URLSearchParams()
    if (params?.mode) query.set('mode', params.mode)
    if (params?.offset !== undefined) query.set('offset', String(params.offset))
    if (params?.limit !== undefined) query.set('limit', String(params.limit))
    const suffix = query.toString()
    return safe(this.http.request<JobLogPage>(`/jobs/${id}/logs${suffix ? `?${suffix}` : ''}`, options))
  }

  async stop(id: JobId, options?: RequestOptions): Promise<Result<void>> {
    return safe(
      this.http
        .request(`/jobs/${id}/stop`, {
          ...options,
          method: 'POST',
        })
        .then(() => {})
    )
  }

  async delete(id: JobId, options?: RequestOptions): Promise<Result<void>> {
    return safe(
      this.http
        .request(`/jobs/${id}`, {
          ...options,
          method: 'DELETE',
        })
        .then(() => {})
    )
  }
}
