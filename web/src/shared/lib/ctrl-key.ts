/**
 * The byte a terminal sends for Ctrl plus one typed character, or null when
 * that character has no Ctrl form (digits, most punctuation).
 */
export function ctrlByte(char: string): string | null {
  if (char.length !== 1) return null
  if (char === ' ') return '\x00' // Ctrl+Space: set mark in emacs, NUL elsewhere
  if (char === '/' || char === '-') return '\x1f' // Ctrl+/ and Ctrl+-: undo in nano and emacs
  if (char === '?') return '\x7f'
  const code = char.toUpperCase().charCodeAt(0)
  // @ A-Z [ \ ] ^ _ map to 0x00-0x1f.
  return code >= 64 && code <= 95 ? String.fromCharCode(code - 64) : null
}
