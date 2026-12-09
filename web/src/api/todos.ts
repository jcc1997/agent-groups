import { api } from './client'
import { asRecord, listOf, pick, pickString } from './normalize'
import type { Todo, TodoKind } from './types'

function normalizeKind(raw: string): TodoKind {
  const kind = raw.toLowerCase()
  if (kind.includes('meeting')) return 'meeting'
  if (kind.includes('accept')) return 'acceptance'
  if (kind.includes('approv')) return 'approval'
  return 'other'
}

function normalizeStatus(raw: string): Todo['status'] {
  const status = raw.toLowerCase()
  if (['done', 'decided', 'closed', 'completed', 'resolved', 'cancelled', 'canceled'].includes(status)) return 'done'
  if (['pending', 'open', 'active', 'awaiting', 'waiting', 'todo'].includes(status)) return 'pending'
  return 'other'
}

function contextRoomId(record: Record<string, unknown>): string | undefined {
  const context = asRecord(pick(record, 'context'))
  return pickString(context, 'roomId', 'room_id')
}

export function normalizeTodo(payload: unknown): Todo {
  const record = asRecord(payload)
  const kindRaw = pickString(record, 'kind', 'type', 'todoKind', 'todo_kind', 'todoType') ?? ''
  const statusRaw = pickString(record, 'status', 'state') ?? 'pending'
  return {
    id: pickString(record, 'id', 'todoId', 'todo_id') ?? '',
    kind: normalizeKind(kindRaw),
    kindRaw,
    status: normalizeStatus(statusRaw),
    agentId: pickString(record, 'agentId', 'agent_id', 'leaderId', 'leader_id'),
    roomId: pickString(record, 'roomId', 'room_id') ?? contextRoomId(record),
    messageId: pickString(
      record,
      'messageId',
      'message_id',
      'cardMessageId',
      'card_message_id',
      'refMessageId',
      'ref_message_id',
      'refId',
      'ref_id',
    ),
    title: pickString(record, 'title', 'summary', 'text', 'label', 'description'),
    createdAt: pickString(record, 'createdAt', 'created_at', 'since'),
  }
}

export async function listTodos(): Promise<Todo[]> {
  const data = await api.get<unknown>('/todos')
  return listOf(data, 'todos', 'items', 'list')
    .map(normalizeTodo)
    .filter((todo) => Boolean(todo.id) || Boolean(todo.messageId))
}
