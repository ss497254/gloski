import { Monitor, Moon, Sun } from 'lucide-react'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/ui/card'
import { ToggleGroup, ToggleGroupItem } from '@/ui/toggle-group'

type Theme = 'light' | 'dark' | 'system'

const themes = [
  { id: 'light', label: 'Light', icon: Sun },
  { id: 'dark', label: 'Dark', icon: Moon },
  { id: 'system', label: 'System', icon: Monitor },
] as const

export function AppearanceCard({ theme, setTheme }: { theme: Theme; setTheme: (theme: Theme) => void }) {
  return (
    <Card>
      <CardHeader>
        <CardTitle>Appearance</CardTitle>
        <CardDescription>Choose how Gloski looks on this browser</CardDescription>
      </CardHeader>
      <CardContent>
        <ToggleGroup
          type="single"
          variant="outline"
          spacing={3}
          value={theme}
          onValueChange={(value) => {
            if (value) setTheme(value as Theme)
          }}
          className="w-full"
        >
          {themes.map((t) => (
            <ToggleGroupItem
              key={t.id}
              value={t.id}
              aria-label={`${t.label} theme`}
              className="flex h-auto flex-1 flex-col gap-2 rounded-lg px-4 py-4 data-[state=on]:border-primary data-[state=on]:bg-accent data-[state=on]:text-accent-foreground"
            >
              <t.icon className="h-5 w-5" />
              <span className="text-sm font-medium">{t.label}</span>
            </ToggleGroupItem>
          ))}
        </ToggleGroup>
      </CardContent>
    </Card>
  )
}
