import { safe } from '../errors'
import type { HttpClient, RequestOptions } from '../http'
import type {
  Job,
  JobId,
  JobLogPage,
  JobLogsResponse,
  JobStatus,
  JobsResponse,
  Result,
  StartJobOptions,
} from '../types'

/**
 * Job management resource
 *
 * Jobs are script executions that run on the device.
 * Output is persisted in the database and streamed via WebSocket deltas.
 */
export class JobsResource {
  private http: HttpClient

  constructor(http: HttpClient) {
    this.http = http
  }

  /**
   * List all jobs
   */
  async list(options?: RequestOptions): Promise<Result<Job[]>> {
    return safe(this.http.request<JobsResponse>('/jobs', options).then((response) => response.jobs))
  }

  /**
   * Start a new job
   * @param command - Shell script/command to execute
   * @param cwd - Working directory (optional)
   * @param jobOptions - Optional script linkage and detachment settings
   */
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

  /**
   * Get job by ID
   * @param id - Job ID
   */
  async get(id: JobId, options?: RequestOptions): Promise<Result<Job>> {
    return safe(this.http.request<Job>(`/jobs/${id}`, options))
  }

  /**
   * Get paginated byte-addressed job logs (defaults to latest tail).
   */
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

  /**
   * Get job logs as lines
   * @param id - Job ID
   */
  async getLogs(id: JobId, options?: RequestOptions): Promise<Result<string[]>> {
    return safe(
      this.http.request<JobLogsResponse>(`/jobs/${id}/logs`, options).then((response) => {
        if (Array.isArray(response.logs)) return response.logs
        const text = response.text ?? ''
        if (!text) return []
        const lines = text.split('\n').map((line) => line.replace(/\r$/, ''))
        if (lines.length > 0 && lines[lines.length - 1] === '') lines.pop()
        return lines
      })
    )
  }

  /**
   * Stop/kill a running job
   * @param id - Job ID
   */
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

  /**
   * Delete a job and its logs
   * @param id - Job ID
   */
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

  /**
   * Stream job logs as they are produced (polling-based).
   * Yields arrays of new log lines since the last poll.
   * Stops automatically when the job reaches a terminal status.
   *
   * @param id - Job ID
   * @param options - Polling interval (default: 1000ms) and AbortSignal
   *
   * @example
   * ```ts
   * for await (const lines of client.jobs.streamLogs(job.id)) {
   *   lines.forEach(line => console.log(line))
   * }
   * ```
   */
  async *streamLogs(
    id: JobId,
    options?: { interval?: number; signal?: AbortSignal }
  ): AsyncGenerator<string[], void, unknown> {
    const interval = options?.interval ?? 1000
    const terminalStatuses: JobStatus[] = ['finished', 'failed', 'stopped', 'abandoned']
    let lastLogCount = 0

    while (!options?.signal?.aborted) {
      const result = await this.getLogs(id)
      if (result.error) throw result.error

      const logs = result.data
      if (logs.length > lastLogCount) {
        yield logs.slice(lastLogCount)
        lastLogCount = logs.length
      }

      // Check if job is finished
      const job = await this.get(id)
      if (job.error) throw job.error
      if (terminalStatuses.includes(job.data.status)) {
        // One final check for remaining logs
        const final = await this.getLogs(id)
        if (!final.error && final.data.length > lastLogCount) {
          yield final.data.slice(lastLogCount)
        }
        return
      }

      await new Promise((r) => setTimeout(r, interval))
    }
  }
}
