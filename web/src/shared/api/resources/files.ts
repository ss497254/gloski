import { GloskiError, safe } from '../errors'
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

/**
 * Progress callback for file transfer operations (uploads and streamed reads)
 */
export type TransferProgressCallback = (loaded: number, total: number | null) => void

/**
 * File operations resource
 */
export class FilesResource {
  private http: HttpClient

  constructor(http: HttpClient) {
    this.http = http
  }

  /**
   * List directory contents
   * @param path - Directory path (default: "/")
   */
  async list(path = '/', options?: RequestOptions): Promise<Result<DirectoryListing>> {
    return safe(this.http.request<DirectoryListing>(`/files?path=${encodeURIComponent(path)}`, options))
  }

  /**
   * Read file content
   * @param path - File path
   * @param options - Request options
   * @param forceText - Return the file even when it looks binary
   */
  async read(path: string, options?: RequestOptions, forceText = false): Promise<Result<FileContent>> {
    const query = `path=${encodeURIComponent(path)}${forceText ? '&text=1' : ''}`
    return safe(this.http.request<FileContent>(`/files/read?${query}`, options))
  }

  /**
   * Read file with progress callback (for large files)
   * @param path - File path
   * @param onProgress - Progress callback
   */
  async readWithProgress(path: string, onProgress?: TransferProgressCallback): Promise<Result<FileContent>> {
    return safe(
      (async () => {
        const url = this.http.buildAuthUrl(`/files/read?path=${encodeURIComponent(path)}`)

        const response = await this.http.getFetch()(url)
        if (!response.ok) {
          const data = await response.json().catch(() => ({ error: 'Unknown error' }))
          throw new GloskiError(response.status, data.error || `HTTP ${response.status}`)
        }

        const contentLength = response.headers.get('Content-Length')
        const total = contentLength ? parseInt(contentLength, 10) : null

        const reader = response.body?.getReader()
        if (!reader) {
          // Fallback if streaming not supported
          const json = await response.json()
          return json.data ?? json
        }

        const chunks: Uint8Array[] = []
        let loaded = 0

        while (true) {
          const { done, value } = await reader.read()
          if (done) break

          chunks.push(value)
          loaded += value.length
          onProgress?.(loaded, total)
        }

        const allChunks = new Uint8Array(loaded)
        let position = 0
        for (const chunk of chunks) {
          allChunks.set(chunk, position)
          position += chunk.length
        }

        const text = new TextDecoder().decode(allChunks)
        const json = JSON.parse(text)
        return json.data ?? json
      })()
    )
  }

  /**
   * Read file as a stream (async generator)
   * Yields string chunks as they arrive
   * @param path - File path
   */
  async *readStream(path: string): AsyncGenerator<string, void, unknown> {
    const url = this.http.buildAuthUrl(`/files/read?path=${encodeURIComponent(path)}`)

    const response = await this.http.getFetch()(url)
    if (!response.ok) {
      const data = await response.json().catch(() => ({ error: 'Unknown error' }))
      throw new GloskiError(response.status, data.error || `HTTP ${response.status}`)
    }

    const reader = response.body?.getReader()
    if (!reader) {
      throw new GloskiError(0, 'Streaming not supported')
    }

    const decoder = new TextDecoder()

    try {
      while (true) {
        const { done, value } = await reader.read()
        if (done) break
        yield decoder.decode(value, { stream: true })
      }
    } finally {
      reader.releaseLock()
    }
  }

  /**
   * Write content to a file
   * @param path - File path
   * @param content - File content
   */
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

  /**
   * Create a directory
   * @param path - Directory path
   */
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

  /**
   * Delete a file or directory
   * @param path - Path to delete
   */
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

  /**
   * Delete multiple files or directories in parallel
   * @param paths - Array of paths to delete
   */
  async deleteMany(paths: string[], options?: RequestOptions): Promise<Result<void>[]> {
    return Promise.all(paths.map((filePath) => this.delete(filePath, options)))
  }

  /**
   * Rename or move a file/directory
   * @param oldPath - Current path
   * @param newPath - New path
   */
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

  /**
   * Upload a file
   * @param destPath - Destination directory path
   * @param file - File or Blob to upload
   * @param filename - Optional filename (uses file.name if not provided)
   * @param onProgress - Optional progress callback (requires XMLHttpRequest)
   */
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

  /**
   * Get download URL for a file (authenticated)
   * @param path - File path
   */
  getDownloadUrl(path: string): string {
    return this.http.buildAuthUrl('/files/download', {
      path,
    })
  }
}
