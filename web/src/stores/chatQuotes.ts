import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import {
  boardNodeQuoteText,
  encodeBoardNodeUrl,
  type ChatQuote,
  type QueueBoardQuoteInput,
  type QueueChatQuoteInput,
} from '../lib/chatQuotes'

/**
 * Shared inbox for "引用到聊天" quotes from the project document page.
 *
 * Issue 7 (CoS Chat window) should consume this store: subscribe to `pending`
 * (FIFO list) and call `consumeQuote()` once the quote has been inserted into
 * the shared chat draft. The store is intentionally UI-independent so the
 * quote still succeeds when no CoS Chat window is mounted.
 */
export const useChatQuoteStore = defineStore('chatQuotes', () => {
  const pending = ref<ChatQuote[]>([])
  let nextQuoteId = 1

  const pendingCount = computed(() => pending.value.length)
  const hasPending = computed(() => pending.value.length > 0)
  const latestQuote = computed<ChatQuote | null>(
    () => pending.value[pending.value.length - 1] ?? null,
  )

  function queueQuote(input: QueueChatQuoteInput): ChatQuote {
    const quote: ChatQuote = {
      id: `quote-${nextQuoteId++}`,
      source: input.source ?? 'board',
      projectId: input.projectId,
      path: input.path,
      nodeId: input.nodeId,
      nodeType: input.nodeType ?? 'markdown',
      text: input.text,
      url: input.url,
      selected: Boolean(input.selected),
      createdAt: Date.now(),
    }
    // Repeated quotes are preserved in FIFO order; consumers decide how many
    // to drain. This never throws when CoS Chat is closed/not mounted yet.
    pending.value = [...pending.value, quote]
    return quote
  }

  /** Build and enqueue a whiteboard node quote (whole node or selected text). */
  function queueBoardQuote(input: QueueBoardQuoteInput): ChatQuote {
    const selectedText = (input.selectedText ?? '').trim()
    return queueQuote({
      projectId: input.projectId,
      path: input.path,
      nodeId: input.node.id,
      nodeType: input.node.type,
      text: boardNodeQuoteText(input.node, selectedText),
      url: encodeBoardNodeUrl(input.projectId, input.path, input.node.id),
      selected: Boolean(selectedText),
    })
  }

  /** Take the oldest pending quote, or undefined when there is none. */
  function consumeQuote(): ChatQuote | undefined {
    if (!pending.value.length) return undefined
    const [first, ...rest] = pending.value
    pending.value = rest
    return first
  }

  function clearQuotes(): void {
    pending.value = []
  }

  return {
    pending,
    pendingCount,
    hasPending,
    latestQuote,
    queueQuote,
    queueBoardQuote,
    consumeQuote,
    clearQuotes,
  }
})
