<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import Button from '../ui/Button.vue'
import Field from '../ui/Field.vue'
import Textarea from '../ui/Textarea.vue'
import TextInput from '../ui/TextInput.vue'

/**
 * Create-project dialog (boss-only real `POST /api/v1/projects`).
 *
 * Keeps the real fields (name required, description optional), inline error
 * from the API envelope, loading state and the established E2E hooks. Esc and
 * Tab are trapped inside the modal; inputs survive a failed create so the boss
 * can retry without retyping.
 */
const props = defineProps<{
  submitting: boolean
  onClose: () => void
  onSubmit: (value: { name: string; description?: string }) => Promise<string | undefined>
}>()

const formRef = ref<HTMLFormElement | null>(null)
const name = ref('')
const description = ref('')
const error = ref('')

const canSubmit = computed(() => Boolean(name.value.trim()) && !props.submitting)

watch([name, description], () => {
  if (error.value) error.value = ''
})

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
  if (props.submitting) return
  props.onClose()
}

function onBackdrop(event: MouseEvent): void {
  if (event.target === event.currentTarget) close()
}

function onKeydown(event: KeyboardEvent): void {
  if (event.key === 'Escape') {
    if (props.submitting) return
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
  const first = focusable[0]
  const last = focusable[focusable.length - 1]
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
  if (!canSubmit.value) return
  error.value = ''
  let failure: string | undefined
  try {
    failure = await props.onSubmit({
      name: name.value.trim(),
      description: description.value.trim() || undefined,
    })
  } catch (cause) {
    failure = cause instanceof Error ? cause.message : '创建项目失败，请重试。'
  }
  if (failure) {
    error.value = failure
    await nextTick()
    formRef.value?.querySelector<HTMLElement>('[data-testid="projects-create-error"]')?.focus?.()
  }
}

onMounted(async () => {
  window.addEventListener('keydown', onKeydown)
  await nextTick()
  const input = formRef.value?.querySelector<HTMLInputElement>('[data-testid="project-name-input"]')
  input?.focus()
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onKeydown)
})
</script>

<template>
  <div class="create-backdrop" @click.self="onBackdrop">
    <form
      ref="formRef"
      class="create-dialog project-dialog"
      role="dialog"
      aria-modal="true"
      aria-labelledby="project-create-title"
      data-testid="projects-create-dialog"
      @submit.prevent="submit"
    >
      <div class="create-dialog-head">
        <h2 id="project-create-title">新建项目</h2>
        <button
          type="button"
          class="create-close"
          aria-label="关闭"
          data-testid="projects-create-close"
          :disabled="props.submitting"
          @click="close"
        >×</button>
      </div>
      <Field label="项目名" for-id="project-name-input">
        <TextInput
          id="project-name-input"
          v-model="name"
          data-testid="project-name-input"
          maxlength="80"
          placeholder="例如：家庭账本"
          autocomplete="off"
          :disabled="props.submitting"
        />
      </Field>
      <Field label="说明（可选）" for-id="project-description-input">
        <Textarea
          id="project-description-input"
          v-model="description"
          data-testid="project-description-input"
          rows="3"
          maxlength="500"
          placeholder="一句话说明项目目标（可留空）"
          :disabled="props.submitting"
        />
      </Field>
      <p v-if="error" class="dialog-error" role="alert" tabindex="-1" data-testid="projects-create-error">{{ error }}</p>
      <div class="create-actions">
        <Button
          type="button"
          variant="quiet"
          data-testid="project-create-cancel"
          :disabled="props.submitting"
          :on-click="close"
        >取消</Button>
        <Button
          type="submit"
          variant="solid"
          data-testid="project-create-submit"
          :disabled="!canSubmit"
          :loading="props.submitting"
        >{{ props.submitting ? '创建中…' : '创建项目' }}</Button>
      </div>
    </form>
  </div>
</template>

<style scoped>
.project-dialog {
  align-content: start;
}
.project-dialog :deep(.field) {
  margin-bottom: 0;
}
.project-dialog :deep(.field-label) {
  font-size: 11px;
}
.dialog-error {
  margin: 0;
  padding: var(--space-1-5) var(--space-2);
  border: 1px solid var(--red);
  border-radius: 6px;
  background: var(--red-soft);
  font-size: 11px;
  line-height: 1.6;
  color: var(--red);
}
.dialog-error:focus {
  outline: none;
}
.create-close:disabled {
  opacity: 0.4;
  cursor: not-allowed;
}
</style>
