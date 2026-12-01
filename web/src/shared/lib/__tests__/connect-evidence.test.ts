import { describe, expect, test } from 'bun:test'
import { connectEvidenceLines, parseConnectEvidence } from '../connect-evidence'

describe('parseConnectEvidence', () => {
  test('parses a collected bundle', () => {
    expect(parseConnectEvidence('{"master_url":"http://10.0.0.1:9090","agent_alive":false}')).toEqual({
      master_url: 'http://10.0.0.1:9090',
      agent_alive: false,
    })
  })

  test('returns null for missing or broken bundles', () => {
    expect(parseConnectEvidence(undefined)).toBeNull()
    expect(parseConnectEvidence('')).toBeNull()
    expect(parseConnectEvidence('not json')).toBeNull()
    expect(parseConnectEvidence('[1,2]')).toBeNull()
  })
})

describe('connectEvidenceLines', () => {
  test('keeps only the fields that were collected', () => {
    expect(connectEvidenceLines({ master_url: 'http://m:9090', agent_alive: true, collect_error: 'ssh down' })).toEqual([
      'Agent configured master URL: http://m:9090',
      'Agent process alive: true',
      'Collection error: ssh down',
    ])
    expect(connectEvidenceLines({ dial_error: 'connection refused' })).toEqual(['Agent dial error: connection refused'])
  })
})
