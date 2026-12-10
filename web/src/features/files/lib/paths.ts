/**
 * Path helpers for device file paths: slash-joined strings that may be
 * absolute ("/tmp/x") or home-relative ("~/x") exactly as the agent
 * reports them. Byte sizes and dates use the shared formatters in
 * `@/shared/lib/utils` (`formatBytes`, `formatRelativeTime`).
 */

/** Join path segments, collapsing repeated slashes. */
export function joinPath(...segments: string[]): string {
  return segments.join('/').replace(/\/+/g, '/')
}

/** Parent directory path; the parent of a top-level path is `/` (or `~` parts joined back). */
export function getParentPath(path: string): string {
  return path.split('/').slice(0, -1).join('/') || '/'
}

/** Non-empty path segments, for breadcrumbs. */
export function getPathParts(path: string): string[] {
  return path.split('/').filter(Boolean)
}

/**
 * Path of the breadcrumb at index: "/a/b" for an absolute path, "~/a" for a
 * path under the home directory as the device reports it.
 */
export function pathUpTo(path: string, index: number): string {
  const joined = getPathParts(path)
    .slice(0, index + 1)
    .join('/')
  return path.startsWith('/') ? '/' + joined : joined
}

/**
 * Every ancestor folder of a path, shallowest first, for Miller columns:
 * "/tmp/gt/a" -> ["/", "/tmp", "/tmp/gt", "/tmp/gt/a"];
 * "~/projects/app" -> ["~", "~/projects", "~/projects/app"].
 */
export function columnPaths(path: string): string[] {
  const parts = getPathParts(path)
  if (parts.length === 0) return ['/']
  const columns = parts.map((_, index) => pathUpTo(path, index))
  return path.startsWith('/') ? ['/', ...columns] : columns
}
