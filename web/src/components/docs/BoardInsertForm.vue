<script setup lang="ts">
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import { errorMessage } from '../../api/client'

export interface BoardInsertValue {
  type: string
  text?: string
  url?: string
}

/** Inline insert editor for a board node (between nodes, append or empty board). */
const props = defineProps<{
  onCancel: () => void
  onSubmit: (value: BoardInsertValue) => Promise<void>
}>()

const type = ref('markdown')
const draft = ref('')
const error = ref('')
const saving = ref(false)
const formRef = ref<HTMLFormElement | null>(null)

const isUrlType = computed(() => type.value === 'link' || type.value === 'image')
const contentPlaceholder = computed(() =>
  type.value === 'mermaid' ? 'flowchart LR\n  A --> B' : 'Markdown 内容',
)

function focusField(): void {
  const selector = isUrlType.value
    ? '[data-testid="board-insert-url"]'
    : '[data-testid="board-insert-text"]'
  formRef.value?.querySelector<HTMLElement>(selector)?.focus()
}

function cancel(): void {
  if (saving.value) return
  props.onCancel()
}

function onKeydown(event: KeyboardEvent): void {
  if (event.key === 'Escape') {
    event.preventDefault()
    event.stopPropagation()
    cancel()
    return
  }
  if ((event.metaKey || event.ctrlKey) && event.key === 'Enter') {
    event.preventDefault()
    void submit()
  }
}

async function submit(): Promise<void> {
  if (saving.value) return
  const value = draft.value
  if (isUrlType.value && !value.trim()) {
    error.value = '请填写 URL'
    return
  }
  if (!isUrlType.value && !value.trim()) {
    error.value = '请填写节点内容'
    return
  }
  saving.value = true
  error.value = ''
  try {
    await props.onSubmit(
      isUrlType.value
        ? { type: type.value, url: value.trim() }
        : { type: type.value, text: value },
    )
  } catch (cause) {
    error.value = errorMessage(cause)
  } finally {
    saving.value = false
  }
}

watch(type, () => {
  if (error.value) error.value = ''
  void nextTick(focusField)
})

onMounted(() => {
  void nextTick(focusField)
})
</script>

<template>
  <form
    ref="formRef"
    class="docs-board-insert-form"
    data-testid="board-insert-form"
    @submit.prevent="submit"
  >
    <div class="docs-board-insert-row">
      <label class="docs-board-insert-field">
        <span>类型</span>
        <select
          v-model="type"
          class="select ui-control"
          data-testid="board-insert-type"
          aria-label="节点类型"
          :disabled="saving"
        >
          <option value="markdown">Markdown</option>
          <option value="mermaid">Mermaid</option>
          <option value="link">链接</option>
          <option value="image">图片</option>
        </select>
      </label>
      <label class="docs-board-insert-field docs-board-insert-field--grow">
        <span>{{ isUrlType ? 'URL' : '内容' }}</span>
        <input
          v-if="isUrlType"
          v-model="draft"
          type="text"
          class="input ui-control"
          data-testid="board-insert-url"
          aria-label="URL"
          placeholder="https://... 或 /projects/..."
          :disabled="saving"
          @keydown="onKeydown"
        />
        <textarea
          v-else
          v-model="draft"
          class="textarea ui-control docs-board-insert-textarea"
          data-testid="board-insert-text"
          aria-label="节点内容"
          :placeholder="contentPlaceholder"
          :disabled="saving"
          rows="4"
          @keydown="onKeydown"
        ></textarea>
      </label>
    </div>
    <p v-if="error" class="docs-board-node-error" data-testid="board-insert-error" role="alert">{{ error }}</p>
    <div class="docs-board-edit-actions">
      <button
        type="submit"
        class="docs-board-btn docs-board-btn--primary"
        data-testid="board-insert-save"
        :disabled="saving"
      >{{ saving ? '保存中…' : '保存' }}</button>
      <button
        type="button"
        class="docs-board-btn"
        data-testid="board-insert-cancel"
        :disabled="saving"
        @click="cancel"
      >取消</button>
      <span class="docs-board-edit-hint">⌘/Ctrl + Enter 保存 · Esc 取消</span>
    </div>
  </form>
</template>

<style scoped>
.docs-board-insert-form {
  padding: var(--space-3);
  border: 1px solid var(--hair-strong);
  border-radius: 8px;
  background: var(--sheet);
  display: grid;
  gap: var(--space-2);
}
.docs-board-insert-row {
  display: flex;
  gap: var(--space-2);
  align-items: flex-start;
  flex-wrap: wrap;
}
.docs-board-insert-field {
  display: grid;
  gap: 3px;
  font-size: 11px;
  color: var(--muted);
}
.docs-board-insert-field--grow {
  flex: 1 1 200px;
  min-width: 0;
}
.docs-board-insert-textarea {
  width: 100%;
  min-height: 84px;
  font-family: var(--mono);
  font-size: 12px;
  line-height: 1.6;
  resize: vertical;
}
</style>
