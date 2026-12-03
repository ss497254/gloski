// Main client
export { GloskiClient } from './client'

// Error classes, utilities, and type guards
export { ErrorCode, GloskiError, isGloskiError, isNetworkError, safe, unwrap } from './errors'
export type { ErrorCode as ErrorCodeType } from './errors'

// HTTP types (for request options)
export type { RequestOptions } from './http'

// Middleware and utilities
export { paginate, withRetry } from './middleware'
export type { PaginateOptions, RetryOptions } from './middleware'

// Event emitter (for extending)
export { EventEmitter } from './events'

// WebSocket base class (for extending)
export { WebSocketConnection, type WebSocketConnectionEvents } from './resources'

// Resources (for type inference)
export {
  FilesResource,
  JobsResource,
  StatsConnection,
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
  HealthResponse,
  Job,
  JobId,
  JobLogDelta,
  JobLogPage,
  JobLogsResponse,
  JobsResponse,
  JobStatus,
  StartJobOptions,
  LoadAvg,
  MemoryStats,
  Middleware,
  MiddlewareNext,
  MiddlewareRequest,
  NetworkInterface,
  NetworkStats,
  PinnedFolder,
  PinnedFolderId,
  ProcessInfo,
  Result,
  StatsConnectionEvents,
  SwapStats,
  SystemStats,
  TerminalEvents,
  TerminalInfo,
  TerminalOptions,
  WebSocketConnectionOptions,
  WebSocketConnectionState,
} from './types'
