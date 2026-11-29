/** Map a device filename to a Monaco built-in language id. */
export function monacoLanguage(filename?: string): string {
  if (!filename) return 'plaintext'
  const base = filename.split(/[\\/]/).pop()?.toLowerCase() ?? ''
  if (base === 'dockerfile' || base === 'containerfile' || base.startsWith('dockerfile.')) return 'dockerfile'
  if (base === 'nginx.conf') return 'ini'

  const dot = base.lastIndexOf('.')
  const ext = dot > 0 ? base.slice(dot + 1) : base.startsWith('.') ? base.slice(1) : ''
  switch (ext) {
    case 'sh':
    case 'bash':
    case 'bashrc':
    case 'zsh':
    case 'zshrc':
    case 'profile':
    case 'fish':
      return 'shell'
    case 'toml':
    case 'ini':
    case 'cfg':
    case 'conf':
    case 'env':
    case 'properties':
      return 'ini'
    case 'json':
      return 'json'
    case 'yaml':
    case 'yml':
      return 'yaml'
    case 'md':
    case 'mdx':
      return 'markdown'
    case 'js':
    case 'jsx':
    case 'mjs':
    case 'cjs':
      return 'javascript'
    case 'ts':
    case 'tsx':
      return 'typescript'
    case 'html':
    case 'htm':
      return 'html'
    case 'css':
    case 'scss':
    case 'less':
      return 'css'
    case 'go':
      return 'go'
    case 'py':
    case 'pyw':
    case 'pyi':
      return 'python'
    case 'rs':
      return 'rust'
    case 'java':
    case 'kt':
    case 'kts':
      return 'java'
    case 'c':
    case 'h':
    case 'cpp':
    case 'hpp':
    case 'cc':
    case 'cxx':
      return 'cpp'
    case 'sql':
      return 'sql'
    case 'xml':
    case 'svg':
      return 'xml'
    default:
      return 'plaintext'
  }
}
