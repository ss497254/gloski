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
  const [from, to] = start < end ? [start, end] : [end, start]
  const next = new Set(current)
  for (const path of allPaths.slice(from, to + 1)) next.add(path)
  return next
}

/** Ctrl/Cmd-click selection: toggles one path. */
export function toggleIn(current: ReadonlySet<string>, path: string): Set<string> {
  const next = new Set(current)
  if (next.has(path)) next.delete(path)
  else next.add(path)
  return next
}
