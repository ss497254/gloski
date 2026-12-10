import { safe } from '../errors'
import type { HttpClient, RequestOptions } from '../http'
import type {
  CopyRequest,
  CopyResult,
  DirectoryListing,
  FileContent,
  FileOperation,
  FileUploadResult,
  Result,
} from '../types'

/** Progress callback for uploads: bytes loaded so far and total, when known. */
export type TransferProgressCallback = (loaded: number, total: number | null) => void

/** File operations resource, device-scoped through the master's proxy. */
export class FilesResource {
  private http: HttpClient

  constructor(http: HttpClient) {
    this.http = http
  }

  async list(path = '/', options?: RequestOptions): Promise<Result<DirectoryListing>> {
    return safe(this.http.request<DirectoryListing>(`/files?path=${encodeURIComponent(path)}`, options))
  }

  /** Read a file; `forceText` returns the content even when it looks binary. */
  async read(path: string, options?: RequestOptions, forceText = false): Promise<Result<FileContent>> {
    const query = `path=${encodeURIComponent(path)}${forceText ? '&text=1' : ''}`
    return safe(this.http.request<FileContent>(`/files/read?${query}`, options))
  }

  async write(path: string, content: string, options?: RequestOptions): Promise<Result<void>> {
    return safe(
      this.http
        .request('/files/write', {
          ...options,
          method: 'POST',
          body: { path, content },
        })
        .then(() => {})
    )
  }

  async mkdir(path: string, options?: RequestOptions): Promise<Result<void>> {
    return safe(
      this.http
        .request('/files/mkdir', {
          ...options,
          method: 'POST',
          body: { path },
        })
        .then(() => {})
    )
  }

  async delete(path: string, options?: RequestOptions): Promise<Result<void>> {
    return safe(
      this.http
        .request(`/files?path=${encodeURIComponent(path)}`, {
          ...options,
          method: 'DELETE',
        })
        .then(() => {})
    )
  }

  async rename(oldPath: string, newPath: string, options?: RequestOptions): Promise<Result<void>> {
    return safe(
      this.http
        .request('/files/rename', {
          ...options,
          method: 'POST',
          body: { old_path: oldPath, new_path: newPath },
        })
        .then(() => {})
    )
  }

  /**
   * Copy or move items into a folder on this device. A target that exists and
   * no conflict choice fails with a 409 GloskiError whose code is
   * `file_exists` and whose details hold `{ conflicts: string[] }`.
   * A large copy can take minutes, so the timeout is long.
   */
  async copy(request: CopyRequest, options?: RequestOptions): Promise<Result<CopyResult>> {
    return safe(
      this.http.request<CopyResult>('/files/copy', {
        timeout: 2 * 60 * 60 * 1000,
        ...options,
        method: 'POST',
        body: request,
      })
    )
  }

  /**
   * Start copying or moving items from another device (request.source_device)
   * into destination on this device. The master answers 202 with a background
   * FileOperation; progress arrives on the `file_ops` WebSocket topic. A 409
   * `file_exists` lists conflicting names exactly like copy().
   */
  async startCrossDeviceCopy(request: CopyRequest, options?: RequestOptions): Promise<Result<FileOperation>> {
    return safe(
      this.http.request<FileOperation>('/files/copy', {
        ...options,
        method: 'POST',
        body: request,
      })
    )
  }

  /** Upload into a directory; progress reporting needs XMLHttpRequest. */
  async upload(
    destPath: string,
    file: File | Blob,
    filename?: string,
    onProgress?: TransferProgressCallback
  ): Promise<Result<FileUploadResult>> {
    const formData = new FormData()
    formData.append('path', destPath)

    if (file instanceof File) {
      formData.append('file', file, filename || file.name)
    } else {
      formData.append('file', file, filename || 'upload')
    }

    if (onProgress) {
      return safe(this.http.uploadWithProgress<FileUploadResult>('/files/upload', formData, onProgress))
    }
    return safe(this.http.upload<FileUploadResult>('/files/upload', formData))
  }

  /** Authenticated download URL for a file path. */
  getDownloadUrl(path: string): string {
    return this.http.buildAuthUrl('/files/download', {
      path,
    })
  }
}
