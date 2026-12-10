import { CodeEditor } from '@/shared/components/code-editor'
import { useIsDesktop } from '@/shared/hooks/use-is-desktop'
import { Loader2 } from 'lucide-react'
import { lazy, Suspense } from 'react'

const MonacoTextEditor = lazy(() =>
  import('@/shared/components/monaco-text-editor').then((module) => ({ default: module.MonacoTextEditor }))
)

interface ScriptCodeEditorProps {
  value: string
  onChange: (value: string) => void
  filename?: string
  className?: string
  id?: string
  ariaLabel?: string
}

/**
 * The file editor's two engines for script text: Monaco on desktop,
 * CodeMirror on mobile, following TextPreview. The parent gives it height.
 */
export function ScriptCodeEditor({
  value,
  onChange,
  filename = 'script.sh',
  className,
  id,
  ariaLabel = 'Shell script editor',
}: ScriptCodeEditorProps) {
  const isDesktop = useIsDesktop()

  if (!isDesktop) {
    return (
      <div className={className} id={id}>
        <CodeEditor
          value={value}
          onChange={onChange}
          filename={filename}
          ariaLabel={ariaLabel}
          className="h-full border-0 rounded-none"
        />
      </div>
    )
  }

  return (
    <div className={className} id={id}>
      <Suspense
        fallback={
          <div className="flex h-full items-center justify-center">
            <Loader2 className="h-8 w-8 animate-spin text-muted-foreground" />
          </div>
        }
      >
        <MonacoTextEditor
          value={value}
          onChange={onChange}
          filename={filename}
          ariaLabel={ariaLabel}
          className="border-0 rounded-none"
        />
      </Suspense>
    </div>
  )
}
