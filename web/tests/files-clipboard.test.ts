import { afterAll, describe, expect, test } from 'bun:test'
import { GlobalRegistrator } from '@happy-dom/global-registrator'
import type { CopyResult } from '@/shared/api'

GlobalRegistrator.register()

const {
  clipboardAfterPaste,
  conflictNames,
  describeItems,
  dropModeFor,
  isSameOrInside,
  itemsForEntry,
  pasteBlockReason,
  pasteMode,
  summarizePaste,
} = await import('@/features/files/lib/clipboard')
const { findByPrefix, rangeBetween, selectRangeFrom, toggleIn } = await import('@/features/files/lib/selection')
const { columnPaths, pathUpTo } = await import('@/features/files/lib/file-utils')
const { useFilesStore } = await import('@/features/files/stores/files')

afterAll(() => {
  localStorage.removeItem('gloski-files')
  GlobalRegistrator.unregister()
})

describe('clipboard', () => {
  test('a copy stays after pasting, a cut is used up except the items that failed', () => {
    const copy = { mode: 'copy' as const, items: ['/a/x', '/a/y'], deviceId: 'd1' }
    const cut = { mode: 'cut' as const, items: ['/a/x', '/a/y'], deviceId: 'd1' }
    const allOk: CopyResult = {
      mode: 'move',
      destination: '/b',
      copied: 2,
      skipped: 0,
      failed: 0,
      bytes: 0,
      results: [
        { path: '/a/x', status: 'ok', bytes: 0 },
        { path: '/a/y', status: 'ok', bytes: 0 },
      ],
    }
    const oneFailed: CopyResult = {
      ...allOk,
      copied: 1,
      failed: 1,
      results: [
        { path: '/a/x', status: 'ok', bytes: 0 },
        { path: '/a/y', status: 'error', error: 'permission denied', bytes: 0 },
      ],
    }
    expect(clipboardAfterPaste(copy, allOk)).toBe(copy)
    expect(clipboardAfterPaste(copy, oneFailed)).toBe(copy)
    expect(clipboardAfterPaste(cut, allOk)).toBeNull()
    expect(clipboardAfterPaste(cut, oneFailed)).toEqual({ mode: 'cut', items: ['/a/y'], deviceId: 'd1' })
    expect(clipboardAfterPaste(null, allOk)).toBeNull()
    expect(pasteMode(copy)).toBe('copy')
    expect(pasteMode(cut)).toBe('move')
  })

  test('paste is refused with a plain reason', () => {
    expect(pasteBlockReason([], 'copy', '/b', 'd1', 'd1')).toBe('Nothing to paste')
    expect(pasteBlockReason(['/a/x'], 'copy', '/a/x', 'd1', 'd1')).toContain('into itself')
    expect(pasteBlockReason(['/a/x'], 'copy', '/a/x/deep', 'd1', 'd1')).toContain('into itself')
    expect(pasteBlockReason(['/a/x'], 'move', '/a', 'd1', 'd1')).toContain('already in this folder')
    // Copying into the same folder is allowed: the conflict dialog offers "Keep both".
    expect(pasteBlockReason(['/a/x'], 'copy', '/a', 'd1', 'd1')).toBeNull()
    expect(pasteBlockReason(['/a/x'], 'move', '/a/xy', 'd1', 'd1')).toBeNull()
    expect(pasteBlockReason(['~/x'], 'move', '~', 'd1', 'd1')).toContain('already in this folder')
  })

  test('paste from another device is allowed; same-device path rules do not apply', () => {
    expect(pasteBlockReason(['/a/x'], 'copy', '/b', 'd1', 'd2')).toBeNull()
    // The same path on two devices is two different folders.
    expect(pasteBlockReason(['/a/x'], 'copy', '/a/x', 'd1', 'd2')).toBeNull()
    expect(pasteBlockReason(['/a/x'], 'move', '/a', 'd1', 'd2')).toBeNull()
    expect(pasteBlockReason([], 'copy', '/b', 'd1', 'd2')).toBe('Nothing to paste')
  })

  test('isSameOrInside does not treat a name prefix as a parent', () => {
    expect(isSameOrInside('/a/bc', '/a/b')).toBe(false)
    expect(isSameOrInside('/a/b/c', '/a/b')).toBe(true)
    expect(isSameOrInside('/a/b', '/a/b')).toBe(true)
  })

  test('drag moves on the same device and copies across devices; Ctrl, Cmd, Alt force copy, Shift forces move', () => {
    const plain = { ctrlKey: false, altKey: false }
    expect(dropModeFor(plain, true)).toBe('move')
    expect(dropModeFor(plain, false)).toBe('copy')
    expect(dropModeFor({ ctrlKey: true, altKey: false }, true)).toBe('copy')
    expect(dropModeFor({ ctrlKey: false, altKey: true }, true)).toBe('copy')
    expect(dropModeFor({ ctrlKey: false, altKey: false, metaKey: true }, true)).toBe('copy')
    expect(dropModeFor({ ctrlKey: false, altKey: false, shiftKey: true }, false)).toBe('move')
  })

  test('an action on a selected entry takes the whole selection', () => {
    const selected = new Set(['/a/1', '/a/2'])
    expect(itemsForEntry('/a/1', selected).sort()).toEqual(['/a/1', '/a/2'])
    expect(itemsForEntry('/a/3', selected)).toEqual(['/a/3'])
  })

  test('describeItems names one item and counts many', () => {
    expect(describeItems(['/a/notes.txt'])).toBe('"notes.txt"')
    expect(describeItems(['/a/1', '/a/2', '/a/3'])).toBe('3 items')
  })

  test('summarizePaste reports partial failures plainly', () => {
    const result: CopyResult = {
      mode: 'move',
      destination: '/b',
      copied: 1,
      skipped: 1,
      failed: 1,
      bytes: 3,
      results: [
        { path: '/a/1', status: 'ok', bytes: 3 },
        { path: '/a/2', status: 'skipped', bytes: 0 },
        { path: '/a/3', status: 'error', error: 'permission denied', code: 'permission_denied', bytes: 0 },
      ],
    }
    const summary = summarizePaste(result)
    expect(summary.ok).toBe('Moved 1 item, skipped 1')
    expect(summary.failed).toBe('1 item failed. 3: permission denied')
  })

  test('conflictNames reads the 409 details', () => {
    expect(conflictNames({ conflicts: ['a.txt', 3, 'b'] })).toEqual(['a.txt', 'b'])
    expect(conflictNames(undefined)).toEqual([])
    expect(conflictNames({})).toEqual([])
  })
})

describe('selection', () => {
  const all = ['/a', '/b', '/c', '/d', '/e']

  test('shift-click selects the range from the anchor, in either direction', () => {
    expect([...selectRangeFrom(all, '/b', '/d', new Set(['/b']))]).toEqual(['/b', '/c', '/d'])
    expect([...selectRangeFrom(all, '/d', '/b', new Set())].sort()).toEqual(['/b', '/c', '/d'])
    expect([...selectRangeFrom(all, '/e', '/e', new Set(['/a']))].sort()).toEqual(['/a', '/e'])
  })

  test('without an anchor only the target is selected', () => {
    expect([...selectRangeFrom(all, null, '/c', new Set(['/a']))]).toEqual(['/c'])
    expect([...selectRangeFrom(all, '/gone', '/c', new Set(['/a']))]).toEqual(['/c'])
  })

  test('rangeBetween is the replace-selection range (shrinks back toward the anchor)', () => {
    expect(rangeBetween(all, '/b', '/d')).toEqual(['/b', '/c', '/d'])
    // Moving the cursor back gives a smaller range: replace, not union.
    expect(rangeBetween(all, '/b', '/c')).toEqual(['/b', '/c'])
    expect(rangeBetween(all, '/d', '/b')).toEqual(['/b', '/c', '/d'])
    expect(rangeBetween(all, null, '/c')).toEqual(['/c'])
  })

  test('type-ahead finds the next prefix match, wrapping around', () => {
    const names = ['apple', 'Banana', 'band', 'cherry']
    expect(findByPrefix(names, 'ban', 0)).toBe(1)
    expect(findByPrefix(names, 'BAN', 2)).toBe(2)
    expect(findByPrefix(names, 'ban', 3)).toBe(1)
    expect(findByPrefix(names, 'c', 0)).toBe(3)
    expect(findByPrefix(names, 'zzz', 0)).toBe(-1)
    expect(findByPrefix(names, '', 0)).toBe(-1)
  })

  test('ctrl-click toggles one path', () => {
    expect([...toggleIn(new Set(['/a']), '/b')].sort()).toEqual(['/a', '/b'])
    expect([...toggleIn(new Set(['/a', '/b']), '/a')]).toEqual(['/b'])
  })

  test('the shared store keeps the clipboard (not persisted) across panes', () => {
    useFilesStore.getState().setClipboard({ mode: 'cut', items: ['/a'], deviceId: 'd1' })
    expect(useFilesStore.getState().clipboard?.items).toEqual(['/a'])
    const persisted = JSON.parse(localStorage.getItem('gloski-files') ?? '{}') as { state?: Record<string, unknown> }
    expect(persisted.state?.clipboard).toBeUndefined()
    // Selection and view preferences are per-pane now, not in the shared store.
    expect(useFilesStore.getState()).not.toHaveProperty('selectedPaths')
    expect(useFilesStore.getState()).not.toHaveProperty('viewMode')
  })
})

describe('breadcrumb paths', () => {
  test('keeps absolute and home-relative forms', () => {
    expect(pathUpTo('/var/log/nginx', 1)).toBe('/var/log')
    expect(pathUpTo('~/projects/app', 0)).toBe('~')
    expect(pathUpTo('~/projects/app', 1)).toBe('~/projects')
  })

  test('column paths list every ancestor shallowest first', () => {
    expect(columnPaths('/tmp/gt/a')).toEqual(['/', '/tmp', '/tmp/gt', '/tmp/gt/a'])
    expect(columnPaths('~/projects/app')).toEqual(['~', '~/projects', '~/projects/app'])
    expect(columnPaths('/')).toEqual(['/'])
    expect(columnPaths('~')).toEqual(['~'])
  })
})
