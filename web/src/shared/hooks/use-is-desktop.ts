import { useMediaQuery } from './use-media-query'

// Monaco is a desktop-only editor; touch and narrow viewports use CodeMirror.
const DESKTOP_QUERY = '(min-width: 768px) and (pointer: fine)'

export function useIsDesktop(): boolean {
  return useMediaQuery(DESKTOP_QUERY)
}
