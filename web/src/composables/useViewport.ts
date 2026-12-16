import { computed } from 'vue'
import { useMediaQuery, useWindowSize } from '@vueuse/core'

export type ViewportSize = 'small' | 'medium' | 'large'

/**
 * Single viewport source. Media queries are the truth for layout mode;
 * useWindowSize is kept only for callers that need the raw width
 * (e.g. the 721–900 page-stack breakpoint in DesktopLeaderPage).
 */
export function useViewport() {
  const isSmall = useMediaQuery('(max-width: 720px)')
  const isMedium = useMediaQuery('(min-width: 721px) and (max-width: 1199px)')
  const { width } = useWindowSize({
    initialWidth: typeof window === 'undefined' ? 1440 : window.innerWidth,
    initialHeight: typeof window === 'undefined' ? 900 : window.innerHeight,
  })
  const size = computed<ViewportSize>(() => {
    // Media queries are authoritative; width is the pre-mount/first-paint fallback.
    if (isSmall.value || width.value <= 720) return 'small'
    if (isMedium.value || width.value < 1200) return 'medium'
    return 'large'
  })
  return { width, size }
}
