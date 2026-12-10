import { afterEach, describe, expect, test } from 'bun:test'
import type { FileOperation } from '@/shared/api'
import {
  mergeOperations,
  movedItemPaths,
  operationPercent,
  operationTouchesFolder,
  runningCount,
  upsertOperation,
} from '@/features/files/lib/file-ops'
import { useFileOpsStore } from '@/features/files/stores/fileOps'

function op(id: string, started: string, extra: Partial<FileOperation> = {}): FileOperation {
  return {
    id,
    mode: 'copy',
    state: 'running',
    phase: 'copying',
    source_device: 'a',
    source_name: 'alpha',
    target_device: 'b',
    target_name: 'beta',
    items: ['/src/x'],
    destination: '/dst',
    conflict: '',
    path: 'direct',
    files_done: 0,
    files_total: 2,
    bytes_done: 0,
    bytes_total: 100,
    errors: [],
    skipped: [],
    results: [],
    started_at: started,
    ...extra,
  }
}

afterEach(() => useFileOpsStore.setState({ operations: [], panelOpen: false }))

describe('file operations', () => {
  test('upsert adds, replaces by id and keeps newest first', () => {
    let list = upsertOperation([], op('1', '2026-12-03T10:00:00Z'))
    list = upsertOperation(list, op('2', '2026-12-03T11:00:00Z'))
    expect(list.map((item) => item.id)).toEqual(['2', '1'])
    list = upsertOperation(list, op('1', '2026-12-03T10:00:00Z', { bytes_done: 50, files_done: 1 }))
    expect(list).toHaveLength(2)
    expect(list.find((item) => item.id === '1')?.bytes_done).toBe(50)
    expect(list.map((item) => item.id)).toEqual(['2', '1'])
  })

  test('a late running update never replaces a finished operation or moves progress back', () => {
    const done = op('1', '2026-12-03T10:00:00Z', { state: 'done', bytes_done: 100, files_done: 2 })
    let list = upsertOperation([], done)
    list = upsertOperation(list, op('1', '2026-12-03T10:00:00Z', { bytes_done: 40 }))
    expect(list[0].state).toBe('done')

    list = upsertOperation([], op('2', '2026-12-03T10:00:00Z', { bytes_done: 60, files_done: 1 }))
    list = upsertOperation(list, op('2', '2026-12-03T10:00:00Z', { bytes_done: 10, files_done: 1 }))
    expect(list[0].bytes_done).toBe(60)
  })

  test('merge combines the list reply with WebSocket updates', () => {
    const fromSocket = [op('1', '2026-12-03T10:00:00Z', { state: 'failed' })]
    const merged = mergeOperations(fromSocket, [op('1', '2026-12-03T10:00:00Z'), op('3', '2026-12-03T12:00:00Z')])
    expect(merged.map((item) => [item.id, item.state])).toEqual([
      ['3', 'running'],
      ['1', 'failed'],
    ])
  })

  test('running count, percent and touched folders', () => {
    const list = [op('1', 'a'), op('2', 'b', { state: 'cancelled' }), op('3', 'c')]
    expect(runningCount(list)).toBe(2)
    expect(operationPercent(op('4', 'd', { bytes_done: 25 }))).toBe(25)
    expect(operationPercent(op('5', 'e', { bytes_total: 0, files_done: 1 }))).toBe(50)
    expect(operationPercent(op('6', 'f', { state: 'done' }))).toBe(100)

    const move = op('7', 'g', { mode: 'move' })
    expect(operationTouchesFolder(move, 'b', '/dst')).toBe(true)
    expect(operationTouchesFolder(move, 'a', '/src')).toBe(true)
    expect(operationTouchesFolder(op('8', 'h'), 'a', '/src')).toBe(false)
    expect(operationTouchesFolder(move, 'a', '/dst')).toBe(false)
  })

  test('moved items are the finished move results that succeeded', () => {
    const results = [
      { path: '/src/x', status: 'ok' as const, bytes: 1 },
      { path: '/src/y', status: 'error' as const, bytes: 0, error: 'denied' },
      { path: '/src/z', status: 'skipped' as const, bytes: 0 },
    ]
    expect(movedItemPaths(op('1', 'a', { mode: 'move', state: 'done', results }))).toEqual(['/src/x'])
    // Still running: nothing is known to have moved yet.
    expect(movedItemPaths(op('2', 'b', { mode: 'move', results }))).toEqual([])
    // Copies never remove source items.
    expect(movedItemPaths(op('3', 'c', { mode: 'copy', state: 'done', results }))).toEqual([])
  })

  test('the store upserts and merges', () => {
    const { upsert, merge } = useFileOpsStore.getState()
    upsert(op('1', '2026-12-03T10:00:00Z'))
    merge([op('2', '2026-12-03T11:00:00Z')])
    expect(useFileOpsStore.getState().operations.map((item) => item.id)).toEqual(['2', '1'])
    expect(runningCount(useFileOpsStore.getState().operations)).toBe(2)
  })
})
