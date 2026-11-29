import { expect, test } from 'bun:test'
import { monacoLanguage } from '@/shared/lib/monaco-language'

test('maps homelab config files to Monaco languages', () => {
  expect(monacoLanguage('/etc/nginx/nginx.conf')).toBe('ini')
  expect(monacoLanguage('/srv/app/docker-compose.yaml')).toBe('yaml')
  expect(monacoLanguage('/home/me/.env')).toBe('ini')
  expect(monacoLanguage('/home/me/.bashrc')).toBe('shell')
  expect(monacoLanguage('/home/me/.zshrc')).toBe('shell')
  expect(monacoLanguage('/home/me/settings.toml')).toBe('ini')
  expect(monacoLanguage('/home/me/Dockerfile')).toBe('dockerfile')
  expect(monacoLanguage('start.sh')).toBe('shell')
  expect(monacoLanguage('main.go')).toBe('go')
  expect(monacoLanguage('Caddyfile')).toBe('plaintext')
})
