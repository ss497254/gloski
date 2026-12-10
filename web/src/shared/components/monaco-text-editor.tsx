import Editor, { loader, type OnMount } from '@monaco-editor/react'
import * as monaco from 'monaco-editor'
import EditorWorker from 'monaco-editor/editor/editor.worker?worker'
import { useEffect, useRef } from 'react'
import { cn } from '@/shared/lib/utils'
import { monacoLanguage } from '@/shared/lib/monaco-language'

// Use the bundled editor instead of the CDN loader so the dashboard works
// behind the reverse proxy with no outbound network access.
type MonacoHost = typeof globalThis & { MonacoEnvironment?: { getWorker: () => Worker } }
;(globalThis as MonacoHost).MonacoEnvironment = { getWorker: () => new EditorWorker() }
loader.config({ monaco })

export interface MonacoTextEditorProps {
  value: string
  onChange?: (value: string) => void
  onSave?: () => void
  filename?: string
  readOnly?: boolean
  className?: string
  ariaLabel?: string
}

/** The real VS Code editor, loaded only on desktop via React.lazy. */
export function MonacoTextEditor({
  value,
  onChange,
  onSave,
  filename,
  readOnly = false,
  className,
  ariaLabel,
}: MonacoTextEditorProps) {
  const saveRef = useRef(onSave)
  useEffect(() => {
    saveRef.current = onSave
  }, [onSave])

  const handleMount: OnMount = (editor) => {
    editor.addCommand(monaco.KeyMod.CtrlCmd | monaco.KeyCode.KeyS, () => saveRef.current?.())
  }

  return (
    <div className={cn('h-full overflow-hidden', className)}>
      <Editor
        height="100%"
        path={filename ?? 'untitled.txt'}
        language={monacoLanguage(filename)}
        value={value}
        theme="vs-dark"
        onChange={(next) => onChange?.(next ?? '')}
        onMount={handleMount}
        loading={
          <div className="flex h-full items-center justify-center text-sm text-muted-foreground">Loading editor…</div>
        }
        options={{
          automaticLayout: true,
          minimap: { enabled: true },
          fontSize: 13,
          lineHeight: 20,
          wordWrap: 'on',
          scrollBeyondLastLine: false,
          renderLineHighlight: 'all',
          smoothScrolling: true,
          readOnly,
          tabSize: 2,
          padding: { top: 12 },
          ariaLabel,
        }}
      />
    </div>
  )
}
