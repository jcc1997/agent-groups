<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import { errorMessage } from '../../api/client'
import { getKnowledgeTree } from '../../api/knowledge'
import type { KnowledgeFile } from '../../api/types'
import Button from '../ui/Button.vue'
import TextInput from '../ui/TextInput.vue'

/**
 * #73 pick one existing project-knowledge document to link to an issue.
 * The selectable set is the project knowledge tree (never a free-form URL);
 * documents already linked are shown disabled so the same path is not added
 * twice.
 */
const props = withDefaults(
  defineProps<{
    projectId: string
    /** Paths already linked to the issue. */
    existingPaths?: string[]
    onClose: () => void
    onPick: (path: string) => Promise<void>
  }>(),
  { existingPaths: () => [] },
)

const files = ref<KnowledgeFile[]>([])
const loading = ref(false)
const loadError = ref('')
const query = ref('')
const error = ref('')
const picking = ref('')
const dialogRef = ref<HTMLElement | null>(null)

const existing = computed(() => new Set(props.existingPaths))
const filtered = computed(() => {
  const needle = query.value.trim().toLowerCase()
  if (!needle) return files.value
  return files.value.filter((file) => file.path.toLowerCase().includes(needle))
})

function close(): void {
  if (picking.value) return
  props.onClose()
}

function onBackdrop(event: MouseEvent): void {
  if (event.target === event.currentTarget) close()
}

function onKeydown(event: KeyboardEvent): void {
  if (event.key !== 'Escape') return
  if (picking.value) return
  event.preventDefault()
  close()
}

async function loadTree(): Promise<void> {
  if (!props.projectId) return
  loading.value = true
  loadError.value = ''
  try {
    const tree = await getKnowledgeTree(props.projectId)
    files.value = tree.files
  } catch (cause) {
    loadError.value = errorMessage(cause)
  } finally {
    loading.value = false
  }
}

async function pick(file: KnowledgeFile): Promise<void> {
  if (picking.value || existing.value.has(file.path)) return
  picking.value = file.path
  error.value = ''
  try {
    await props.onPick(file.path)
    props.onClose()
  } catch (cause) {
    error.value = errorMessage(cause)
  } finally {
    picking.value = ''
  }
}

onMounted(async () => {
  window.addEventListener('keydown', onKeydown)
  await nextTick()
  dialogRef.value?.querySelector<HTMLInputElement>('[data-testid="issue-related-doc-search"]')?.focus()
  void loadTree()
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onKeydown)
})
</script>

<template>
  <div class="create-backdrop" @click.self="onBackdrop">
    <div
      ref="dialogRef"
      class="create-dialog issue-related-doc-picker"
      role="dialog"
      aria-modal="true"
      aria-labelledby="issue-related-doc-picker-title"
      data-testid="issue-related-doc-picker"
    >
      <div class="create-dialog-head">
        <h2 id="issue-related-doc-picker-title">添加关联文档</h2>
        <button
          type="button"
          class="create-close"
          aria-label="关闭"
          data-testid="issue-related-doc-picker-close"
          :disabled="Boolean(picking)"
          @click="close"
        >×</button>
      </div>

      <TextInput
        v-model="query"
        type="search"
        placeholder="搜索项目知识库文档"
        autocomplete="off"
        data-testid="issue-related-doc-search"
        :disabled="Boolean(picking)"
      />

      <div class="issue-related-doc-picker-body">
        <p
          v-if="loadError"
          class="dialog-error"
          role="alert"
          data-testid="issue-related-doc-picker-load-error"
        >{{ loadError }}</p>
        <p
          v-else-if="loading"
          class="issue-related-doc-picker-note"
          data-testid="issue-related-doc-picker-loading"
        >正在加载知识库文档…</p>
        <p
          v-else-if="!files.length"
          class="issue-related-doc-picker-note"
          data-testid="issue-related-doc-picker-empty"
        >项目知识库还没有文档。</p>
        <p
          v-else-if="!filtered.length"
          class="issue-related-doc-picker-note"
          data-testid="issue-related-doc-picker-no-match"
        >没有匹配的文档。</p>
        <ul
          v-else
          class="issue-related-doc-picker-list"
          data-testid="issue-related-doc-picker-list"
        >
          <li v-for="file in filtered" :key="file.path">
            <button
              type="button"
              class="issue-related-doc-option"
              data-testid="issue-related-doc-option"
              :data-path="file.path"
              :disabled="Boolean(picking) || existing.has(file.path)"
              @click="pick(file)"
            >
              <span class="issue-related-doc-option-title">{{ file.path.split('/').filter(Boolean).pop() || file.path }}</span>
              <span class="issue-related-doc-option-path">{{ file.path }}</span>
              <span
                v-if="existing.has(file.path)"
                class="issue-related-doc-option-tag"
                data-testid="issue-related-doc-option-linked"
              >已关联</span>
              <span
                v-else-if="picking === file.path"
                class="issue-related-doc-option-tag"
              >添加中…</span>
            </button>
          </li>
        </ul>
      </div>

      <p
        v-if="error"
        class="dialog-error"
        role="alert"
        data-testid="issue-related-doc-picker-error"
      >{{ error }}</p>

      <div class="create-actions">
        <Button
          type="button"
          variant="quiet"
          data-testid="issue-related-doc-picker-cancel"
          :disabled="Boolean(picking)"
          :on-click="close"
        >取消</Button>
      </div>
    </div>
  </div>
</template>

<style scoped>
.issue-related-doc-picker {
  width: min(520px, calc(100vw - 32px));
  max-height: calc(100vh - 48px);
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}
.issue-related-doc-picker-body {
  min-height: 96px;
  max-height: 320px;
  overflow-y: auto;
  border: 1px solid var(--hair);
  border-radius: var(--radius-lg);
  background: var(--sheet);
}
.issue-related-doc-picker-note {
  margin: 0;
  padding: var(--space-4) var(--space-3);
  color: var(--muted);
  font-size: var(--font-size-12-5);
  text-align: center;
}
.issue-related-doc-picker-list {
  list-style: none;
  margin: 0;
  padding: var(--space-1);
  display: grid;
  gap: var(--space-0-5);
}
.issue-related-doc-option {
  display: flex;
  align-items: baseline;
  gap: var(--space-2);
  width: 100%;
  padding: var(--space-2) var(--space-2-5);
  border: 0;
  border-radius: var(--radius-sm);
  background: transparent;
  color: var(--ink);
  text-align: left;
  cursor: pointer;
}
.issue-related-doc-option:hover:not(:disabled) {
  background: var(--sheet-2);
}
.issue-related-doc-option:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}
.issue-related-doc-option-title {
  font-size: var(--font-size-lg);
  font-weight: var(--font-weight-medium);
  white-space: nowrap;
}
.issue-related-doc-option-path {
  flex: 1 1 auto;
  min-width: 0;
  color: var(--muted);
  font-family: var(--mono);
  font-size: var(--font-size-sm);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.issue-related-doc-option-tag {
  flex: 0 0 auto;
  color: var(--muted);
  font-size: var(--font-size-sm);
}
</style>
