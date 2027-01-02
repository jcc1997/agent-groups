<script setup lang="ts">
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import { errorMessage } from '../../api/client'
import Button from '../ui/Button.vue'
import Field from '../ui/Field.vue'
import SelectInput from '../ui/SelectInput.vue'
import TextInput from '../ui/TextInput.vue'
import Textarea from '../ui/Textarea.vue'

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
    <div class="docs-board-insert-fields">
      <Field label="类型" for-id="board-insert-type">
        <SelectInput
          id="board-insert-type"
          v-model="type"
          data-testid="board-insert-type"
          aria-label="节点类型"
          :disabled="saving"
        >
          <option value="markdown">Markdown</option>
          <option value="mermaid">Mermaid</option>
          <option value="link">链接</option>
          <option value="image">图片</option>
        </SelectInput>
      </Field>
      <Field
        :label="isUrlType ? 'URL' : '内容'"
        :for-id="isUrlType ? 'board-insert-url' : 'board-insert-text'"
      >
        <TextInput
          v-if="isUrlType"
          id="board-insert-url"
          v-model="draft"
          data-testid="board-insert-url"
          aria-label="URL"
          placeholder="https://... 或 /projects/..."
          :disabled="saving"
          @keydown="onKeydown"
        />
        <Textarea
          v-else
          id="board-insert-text"
          v-model="draft"
          class="docs-board-insert-textarea"
          data-testid="board-insert-text"
          aria-label="节点内容"
          :placeholder="contentPlaceholder"
          :disabled="saving"
          rows="3"
          @keydown="onKeydown"
        ></Textarea>
      </Field>
    </div>
    <p v-if="error" class="docs-board-node-error docs-board-insert-error" data-testid="board-insert-error" role="alert">{{ error }}</p>
    <div class="docs-board-insert-actions">
      <span class="docs-board-insert-hint">⌘/Ctrl + Enter 保存 · Esc 取消</span>
      <Button
        variant="quiet"
        size="sm"
        data-testid="board-insert-cancel"
        :disabled="saving"
        :on-click="cancel"
      >取消</Button>
      <Button
        variant="solid"
        size="sm"
        type="submit"
        data-testid="board-insert-save"
        :loading="saving"
      >{{ saving ? '保存中…' : '保存' }}</Button>
    </div>
  </form>
</template>

<style scoped>
.docs-board-insert-form {
  display: grid;
  gap: var(--space-2);
  min-width: 0;
  padding: var(--space-3);
  border: 1px solid var(--hair-strong);
  border-radius: var(--radius-lg);
  background: var(--sheet);
  box-shadow: 0 10px 28px -22px rgba(20, 18, 14, 0.45);
}
.docs-board-insert-fields {
  display: grid;
  grid-template-columns: minmax(96px, 132px) minmax(0, 1fr);
  gap: var(--space-2-5);
  align-items: start;
}
.docs-board-insert-form :deep(.field),
.docs-board-insert-form :deep(.ui-field__control) {
  min-width: 0;
}
.docs-board-insert-form :deep(.ui-field__control) {
  display: block;
}
.docs-board-insert-textarea {
  width: 100%;
  min-height: 76px;
  font-family: var(--mono);
  font-size: var(--font-size-md);
  line-height: var(--line-height-relaxed);
  resize: vertical;
}
.docs-board-insert-error {
  margin: 0;
}
.docs-board-insert-actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: var(--space-2);
  flex-wrap: wrap;
}
.docs-board-insert-hint {
  margin-right: auto;
  color: var(--muted);
  font-size: var(--font-size-10-5);
  line-height: var(--line-height-1-3);
}
@media (max-width: 640px) {
  .docs-board-insert-fields {
    grid-template-columns: minmax(0, 1fr);
  }
  .docs-board-insert-hint {
    flex-basis: 100%;
    order: 3;
    margin-right: 0;
  }
}

/* #125 M13: mobile meta font-size floor (<=720) */
@media (max-width: 720px) {
  .docs-board-insert-hint {
    font-size: 11px;
  }
}
</style>
