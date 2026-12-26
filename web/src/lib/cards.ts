import type { Message } from '../api/types'

/** View author type used by `MessageBubble` / leader lists. */
export function messageFromOf(message: Pick<Message, 'author' | 'authorKind' | 'authorName'>): 'boss' | 'cos' | 'leader' | 'system' {
  const kind = (message.authorKind ?? '').toLowerCase()
  const author = (message.author ?? '').toLowerCase()
  if (kind === 'boss' || author === 'boss' || message.authorName === '你') return 'boss'
  if (kind === 'cos' || author === 'cos') return 'cos'
  if (kind === 'system' || author === 'system') return 'system'
  return 'leader'
}
