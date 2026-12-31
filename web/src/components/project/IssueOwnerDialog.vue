<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { errorMessage } from '../../api/client'
import type { Agent, Issue, IssueOwnerOverrideInput, IssueOwnerOverrideResult } from '../../api/types'
import { activeLeaderOptions } from '../../lib/issueList'
import Button from '../ui/Button.vue'
import Field from '../ui/Field.vue'
import SelectInput from '../ui/SelectInput.vue'
import Textarea from '../ui/Textarea.vue'
import TextInput from '../ui/TextInput.vue'

/** `⋯` → 改派: Boss owner override dialog (reason + scope both required). */
const props = withDefaults(
  defineProps<{
    issue: Issue
    agents?: Agent[]
    onClose: () => void
    onSubmit: (input: IssueOwnerOverrideInput) => Promise<IssueOwnerOverrideResult | void>
  }>(),
  { agents: () => [] },
)

const formRef = ref<HTMLFormElement | null>(null)
const leaderOptions = computed(() => activeLeaderOptions(props.agents))
const initialOwner = computed(() => {
  const current = (props.issue.ownerAgentId ?? '').trim()
  return current && leaderOptions.value.some((option) => option.value === current) ? current : ''
})
const ownerAgentId = ref(initialOwner.value)
const reason = ref('')
const scope = ref('')
const error = ref('')
const saving = ref(false)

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
  const trimmedReason = reason.value.trim()
  const trimmedScope = scope.value.trim()
  if (!trimmedReason) {
    error.value = '请填写改派原因'
    return
  }
  if (!trimmedScope) {
    error.value = '请填写范围 / 说明'
    return
  }
  saving.value = true
  error.value = ''
  try {
    await props.onSubmit({
      ownerAgentId: ownerAgentId.value.trim(),
      reason: trimmedReason,
      scope: trimmedScope,
    })
    props.onClose()
  } catch (cause) {
    error.value = errorMessage(cause)
  } finally {
    saving.value = false
  }
}

watch([ownerAgentId, reason, scope], () => {
  if (error.value) error.value = ''
})

onMounted(async () => {
  window.addEventListener('keydown', onKeydown)
  await nextTick()
  formRef.value?.querySelector<HTMLSelectElement>('[data-testid="issue-owner-select"]')?.focus()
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
      aria-labelledby="issue-owner-dialog-title"
      data-testid="issue-owner-dialog"
      @submit.prevent="submit"
    >
      <div class="create-dialog-head">
        <h2 id="issue-owner-dialog-title">改派负责人</h2>
        <button
          type="button"
          class="create-close"
          aria-label="关闭"
          data-testid="issue-owner-close"
          :disabled="saving"
          @click="close"
        >×</button>
      </div>

      <Field label="负责 Leader" for-id="issue-owner-select">
        <SelectInput
          id="issue-owner-select"
          v-model="ownerAgentId"
          data-testid="issue-owner-select"
          :disabled="saving"
        >
          <option value="">解除负责人</option>
          <option v-for="option in leaderOptions" :key="option.value" :value="option.value">
            {{ option.label }}
          </option>
        </SelectInput>
      </Field>

      <Field label="原因" for-id="issue-owner-reason-input">
        <Textarea
          id="issue-owner-reason-input"
          v-model="reason"
          data-testid="issue-owner-reason-input"
          rows="3"
          maxlength="500"
          placeholder="为什么改派 / 解除负责人（必填）"
          :disabled="saving"
        />
      </Field>

      <Field label="范围 / 说明" for-id="issue-owner-scope-input">
        <TextInput
          id="issue-owner-scope-input"
          v-model="scope"
          data-testid="issue-owner-scope-input"
          maxlength="120"
          placeholder="例如 owner / in-flight"
          autocomplete="off"
          :disabled="saving"
        />
      </Field>

      <p
        v-if="error"
        class="dialog-error"
        role="alert"
        tabindex="-1"
        data-testid="issue-owner-error"
      >{{ error }}</p>

      <div class="create-actions">
        <Button
          type="button"
          variant="quiet"
          data-testid="issue-owner-cancel"
          :disabled="saving"
          :on-click="close"
        >取消</Button>
        <Button
          type="submit"
          variant="solid"
          data-testid="issue-owner-save"
          :disabled="saving"
          :loading="saving"
        >{{ saving ? '提交中…' : '确认改派' }}</Button>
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
.issue-action-dialog :deep(.field-label) {
  font-size: var(--font-size-sm);
}
.issue-action-dialog :deep(.select),
.issue-action-dialog :deep(.input),
.issue-action-dialog :deep(.textarea) {
  width: 100%;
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
