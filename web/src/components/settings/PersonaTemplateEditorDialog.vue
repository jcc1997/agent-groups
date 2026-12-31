<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { errorMessage } from '../../api/client'
import type { PersonaTemplate } from '../../api/types'
import { isBuiltinTemplate } from '../../lib/personaTemplates'
import { usePersonaTemplatesStore } from '../../stores/personaTemplates'
import Button from '../ui/Button.vue'
import Switch from '../ui/Switch.vue'
import Textarea from '../ui/Textarea.vue'
import TextInput from '../ui/TextInput.vue'

/**
 * M9 Settings → 05 template library editor. Builtin templates are read-only
 * (view only); custom templates can be created / edited / enabled.
 * `template === null` opens the "new leader persona template" form.
 */
const props = defineProps<{
  template: PersonaTemplate | null
  onClose: () => void
  onSaved: (template: PersonaTemplate) => void
}>()

const store = usePersonaTemplatesStore()
const readonly = computed(() => (props.template ? isBuiltinTemplate(props.template) : false))
const isNew = computed(() => props.template === null)

const name = ref(props.template?.name ?? '')
const description = ref(props.template?.description ?? '')
const body = ref(props.template?.body ?? '')
const enabled = ref(props.template?.enabled !== false)
const error = ref('')

const canSave = computed(
  () => !readonly.value && !store.saving && name.value.trim().length > 0 && body.value.trim().length > 0,
)

function onKeydown(event: KeyboardEvent): void {
  if (event.key !== 'Escape' || store.saving) return
  event.preventDefault()
  props.onClose()
}

async function submit(): Promise<void> {
  if (readonly.value || store.saving) return
  error.value = ''
  const trimmedName = name.value.trim()
  const trimmedBody = body.value.trim()
  if (!trimmedName) {
    error.value = '请填写模板名称。'
    return
  }
  if (!trimmedBody) {
    error.value = '请填写人格正文。'
    return
  }
  try {
    let saved: PersonaTemplate | undefined
    if (props.template) {
      saved = await store.update(props.template.id, {
        name: trimmedName,
        description: description.value.trim(),
        body: trimmedBody,
        enabled: enabled.value,
      })
    } else {
      saved = await store.create({
        name: trimmedName,
        description: description.value.trim(),
        body: trimmedBody,
        role: 'leader',
      })
    }
    if (!saved) {
      error.value = store.error || '保存模板失败。'
      return
    }
    props.onSaved(saved)
    props.onClose()
  } catch (cause) {
    error.value = errorMessage(cause)
  }
}

onMounted(() => {
  window.addEventListener('keydown', onKeydown)
})
onBeforeUnmount(() => {
  window.removeEventListener('keydown', onKeydown)
})
</script>

<template>
  <div class="pt-editor-backdrop" @click.self="props.onClose">
    <form
      class="pt-editor-dialog"
      role="dialog"
      aria-modal="true"
      :aria-label="readonly ? '查看人格模板' : isNew ? '新建人格模板' : '编辑人格模板'"
      data-testid="persona-template-editor"
      :data-readonly="readonly ? 'true' : 'false'"
      @submit.prevent="submit"
    >
      <div class="pt-editor-head">
        <div>
          <div class="kicker">LEADER PERSONA</div>
          <h2>{{ readonly ? '查看模板（内置只读）' : isNew ? '新建 Leader 人格模板' : '编辑 Leader 人格模板' }}</h2>
        </div>
        <button type="button" class="pt-editor-close" aria-label="关闭" :disabled="store.saving" @click="props.onClose">×</button>
      </div>
      <p v-if="readonly" class="pt-editor-note" data-testid="persona-template-editor-readonly-note">
        平台内置模板只读，不能修改或删除；可以复制正文后“另存为我的模板”。
      </p>
      <p v-else class="pt-editor-note">
        模板只用于预填 Leader 人格并记录来源；之后修改模板不会联动已创建的 Leader（需在 Leader 配置里“从模板重新套用”）。
      </p>

      <label class="field">
        <span class="field-label">模板名称</span>
        <TextInput
          v-model="name"
          data-testid="persona-template-editor-name"
          maxlength="120"
          placeholder="例如：我的设计型 Leader"
          autocomplete="off"
          :disabled="readonly || store.saving"
        />
      </label>
      <label class="field">
        <span class="field-label">说明（模板选择器显示）</span>
        <Textarea
          v-model="description"
          data-testid="persona-template-editor-description"
          rows="2"
          maxlength="500"
          placeholder="一句话说明这套人格适合什么场景"
          :disabled="readonly || store.saving"
        />
      </label>
      <label class="field">
        <span class="field-label">人格正文</span>
        <Textarea
          v-model="body"
          data-testid="persona-template-editor-body"
          rows="10"
          placeholder="第一人称人物设定：背景、审美、判断、口吻与底线；不要复述固定流程或工具硬规则。"
          :disabled="readonly || store.saving"
        />
      </label>
      <div v-if="!isNew && !readonly" class="pt-editor-toggle">
        <span>在模板选择器中启用</span>
        <Switch v-model="enabled" data-testid="persona-template-editor-enabled" aria-label="启用模板" />
      </div>
      <p v-if="props.template && !readonly" class="pt-editor-meta mono">
        {{ props.template.id }} · 更新于 {{ props.template.updatedAt || '—' }}
      </p>

      <p v-if="error" class="pt-editor-error" role="alert" data-testid="persona-template-editor-error">{{ error }}</p>

      <div class="pt-editor-actions">
        <Button type="button" :disabled="store.saving" data-testid="persona-template-editor-cancel" :on-click="props.onClose">
          {{ readonly ? '关闭' : '取消' }}
        </Button>
        <Button
          v-if="!readonly"
          type="submit"
          variant="solid"
          data-testid="persona-template-editor-save"
          :disabled="!canSave"
          :loading="store.saving"
        >{{ isNew ? '创建模板' : '保存模板' }}</Button>
      </div>
    </form>
  </div>
</template>

<style scoped>
.pt-editor-backdrop {
  position: fixed;
  inset: 0;
  z-index: 130;
  display: grid;
  place-items: center;
  padding: var(--space-4);
  background: rgba(27, 26, 23, 0.42);
}
.pt-editor-dialog {
  width: min(640px, 100%);
  max-height: calc(100vh - var(--space-8));
  overflow: auto;
  background: var(--sheet);
  border: 1px solid var(--hair-strong);
  border-radius: var(--radius-2xl);
  padding: var(--space-5);
  display: grid;
  gap: var(--space-3);
  box-shadow: 0 24px 60px -28px rgba(0, 0, 0, 0.45);
}
.pt-editor-head { display: flex; align-items: flex-start; justify-content: space-between; gap: var(--space-4); }
.pt-editor-head h2 { font-family: var(--serif); font-size: var(--font-size-24); font-weight: var(--font-weight-medium); margin-top: var(--space-1); }
.pt-editor-close { border: 0; background: none; color: var(--muted); font-size: var(--font-size-22); line-height: var(--line-height-1); }
.pt-editor-note { margin: 0; font-size: var(--font-size-sm); line-height: var(--line-height-relaxed); color: var(--muted); }
.pt-editor-toggle { display: flex; align-items: center; justify-content: space-between; gap: var(--space-3); font-size: var(--font-size-md); }
.pt-editor-meta { margin: 0; font-size: var(--font-size-2xs); color: var(--muted); }
.pt-editor-error { margin: 0; font-size: var(--font-size-sm); line-height: var(--line-height-relaxed); color: var(--red); }
.pt-editor-actions { display: flex; justify-content: flex-end; gap: var(--space-1-5); }
@media (max-width: 720px) {
  .pt-editor-backdrop { align-items: end; padding: 0; }
  .pt-editor-dialog { width: 100%; border-radius: var(--radius-14) var(--radius-14) 0 0; padding: var(--space-5) var(--space-4) calc(var(--space-5) + var(--safe-bottom, 0px)); }
}
</style>
