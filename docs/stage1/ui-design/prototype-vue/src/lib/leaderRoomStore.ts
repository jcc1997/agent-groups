import { reactive } from 'vue'
import type { Message, ThreadReply } from '../types'

/**
 * Session-scoped leader-room state. Kept outside page components so messages,
 * replies and thread replies survive section switches and viewport changes.
 */
export const leaderRoomStore = reactive({
  extraMessages: {} as Record<string, Message[]>,
  extraAcceptanceMessages: {} as Record<string, Message[]>,
  extraThreadReplies: {} as Record<string, ThreadReply[]>,
})
