import { beforeEach, describe, expect, test } from 'bun:test'
import { clearLastFolders, lastFolderFor, rememberLastFolder, resolveInitialPath } from '../last-folder'

describe('last folder memory', () => {
  beforeEach(() => clearLastFolders())

  test('an explicit URL path wins over memory', () => {
    rememberLastFolder('main', 'dev-a', '/srv/old')
    expect(resolveInitialPath('main', 'dev-a', '/srv/new')).toBe('/srv/new')
  })

  test('without a URL path the last folder on this device is restored', () => {
    rememberLastFolder('main', 'dev-a', '/srv/old')
    expect(resolveInitialPath('main', 'dev-a', null)).toBe('/srv/old')
    expect(resolveInitialPath('main', 'dev-a', '')).toBe('/srv/old')
  })

  test('falls back to home when nothing is remembered', () => {
    expect(resolveInitialPath('main', 'dev-a', null)).toBe('~')
  })

  test('folders are remembered per device and per pane', () => {
    rememberLastFolder('main', 'dev-a', '/main-a')
    rememberLastFolder('split', 'dev-a', '/split-a')
    rememberLastFolder('main', 'dev-b', '/main-b')
    expect(lastFolderFor('main', 'dev-a')).toBe('/main-a')
    expect(lastFolderFor('split', 'dev-a')).toBe('/split-a')
    expect(lastFolderFor('main', 'dev-b')).toBe('/main-b')
    expect(lastFolderFor('split', 'dev-b')).toBeUndefined()
  })

  test('remembering replaces the previous folder and ignores empty paths', () => {
    rememberLastFolder('main', 'dev-a', '/one')
    rememberLastFolder('main', 'dev-a', '/two')
    rememberLastFolder('main', 'dev-a', '')
    expect(lastFolderFor('main', 'dev-a')).toBe('/two')
  })
})
