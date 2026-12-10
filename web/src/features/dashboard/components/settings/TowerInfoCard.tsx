import { ExternalLink, Github, Server } from 'lucide-react'
import { Badge } from '@/ui/badge'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/ui/card'
import type { SettingsForm } from '../../hooks/useSettingsForm'
import { InfoRow } from './InfoRow'

declare const __APP_VERSION__: string

export function TowerInfoCard({ form }: { form: SettingsForm }) {
  const { info, connected } = form

  return (
    <Card id="tower-info">
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <Server className="h-4 w-4 text-muted-foreground" />
          Control Tower Info
        </CardTitle>
        <CardDescription>Startup flags and embedded agent builds</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3 text-sm">
        <InfoRow gap={false} label="Web UI version">
          <Badge variant="outline">{__APP_VERSION__}</Badge>
        </InfoRow>
        {info && (
          <>
            <InfoRow gap={false} label="Tower name">
              <span className="font-medium">{info.name || 'gloski'}</span>
            </InfoRow>
            <InfoRow gap={false} label="Master version">
              <span className="font-mono text-xs">{info.version || __APP_VERSION__}</span>
            </InfoRow>
            <InfoRow gap={false} label="Event stream">
              <Badge variant={connected ? 'success' : 'secondary'}>{connected ? 'Connected' : 'Reconnecting'}</Badge>
            </InfoRow>
            <InfoRow gap={false} label="Tailscale discovery">
              <Badge variant={info.tailscale_available ? 'success' : 'secondary'}>
                {info.tailscale_available ? 'Active' : 'Unavailable'}
              </Badge>
            </InfoRow>
            <InfoRow gap={false} label="Embedded agent builds">
              <div className="flex flex-wrap justify-end gap-1">
                {info.agent_builds.length > 0 ? (
                  info.agent_builds.map((arch) => (
                    <Badge key={arch} variant="secondary" className="font-mono text-[11px]">
                      {arch}
                    </Badge>
                  ))
                ) : (
                  <span className="text-xs text-warning">None (run make build)</span>
                )}
              </div>
            </InfoRow>
          </>
        )}
        <div className="pt-1">
          <a
            href="https://github.com/ss497254/gloski"
            target="_blank"
            rel="noopener noreferrer"
            className="inline-flex items-center gap-2 text-xs text-muted-foreground hover:text-foreground transition-colors"
          >
            <Github className="h-4 w-4" />
            <span>ss497254/gloski</span>
            <ExternalLink className="h-3.5 w-3.5" />
          </a>
        </div>
      </CardContent>
    </Card>
  )
}
