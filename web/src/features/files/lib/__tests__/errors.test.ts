import { describe, expect, test } from 'bun:test'
import { describeListError } from '../errors'

describe('describeListError', () => {
  test('names known codes plainly', () => {
    expect(describeListError('file_not_found', 'no such file').title).toBe('This folder does not exist')
    expect(describeListError('permission_denied', 'denied').showParent).toBe(true)
    expect(describeListError('path_not_allowed', 'path not allowed').showParent).toBe(false)
  })

  test('falls back to the raw message', () => {
    const text = describeListError(undefined, 'something broke')
    expect(text.title).toBe('Cannot list this folder')
    expect(text.description).toBe('something broke')
  })
})
