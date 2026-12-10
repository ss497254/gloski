/** Every path between anchor and target inclusive (either direction); just target with no usable anchor. */
export function rangeBetween(allPaths: string[], anchor: string | null, target: string): string[] {
  const start = anchor ? allPaths.indexOf(anchor) : -1
  const end = allPaths.indexOf(target)
  if (start === -1 || end === -1) return [target]
  const [from, to] = start < end ? [start, end] : [end, start]
  return allPaths.slice(from, to + 1)
}

/**
 * Shift-click selection: adds every path between anchor and target (in list
 * order) to the current selection. With no usable anchor, only target is
 * selected.
 */
export function selectRangeFrom(
  allPaths: string[],
  anchor: string | null,
  target: string,
  current: ReadonlySet<string>
): Set<string> {
  const start = anchor ? allPaths.indexOf(anchor) : -1
  const end = allPaths.indexOf(target)
  if (start === -1 || end === -1) return new Set([target])
  const next = new Set(current)
  for (const path of rangeBetween(allPaths, anchor, target)) next.add(path)
  return next
}

/**
 * Type-ahead search: the next index at or after `start` (wrapping around)
 * whose name starts with `prefix`, case-insensitive; -1 when none matches.
 */
export function findByPrefix(names: string[], prefix: string, start: number): number {
  if (!prefix || names.length === 0) return -1
  const needle = prefix.toLowerCase()
  for (let step = 0; step < names.length; step++) {
    const index = (start + step) % names.length
    if (names[index].toLowerCase().startsWith(needle)) return index
  }
  return -1
}

/** Ctrl/Cmd-click selection: toggles one path. */
export function toggleIn(current: ReadonlySet<string>, path: string): Set<string> {
  const next = new Set(current)
  if (next.has(path)) next.delete(path)
  else next.add(path)
  return next
}
