import { beforeEach, describe, expect, test } from 'bun:test'
import { clearScrollMemory, rememberScroll, scrollFor } from '../scroll-memory'

describe('scroll memory', () => {
  beforeEach(() => clearScrollMemory())

  test('positions are remembered per pane, device and folder', () => {
    rememberScroll('main', 'dev-a', '/srv', 420)
    expect(scrollFor('main', 'dev-a', '/srv')).toBe(420)
    expect(scrollFor('split', 'dev-a', '/srv')).toBeUndefined()
    expect(scrollFor('main', 'dev-b', '/srv')).toBeUndefined()
    expect(scrollFor('main', 'dev-a', '/other')).toBeUndefined()
  })

  test('remembering replaces the previous position, including back to top', () => {
    rememberScroll('main', 'dev-a', '/srv', 420)
    rememberScroll('main', 'dev-a', '/srv', 0)
    expect(scrollFor('main', 'dev-a', '/srv')).toBe(0)
  })
})
