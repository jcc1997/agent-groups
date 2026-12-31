<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import type { ExecutionNode } from '../../api/nodes'
import type { Project } from '../../api/types'
import {
  initialProjectForm,
  validateProjectForm,
  type ProjectFormValue,
  type ProjectLocationMode,
} from '../../lib/projectForm'
import Button from '../ui/Button.vue'
import Field from '../ui/Field.vue'
import SelectInput from '../ui/SelectInput.vue'
import Textarea from '../ui/Textarea.vue'
import TextInput from '../ui/TextInput.vue'

/**
 * Shared create/edit project dialog (boss-only real POST/PATCH).
 *
 * Keeps the real fields (name required, description optional, one mutually
 * exclusive location mode), inline error from the API envelope, loading state
 * and the established E2E hooks. Esc and Tab are trapped inside the modal;
 * inputs survive a failed submit so the boss can retry without retyping.
 */
const props = withDefaults(
  defineProps<{
    mode?: 'create' | 'edit'
    initial?: Project
    nodes?: readonly ExecutionNode[]
    submitting: boolean
    onClose: () => void
    onSubmit: (value: ProjectFormValue) => Promise<string | undefined>
  }>(),
  {
    mode: 'create',
    nodes: () => [],
  },
)

const formRef = ref<HTMLFormElement | null>(null)
const initial = initialProjectForm(props.initial)
const name = ref(initial.name)
const description = ref(initial.description)
const locationMode = ref<ProjectLocationMode>(initial.mode)
const repoUrl = ref(initial.repoUrl)
const defaultBranch = ref(initial.defaultBranch)
const nodeId = ref(initial.nodeId)
const directory = ref(initial.directory)
const error = ref('')

const isEdit = computed(() => props.mode === 'edit')
const canSubmit = computed(() => Boolean(name.value.trim()) && !props.submitting)

const nodeOptions = computed(() => {
  const list = (props.nodes ?? []).filter((node) => node.status !== 'revoked')
  const current = nodeId.value.trim()
  if (current && !list.some((node) => node.id === current)) {
    return [...list, { id: current, name: current } as ExecutionNode]
  }
  return list
})

function setLocationMode(next: ProjectLocationMode): void {
  if (locationMode.value === next) return
  locationMode.value = next
  if (next !== 'repo') {
    repoUrl.value = ''
    defaultBranch.value = ''
  }
  if (next !== 'node') {
    nodeId.value = ''
    directory.value = ''
  }
  if (error.value) error.value = ''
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
  if (props.submitting) return
  // Edit mode only edits name/description: keep the existing location config
  // untouched (the location fields are hidden there).
  const base = isEdit.value ? initial : {
    name: name.value,
    description: description.value,
    mode: locationMode.value,
    repoUrl: locationMode.value === 'repo' ? repoUrl.value : '',
    defaultBranch: locationMode.value === 'repo' ? defaultBranch.value : '',
    nodeId: locationMode.value === 'node' ? nodeId.value : '',
    directory: locationMode.value === 'node' ? directory.value : '',
  }
  const value: ProjectFormValue = {
    ...base,
    name: name.value,
    description: description.value,
  }
  const invalid = isEdit.value
    ? (name.value.trim() ? undefined : '请填写项目名')
    : validateProjectForm(value)
  if (invalid) {
    error.value = invalid
    await nextTick()
    formRef.value?.querySelector<HTMLElement>('[data-testid="projects-create-error"]')?.focus?.()
    return
  }
  error.value = ''
  let failure: string | undefined
  try {
    failure = await props.onSubmit(value)
  } catch (cause) {
    failure = cause instanceof Error ? cause.message : `${isEdit.value ? '保存' : '创建'}项目失败，请重试。`
  }
  if (failure) {
    error.value = failure
    await nextTick()
    formRef.value?.querySelector<HTMLElement>('[data-testid="projects-create-error"]')?.focus?.()
  }
}

watch(
  [name, description, locationMode, repoUrl, defaultBranch, nodeId, directory],
  () => {
    if (error.value) error.value = ''
  },
)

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
      :aria-labelledby="isEdit ? 'project-edit-title' : 'project-create-title'"
      data-testid="projects-create-dialog"
      :data-mode="isEdit ? 'edit' : 'create'"
      @submit.prevent="submit"
    >
      <div class="create-dialog-head">
        <h2 :id="isEdit ? 'project-edit-title' : 'project-create-title'">{{ isEdit ? '编辑项目' : '新建项目' }}</h2>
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

      <fieldset v-if="!isEdit" class="project-location-fieldset" data-testid="project-location-mode">
        <legend>位置</legend>
        <div class="project-location-modes" role="radiogroup" aria-label="项目位置">
          <label class="project-location-option" :class="{ active: locationMode === 'none' }">
            <input
              type="radio"
              name="project-location-mode"
              value="none"
              data-testid="project-location-none"
              :checked="locationMode === 'none'"
              :disabled="props.submitting"
              @change="setLocationMode('none')"
            />
            <span>还没有</span>
          </label>
          <label class="project-location-option" :class="{ active: locationMode === 'repo' }">
            <input
              type="radio"
              name="project-location-mode"
              value="repo"
              data-testid="project-location-repo"
              :checked="locationMode === 'repo'"
              :disabled="props.submitting"
              @change="setLocationMode('repo')"
            />
            <span>Git 仓库</span>
          </label>
          <label class="project-location-option" :class="{ active: locationMode === 'node' }">
            <input
              type="radio"
              name="project-location-mode"
              value="node"
              data-testid="project-location-node"
              :checked="locationMode === 'node'"
              :disabled="props.submitting"
              @change="setLocationMode('node')"
            />
            <span>机器上的目录</span>
          </label>
        </div>

        <div v-if="locationMode === 'repo'" class="project-location-fields" data-testid="project-location-repo-fields">
          <Field label="仓库地址" for-id="project-repo-url-input">
            <TextInput
              id="project-repo-url-input"
              v-model="repoUrl"
              data-testid="project-repo-url-input"
              placeholder="https://github.com/org/repo"
              autocomplete="off"
              :disabled="props.submitting"
            />
          </Field>
          <Field label="默认分支（可选）" for-id="project-default-branch-input">
            <TextInput
              id="project-default-branch-input"
              v-model="defaultBranch"
              data-testid="project-default-branch-input"
              placeholder="main"
              autocomplete="off"
              :disabled="props.submitting"
            />
          </Field>
        </div>

        <div v-if="locationMode === 'node'" class="project-location-fields" data-testid="project-location-node-fields">
          <Field label="机器" for-id="project-node-select">
            <SelectInput
              id="project-node-select"
              v-model="nodeId"
              data-testid="project-node-select"
              :disabled="props.submitting"
            >
              <option value="">选择机器</option>
              <option v-for="node in nodeOptions" :key="node.id" :value="node.id">
                {{ node.name }}{{ node.name && node.name !== node.id ? ` (${node.id})` : '' }}
              </option>
            </SelectInput>
          </Field>
          <Field label="目录" for-id="project-directory-input">
            <TextInput
              id="project-directory-input"
              v-model="directory"
              data-testid="project-directory-input"
              placeholder="/srv/apps/my-project"
              autocomplete="off"
              :disabled="props.submitting"
            />
          </Field>
        </div>
      </fieldset>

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
        >{{ props.submitting ? (isEdit ? '保存中…' : '创建中…') : (isEdit ? '保存' : '创建项目') }}</Button>
      </div>
    </form>
  </div>
</template>

<style scoped>
.project-dialog {
  align-content: start;
  width: min(520px, calc(100vw - 32px));
  max-height: calc(100vh - 48px);
  overflow-y: auto;
}
.project-dialog :deep(.field) {
  margin-bottom: 0;
}
.project-dialog :deep(.field-label) {
  font-size: var(--font-size-sm);
}
.project-location-fieldset {
  margin: 0;
  padding: 0;
  border: 0;
  min-width: 0;
}
.project-location-fieldset > legend {
  padding: 0;
  margin-bottom: var(--space-1-5);
  font-size: var(--font-size-sm);
  color: var(--muted);
}
.project-location-modes {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: var(--space-1-5);
}
.project-location-option {
  display: flex;
  align-items: center;
  gap: var(--space-1-5);
  min-width: 0;
  padding: var(--space-1-5) var(--space-2);
  border: 1px solid var(--hair-strong);
  border-radius: var(--radius-md);
  background: var(--sheet);
  font-size: var(--font-size-11-5);
  cursor: pointer;
}
.project-location-option.active {
  border-color: var(--copper);
  background: var(--sheet-2);
  color: var(--ink);
  font-weight: var(--font-weight-semibold);
}
.project-location-option input {
  margin: 0;
  accent-color: var(--copper);
}
.project-location-fields {
  display: grid;
  gap: var(--space-2-5);
  margin-top: var(--space-2-5);
  padding: var(--space-2-5);
  border: 1px solid var(--hair);
  border-radius: var(--radius-md);
  background: var(--sheet-2);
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
@media (max-width: 520px) {
  .project-location-modes {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
