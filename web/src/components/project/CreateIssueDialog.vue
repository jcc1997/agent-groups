<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import type { Issue } from '../../api/types'
import {
  ISSUE_PRIORITY_OPTIONS,
  type CreateIssueFormValue,
  type IssueFilterOption,
} from '../../lib/issueList'
import Button from '../ui/Button.vue'
import Field from '../ui/Field.vue'
import SelectInput from '../ui/SelectInput.vue'
import Textarea from '../ui/Textarea.vue'
import TextInput from '../ui/TextInput.vue'

const props = withDefaults(
  defineProps<{
    tracks?: readonly string[]
    leaders?: readonly IssueFilterOption[]
    issues?: readonly Issue[]
    submitting: boolean
    onClose: () => void
    onSubmit: (value: CreateIssueFormValue) => Promise<string | undefined>
  }>(),
  {
    tracks: () => [],
    leaders: () => [],
    issues: () => [],
  },
)

const formRef = ref<HTMLFormElement | null>(null)
const title = ref('')
const goal = ref('')
const track = ref('')
const priority = ref('medium')
const ownerAgentId = ref('')
const waitingOnIssueId = ref('')
const error = ref('')
const localSubmitting = ref(false)

const busy = computed(() => props.submitting || localSubmitting.value)
const trackOptions = computed(() => {
  const seen = new Set<string>()
  const options: string[] = []
  for (const raw of props.tracks) {
    const name = (raw ?? '').trim()
    if (!name || seen.has(name)) continue
    seen.add(name)
    options.push(name)
  }
  return options
})
const waitingOptions = computed(() =>
  [...props.issues].sort(
    (a, b) => (a.number ?? 0) - (b.number ?? 0) || a.id.localeCompare(b.id),
  ),
)
const canSubmit = computed(() => !busy.value)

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
  if (busy.value) return
  props.onClose()
}

function onBackdrop(event: MouseEvent): void {
  if (event.target === event.currentTarget) close()
}

function onKeydown(event: KeyboardEvent): void {
  if (event.key === 'Escape') {
    if (busy.value) return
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

async function focusError(): Promise<void> {
  await nextTick()
  formRef.value?.querySelector<HTMLElement>('[data-testid="issue-create-error"]')?.focus?.()
}

async function submit(): Promise<void> {
  if (busy.value) return
  const value: CreateIssueFormValue = {
    title: title.value,
    goal: goal.value,
    track: track.value,
    priority: priority.value || 'medium',
    ownerAgentId: ownerAgentId.value,
    waitingOnIssueId: waitingOnIssueId.value,
  }
  if (!value.title.trim()) {
    error.value = '请填写 issue 标题'
    await focusError()
    return
  }
  error.value = ''
  localSubmitting.value = true
  let failure: string | undefined
  try {
    failure = await props.onSubmit(value)
  } catch (cause) {
    failure = cause instanceof Error ? cause.message : '创建 issue 失败，请重试。'
  } finally {
    localSubmitting.value = false
  }
  if (failure) {
    error.value = failure
    await focusError()
  }
}

watch(
  [title, goal, track, priority, ownerAgentId, waitingOnIssueId],
  () => {
    if (error.value) error.value = ''
  },
)

onMounted(async () => {
  window.addEventListener('keydown', onKeydown)
  await nextTick()
  formRef.value?.querySelector<HTMLInputElement>('[data-testid="issue-title-input"]')?.focus()
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onKeydown)
})
</script>

<template>
  <div class="create-backdrop" @click.self="onBackdrop">
    <form
      ref="formRef"
      class="create-dialog issue-dialog"
      role="dialog"
      aria-modal="true"
      aria-labelledby="issue-create-title"
      data-testid="issue-create-dialog"
      @submit.prevent="submit"
    >
      <div class="create-dialog-head">
        <h2 id="issue-create-title">新建 issue</h2>
        <button
          type="button"
          class="create-close"
          aria-label="关闭"
          data-testid="issue-create-close"
          :disabled="busy"
          @click="close"
        >×</button>
      </div>

      <Field label="标题" for-id="issue-title-input">
        <TextInput
          id="issue-title-input"
          v-model="title"
          data-testid="issue-title-input"
          maxlength="300"
          placeholder="一句话说清要推进什么"
          autocomplete="off"
          :disabled="busy"
        />
      </Field>

      <Field label="背景和目标" for-id="issue-goal-input">
        <Textarea
          id="issue-goal-input"
          v-model="goal"
          data-testid="issue-goal-input"
          rows="5"
          maxlength="16384"
          placeholder="为什么做、希望达成什么结果（可留空）"
          :disabled="busy"
        />
      </Field>

      <div class="issue-dialog-grid">
        <Field label="Track" for-id="issue-track-select">
          <SelectInput
            id="issue-track-select"
            v-model="track"
            data-testid="issue-track-select"
            :disabled="busy"
          >
            <option value="">未设置</option>
            <option v-for="name in trackOptions" :key="name" :value="name">{{ name }}</option>
          </SelectInput>
        </Field>

        <Field label="优先级" for-id="issue-priority-select">
          <SelectInput
            id="issue-priority-select"
            v-model="priority"
            data-testid="issue-priority-select"
            :disabled="busy"
          >
            <option v-for="option in ISSUE_PRIORITY_OPTIONS" :key="option.value" :value="option.value">
              {{ option.label }}
            </option>
          </SelectInput>
        </Field>

        <Field label="负责 Leader" for-id="issue-leader-select">
          <SelectInput
            id="issue-leader-select"
            v-model="ownerAgentId"
            data-testid="issue-leader-select"
            :disabled="busy"
          >
            <option value="">未指派</option>
            <option v-for="option in props.leaders" :key="option.value" :value="option.value">
              {{ option.label }}
            </option>
          </SelectInput>
        </Field>

        <Field label="在等哪个 issue" for-id="issue-waiting-select">
          <SelectInput
            id="issue-waiting-select"
            v-model="waitingOnIssueId"
            data-testid="issue-waiting-select"
            :disabled="busy"
          >
            <option value="">无</option>
            <option v-for="item in waitingOptions" :key="item.id" :value="item.id">
              #{{ item.number ?? 0 }} {{ item.title }}
            </option>
          </SelectInput>
        </Field>
      </div>

      <p
        v-if="error"
        class="dialog-error"
        role="alert"
        tabindex="-1"
        data-testid="issue-create-error"
      >{{ error }}</p>

      <div class="create-actions">
        <Button
          type="button"
          variant="quiet"
          data-testid="issue-create-cancel"
          :disabled="busy"
          :on-click="close"
        >取消</Button>
        <Button
          type="submit"
          variant="solid"
          data-testid="issue-create-submit"
          :disabled="!canSubmit"
          :loading="busy"
        >{{ busy ? '创建中…' : '创建 issue' }}</Button>
      </div>
    </form>
  </div>
</template>

<style scoped>
.issue-dialog {
  align-content: start;
  width: min(560px, calc(100vw - 32px));
  max-height: calc(100vh - 48px);
  overflow-y: auto;
}
.issue-dialog :deep(.field) {
  margin-bottom: 0;
}
.issue-dialog :deep(.field-label) {
  font-size: var(--font-size-sm);
}
.issue-dialog :deep(.select) {
  width: 100%;
}
.issue-dialog-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--space-2-5) var(--space-3);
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
.create-close:disabled {
  opacity: 0.4;
  cursor: not-allowed;
}
@media (max-width: 560px) {
  .issue-dialog-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
