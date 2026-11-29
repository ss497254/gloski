import { safe } from '../errors'
import type { HttpClient, RequestOptions } from '../http'
import type { ProcessInfo, Result, SystemStats, WebSocketConnectionOptions } from '../types'
import { createStatsConnection, type StatsConnection } from './stats-ws'

/**
 * System information and monitoring resource
 */
export class SystemResource {
  private http: HttpClient

  constructor(http: HttpClient) {
    this.http = http
  }

  /**
   * Get current system stats
   */
  async getStats(options?: RequestOptions): Promise<Result<SystemStats>> {
    return safe(this.http.request<SystemStats>('/system/stats', options))
  }

  /**
   * Get list of running processes
   * @param limit - Maximum number of processes to return (default: 100)
   * @param sortBy - Sort order: "cpu" (default), "memory", or "pid"
   */
  async getProcesses(
    limit = 100,
    sortBy: 'cpu' | 'memory' | 'pid' = 'cpu',
    options?: RequestOptions
  ): Promise<Result<ProcessInfo[]>> {
    return safe(
      this.http
        .request<ProcessInfo[] | { processes: ProcessInfo[] }>(
          `/system/processes?limit=${limit}&sort=${sortBy}`,
          options
        )
        // The master returns the bare list; older responses wrapped it.
        .then((response) => (Array.isArray(response) ? response : (response?.processes ?? [])))
    )
  }

  /**
   * Create a WebSocket connection for real-time stats streaming
   *
   * @example
   * ```typescript
   * const statsConn = client.system.connectStats()
   *
   * statsConn.on('open', () => {
   *   console.log('Connected to stats stream')
   * })
   *
   * statsConn.on('stats', (stats) => {
   *   console.log('CPU:', stats.cpu.usage_percent)
   *   console.log('Memory:', stats.memory.used_percent)
   * })
   *
   * statsConn.on('error', (error) => {
   *   console.error('Stats connection error:', error)
   * })
   *
   * // Later: close the connection
   * statsConn.close()
   * ```
   *
   * @param options - Connection options (auto-reconnect, retry settings).
   *   Defaults to maxReconnectAttempts=10 (vs 5 for other WebSocket connections).
   * @returns StatsConnection instance with event emitter
   */
  connectStats(options?: WebSocketConnectionOptions): StatsConnection {
    return createStatsConnection(this.http, options)
  }
}
