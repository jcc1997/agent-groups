<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { errorMessage } from '../../api/client'
import type { PersonaTemplate } from '../../api/types'
import { fixedLayerText, isBuiltinTemplate } from '../../lib/personaTemplates'
import { useAgentsStore } from '../../stores/agents'
import { useEventsStore } from '../../stores/events'
import { useMetaStore } from '../../stores/meta'
import { usePersonaTemplatesStore } from '../../stores/personaTemplates'
import { useUiStore } from '../../stores/ui'
import Button from '../ui/Button.vue'
import EmptyState from '../ui/EmptyState.vue'
import ErrorBanner from '../ui/ErrorBanner.vue'
import SelectInput from '../ui/SelectInput.vue'
import Skeleton from '../ui/Skeleton.vue'
import Tag from '../ui/Tag.vue'
import PersonaTemplateEditorDialog from './PersonaTemplateEditorDialog.vue'

/**
 * M9/prompt-v10 Settings → 04 提示词.
 *  - Fixed layers (commonPrompt / rolePrompt per role / hard rules) are
 *    read-only and always injected; no editable global role prompts remain.
 *  - Default CoS / Niuma personas are read-only fallbacks from /meta.
 *  - Leader persona template library: builtin read-only, custom create/edit/delete.
 */
const props = defineProps<{ onNavigate: (path: string) => void }>()

const meta = useMetaStore()
const events = useEventsStore()
const store = usePersonaTemplatesStore()
const agents = useAgentsStore()
const ui = useUiStore()

const fixed = computed(() => meta.meta?.promptDefaults)
const promptVersion = computed(() => fixed.value?.promptVersion || '')
const commonPromptText = computed(() => fixedLayerText('commonPrompt', fixed.value, null))
const rolePromptSegments = computed(() => {
  const defaults = fixed.value
  if (!defaults) return []
  return [
    { key: 'cos', label: 'CoS', text: (defaults.cosPrompt ?? '').trim() },
    { key: 'leader', label: 'Leader', text: (defaults.leaderPrompt ?? '').trim() },
    { key: 'niuma', label: 'Niuma', text: (defaults.niumaPrompt ?? '').trim() },
  ].filter((segment) => segment.text)
})

const templates = computed(() => store.leaderTemplates)
const leaders = computed(() => agents.agents.filter((agent) => agent.role === 'leader'))

const editorOpen = ref(false)
const editing = ref<PersonaTemplate | null>(null)
const applyLeaderId = ref('')

function usageCount(template: PersonaTemplate): number {
  return agents.agents.filter(
    (agent) =>
      (agent.effectiveConfig?.personaTemplateId ?? agent.personaTemplateId) === template.id,
  ).length
}

function openCreate(): void {
  editing.value = null
  editorOpen.value = true
}

function openView(template: PersonaTemplate): void {
  editing.value = template
  editorOpen.value = true
}

function closeEditor(): void {
  editorOpen.value = false
  editing.value = null
}

function onSaved(template: PersonaTemplate): void {
  ui.toast(`模板「${template.name}」已保存`)
}

async function removeTemplate(template: PersonaTemplate): Promise<void> {
  if (isBuiltinTemplate(template) || store.deletingId) return
  const result = await ui.confirm({
    title: `删除模板「${template.name}」？`,
    body: '已创建的 Leader 保留自己的人格副本，不受影响；模板将从选择器中移除。',
    confirmLabel: '删除模板',
    danger: true,
    confirmTestId: 'prompt-template-delete-confirm',
    cancelTestId: 'prompt-template-delete-cancel',
  })
  if (!result.ok) return
  const ok = await store.remove(template.id)
  if (!ok) {
    ui.toast(`删除失败：${store.error || '未知错误'}`, 'error')
    return
  }
  ui.toast(`模板「${template.name}」已删除`)
}

function goToLeaderConfig(): void {
  if (!applyLeaderId.value) return
  props.onNavigate(`/agents/${encodeURIComponent(applyLeaderId.value)}`)
}

async function retryLoad(): Promise<void> {
  await Promise.all([store.load(true), agents.load()])
  if (store.error) ui.toast(`加载模板失败：${errorMessage(store.error)}`, 'error')
}

onMounted(() => {
  void meta.load()
  void store.load(true)
  void agents.load()
})

watch(
  () => events.resyncEpoch,
  (epoch) => {
    if (epoch) void store.load(true)
  },
)
</script>

<template>
  <div class="prompts-section" data-testid="prompts-section">
    <!-- 固定层（只读，可折叠） -->
    <div class="prompts-block prompts-fixed ui-card ui-card-padded" data-testid="prompt-fixed-layers">
      <div class="prompts-block-head">
        <div>
          <div class="kicker">FIXED LAYERS</div>
          <h3>固定提示词（只读）</h3>
        </div>
        <Tag data-testid="prompt-layer-version">{{ promptVersion || 'prompt-v1' }}</Tag>
      </div>
      <p class="prompt-note ui-hint">
        所有角色共享且始终注入：共同提示词 → 角色提示词 → 人格 → Skills → 硬规则。人格/模板不能覆盖或删除固定层；这里不再有可编辑的全局 role prompt。点击各块可展开查看正文。
      </p>
      <details class="prompt-layer ui-collapse" data-testid="prompt-layer-common">
        <summary class="prompt-layer-head"><span>共同提示词</span><Tag>产品固定</Tag></summary>
        <Skeleton v-if="meta.loading && !fixed" variant="text" :lines="2" test-id="prompt-fixed-common-loading" />
        <p v-else class="prompt-layer-body">{{ commonPromptText || '—' }}</p>
      </details>
      <details class="prompt-layer ui-collapse" data-testid="prompt-layer-role">
        <summary class="prompt-layer-head"><span>角色提示词</span><Tag>产品固定</Tag></summary>
        <Skeleton v-if="meta.loading && !fixed" variant="text" :lines="2" test-id="prompt-fixed-role-loading" />
        <template v-else>
          <div
            v-for="segment in rolePromptSegments"
            :key="segment.key"
            class="prompt-role-segment"
            :data-testid="`prompt-layer-role-${segment.key}`"
          >
            <span class="prompt-role-label"><Tag>{{ segment.label }}</Tag></span>
            <p>{{ segment.text }}</p>
          </div>
          <p v-if="!rolePromptSegments.length" class="prompt-layer-body">—</p>
        </template>
      </details>
      <details class="prompt-layer ui-collapse" data-testid="prompt-layer-hardrules">
        <summary class="prompt-layer-head"><span>硬规则</span><Tag>产品固定</Tag><Tag>最后注入</Tag></summary>
        <Skeleton v-if="meta.loading && !fixed" variant="text" :lines="2" test-id="prompt-fixed-hardrules-loading" />
        <p v-else class="prompt-layer-body">{{ fixed?.hardRules || '—' }}</p>
      </details>
    </div>

    <!-- 默认 CoS / Niuma 人格（只读） -->
    <div class="prompts-block ui-card ui-card-padded" data-testid="prompt-default-personas">
      <div class="prompts-block-head">
        <div>
          <div class="kicker">DEFAULT PERSONAS</div>
          <h3>默认人格（只读）</h3>
        </div>
      </div>
      <p class="prompt-note ui-hint">
        CoS / Niuma 没有模板库：这里是平台默认人格，个人人格在各自配置中单独编辑。
      </p>
      <div class="prompt-layer" data-testid="prompt-default-cos">
        <div class="prompt-layer-head"><span>默认 CoS 人格</span><Tag>兜底默认</Tag></div>
        <p>{{ fixed?.defaultCoSPersona || '—' }}</p>
        <p class="prompt-link-row">
          <button type="button" class="prompt-link" data-testid="prompt-open-cos" @click="props.onNavigate('/settings/cos')">
            去 Settings → CoS 编辑当前 CoS 人格 →
          </button>
        </p>
      </div>
      <div class="prompt-layer" data-testid="prompt-default-niuma">
        <div class="prompt-layer-head"><span>默认 Niuma 人格</span><Tag>兜底默认</Tag></div>
        <p>{{ fixed?.defaultNiumaPersona || '—' }}</p>
        <p class="prompt-link-note">Niuma 人格由 leader 在「Leader 配置 → 团队」中逐个配置；不继承 leader 人格。</p>
      </div>
    </div>

    <!-- Leader 人格模板库 -->
    <div class="prompts-block prompts-templates ui-card ui-card-padded" data-testid="prompt-template-library">
      <div class="prompts-block-head">
        <div>
          <div class="kicker">LEADER PERSONA TEMPLATES</div>
          <h3>Leader 人格模板库</h3>
        </div>
        <Button size="sm" variant="solid" data-testid="prompt-template-new" :on-click="openCreate">＋ 新建模板</Button>
      </div>
      <p class="prompt-note">
        内置模板只读；自定义模板可新建/编辑/删除。模板只是可复用的人格正文：创建或配置 Leader 时复制进该 Leader，之后修改模板不会联动已有 Leader。
      </p>

      <ErrorBanner
        v-if="store.available === false || (!store.loaded && store.error)"
        :message="store.available === false ? '人格模板 API 暂不可用。' : store.error"
        hint="请确认 hub 已升级到支持 persona_templates 的版本；模板加载失败不影响 Leader 使用已有 prompt。"
        :on-retry="retryLoad"
        test-id="prompt-template-error"
      />

      <Skeleton
        v-if="store.loading && !templates.length"
        variant="row"
        :count="2"
        test-id="prompt-template-loading"
      />
      <EmptyState
        v-else-if="store.loaded && !templates.length && store.available !== false"
        title="还没有人格模板"
        description="人格模板用来复用 Leader 的人格正文；点「＋ 新建模板」创建第一个模板，内置模板也会显示在列表里。"
        data-testid="prompt-template-empty"
      />
      <div v-else class="pt-list" data-testid="prompt-template-list">
        <article
          v-for="template in templates"
          :key="template.id"
          class="pt-row"
          data-testid="prompt-template-row"
          :data-template-id="template.id"
          :data-builtin="template.builtin ? 'true' : 'false'"
        >
          <div class="pt-row-main">
            <div class="pt-row-title">
              <b>{{ template.name }}</b>
              <span class="mono pt-id">{{ template.id }}</span>
              <Tag data-testid="prompt-template-origin">{{ isBuiltinTemplate(template) ? '内置 · 只读' : '自定义' }}</Tag>
              <Tag v-if="!template.enabled">已停用</Tag>
              <Tag v-if="usageCount(template)">用于 {{ usageCount(template) }} 个 leader</Tag>
            </div>
            <p v-if="template.description" class="pt-row-desc">{{ template.description }}</p>
            <details class="pt-row-body">
              <summary>查看人格正文</summary>
              <pre>{{ template.body }}</pre>
            </details>
          </div>
          <div class="pt-row-actions">
            <Button
              v-if="isBuiltinTemplate(template)"
              size="sm"
              variant="quiet"
              data-testid="prompt-template-view"
              :data-template-id="template.id"
              :on-click="() => openView(template)"
            >查看</Button>
            <template v-else>
              <Button
                size="sm"
                data-testid="prompt-template-edit"
                :data-template-id="template.id"
                :on-click="() => openView(template)"
              >编辑</Button>
              <Button
                size="sm"
                variant="quiet"
                data-testid="prompt-template-delete"
                :data-template-id="template.id"
                :loading="store.deletingId === template.id"
                :on-click="() => removeTemplate(template)"
              >删除</Button>
            </template>
          </div>
        </article>
      </div>

      <div class="prompts-apply" data-testid="prompt-template-apply">
        <div class="prompts-apply-copy">
          <span class="field-label">把模板套用到 Leader</span>
          <p class="prompt-note">
            选择 Leader 打开配置 → 02 提示词 → 选择模板并确认/修改人格正文后保存。选择模板不会自动覆盖已有 Leader。
          </p>
        </div>
        <div class="prompts-apply-row">
          <SelectInput
            v-model="applyLeaderId"
            data-testid="prompt-template-apply-leader-select"
            aria-label="选择要套用模板的 Leader"
            :disabled="!leaders.length"
          >
            <option value="">{{ leaders.length ? '选择 Leader…' : '还没有 Leader' }}</option>
            <option v-for="leader in leaders" :key="leader.id" :value="leader.id">
              {{ leader.name }} · {{ leader.id }}
            </option>
          </SelectInput>
          <Button
            size="sm"
            data-testid="prompt-template-apply-open"
            :disabled="!applyLeaderId"
            :on-click="goToLeaderConfig"
          >打开 Leader 配置</Button>
        </div>
      </div>
    </div>

    <PersonaTemplateEditorDialog
      v-if="editorOpen"
      :template="editing"
      :on-close="closeEditor"
      :on-saved="onSaved"
    />
  </div>
</template>

<style scoped>
.prompts-section { display: grid; gap: var(--space-4); }
.prompts-block { display: grid; gap: var(--space-2-5); align-content: start; }
.prompts-block-head { display: flex; align-items: flex-start; justify-content: space-between; gap: var(--space-3); flex-wrap: wrap; }
.prompts-block-head h3 { font-family: var(--serif); font-size: var(--font-size-2xl); font-weight: var(--font-weight-medium); line-height: var(--line-height-1-3); margin: 0; color: var(--ink); }
.kicker { font-family: var(--mono); font-size: var(--font-size-8); letter-spacing: .1em; color: var(--muted); }
.prompt-note { margin: 0; font-size: var(--font-size-sm); line-height: var(--line-height-1-65); color: var(--muted); }
.prompt-layer p { white-space: pre-wrap; overflow-wrap: anywhere; }
.prompt-role-segment { display: grid; gap: var(--space-1); margin-top: var(--space-2); }
.prompt-role-label { display: flex; }
.prompt-default-personas { display: grid; gap: var(--space-2); }
.prompt-link-row { margin-top: var(--space-2) !important; }
.prompt-link {
  border: 0;
  background: none;
  padding: 0;
  font: inherit;
  font-size: var(--font-size-sm);
  color: var(--copper-ink);
  text-decoration: underline;
  cursor: pointer;
}
.prompt-link-note { margin-top: var(--space-1-5) !important; font-size: var(--font-size-10-5); color: var(--muted); }
.pt-list { display: grid; gap: var(--space-1-5); }
.pt-row {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  gap: var(--space-3);
  align-items: start;
  border: 1px solid var(--hair);
  border-radius: var(--radius-lg);
  padding: var(--space-2-5) var(--space-3);
  background: var(--sheet);
}
.pt-row-main { min-width: 0; display: grid; gap: var(--space-1); }
.pt-row-title { display: flex; align-items: center; gap: var(--space-1-5); flex-wrap: wrap; font-size: var(--font-size-12-5); }
.pt-id { font-size: var(--font-size-8-5); color: var(--muted); }
.pt-row-desc { margin: 0; font-size: var(--font-size-sm); line-height: var(--line-height-relaxed); color: var(--ink-2); }
.pt-row-body summary { cursor: pointer; font-size: var(--font-size-10-5); color: var(--muted); }
.pt-row-body pre {
  margin: var(--space-1-5) 0 0;
  padding: var(--space-2) var(--space-2-5);
  border: 1px solid var(--hair);
  border-radius: var(--radius-md);
  background: var(--sheet-2);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  font-family: inherit;
  font-size: var(--font-size-sm);
  line-height: var(--line-height-1-65);
  color: var(--ink-2);
}
.pt-row-actions { display: flex; gap: var(--space-1); flex-wrap: wrap; justify-content: flex-end; }
.prompts-apply {
  margin-top: var(--space-1);
  display: grid;
  gap: var(--space-1-5);
  border: 1px dashed var(--hair-strong);
  border-radius: var(--radius-lg);
  padding: var(--space-2-5) var(--space-3);
  background: var(--sheet-2);
}
.prompts-apply-copy { display: grid; gap: var(--space-0-5); }
.prompts-apply-row { display: flex; gap: var(--space-1-5); align-items: center; flex-wrap: wrap; }
.prompts-apply-row .select { flex: 1 1 200px; min-width: 0; }
@media (max-width: 720px) {
  .pt-row { grid-template-columns: 1fr; }
  .pt-row-actions { justify-content: flex-start; }
}

/* #125 M13: mobile meta font-size floor (<=720) */
@media (max-width: 720px) {
  .kicker,
  .prompt-link-note,
  .pt-id,
  .pt-row-body summary {
    font-size: 11px;
  }
}
</style>
