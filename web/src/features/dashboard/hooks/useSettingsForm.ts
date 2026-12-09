import { useEffect, useState } from 'react'
import { toast } from 'sonner'
import {
  useTower,
  type ProbeDefinition,
  type TowerLogLevel,
  type TowerSettingKey,
  type TowerSettingsPatch,
} from '@/shared/tower'
import { runTowerMaintenance, updateTowerSettings } from '@/shared/tower/client'

/** All state and actions behind the Settings page, so each card only renders. */
export type SettingsForm = ReturnType<typeof useSettingsForm>

function probesText(probes?: ProbeDefinition[]): string {
  return probes && probes.length > 0 ? JSON.stringify(probes, null, 2) : ''
}

export function useSettingsForm() {
  const { mode, info, connected, refresh } = useTower()

  const [logLevel, setLogLevel] = useState<TowerLogLevel>(info?.log_level ?? 'info')
  const [observability, setObservability] = useState<'full' | 'normal' | 'lean'>(info?.observability_level ?? 'full')
  const [deviceTimeout, setDeviceTimeout] = useState(String(info?.device_timeout ?? 30))
  const [deployTimeout, setDeployTimeout] = useState(String(info?.deploy_timeout ?? 120))
  const [agentGrpcURL, setAgentGrpcURL] = useState(info?.agent_grpc_url ?? '')
  const [agentGrace, setAgentGrace] = useState(String((info?.agent_grace ?? 300) / 60))
  const [heartbeat, setHeartbeat] = useState(String(info?.heartbeat_interval ?? 10))
  const [sshKeyFile, setSSHKeyFile] = useState(info?.ssh_key_file ?? '')
  const [origins, setOrigins] = useState((info?.allowed_origins ?? []).join('\n'))
  const [probes, setProbes] = useState(probesText(info?.probes))
  const [directTransfers, setDirectTransfers] = useState(info?.direct_transfers ?? true)
  const [saving, setSaving] = useState(false)
  const [runningMaint, setRunningMaint] = useState(false)

  useEffect(() => {
    if (!info) return
    if (info.log_level) setLogLevel(info.log_level)
    if (info.observability_level) setObservability(info.observability_level)
    if (info.device_timeout !== undefined) setDeviceTimeout(String(info.device_timeout))
    if (info.deploy_timeout !== undefined) setDeployTimeout(String(info.deploy_timeout))
    setAgentGrpcURL(info.agent_grpc_url ?? '')
    if (info.agent_grace !== undefined) setAgentGrace(String(info.agent_grace / 60))
    if (info.heartbeat_interval !== undefined) setHeartbeat(String(info.heartbeat_interval))
    setSSHKeyFile(info.ssh_key_file ?? '')
    setOrigins((info.allowed_origins ?? []).join('\n'))
    setProbes(probesText(info.probes))
    setDirectTransfers(info.direct_transfers ?? true)
  }, [info])

  const pinned = info?.pinned ?? {}

  const handleSaveMaster = async () => {
    const devTimeout = Number.parseInt(deviceTimeout, 10)
    const depTimeout = Number.parseInt(deployTimeout, 10)
    if (!Number.isFinite(devTimeout) || devTimeout < 5 || devTimeout > 86400) {
      toast.error('Device offline timeout must be between 5 and 86400 seconds')
      return
    }
    if (!Number.isFinite(depTimeout) || depTimeout < 10 || depTimeout > 3600) {
      toast.error('SSH deploy timeout must be between 10 and 3600 seconds')
      return
    }
    const graceSec = Math.round(Number.parseFloat(agentGrace) * 60)
    if (!Number.isFinite(graceSec) || graceSec < 60 || graceSec > 86400) {
      toast.error('Agent grace period must be between 1 and 1440 minutes')
      return
    }
    const heartbeatSec = Number.parseInt(heartbeat, 10)
    if (!pinned.heartbeat_interval && (!Number.isFinite(heartbeatSec) || heartbeatSec < 2 || heartbeatSec > 300)) {
      toast.error('Heartbeat interval must be between 2 and 300 seconds')
      return
    }
    let probeList: ProbeDefinition[] = []
    if (!pinned.probes && probes.trim()) {
      try {
        const parsed: unknown = JSON.parse(probes)
        if (!Array.isArray(parsed)) throw new Error('not a list')
        probeList = parsed as ProbeDefinition[]
      } catch {
        toast.error('Probes must be a JSON list, for example [{"kind": "http", "target": "http://10.0.0.5"}]')
        return
      }
    }
    const trimmedAgentURL = agentGrpcURL.trim()
    if (trimmedAgentURL) {
      try {
        const parsed = new URL(trimmedAgentURL)
        if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') throw new Error('scheme')
      } catch {
        toast.error('Agent URL must start with http:// or https://, for example http://10.0.0.4:9090')
        return
      }
    }
    setSaving(true)
    try {
      const draftPatch: TowerSettingsPatch = {
        log_level: logLevel,
        observability_level: observability,
        device_timeout: devTimeout,
        deploy_timeout: depTimeout,
        agent_grpc_url: trimmedAgentURL,
        agent_grace: graceSec,
        heartbeat_interval: heartbeatSec,
        ssh_key_file: sshKeyFile.trim(),
        allowed_origins: origins
          .split(/[\s,]+/)
          .map((origin) => origin.trim())
          .filter(Boolean),
        probes: probeList,
        direct_transfers: directTransfers,
      }
      // Send only what changed. A setting fixed by the config file or
      // environment cannot be changed here, and the master refuses a save
      // that includes one.
      const currentSettings = info as unknown as Record<string, unknown>
      const patch = Object.fromEntries(
        Object.entries(draftPatch).filter(
          ([key, value]) =>
            !pinned[key as TowerSettingKey] &&
            JSON.stringify(value) !==
              JSON.stringify(
                currentSettings[key] ?? (Array.isArray(value) ? [] : typeof value === 'string' ? '' : undefined)
              )
        )
      ) as TowerSettingsPatch
      if (Object.keys(patch).length === 0) {
        toast.info('Nothing to save')
        return
      }
      await updateTowerSettings(patch)
      await refresh()
      toast.success('Master settings updated')
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Failed to update master settings')
    } finally {
      setSaving(false)
    }
  }

  const handleMaintenance = async () => {
    setRunningMaint(true)
    try {
      await runTowerMaintenance()
      await refresh()
      toast.success('Maintenance & backup completed')
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Maintenance failed')
    } finally {
      setRunningMaint(false)
    }
  }

  return {
    mode,
    info,
    connected,
    refresh,
    pinned,
    logLevel,
    setLogLevel,
    observability,
    setObservability,
    deviceTimeout,
    setDeviceTimeout,
    deployTimeout,
    setDeployTimeout,
    agentGrpcURL,
    setAgentGrpcURL,
    agentGrace,
    setAgentGrace,
    heartbeat,
    setHeartbeat,
    sshKeyFile,
    setSSHKeyFile,
    origins,
    setOrigins,
    probes,
    setProbes,
    directTransfers,
    setDirectTransfers,
    saving,
    runningMaint,
    handleSaveMaster,
    handleMaintenance,
  }
}
