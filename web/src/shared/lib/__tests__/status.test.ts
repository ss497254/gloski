import { describe, expect, test } from 'bun:test'
import { agentWantedLine } from '../status'

describe('agentWantedLine', () => {
  test('managed running device', () => {
    expect(
      agentWantedLine({
        status: 'online',
        managed: true,
        master: false,
        version: '1.2.3',
        deployment: { status: 'running' } as never,
      })
    ).toBe('Wanted: agent running · Actual: connected · v1.2.3')
  })

  test('stopped on purpose', () => {
    expect(
      agentWantedLine({
        status: 'offline',
        managed: true,
        master: false,
        version: '',
        deployment: { status: 'stopped' } as never,
        offline_reason: 'stopped by owner',
      })
    ).toBe('Wanted: agent stopped · Actual: offline — stopped by owner')
  })

  test('unmanaged device has no wanted state', () => {
    expect(
      agentWantedLine({ status: 'online', managed: false, master: false, version: '1', deployment: null })
    ).toBeNull()
  })
})
