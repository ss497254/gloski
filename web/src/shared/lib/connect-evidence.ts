import type { ConnectEvidence } from '@/shared/tower/types'

/** Parse the JSON bundle the master stores when a deploy never connected. */
export function parseConnectEvidence(raw: string | null | undefined): ConnectEvidence | null {
  if (!raw) return null
  try {
    const parsed: unknown = JSON.parse(raw)
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return null
    return parsed as ConnectEvidence
  } catch {
    // Older rows may not be JSON; the caller can still show the raw text.
    return null
  }
}

/** The useful parts of a bundle, one line each, for copy and detail views. */
export function connectEvidenceLines(evidence: ConnectEvidence): string[] {
  const lines: string[] = []
  if (evidence.master_url) lines.push(`Agent configured master URL: ${evidence.master_url}`)
  if (evidence.agent_alive !== undefined) lines.push(`Agent process alive: ${evidence.agent_alive}`)
  if (evidence.dial_error) lines.push(`Agent dial error: ${evidence.dial_error}`)
  if (evidence.collect_error) lines.push(`Collection error: ${evidence.collect_error}`)
  return lines
}
