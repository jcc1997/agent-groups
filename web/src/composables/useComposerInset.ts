import { computed, onBeforeUnmount, ref, watch, type Ref } from 'vue'

/**
 * Reserve the real height of a fixed bottom composer.
 *
 * On mobile the composer is `position: fixed`, so it no longer takes part in
 * the room's flex layout and the scrollable message list must pad itself by
 * exactly the composer height (multi-line drafts, attachments and the
 * safe-area inset all change it). The returned `insetStyle` sets the
 * `--mobile-composer-h` custom property on the room element; mobile CSS uses it
 * for the list's bottom padding with a static fallback.
 */
export function useComposerInset(target: Ref<HTMLElement | null | undefined>) {
  const composerHeight = ref(0)
  let observer: ResizeObserver | null = null
  let observed: HTMLElement | null = null

  function measure(): void {
    if (!observed) return
    const height = Math.ceil(observed.getBoundingClientRect().height)
    if (height > 0) composerHeight.value = height
  }

  function detach(): void {
    observer?.disconnect()
    observer = null
    if (observed && typeof window !== 'undefined') window.removeEventListener('resize', measure)
    observed = null
  }

  function attach(element: HTMLElement): void {
    if (element === observed) return
    detach()
    observed = element
    if (typeof ResizeObserver !== 'undefined') {
      observer = new ResizeObserver(measure)
      observer.observe(element)
    }
    // Fallback for environments without ResizeObserver (and window resizes
    // that change the editor width/wrapping).
    if (typeof window !== 'undefined') window.addEventListener('resize', measure)
    measure()
  }

  watch(
    target,
    (element) => {
      if (element) attach(element)
      else {
        detach()
        composerHeight.value = 0
      }
    },
    { immediate: true, flush: 'post' },
  )

  onBeforeUnmount(detach)

  const insetStyle = computed<Record<string, string> | undefined>(() =>
    composerHeight.value > 0 ? { '--mobile-composer-h': `${composerHeight.value}px` } : undefined,
  )

  return { composerHeight, insetStyle }
}
