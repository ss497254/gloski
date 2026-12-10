import { GloskiClient } from '@/shared/api'

export interface DeviceData {
  id: string
  name: string
  url: string
  apiPrefix?: string
}

/**
 * One device as the dashboard talks to it. The master proxies the device
 * API, so no browser-side credentials are needed; callers use `getClient()`
 * for the typed resources (files, jobs, terminal, system).
 */
export class DeviceClient {
  id: string
  name: string
  url: string
  apiPrefix?: string
  private client: GloskiClient

  constructor(data: DeviceData) {
    this.id = data.id
    this.name = data.name
    this.url = data.url
    this.apiPrefix = data.apiPrefix
    this.client = new GloskiClient({ url: this.url, apiPrefix: this.apiPrefix })
  }

  getClient(): GloskiClient {
    return this.client
  }
}
