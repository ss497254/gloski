import { HttpClient, checkHealth } from './http'
import { FilesResource, JobsResource, SystemResource, TerminalResource } from './resources'
import type { GloskiClientConfig, HealthResponse, Middleware } from './types'

/**
 * Gloski SDK Client
 *
 * Main entry point for interacting with a Gloski device.
 *
 * @example
 * ```typescript
 * const client = new GloskiClient({
 *   url: 'https://device.example.com',
 *   apiKey: 'your-api-key',
 * })
 *
 * // Get system stats
 * const stats = await client.system.getStats()
 *
 * // List files
 * const files = await client.files.list('/home')
 *
 * // Connect to terminal
 * const term = client.terminal.connect()
 * term.on('data', (data) => console.log(data))
 * term.write('ls -la\n')
 * ```
 */
export class GloskiClient {
  private readonly http: HttpClient

  /** System information and monitoring */
  readonly system: SystemResource

  /** File operations */
  readonly files: FilesResource

  /** Job management (ad-hoc command execution) */
  readonly jobs: JobsResource

  /** Terminal WebSocket connections */
  readonly terminal: TerminalResource

  /**
   * Create a new Gloski client
   * @param config - Client configuration
   */
  constructor(config: GloskiClientConfig) {
    // Normalize URL (remove trailing slash)
    const normalizedConfig: GloskiClientConfig = {
      ...config,
      url: config.url.replace(/\/+$/, ''),
    }

    // Create HTTP client with callbacks
    this.http = new HttpClient(normalizedConfig, {
      onUnauthorized: config.onUnauthorized,
      onOffline: config.onOffline,
      onOnline: config.onOnline,
    })

    this.system = new SystemResource(this.http)
    this.files = new FilesResource(this.http)
    this.jobs = new JobsResource(this.http)
    this.terminal = new TerminalResource(this.http)
  }

  /**
   * Add a request middleware.
   * Middlewares run in the order they are added.
   */
  use(middleware: Middleware): this {
    this.http.use(middleware)
    return this
  }

  /**
   * Dispose the client and release resources.
   * Clears pending request references from the HTTP client.
   */
  dispose(): void {
    this.http.dispose()
  }

  /**
   * Check device health (static method, no authentication required)
   *
   * @example
   * ```typescript
   * const health = await GloskiClient.checkHealth('https://device.example.com')
   * console.log(health.status) // "ok"
   * ```
   *
   * @param url - Server URL
   * @param timeout - Request timeout in milliseconds (default: 5000)
   */
  static checkHealth(url: string, timeout?: number): Promise<HealthResponse> {
    return checkHealth(url.replace(/\/+$/, ''), timeout)
  }
}
