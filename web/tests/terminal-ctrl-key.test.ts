import { expect, test } from 'bun:test'
import { ctrlByte } from '@/features/terminal/lib/ctrl-key'

test('letters map to their control codes in either case', () => {
  expect(ctrlByte('c')).toBe('\x03')
  expect(ctrlByte('C')).toBe('\x03')
  expect(ctrlByte('z')).toBe('\x1a')
  expect(ctrlByte('[')).toBe('\x1b')
})

test('space, slash, dash and question mark have their usual Ctrl forms', () => {
  expect(ctrlByte(' ')).toBe('\x00')
  expect(ctrlByte('/')).toBe('\x1f')
  expect(ctrlByte('-')).toBe('\x1f')
  expect(ctrlByte('?')).toBe('\x7f')
})

test('characters with no Ctrl form, and longer input, are left alone', () => {
  expect(ctrlByte('5')).toBeNull()
  expect(ctrlByte('|')).toBeNull()
  expect(ctrlByte('\x1b[A')).toBeNull()
})
