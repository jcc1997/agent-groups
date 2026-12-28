import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch, type Ref } from 'vue'

/**
 * Scroll behaviour shared by the chat timelines:
 *
 * - opening a room lands on the newest message immediately (no animation);
 * - appending a message follows to the bottom only when the reader is already
 *   there, otherwise it is counted behind a "N new messages" hint so reading
 *   older history is never interrupted;
 * - prepending an earlier page keeps the reading position (anchored by the
 *   distance from the bottom, which the page above does not change);
 * - content-height changes (images loading, cards expanding, the working row
 *   appearing) keep the reader at the bottom if they were there, otherwise
 *   leave their scroll position untouched;
 * - scrolling within one screen of the top asks for one earlier page (the
 *   caller guards against concurrent loads and exhausted history).
 */
export interface ChatScrollOptions {
  /** Scrolling element to bind in the template; a fresh ref is made when omitted. */
  el?: Ref<HTMLElement | null>
  /** Optional content wrapper to observe for height changes (defaults to el's first child). */
  content?: Ref<HTMLElement | null>
  /** Number of rendered messages; drives follow-to-bottom and the hint. */
  count: () => number
  /**
   * Identity of the newest message. A changed value means messages were
   * appended at the bottom; an unchanged one means a page was prepended.
   */
  lastId: () => string | undefined
  /** Older history may still exist. */
  hasEarlier: () => boolean
  /** An earlier page is already in flight. */
  loadingEarlier: () => boolean
  /** Load one earlier page. */
  loadEarlier: () => unknown
  /** Distance from the bottom (px) still treated as "at the bottom". */
  bottomThreshold?: number
  /**
   * Distance from the top (px) that asks for an earlier page. Defaults to one
   * viewport height (`clientHeight`), so the page loads before hitting the top.
   */
  topThreshold?: number
  /**
   * Automatic scroll-to-bottom is paused while this returns false, e.g. when
   * the Leader config form renders in the same scroller as the chat timeline.
   * Bookkeeping (counts, ids) keeps updating so returning to the chat resumes
   * cleanly.
   */
  autoScroll?: () => boolean
}

export interface ChatScroll {
  /** Bind to the scrolling element: `<div ref="el" @scroll.passive="onScroll">`. */
  el: Ref<HTMLElement | null>
  atBottom: Ref<boolean>
  pendingNew: Ref<number>
  hasNewMessages: Ref<boolean>
  scrollToBottom: () => void
  onScroll: () => void
  /** Refresh atBottom/pending after a programmatic jump without asking for earlier pages. */
  syncScrollPosition: () => void
  /**
   * Stop following the bottom before a deliberate jump to a deep-linked
   * message, so content resize callbacks during the smooth scroll do not snap
   * the viewport back to the end. Scroll events refresh atBottom afterwards.
   */
  leaveBottom: () => void
  /** Room switch: forget the old position and land on the bottom again. */
  resetToBottom: () => void
  /**
   * Skip the next appended-message follow/hint bookkeeping. Used when the page
   * deliberately jumps to a deep-linked message (loadAround) instead of
   * treating the window replacement as newly arrived messages.
   */
  holdNextAppend: () => void
  /** Sync count/id bookkeeping after a deliberate window replacement. */
  resetWindowState: () => void
}

export function useChatScroll(options: ChatScrollOptions): ChatScroll {
  const bottomThreshold = options.bottomThreshold ?? 80
  const el = options.el ?? ref<HTMLElement | null>(null)
  const atBottom = ref(true)
  const pendingNew = ref(0)
  const hasNewMessages = computed(() => pendingNew.value > 0)
  let lastCount = 0
  let lastId: string | undefined
  let requestingEarlier = false
  let suppressNextAppend = false
  let resizeObserver: ResizeObserver | null = null
  // Distance from the top of the viewport to the bottom of the content at the
  // last known position. A prepended page keeps this anchor stable.
  let anchorFromBottom = 0
  // Topmost visible message and its viewport position captured before a
  // prepend. Restoring that exact element handles grouping/header height
  // changes of existing messages as well as newly inserted content.
  let pendingAnchor: { id: string; top: number } | null = null
  // Last scrollTop we know about, used to tell user scroll-up from content
  // growth at the bottom (an image loading raises the bottom edge).
  let lastScrollTop = 0
  let lastScrollHeight = 0

  function notePosition(node: HTMLElement): void {
    anchorFromBottom = node.scrollHeight - node.scrollTop
  }

  function captureAnchor(node: HTMLElement): void {
    pendingAnchor = null
    const containerTop = node.getBoundingClientRect().top
    for (const el of node.querySelectorAll<HTMLElement>('[data-message-id]')) {
      const rect = el.getBoundingClientRect()
      if (rect.bottom <= containerTop + 1) continue
      const id = el.getAttribute('data-message-id') || ''
      if (id) pendingAnchor = { id, top: rect.top }
      return
    }
  }

  function findAnchor(node: HTMLElement, id: string): HTMLElement | null {
    for (const el of node.querySelectorAll<HTMLElement>('[data-message-id]')) {
      if (el.getAttribute('data-message-id') === id) return el
    }
    return null
  }

  function autoScrollEnabled(): boolean {
    return options.autoScroll ? options.autoScroll() : true
  }

  function distanceFromBottom(): number {
    const node = el.value
    if (!node) return 0
    return node.scrollHeight - node.scrollTop - node.clientHeight
  }

  function scrollToBottom(): void {
    const node = el.value
    if (node) {
      node.scrollTop = node.scrollHeight
      lastScrollTop = node.scrollTop
      lastScrollHeight = node.scrollHeight
      notePosition(node)
    }
    atBottom.value = true
    pendingNew.value = 0
  }

  function topTriggerPx(node: HTMLElement): number {
    if (options.topThreshold !== undefined) return options.topThreshold
    return Math.max(0, node.clientHeight || 0)
  }

  function updateScrollPosition(node: HTMLElement): void {
    lastScrollTop = node.scrollTop
    lastScrollHeight = node.scrollHeight
    notePosition(node)
    atBottom.value = distanceFromBottom() <= bottomThreshold
    if (atBottom.value) pendingNew.value = 0
  }

  function onScroll(): void {
    const node = el.value
    if (!node) return
    // Auto-scroll is off when a non-chat form renders in this scroller (Leader
    // config): its hash anchor scroll must not trip the pinned-at-bottom check
    // and yank the page to the bottom, and scrolling near the top must not
    // request earlier chat pages. Returning to chat resets to the bottom.
    if (!autoScrollEnabled()) return
    // Content growing at the bottom (e.g. an image finishing load) can deliver
    // a scroll event whose distance from the bottom now exceeds the threshold
    // even though the reader never scrolled away. Only a smaller scrollTop
    // means they left; stay pinned instead of showing a hint on our own growth.
    if (
      atBottom.value &&
      node.scrollTop >= lastScrollTop &&
      node.scrollHeight > lastScrollHeight &&
      distanceFromBottom() > bottomThreshold
    ) {
      scrollToBottom()
      return
    }
    updateScrollPosition(node)
    const trigger = topTriggerPx(node)
    const thresholdKnown = options.topThreshold !== undefined || (node.clientHeight || 0) > 0
    if (thresholdKnown && node.scrollTop <= trigger) void requestEarlier()
  }

  function syncScrollPosition(): void {
    const node = el.value
    if (node) updateScrollPosition(node)
  }

  function leaveBottom(): void {
    // Keep pendingNew: focusing a message while reading older history must not
    // drop the "N new messages" hint for arrivals at the bottom.
    atBottom.value = false
  }

  async function requestEarlier(): Promise<void> {
    if (requestingEarlier || options.loadingEarlier() || !options.hasEarlier()) return
    requestingEarlier = true
    try {
      await options.loadEarlier()
    } finally {
      requestingEarlier = false
    }
  }

  function onResize(): void {
    const node = el.value
    if (!node || !autoScrollEnabled()) return
    if (atBottom.value) {
      scrollToBottom()
      return
    }
    // Reading older messages: a height change (image/card/working row) must
    // not move the viewport; refresh the anchor for a later prepend.
    notePosition(node)
  }

  function observeContent(): void {
    if (typeof ResizeObserver === 'undefined') return
    const node = el.value
    if (!node) return
    resizeObserver?.disconnect()
    resizeObserver = new ResizeObserver(() => onResize())
    resizeObserver.observe(node)
    const content = options.content?.value ?? node.firstElementChild
    if (content && content !== node) resizeObserver.observe(content)
  }

  async function onCountChanged(): Promise<void> {
    const count = options.count()
    const id = options.lastId()
    const added = count - lastCount
    const appended = id !== lastId
    const node = el.value
    if (added > 0 && !appended && node) captureAnchor(node)
    lastCount = count
    lastId = id
    if (suppressNextAppend) {
      suppressNextAppend = false
      pendingAnchor = null
      return
    }
    if (added <= 0) return
    if (!autoScrollEnabled()) return
    if (!appended) {
      // An earlier page was prepended: restore the reading position. Prefer
      // the exact message that was at the top of the viewport before the
      // update (covers grouping/header height changes); fall back to the
      // distance-from-bottom anchor when no message anchor was available.
      if (!node) return
      const anchor = pendingAnchor
      pendingAnchor = null
      await nextTick()
      if (anchor) {
        const target = findAnchor(node, anchor.id)
        if (target) {
          const delta = target.getBoundingClientRect().top - anchor.top
          if (delta) node.scrollTop += delta
          lastScrollTop = node.scrollTop
          lastScrollHeight = node.scrollHeight
          notePosition(node)
          return
        }
      }
      const fromBottom = anchorFromBottom
      node.scrollTop = Math.max(0, node.scrollHeight - fromBottom)
      lastScrollTop = node.scrollTop
      lastScrollHeight = node.scrollHeight
      notePosition(node)
      return
    }
    if (atBottom.value) {
      await nextTick()
      scrollToBottom()
    } else {
      pendingNew.value += added
    }
  }

  function resetToBottom(): void {
    atBottom.value = true
    pendingNew.value = 0
    lastCount = options.count()
    lastId = options.lastId()
    const node = el.value
    if (node) {
      lastScrollTop = node.scrollTop
      lastScrollHeight = node.scrollHeight
    }
    if (!autoScrollEnabled()) return
    void nextTick(() => scrollToBottom())
  }

  function holdNextAppend(): void {
    suppressNextAppend = true
    lastCount = options.count()
    lastId = options.lastId()
  }

  function resetWindowState(): void {
    suppressNextAppend = false
    lastCount = options.count()
    lastId = options.lastId()
  }

  watch(() => options.count(), () => void onCountChanged())
  // The scroller can appear after mount (room data loading, v-if layouts), so
  // observe it as soon as the template ref binds as well.
  watch(el, (node) => {
    if (node) observeContent()
  }, { flush: 'post' })
  onMounted(() => {
    resetToBottom()
    // Wait for the template refs to exist before observing the content box.
    void nextTick(() => {
      if (!resizeObserver) observeContent()
    })
  })
  onBeforeUnmount(() => {
    resizeObserver?.disconnect()
    resizeObserver = null
  })

  return {
    el,
    atBottom,
    pendingNew,
    hasNewMessages,
    scrollToBottom,
    onScroll,
    syncScrollPosition,
    leaveBottom,
    resetToBottom,
    holdNextAppend,
    resetWindowState,
  }
}
