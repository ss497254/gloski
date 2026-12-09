import { Server } from 'lucide-react'
import { Badge } from '@/ui/badge'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/ui/card'
import type { SettingsForm } from '../../hooks/useSettingsForm'
import { InfoRow } from './InfoRow'

/** Values loaded at startup; they need a restart to change. */
export function StartupCard({ form }: { form: SettingsForm }) {
  const { info } = form
  if (!info) return null

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <Server className="h-4 w-4 text-muted-foreground" />
          Startup & Network
        </CardTitle>
        <CardDescription>Read-only values loaded when the master started</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3 text-sm">
        <InfoRow label="Dashboard address">
          <span className="font-mono text-xs">{info.listen_addr ?? `:${info.port}`}</span>
        </InfoRow>
        <InfoRow label="Data directory">
          <span className="font-mono text-xs">{info.data_dir ?? 'Unknown'}</span>
        </InfoRow>
        <InfoRow label="Config file">
          <span className="font-mono text-xs">{info.config_file || '(built-in defaults)'}</span>
        </InfoRow>
        <InfoRow label="Remote agent port">
          <span className="font-mono text-xs">{info.agent_grpc_port ?? 9090}</span>
        </InfoRow>
        <InfoRow label="Local agent">
          <Badge variant={info.local_agent ? 'success' : 'secondary'}>
            {info.local_agent ? 'Enabled' : 'Disabled'}
          </Badge>
        </InfoRow>
        <InfoRow label="Dashboard source" last>
          <Badge variant={info.web_source === 'embedded' ? 'success' : 'secondary'}>
            {info.web_source === 'embedded' ? 'Embedded in binary' : info.web_source || 'Not found'}
          </Badge>
        </InfoRow>
      </CardContent>
    </Card>
  )
}
