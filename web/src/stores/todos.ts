import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import { listTodos, normalizeTodo } from '../api/todos'
import { errorMessage } from '../api/client'
import { asRecord, pick } from '../api/normalize'
import type { Todo, TodoKind } from '../api/types'

export const useTodosStore = defineStore('todos', () => {
  const todos = ref<Todo[]>([])
  const loading = ref(false)
  const error = ref('')
  const loaded = ref(false)

  const pending = computed(() => todos.value.filter((todo) => todo.status === 'pending'))

  function pendingForAgent(agentId: string | undefined): Todo | undefined {
    if (!agentId) return undefined
    return pending.value.find((todo) => todo.agentId === agentId)
  }

  function kindForAgent(agentId: string | undefined): TodoKind | undefined {
    return pendingForAgent(agentId)?.kind
  }

  function upsert(todo: Todo): void {
    const key = todo.id || todo.messageId
    if (!key) return
    const index = todos.value.findIndex((item) => (item.id || item.messageId) === key)
    if (index >= 0) todos.value[index] = { ...todos.value[index], ...todo }
    else todos.value.push(todo)
  }

  async function load(): Promise<Todo[]> {
    loading.value = true
    error.value = ''
    try {
      todos.value = await listTodos()
      loaded.value = true
      return todos.value
    } catch (cause) {
      error.value = errorMessage(cause)
      return todos.value
    } finally {
      loading.value = false
    }
  }

  /** SSE `todo.created` / `todo.updated`: {todo} or the todo itself. */
  function applyEvent(data: Record<string, unknown>): void {
    const candidate = pick(data, 'todo') ?? data
    const todo = normalizeTodo(asRecord(candidate))
    if (!todo.id && !todo.messageId) return
    // A decided card produces a status projection; keep only one row per card.
    upsert(todo)
  }

  function removeForMessage(messageId: string | undefined): void {
    if (!messageId) return
    todos.value = todos.value.filter((todo) => todo.messageId !== messageId)
  }

  function reset(): void {
    todos.value = []
    loaded.value = false
    error.value = ''
  }

  return {
    todos,
    loading,
    error,
    loaded,
    pending,
    pendingForAgent,
    kindForAgent,
    load,
    upsert,
    applyEvent,
    removeForMessage,
    reset,
  }
})
