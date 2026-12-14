<script setup lang="ts">
import { computed, ref } from 'vue'
import type { Skill, SkillInput } from '../../api/types'
import { isValidSkillSlug } from '../../api/skills'
import { renderMarkdown } from '../../lib/markdown'
import { formatDateTime } from '../../lib/format'
import { useSkillsStore } from '../../stores/skills'
import { useUiStore } from '../../stores/ui'
import Button from '../ui/Button.vue'
import Field from '../ui/Field.vue'
import Switch from '../ui/Switch.vue'
import Textarea from '../ui/Textarea.vue'
import TextInput from '../ui/TextInput.vue'

const props = defineProps<{
  skill: Skill | null
  onClose: () => void
  onSaved: () => void
}>()

const store = useSkillsStore()
const ui = useUiStore()
const creating = !props.skill

const slug = ref(props.skill?.slug ?? 'my-skill')
const name = ref(props.skill?.name ?? '')
const description = ref(props.skill?.description ?? '')
const body = ref(props.skill?.body ?? '')
const enabled = ref(props.skill?.enabled ?? true)
const defaultSelected = ref(props.skill?.defaultSelected ?? false)
const previewMode = ref(false)
const error = ref('')

const previewHtml = computed(() => renderMarkdown(body.value))
const canSave = computed(
  () =>
    !store.saving &&
    Boolean(name.value.trim()) &&
    Boolean(body.value.trim()) &&
    isValidSkillSlug(slug.value),
)

function input(): SkillInput {
  return {
    slug: slug.value.trim(),
    name: name.value.trim(),
    description: description.value.trim(),
    body: body.value,
    defaultSelected: defaultSelected.value,
    enabled: enabled.value,
  }
}

async function save(): Promise<void> {
  error.value = ''
  if (!name.value.trim()) {
    error.value = '请填写名称。'
    return
  }
  if (!body.value.trim()) {
    error.value = '请填写正文（Markdown）。'
    return
  }
  if (!isValidSkillSlug(slug.value)) {
    error.value = 'slug 只允许小写字母/数字/连字符，例如 my-skill。'
    return
  }
  const saved = creating
    ? await store.create(input())
    : await store.update(props.skill!.id, input())
  if (!saved) {
    error.value = store.error || '保存失败，请重试。'
    return
  }
  ui.toast(creating ? 'skill 已创建' : 'skill 已保存')
  props.onSaved()
  props.onClose()
}

async function remove(): Promise<void> {
  if (!props.skill) return
  const result = await ui.confirm({
    title: `删除 skill「${props.skill.name}」？`,
    body: '删除后引用了该 id 的 agent 会跳过它（不会阻塞）；历史配置里仍可能保留旧 id。',
    confirmLabel: '删除',
    danger: true,
  })
  if (!result.ok) return
  const ok = await store.remove(props.skill.id)
  if (!ok) {
    error.value = store.error || '删除失败，请重试。'
    return
  }
  ui.toast('skill 已删除')
  props.onSaved()
  props.onClose()
}
</script>

<template>
  <div class="create-backdrop" @click.self="props.onClose">
    <form class="create-dialog skill-dialog" data-testid="skill-editor" @submit.prevent="save">
      <div class="create-dialog-head">
        <div>
          <div class="kicker">SKILL REPOSITORY</div>
          <h2>{{ creating ? '新建 skill' : '编辑 skill' }}</h2>
        </div>
        <button type="button" class="create-close" aria-label="关闭" @click="props.onClose">×</button>
      </div>

      <div class="skill-flags">
        <span class="field-label">启用</span>
        <Switch v-model="enabled" data-testid="skill-enabled" />
        <span class="field-label">创建 leader 时默认选中</span>
        <Switch v-model="defaultSelected" data-testid="skill-default" />
      </div>

      <div class="form-grid">
        <Field label="slug">
          <TextInput v-model="slug" class="mono" data-testid="skill-slug-input" placeholder="my-skill" autocomplete="off" />
        </Field>
        <Field label="名称">
          <TextInput v-model="name" data-testid="skill-name-input" placeholder="例如：回归测试清单" />
        </Field>
      </div>
      <Field label="描述">
        <TextInput v-model="description" data-testid="skill-description-input" placeholder="列表里展示的摘要（可留空）" />
      </Field>

      <div class="skill-body-block">
        <div class="skill-body-head">
          <span class="field-label">正文（Markdown）</span>
          <div class="skill-body-tabs">
            <button type="button" class="skill-body-tab" :class="{ active: !previewMode }" data-testid="skill-edit-toggle" @click="previewMode = false">编辑</button>
            <button type="button" class="skill-body-tab" :class="{ active: previewMode }" data-testid="skill-preview-toggle" @click="previewMode = true">预览</button>
          </div>
        </div>
        <Textarea v-if="!previewMode" v-model="body" class="skill-body-input" data-testid="skill-body-input" rows="10" placeholder="# 标题&#10;&#10;- 要点&#10;- 代码示例：`go test ./...`" />
        <div v-else class="skill-preview markdown-preview" data-testid="skill-preview" v-html="previewHtml"></div>
      </div>

      <p v-if="error" class="skill-error" data-testid="skill-editor-error" role="alert">{{ error }}</p>
      <div class="skill-meta mono">
        <span v-if="props.skill?.createdByKind">创建者：{{ props.skill.createdByKind }}{{ props.skill.createdBy ? ` · ${props.skill.createdBy}` : '' }}</span>
        <span v-if="props.skill?.createdAt">创建：{{ formatDateTime(props.skill.createdAt) }}</span>
        <span v-if="props.skill?.updatedAt">更新：{{ formatDateTime(props.skill.updatedAt) }}</span>
      </div>

      <div class="create-actions">
        <Button v-if="!creating" type="button" variant="quiet" data-testid="skill-delete" :loading="store.deletingId === props.skill?.id" :on-click="remove">
          删除
        </Button>
        <span class="skill-spacer"></span>
        <Button type="button" data-testid="skill-cancel" :on-click="props.onClose">取消</Button>
        <Button type="submit" variant="solid" data-testid="skill-save" :disabled="!canSave" :loading="store.saving">
          {{ creating ? '创建' : '保存' }}
        </Button>
      </div>
    </form>
  </div>
</template>

<style scoped>
.skill-dialog { width: min(720px, 100%); overflow-y: auto; }
.skill-flags { display: flex; align-items: center; gap: var(--space-2); flex-wrap: wrap; }
.skill-body-block { display: grid; gap: var(--space-1-5); }
.skill-body-head { display: flex; align-items: center; justify-content: space-between; gap: var(--space-2); }
.skill-body-tabs { display: flex; gap: var(--space-1); }
.skill-body-tab { border: 1px solid var(--hair); background: var(--sheet); color: var(--muted); border-radius: 4px; font-size: 10px; padding: 2px 8px; }
.skill-body-tab.active { border-color: var(--copper); color: var(--copper); background: var(--sheet-2); }
.skill-body-input { font-family: var(--mono); font-size: 11.5px; line-height: 1.65; min-height: 220px; }
.skill-preview { min-height: 220px; padding: var(--space-2) var(--space-2-5); border: 1px solid var(--hair); border-radius: 6px; background: var(--sheet); font-size: 12px; line-height: 1.7; overflow-wrap: anywhere; }
.skill-preview :deep(h1), .skill-preview :deep(h2), .skill-preview :deep(h3) { font-family: var(--serif); font-weight: 500; margin: var(--space-2) 0 var(--space-1); }
.skill-preview :deep(h1) { font-size: 18px; }
.skill-preview :deep(h2) { font-size: 16px; }
.skill-preview :deep(h3) { font-size: 14px; }
.skill-preview :deep(p) { margin: var(--space-1) 0; }
.skill-preview :deep(ul), .skill-preview :deep(ol) { margin: var(--space-1) 0; padding-left: var(--space-4-5); }
.skill-preview :deep(pre) { background: var(--sheet-2); border: 1px solid var(--hair); border-radius: 6px; padding: var(--space-2); overflow-x: auto; }
.skill-preview :deep(code) { font-family: var(--mono); font-size: 11px; background: var(--sheet-2); padding: 0 3px; border-radius: 3px; }
.skill-error { color: var(--red); font-size: 11px; }
.skill-meta { display: flex; gap: var(--space-2-5); flex-wrap: wrap; font-size: 8.5px; color: var(--muted); }
.skill-spacer { flex: 1; }
</style>
