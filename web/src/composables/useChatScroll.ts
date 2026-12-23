import { computed, nextTick, onMounted, ref, watch, type Ref } from 'vue'

/**
 * Scroll behaviour shared by the chat timelines (req_20261217T140447_1219716b):
 *
 * - opening a room lands on the newest message immediately (no animation);
 * - appending a message follows to the bottom only when the reader is already
 *   there, otherwise it is counted behind a "new messages" hint so reading
 *   older history is never interrupted;
 * - prepending an earlier page keeps the reading position (anchored by the
 *   distance to the bottom, which the page above does not change);
 * - scrolling near the top asks for one earlier page (the caller guards
 *   against concurrent loads and exhausted history).
 */
export interface ChatScrollOptions {
  /** Scrolling element to bind in the template; a fresh ref is made when omitted. */
  el?: Ref<HTMLElement | null>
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
  /** Distance from the top (px) that asks for an earlier page. */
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
  /** Room switch: forget the old position and land on the bottom again. */
  resetToBottom: () => void
}

export function useChatScroll(options: ChatScrollOptions): ChatScroll {
  const bottomThreshold = options.bottomThreshold ?? 80
  const topThreshold = options.topThreshold ?? 80
  const el = options.el ?? ref<HTMLElement | null>(null)
  const atBottom = ref(true)
  const pendingNew = ref(0)
  const hasNewMessages = computed(() => pendingNew.value > 0)
  let lastCount = 0
  let lastId: string | undefined
  let requestingEarlier = false
  // Distance from the top of the viewport to the bottom of the content at the
  // last known position. A prepended page keeps this anchor stable.
  let anchorFromBottom = 0

  function notePosition(node: HTMLElement): void {
    anchorFromBottom = node.scrollHeight - node.scrollTop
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
      notePosition(node)
    }
    atBottom.value = true
    pendingNew.value = 0
  }

  function onScroll(): void {
    const node = el.value
    if (!node) return
    notePosition(node)
    atBottom.value = distanceFromBottom() <= bottomThreshold
    if (atBottom.value) pendingNew.value = 0
    if (node.scrollTop <= topThreshold) void requestEarlier()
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

  async function onCountChanged(): Promise<void> {
    const count = options.count()
    const id = options.lastId()
    const added = count - lastCount
    const appended = id !== lastId
    lastCount = count
    lastId = id
    if (added <= 0) return
    if (!autoScrollEnabled()) return
    const node = el.value
    if (!appended) {
      // An earlier page was prepended: restore the anchor so the message the
      // reader was looking at does not move.
      if (!node) return
      const anchor = anchorFromBottom
      await nextTick()
      node.scrollTop = Math.max(0, node.scrollHeight - anchor)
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
    if (!autoScrollEnabled()) return
    void nextTick(() => scrollToBottom())
  }

  watch(() => options.count(), () => void onCountChanged())
  onMounted(resetToBottom)

  return { el, atBottom, pendingNew, hasNewMessages, scrollToBottom, onScroll, resetToBottom }
}
