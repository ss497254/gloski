import { CodeEditor } from '@/shared/components/code-editor'
import { useIsDesktop } from '@/shared/hooks/use-is-desktop'
import { lazy, Suspense } from 'react'
import { Loader2 } from 'lucide-react'

const MonacoTextEditor = lazy(() =>
  import('@/shared/components/monaco-text-editor').then((module) => ({ default: module.MonacoTextEditor }))
)

interface TextPreviewProps {
  content: string
  onChange?: (content: string) => void
  onSave?: () => void
  readOnly?: boolean
  filename?: string
}

export function TextPreview({ content, onChange, onSave, readOnly = true, filename }: TextPreviewProps) {
  const isDesktop = useIsDesktop()

  if (!isDesktop) {
    return (
      <CodeEditor
        value={content}
        onChange={onChange}
        readOnly={readOnly}
        filename={filename}
        className="h-full border-0 rounded-none"
      />
    )
  }

  return (
    <Suspense
      fallback={
        <div className="flex h-full items-center justify-center">
          <Loader2 className="h-8 w-8 animate-spin text-muted-foreground" />
        </div>
      }
    >
      <MonacoTextEditor
        value={content}
        onChange={onChange}
        onSave={onSave}
        readOnly={readOnly}
        filename={filename}
        className="border-0 rounded-none"
      />
    </Suspense>
  )
}
