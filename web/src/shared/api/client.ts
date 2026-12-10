import { HttpClient } from './http'
import { FilesResource, JobsResource, SystemResource, TerminalResource } from './resources'
import type { GloskiClientConfig } from './types'

/**
 * Typed client for one device through the master's proxy. Every resource
 * shares one HttpClient, so timeouts, request IDs and the GloskiError shape
 * are the same on every call. See docs/sdk.md.
 */
export class GloskiClient {
  private readonly http: HttpClient

  readonly system: SystemResource
  readonly files: FilesResource
  readonly jobs: JobsResource
  readonly terminal: TerminalResource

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

  /** Abort in-flight requests and release the transport. */
  dispose(): void {
    this.http.dispose()
  }
}
