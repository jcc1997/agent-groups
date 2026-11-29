import { computed, onMounted, onUnmounted, ref } from 'vue'

export type ViewportSize = 'small' | 'medium' | 'large'

export function useViewport() {
  const width = ref(typeof window !== 'undefined' ? window.innerWidth : 1440)
  function update() {
    width.value = window.innerWidth
  }
  onMounted(() => window.addEventListener('resize', update))
  onUnmounted(() => window.removeEventListener('resize', update))
  const size = computed<ViewportSize>(() => (width.value <= 720 ? 'small' : width.value < 1200 ? 'medium' : 'large'))
  return { width, size }
}
