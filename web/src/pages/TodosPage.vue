<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { ApiError, loadTodos, resolveTodoRoomId } from '../api/client.ts'
import {
  TODO_KIND_LABEL,
  formatCompletedTime,
  formatTodoTime,
} from '../api/format.ts'
import type { DataSource, TodoItem } from '../api/types.ts'
import { goToPage, goToRoom } from '../navigation.ts'

const loading = ref(true)
const refreshing = ref(false)
const error = ref('')
const source = ref<DataSource>('api')
const note = ref('')
const pending = ref<TodoItem[]>([])
const completed = ref<TodoItem[]>([])
const hint = ref('')
const detail = ref<TodoItem | null>(null)
const opening = ref('')

// 只用于验收截图：/index.html?empty=1#todos 展示空态。
// TODO(todos): 截图验收完成后删掉这个开关。
const forceEmpty = new URLSearchParams(window.location.search).has('empty')

const pendingCount = computed(() => pending.value.length)
const completedCount = computed(() => completed.value.length)
const sourceLabel = computed(() => {
  if (loading.value) return '加载中'
  if (error.value) return '加载失败'
  return source.value === 'api' ? '接口数据' : '本地 mock'
})
const detailRefLabel = computed(() => {
  if (detail.value?.kind === 'meeting') return '关联会议'
  if (detail.value?.kind === 'acceptance') return '关联验收'
  if (detail.value?.kind === 'approval') return '关联审批'
  return '关联记录'
})

async function load(isRefresh = false): Promise<void> {
  if (isRefresh) refreshing.value = true
  else loading.value = true
  error.value = ''
  try {
    const result = await loadTodos()
    source.value = result.source
    note.value = result.note ?? ''
    pending.value = forceEmpty ? [] : result.data.pending
    completed.value = forceEmpty ? [] : result.data.completed
  } catch (loadError) {
    error.value =
      loadError instanceof ApiError ? loadError.message : '待办加载失败，请稍后重试。'
  } finally {
    loading.value = false
    refreshing.value = false
  }
}

function refresh(): void {
  void load(true)
}

function dismissHint(): void {
  hint.value = ''
}

/** 会议 / 验收：跳到待办指向的房间页；审批：先弹详情占位。 */
async function openTodo(todo: TodoItem): Promise<void> {
  if (todo.kind === 'approval') {
    detail.value = todo
    return
  }
  // 新接口直接给 context.roomId；有就直达，不再请求会议 / 验收详情。
  const contextRoomId = todo.context?.roomId
  if (contextRoomId) {
    hint.value = ''
    goToRoom({ id: contextRoomId, label: todo.title, kind: todo.kind })
    return
  }
  if (!todo.refId) {
    hint.value = `这条${TODO_KIND_LABEL[todo.kind]}待办还没有关联房间，等接口返回 context.roomId 后再跳转。`
    return
  }
  // 旧接口只有 refId（会议 / 验收 id）：解析出 roomId；解析不到就退回到 refId 走房间缺失占位。
  opening.value = todo.id
  hint.value = ''
  try {
    const roomId = await resolveTodoRoomId(todo)
    goToRoom({ id: roomId ?? todo.refId, label: todo.title, kind: todo.kind })
  } finally {
    opening.value = ''
  }
}

function closeDetail(): void {
  detail.value = null
}

function onWindowKeydown(event: KeyboardEvent): void {
  if (event.key === 'Escape' && detail.value) closeDetail()
}

onMounted(() => {
  window.addEventListener('keydown', onWindowKeydown)
  void load()
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onWindowKeydown)
})
</script>

<template>
  <section class="page todos-page">
    <header class="page-head">
      <div>
        <p class="eyebrow">需要你拍板</p>
        <h1>待办</h1>
        <p class="sub">每个 leader 同时只给你一条，按会议 → 审批 → 验收排序。</p>
      </div>
      <div class="head-actions">
        <span class="source-pill" :class="!loading && !error ? source : ''">{{ sourceLabel }}</span>
        <button
          class="icon-button"
          :class="{ spinning: refreshing }"
          type="button"
          title="刷新待办"
          aria-label="刷新待办"
          :disabled="refreshing"
          @click="refresh"
        >
          ↻
        </button>
      </div>
    </header>

    <div v-if="!loading && source === 'mock' && note" class="source-note" role="status">
      <span class="note-tag">MOCK</span>
      <p>{{ note }}</p>
      <button class="link-button" type="button" @click="refresh">重试接口</button>
    </div>

    <div v-if="hint" class="hint-note">
      <p>{{ hint }}</p>
      <button type="button" aria-label="关闭提示" @click="dismissHint">×</button>
    </div>

    <div v-if="error" class="error-panel" role="alert">
      <div>
        <strong>待办加载失败</strong>
        <p>{{ error }}</p>
      </div>
      <button class="link-button" type="button" @click="refresh">重试</button>
    </div>

    <section v-if="!error" class="panel pending-panel" aria-label="待处理">
      <div class="panel-head">
        <h2>待处理</h2>
        <span class="count">{{ loading ? '…' : pendingCount }}</span>
      </div>

      <div v-if="loading" class="skeleton-list" aria-hidden="true">
        <div v-for="n in 3" :key="n" class="skeleton-row">
          <span></span>
          <span></span>
          <span></span>
          <span></span>
        </div>
      </div>

      <div v-else-if="pendingCount === 0" class="empty-state">
        <span class="empty-mark" aria-hidden="true">✓</span>
        <p>暂无待办</p>
        <button type="button" @click="goToPage('chat')">打开直聊</button>
      </div>

      <ul v-else class="todo-list">
        <li v-for="todo in pending" :key="todo.id">
          <button
            class="todo-row"
            type="button"
            :data-todo-id="todo.id"
            :data-todo-kind="todo.kind"
            :disabled="opening === todo.id"
            @click="openTodo(todo)"
          >
            <span class="leader">{{ todo.leaderName }}</span>
            <span class="kind" :class="todo.kind">{{ TODO_KIND_LABEL[todo.kind] }}</span>
            <span class="todo-title" :title="todo.title">{{ todo.title }}</span>
            <time class="todo-time" :datetime="todo.createdAt">{{ formatTodoTime(todo.createdAt) }}</time>
            <span class="chevron" aria-hidden="true">{{ opening === todo.id ? '…' : '›' }}</span>
          </button>
        </li>
      </ul>
    </section>

    <section v-if="!error" class="panel completed-panel" aria-label="已完成">
      <div class="panel-head">
        <h2>已完成</h2>
        <span class="count">{{ loading ? '…' : completedCount }}</span>
      </div>

      <p v-if="loading" class="completed-empty">加载中…</p>
      <ul v-else-if="completedCount > 0" class="completed-list">
        <li v-for="item in completed" :key="item.id">
          <button
            class="completed-row"
            type="button"
            :data-todo-id="item.id"
            :data-todo-kind="item.kind"
            @click="openTodo(item)"
          >
            <time class="completed-time" :datetime="item.resolvedAt ?? item.createdAt">
              {{ formatCompletedTime(item.resolvedAt ?? item.createdAt) }}
            </time>
            <span class="kind" :class="item.kind">{{ TODO_KIND_LABEL[item.kind] }}</span>
            <span class="completed-leader">{{ item.leaderName }}</span>
            <span class="completed-result" :title="item.result ?? '已完成'">{{ item.result ?? '已完成' }}</span>
          </button>
        </li>
      </ul>
      <p v-else class="completed-empty">暂无已完成</p>
    </section>

    <div v-if="detail" class="modal-overlay" data-todo-detail @click.self="closeDetail">
      <div class="modal-card" role="dialog" aria-modal="true" aria-labelledby="todo-detail-title">
        <header class="modal-head">
          <span class="kind" :class="detail.kind">{{ TODO_KIND_LABEL[detail.kind] }}</span>
          <h2 id="todo-detail-title">{{ detail.title }}</h2>
          <button class="modal-close" type="button" aria-label="关闭详情" @click="closeDetail">×</button>
        </header>
        <dl class="modal-list">
          <div>
            <dt>leader</dt>
            <dd>{{ detail.leaderName }}</dd>
          </div>
          <div>
            <dt>创建时间</dt>
            <dd>{{ formatTodoTime(detail.createdAt) }}</dd>
          </div>
          <div>
            <dt>状态</dt>
            <dd>{{ detail.status === 'done' ? '已完成' : '待处理' }}</dd>
          </div>
          <div>
            <dt>{{ detailRefLabel }}</dt>
            <dd>{{ detail.refId ?? '未关联' }}</dd>
          </div>
          <div v-if="detail.result">
            <dt>结果</dt>
            <dd>{{ detail.result }}</dd>
          </div>
          <div v-if="detail.resolvedAt">
            <dt>完成时间</dt>
            <dd>{{ formatCompletedTime(detail.resolvedAt) }}</dd>
          </div>
        </dl>
        <p class="modal-note">审批的处理卡片在 M5 接入，这里先展示详情占位，不会写回 hub。</p>
        <footer class="modal-foot">
          <button class="ghost-button" type="button" @click="closeDetail">知道了</button>
        </footer>
      </div>
    </div>
  </section>
</template>

<style scoped>
.todos-page {
  padding-bottom: 12px;
}

.pending-panel {
  margin-bottom: 16px;
}

.todo-list li + li {
  border-top: 1px solid var(--line);
}

.todo-row {
  display: grid;
  grid-template-columns: 58px 46px minmax(0, 1fr) 66px 12px;
  align-items: center;
  gap: 10px;
  width: 100%;
  padding: 15px 18px;
  border: 0;
  background: transparent;
  color: var(--ink);
  text-align: left;
  transition: background 0.14s ease;
}

.todo-row:hover {
  background: #fafbfe;
}

.leader {
  overflow: hidden;
  color: var(--ink);
  font-size: 13px;
  font-weight: 650;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.todo-title {
  overflow: hidden;
  color: var(--ink-soft);
  font-size: 13px;
  line-height: 1.45;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.todo-time {
  color: var(--muted);
  font-size: 11px;
  font-variant-numeric: tabular-nums;
  text-align: right;
  white-space: nowrap;
}

.chevron {
  color: #b8bec9;
  font-size: 18px;
  line-height: 1;
  text-align: right;
}

.skeleton-row {
  display: grid;
  grid-template-columns: 58px 46px minmax(0, 1fr) 66px;
  align-items: center;
  gap: 10px;
  padding: 17px 18px;
}

.skeleton-row + .skeleton-row {
  border-top: 1px solid var(--line);
}

.skeleton-row span {
  height: 11px;
  border-radius: 999px;
  background: linear-gradient(90deg, #f0f2f7 25%, #f7f8fb 37%, #f0f2f7 63%);
  background-size: 400% 100%;
  animation: shimmer 1.4s ease infinite;
}

.skeleton-row span:nth-child(2) {
  height: 19px;
  border-radius: 6px;
}

.skeleton-row span:nth-child(4) {
  justify-self: end;
  width: 44px;
}

@keyframes shimmer {
  0% {
    background-position: 100% 50%;
  }

  100% {
    background-position: 0 50%;
  }
}

.completed-panel .panel-head {
  padding-top: 12px;
  padding-bottom: 12px;
}

.completed-list li + li {
  border-top: 1px solid var(--line);
}

.completed-row {
  display: grid;
  grid-template-columns: 94px 46px 58px minmax(0, 1fr);
  align-items: center;
  gap: 10px;
  width: 100%;
  padding: 10px 18px;
  border: 0;
  background: transparent;
  font-size: 11.5px;
  text-align: left;
  transition: background 0.14s ease;
}

.completed-row:hover {
  background: #fafbfe;
}

.completed-time {
  color: var(--muted);
  font-size: 10.5px;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}

.completed-leader {
  color: var(--ink-soft);
  font-weight: 600;
  white-space: nowrap;
}

.completed-result {
  overflow: hidden;
  color: var(--muted);
  text-align: left;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.completed-empty {
  padding: 22px 18px;
  color: var(--muted);
  font-size: 11.5px;
}

/* ---- 审批详情占位 ---- */

.modal-overlay {
  position: fixed;
  inset: 0;
  z-index: 40;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 24px;
  background: rgb(16 24 40 / 32%);
  backdrop-filter: blur(2px);
}

.modal-card {
  width: min(460px, 100%);
  max-height: calc(100vh - 48px);
  overflow-y: auto;
  padding: 18px 20px 16px;
  border: 1px solid var(--line);
  border-radius: 16px;
  background: var(--panel);
  box-shadow: 0 24px 60px rgb(16 24 40 / 18%);
}

.modal-head {
  display: flex;
  align-items: flex-start;
  gap: 9px;
}

.modal-head h2 {
  flex: 1;
  min-width: 0;
  font-size: 14px;
  font-weight: 650;
  line-height: 1.45;
}

.modal-close {
  flex-shrink: 0;
  width: 24px;
  height: 24px;
  border: 0;
  border-radius: 7px;
  background: transparent;
  color: var(--muted);
  font-size: 16px;
  line-height: 1;
}

.modal-close:hover {
  background: var(--panel-soft);
  color: var(--ink-soft);
}

.modal-list {
  margin-top: 12px;
}

.modal-list div {
  display: grid;
  grid-template-columns: 72px minmax(0, 1fr);
  gap: 10px;
  padding: 8px 0;
  border-top: 1px solid var(--line);
}

.modal-list dt {
  color: var(--muted);
  font-size: 10.5px;
}

.modal-list dd {
  margin: 0;
  color: var(--ink-soft);
  font-size: 11.5px;
  line-height: 1.45;
  overflow-wrap: anywhere;
}

.modal-note {
  margin-top: 12px;
  padding: 8px 10px;
  border-radius: 8px;
  background: var(--panel-soft);
  color: var(--muted);
  font-size: 10.5px;
  line-height: 1.5;
}

.modal-foot {
  display: flex;
  justify-content: flex-end;
  margin-top: 14px;
}

.ghost-button {
  height: 29px;
  padding: 0 14px;
  border: 1px solid var(--line-strong);
  border-radius: 8px;
  background: var(--panel);
  color: var(--ink-soft);
  font-size: 11.5px;
  font-weight: 550;
}

.ghost-button:hover {
  background: var(--panel-soft);
}

@media (max-width: 760px) {
  .todo-row {
    grid-template-columns: 52px 44px minmax(0, 1fr) 14px;
    gap: 8px;
    padding: 13px 14px;
  }

  .todo-time {
    display: none;
  }

  .completed-row {
    grid-template-columns: 78px 42px minmax(0, 1fr);
    gap: 8px;
    padding: 10px 14px;
  }

  .completed-leader {
    display: none;
  }

  .modal-overlay {
    padding: 14px;
  }
}
</style>
