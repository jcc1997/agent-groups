import { onBeforeUnmount, onMounted, ref, type Ref } from 'vue'

export type ViewportSize = 'small' | 'medium' | 'large'

/** Media-query driven layout mode (single viewport source, no resize polling). */
export function useViewport(): { size: Ref<ViewportSize>; isMobile: Ref<boolean> } {
  const isMobile = ref(false)
  const size = ref<ViewportSize>('large')
  let small: MediaQueryList | null = null
  let medium: MediaQueryList | null = null

  function sync() {
    const smallMatch = small?.matches ?? false
    const mediumMatch = medium?.matches ?? false
    isMobile.value = smallMatch
    size.value = smallMatch ? 'small' : mediumMatch ? 'medium' : 'large'
  }

  onMounted(() => {
    small = window.matchMedia('(max-width: 720px)')
    medium = window.matchMedia('(min-width: 721px) and (max-width: 1199px)')
    small.addEventListener('change', sync)
    medium.addEventListener('change', sync)
    sync()
  })

  onBeforeUnmount(() => {
    small?.removeEventListener('change', sync)
    medium?.removeEventListener('change', sync)
  })

  return { size, isMobile }
}
