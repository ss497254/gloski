import { safe } from '../errors'
import type { HttpClient, RequestOptions } from '../http'
import type { Result, SystemStats } from '../types'

/** System information resource. Live stats reach the dashboard by polling; no streaming stats socket is kept. */
export class SystemResource {
  private http: HttpClient

  constructor(http: HttpClient) {
    this.http = http
  }

  async getStats(options?: RequestOptions): Promise<Result<SystemStats>> {
    return safe(this.http.request<SystemStats>('/system/stats', options))
  }
}
