// Main client
export { GloskiClient } from './client'

// Error class and Result helpers
export { GloskiError, safe, unwrap } from './errors'

// HTTP types (for request options)
export type { RequestOptions } from './http'

// Event emitter (for extending)
export { EventEmitter } from './events'

// WebSocket base class (for extending)
export { WebSocketConnection, type WebSocketConnectionEvents } from './resources'

// Resources (for type inference)
export {
  FilesResource,
  JobsResource,
  SystemResource,
  TerminalConnection,
  TerminalResource,
  type TransferProgressCallback,
} from './resources'

// Branded ID helpers
export { jobId, pinnedFolderId } from './types'

// Convenience aliases used by the web app
export type { DirectoryListing as ListResponse } from './types'

// All types
export type {
  Brand,
  CopyConflict,
  CopyItemResult,
  CopyMode,
  CopyRequest,
  CopyResult,
  CPUStats,
  DirectoryListing,
  DiskStats,
  FileContent,
  FileEntry,
  FileOperation,
  FileOperationState,
  FileUploadResult,
  GloskiClientConfig,
  Job,
  JobId,
  JobLogDelta,
  JobLogPage,
  JobsResponse,
  JobStatus,
  StartJobOptions,
  LoadAvg,
  MemoryStats,
  NetworkInterface,
  NetworkStats,
  PinnedFolder,
  PinnedFolderId,
  Result,
  SwapStats,
  SystemStats,
  TerminalEvents,
  TerminalInfo,
  TerminalOptions,
  WebSocketConnectionOptions,
  WebSocketConnectionState,
} from './types'
