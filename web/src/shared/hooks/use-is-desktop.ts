import { useEffect, useState } from 'react'

const DESKTOP_QUERY = '(min-width: 768px) and (pointer: fine)'

/** Monaco is a desktop-only editor; touch and narrow viewports use CodeMirror. */
export function useIsDesktop(): boolean {
  const [isDesktop, setIsDesktop] = useState(() => window.matchMedia(DESKTOP_QUERY).matches)

  useEffect(() => {
    const media = window.matchMedia(DESKTOP_QUERY)
    const update = () => setIsDesktop(media.matches)
    media.addEventListener('change', update)
    return () => media.removeEventListener('change', update)
  }, [])

  return isDesktop
}
