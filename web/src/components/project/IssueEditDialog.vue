<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { errorMessage } from '../../api/client'
import type { Issue } from '../../api/types'
import Button from '../ui/Button.vue'
import Field from '../ui/Field.vue'
import SelectInput from '../ui/SelectInput.vue'
import TextInput from '../ui/TextInput.vue'

/** `⋯` → 编辑: issue title + waitingOnIssueId PATCH dialog. */
const props = withDefaults(
  defineProps<{
    issue: Issue
    issues?: Issue[]
    onClose: () => void
    onSave: (value: { title: string; waitingOnIssueId: string }) => Promise<void>
  }>(),
  { issues: () => [] },
)

const formRef = ref<HTMLFormElement | null>(null)
const title = ref(props.issue.title ?? '')
const waitingOnIssueId = ref((props.issue.waitingOnIssueId ?? '').trim())
const error = ref('')
const saving = ref(false)

const waitingOptions = computed(() => {
  const options = props.issues
    .filter((item) => item && item.id && item.id !== props.issue.id)
    .slice()
    .sort(
      (a, b) =>
        (a.number ?? 0) - (b.number ?? 0) ||
        a.title.localeCompare(b.title, 'zh-CN') ||
        a.id.localeCompare(b.id),
    )
    .map((item) => ({
      value: item.id,
      label: `#${item.number ?? 0} ${item.title}`,
    }))
  const current = waitingOnIssueId.value
  if (current && !options.some((option) => option.value === current)) {
    options.push({ value: current, label: `${current}（当前关联）` })
  }
  return options
})

function focusTitle(): void {
  formRef.value?.querySelector<HTMLInputElement>('[data-testid="issue-edit-title-input"]')?.focus()
}

function focusableElements(): HTMLElement[] {
  const root = formRef.value
  if (!root) return []
  return Array.from(
    root.querySelectorAll<HTMLElement>(
      'button:not([disabled]), input:not([disabled]), textarea:not([disabled]), select:not([disabled]), a[href], [tabindex]:not([tabindex="-1"])',
    ),
  ).filter((element) => element.getClientRects().length > 0)
}

function close(): void {
  if (saving.value) return
  props.onClose()
}

function onBackdrop(event: MouseEvent): void {
  if (event.target === event.currentTarget) close()
}

function onKeydown(event: KeyboardEvent): void {
  if (event.key === 'Escape') {
    if (saving.value) return
    event.preventDefault()
    close()
    return
  }
  if (event.key !== 'Tab') return
  const focusable = focusableElements()
  if (!focusable.length) {
    event.preventDefault()
    return
  }
  const first = focusable[0]!
  const last = focusable[focusable.length - 1]!
  const active = document.activeElement as HTMLElement | null
  const inside = Boolean(active && formRef.value?.contains(active))
  if (event.shiftKey) {
    if (!inside || active === first) {
      event.preventDefault()
      last.focus()
    }
  } else if (!inside || active === last) {
    event.preventDefault()
    first.focus()
  }
}

async function submit(): Promise<void> {
  if (saving.value) return
  const trimmed = title.value.trim()
  if (!trimmed) {
    error.value = '请填写 issue 标题'
    focusTitle()
    return
  }
  saving.value = true
  error.value = ''
  try {
    await props.onSave({
      title: trimmed,
      waitingOnIssueId: waitingOnIssueId.value.trim(),
    })
    props.onClose()
  } catch (cause) {
    error.value = errorMessage(cause)
  } finally {
    saving.value = false
  }
}

watch([title, waitingOnIssueId], () => {
  if (error.value) error.value = ''
})

onMounted(async () => {
  window.addEventListener('keydown', onKeydown)
  await nextTick()
  focusTitle()
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onKeydown)
})
</script>

<template>
  <div class="create-backdrop" @click.self="onBackdrop">
    <form
      ref="formRef"
      class="create-dialog issue-action-dialog"
      role="dialog"
      aria-modal="true"
      aria-labelledby="issue-edit-dialog-title"
      data-testid="issue-edit-dialog"
      @submit.prevent="submit"
    >
      <div class="create-dialog-head">
        <h2 id="issue-edit-dialog-title">编辑 issue</h2>
        <button
          type="button"
          class="create-close"
          aria-label="关闭"
          data-testid="issue-edit-close"
          :disabled="saving"
          @click="close"
        >×</button>
      </div>

      <Field label="标题" for-id="issue-edit-title-input">
        <TextInput
          id="issue-edit-title-input"
          v-model="title"
          data-testid="issue-edit-title-input"
          maxlength="300"
          placeholder="一句话说清要推进什么"
          autocomplete="off"
          :disabled="saving"
        />
      </Field>

      <Field label="在等哪个 issue" for-id="issue-edit-waiting-select">
        <SelectInput
          id="issue-edit-waiting-select"
          v-model="waitingOnIssueId"
          data-testid="issue-edit-waiting-select"
          :disabled="saving"
        >
          <option value="">无</option>
          <option v-for="option in waitingOptions" :key="option.value" :value="option.value">
            {{ option.label }}
          </option>
        </SelectInput>
      </Field>

      <p
        v-if="error"
        class="dialog-error"
        role="alert"
        tabindex="-1"
        data-testid="issue-edit-error"
      >{{ error }}</p>

      <div class="create-actions">
        <Button
          type="button"
          variant="quiet"
          data-testid="issue-edit-cancel"
          :disabled="saving"
          :on-click="close"
        >取消</Button>
        <Button
          type="submit"
          variant="solid"
          data-testid="issue-edit-save"
          :disabled="saving"
          :loading="saving"
        >{{ saving ? '保存中…' : '保存' }}</Button>
      </div>
    </form>
  </div>
</template>

<style scoped>
.issue-action-dialog {
  width: min(520px, calc(100vw - 32px));
  max-height: calc(100vh - 48px);
  overflow-y: auto;
  align-content: start;
}
.issue-action-dialog :deep(.field) {
  margin-bottom: 0;
}
.dialog-error {
  margin: 0;
  padding: var(--space-1-5) var(--space-2);
  border: 1px solid var(--red);
  border-radius: var(--radius-md);
  background: var(--red-soft);
  font-size: var(--font-size-sm);
  line-height: var(--line-height-relaxed);
  color: var(--red);
}
.dialog-error:focus {
  outline: none;
}
</style>
