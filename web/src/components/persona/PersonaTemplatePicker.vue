<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { errorMessage } from '../../api/client'
import type { PersonaTemplate } from '../../api/types'
import { sortPersonaTemplates, templateOriginLabel } from '../../lib/personaTemplates'
import { usePersonaTemplatesStore } from '../../stores/personaTemplates'
import Button from '../ui/Button.vue'
import SelectInput from '../ui/SelectInput.vue'
import Textarea from '../ui/Textarea.vue'
import TextInput from '../ui/TextInput.vue'

/**
 * M9 shared persona template picker: template select + optional "re-apply" +
 * "save as my template" dialog. Used by CreateLeaderDialog, Onboarding step 07
 * and LeaderConfig 02. The parent owns `modelValue` (provenance) and `prompt`
 * (the editable persona body); selecting a template emits `apply` so the
 * parent can fill the textarea.
 */
const props = withDefaults(
  defineProps<{
    /** Selected template id (provenance); '' = no template linked. */
    modelValue: string
    /** Current persona body, snapshotted when saving as a custom template. */
    prompt: string
    role?: string
    disabled?: boolean
    /** data-testid prefix → `${testId}-template-select`, `-save-template`, `-template-name`, ... */
    testId?: string
    /** Show the "从模板重新套用" button (LeaderConfig after edits). */
    showReapply?: boolean
    allowSave?: boolean
    /** When true, selecting a template does not emit `apply` (parent handles it). */
    manualApply?: boolean
  }>(),
  {
    role: 'leader',
    disabled: false,
    testId: 'persona',
    showReapply: false,
    allowSave: true,
    manualApply: false,
  },
)

const emit = defineEmits<{
  (e: 'update:modelValue', value: string): void
  (e: 'apply', template: PersonaTemplate): void
  (e: 'saved', template: PersonaTemplate): void
}>()

const store = usePersonaTemplatesStore()

const templates = computed(() => {
  const role = props.role || 'leader'
  return sortPersonaTemplates(store.templates.filter((t) => (t.role || 'leader') === role && t.enabled))
})
const current = computed(() => templates.value.find((t) => t.id === props.modelValue))
/** Current provenance value not present in the enabled list (none/deleted/disabled). */
const specialValue = computed<{ value: string; label: string } | null>(() => {
  if (!props.modelValue || current.value) return null
  if (props.modelValue === 'none') return { value: 'none', label: '无人物模板（none）' }
  const known = store.byId.get(props.modelValue)
  if (known) return { value: known.id, label: `${known.name}（已停用）` }
  return { value: props.modelValue, label: `模板不可用（${props.modelValue}）` }
})

const showLoadError = computed(
  () => store.available === false || (!store.loaded && Boolean(store.error)),
)
const showEmptyTemplates = computed(
  () => store.loaded && store.available !== false && templates.value.length === 0,
)

function onSelect(value: string | number): void {
  const id = String(value ?? '')
  saveHint.value = ''
  emit('update:modelValue', id)
  if (!id || props.manualApply) return
  const template = templates.value.find((t) => t.id === id)
  if (template) emit('apply', template)
}

function reapply(): void {
  if (props.disabled) return
  if (current.value) emit('apply', current.value)
}

/* ----------------------------- save-as dialog ---------------------------- */

const saveOpen = ref(false)
const saveName = ref('')
const saveDesc = ref('')
const saveError = ref('')
const saveHint = ref('')

function openSave(): void {
  if (props.disabled) return
  saveError.value = ''
  saveName.value = current.value ? `${current.value.name}（我的版本）` : '我的 Leader 人格'
  saveDesc.value = current.value?.description ?? ''
  saveOpen.value = true
}

function closeSave(): void {
  if (store.saving) return
  saveOpen.value = false
  saveError.value = ''
}

async function submitSave(): Promise<void> {
  if (store.saving) return
  saveError.value = ''
  const name = saveName.value.trim()
  const body = props.prompt.trim()
  if (!name) {
    saveError.value = '请填写模板名称。'
    return
  }
  if (!body) {
    saveError.value = '当前人格内容为空，无法另存为模板。请先填写人格内容。'
    return
  }
  try {
    const created = await store.create({
      name,
      description: saveDesc.value.trim(),
      body,
      role: props.role || 'leader',
    })
    if (!created) {
      saveError.value = store.error || '保存模板失败。'
      return
    }
    emit('update:modelValue', created.id)
    emit('saved', created)
    saveHint.value = `已保存为我的模板「${created.name}」并选中。`
    saveOpen.value = false
  } catch (cause) {
    saveError.value = errorMessage(cause)
  }
}

onMounted(() => {
  if (!store.loaded && !store.loading) void store.load()
})
</script>

<template>
  <div class="persona-picker" :data-testid="`${props.testId}-template-picker`">
    <div class="persona-picker-row">
      <SelectInput
        :model-value="props.modelValue"
        :disabled="props.disabled || !templates.length"
        :data-testid="`${props.testId}-template-select`"
        :aria-label="'人物模板'"
        @update:model-value="onSelect"
      >
        <option v-if="!templates.length" value="">{{ showLoadError ? '模板暂不可用' : '暂无可用模板' }}</option>
        <option v-else value="">不关联模板（使用当前人格）</option>
        <option v-for="template in templates" :key="template.id" :value="template.id">
          {{ template.name }} · {{ templateOriginLabel(template) }}
        </option>
        <option v-if="specialValue" :value="specialValue.value">{{ specialValue.label }}</option>
      </SelectInput>
      <Button
        v-if="props.showReapply"
        size="sm"
        variant="quiet"
        :disabled="props.disabled || !current"
        :data-testid="`${props.testId}-template-apply`"
        :on-click="reapply"
      >从模板重新套用</Button>
      <Button
        v-if="props.allowSave"
        size="sm"
        :disabled="props.disabled"
        :data-testid="`${props.testId}-save-template`"
        :on-click="openSave"
      >另存为我的模板</Button>
    </div>

    <p
      v-if="current?.description"
      class="persona-picker-desc"
      :data-testid="`${props.testId}-template-desc`"
    >{{ current.description }}</p>
    <p v-else-if="showEmptyTemplates" class="persona-picker-meta" :data-testid="`${props.testId}-template-empty`">
      暂无可用人物模板；不选模板时由后端默认人格回退。可先填写人格后另存为我的模板。
    </p>
    <p v-else-if="current" class="persona-picker-meta">
      {{ templateOriginLabel(current) }}模板 · <span class="mono">{{ current.id }}</span>{{ current.builtin ? ' · 只读' : '' }}
    </p>
    <p v-if="showLoadError" class="persona-picker-error" role="alert" :data-testid="`${props.testId}-template-error`">
      人物模板暂不可用：{{ store.error || '请稍后重试' }}
      <button type="button" class="persona-picker-link" :disabled="store.loading" @click="store.load(true)">重试</button>
    </p>
    <p v-if="saveHint" class="persona-picker-hint" role="status" :data-testid="`${props.testId}-template-saved`">
      {{ saveHint }}
    </p>

    <Teleport to="body">
      <div v-if="saveOpen" class="persona-save-backdrop" @click.self="closeSave">
        <form
          class="persona-save-dialog"
          role="dialog"
          aria-modal="true"
          aria-label="另存为我的模板"
          :data-testid="`${props.testId}-template-save-dialog`"
          @submit.prevent="submitSave"
        >
          <div class="persona-save-head">
            <div>
              <div class="kicker">PERSONA TEMPLATE</div>
              <h3>另存为我的模板</h3>
            </div>
            <button type="button" class="persona-save-close" aria-label="关闭" :disabled="store.saving" @click="closeSave">×</button>
          </div>
          <p class="persona-save-note">
            把当前人格正文复制成一个自定义模板，后续创建或配置 Leader 时可再选用；模板以后修改不会联动已有 Leader。
          </p>
          <label class="field">
            <span class="field-label">模板名称</span>
            <TextInput
              v-model="saveName"
              :data-testid="`${props.testId}-template-name`"
              maxlength="120"
              placeholder="例如：我的设计型 Leader"
              autocomplete="off"
              :disabled="store.saving"
            />
          </label>
          <label class="field">
            <span class="field-label">说明（可选）</span>
            <Textarea
              v-model="saveDesc"
              :data-testid="`${props.testId}-template-desc-input`"
              rows="2"
              maxlength="500"
              placeholder="一句话说明这套人格适合什么场景"
              :disabled="store.saving"
            />
          </label>
          <label class="field">
            <span class="field-label">人格正文（来自当前输入框）</span>
            <textarea
              class="textarea ui-control ui-control--textarea"
              :data-testid="`${props.testId}-template-body`"
              rows="5"
              :value="props.prompt"
              readonly
            ></textarea>
          </label>
          <p v-if="saveError" class="persona-save-error" role="alert" :data-testid="`${props.testId}-template-save-error`">
            {{ saveError }}
          </p>
          <div class="persona-save-actions">
            <Button type="button" :disabled="store.saving" :on-click="closeSave">取消</Button>
            <Button
              type="submit"
              variant="solid"
              :loading="store.saving"
              :data-testid="`${props.testId}-template-save-confirm`"
            >保存并选中</Button>
          </div>
        </form>
      </div>
    </Teleport>
  </div>
</template>

<style scoped>
.persona-picker { display: grid; gap: var(--space-1-5); min-width: 0; }
.persona-picker-row { display: flex; align-items: center; gap: var(--space-1-5); flex-wrap: wrap; }
.persona-picker-row .select { flex: 1 1 200px; min-width: 0; }
.persona-picker-desc { margin: 0; font-size: 11px; line-height: 1.6; color: var(--ink-2); }
.persona-picker-meta { margin: 0; font-size: 10px; line-height: 1.6; color: var(--muted); }
.persona-picker-error { margin: 0; font-size: 11px; line-height: 1.6; color: var(--red); }
.persona-picker-hint { margin: 0; font-size: 11px; line-height: 1.6; color: var(--green); }
.persona-picker-link {
  border: 0;
  background: none;
  padding: 0;
  margin-left: var(--space-1);
  font-size: inherit;
  color: var(--copper-ink);
  text-decoration: underline;
  cursor: pointer;
}
.persona-save-backdrop {
  position: fixed;
  inset: 0;
  z-index: 140;
  display: grid;
  place-items: center;
  padding: var(--space-4);
  background: rgba(27, 26, 23, 0.42);
}
.persona-save-dialog {
  width: min(520px, 100%);
  max-height: calc(100vh - var(--space-8));
  overflow: auto;
  background: var(--sheet);
  border: 1px solid var(--hair-strong);
  border-radius: 12px;
  padding: var(--space-5);
  display: grid;
  gap: var(--space-3);
  box-shadow: 0 24px 60px -28px rgba(0, 0, 0, 0.45);
}
.persona-save-head { display: flex; align-items: flex-start; justify-content: space-between; gap: var(--space-4); }
.persona-save-head h3 { font-family: var(--serif); font-size: 22px; font-weight: 500; margin-top: var(--space-1); }
.persona-save-close { border: 0; background: none; color: var(--muted); font-size: 22px; line-height: 1; }
.persona-save-note { margin: 0; font-size: 11px; line-height: 1.6; color: var(--muted); }
.persona-save-error { margin: 0; font-size: 11px; line-height: 1.6; color: var(--red); }
.persona-save-actions { display: flex; justify-content: flex-end; gap: var(--space-1-5); }
@media (max-width: 720px) {
  .persona-save-backdrop { align-items: end; padding: 0; }
  .persona-save-dialog { width: 100%; border-radius: 14px 14px 0 0; padding: var(--space-5) var(--space-4) calc(var(--space-5) + var(--safe-bottom)); }
}
</style>
