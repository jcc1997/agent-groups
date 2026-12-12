<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import type { Skill, SkillInput } from '../../api/types'
import { isValidSkillSlug } from '../../api/skills'
import { renderMarkdown } from '../../lib/markdown'
import { formatDateTime } from '../../lib/format'
import { useSkillsStore } from '../../stores/skills'
import { useUiStore } from '../../stores/ui'
import Button from '../ui/Button.vue'
import EmptyState from '../ui/EmptyState.vue'
import ErrorBanner from '../ui/ErrorBanner.vue'
import Field from '../ui/Field.vue'
import Tag from '../ui/Tag.vue'

/**
 * Settings → Skills 仓库（contract §7）：
 * 共享仓库的列表 + 搜索 + 新建/编辑（Markdown 编辑/预览）+ 启用/默认开关 + 删除。
 * 没有 leader 选择器；leader/niuma 只是从该仓库勾选条目。
 */
const store = useSkillsStore()
const ui = useUiStore()

const selectedId = ref('')
const creating = ref(false)
const previewMode = ref(false)
const formError = ref('')
const savedHint = ref('')

const slug = ref('')
const name = ref('')
const description = ref('')
const body = ref('')
const enabled = ref(true)
const defaultSelected = ref(false)

const list = computed(() => store.filtered)
const current = computed<Skill | undefined>(() =>
  creating.value ? undefined : store.byId.get(selectedId.value),
)

const previewHtml = computed(() => renderMarkdown(body.value))
const editing = computed(() => creating.value || Boolean(selectedId.value))
const canSave = computed(
  () =>
    !store.saving &&
    Boolean(name.value.trim()) &&
    Boolean(body.value.trim()) &&
    (creating.value ? isValidSkillSlug(slug.value) : true),
)

function resetForm(): void {
  slug.value = ''
  name.value = ''
  description.value = ''
  body.value = ''
  enabled.value = true
  defaultSelected.value = false
  previewMode.value = false
  formError.value = ''
  savedHint.value = ''
}

function fillForm(skill: Skill): void {
  slug.value = skill.slug || skill.id
  name.value = skill.name
  description.value = skill.description
  body.value = skill.body
  enabled.value = skill.enabled
  defaultSelected.value = skill.defaultSelected
  previewMode.value = false
  formError.value = ''
  savedHint.value = ''
}

function selectSkill(skill: Skill): void {
  creating.value = false
  selectedId.value = skill.id
  fillForm(skill)
}

function startCreate(): void {
  creating.value = true
  selectedId.value = ''
  resetForm()
  slug.value = 'my-skill'
}

function cancelEdit(): void {
  formError.value = ''
  savedHint.value = ''
  if (creating.value) {
    creating.value = false
    resetForm()
    selectedId.value = ''
    return
  }
  const skill = current.value
  if (skill) fillForm(skill)
}

function toggleEnabled(): void {
  enabled.value = !enabled.value
}

function toggleDefault(): void {
  defaultSelected.value = !defaultSelected.value
}

function buildInput(): SkillInput {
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
  formError.value = ''
  savedHint.value = ''
  if (!name.value.trim()) {
    formError.value = '请填写名称。'
    return
  }
  if (!body.value.trim()) {
    formError.value = '请填写正文（Markdown）。'
    return
  }
  if (creating.value && !isValidSkillSlug(slug.value)) {
    formError.value = 'slug 只允许小写字母/数字/连字符，例如 my-skill。'
    return
  }
  const skill = creating.value
    ? await store.create(buildInput())
    : await store.update(selectedId.value, buildInput())
  if (!skill) {
    formError.value = store.error || '保存失败，请重试。'
    return
  }
  creating.value = false
  selectedId.value = skill.id
  fillForm(skill)
  savedHint.value = '已保存。引用该 skill 的 agent 在下次 prompt 解析时生效。'
  ui.toast('skill 已保存')
}

async function remove(): Promise<void> {
  const skill = current.value
  if (!skill) return
  const result = await ui.confirm({
    title: `删除 skill「${skill.name}」？`,
    body: '删除后引用了该 id 的 agent 会跳过它（不会阻塞）；历史配置里仍可能保留旧 id。',
    confirmLabel: '删除',
    danger: true,
  })
  if (!result.ok) return
  const ok = await store.remove(skill.id)
  if (!ok) {
    formError.value = store.error || '删除失败，请重试。'
    return
  }
  creating.value = false
  selectedId.value = ''
  resetForm()
  ui.toast('skill 已删除')
}

async function retryLoad(): Promise<void> {
  await store.load(true)
}

onMounted(async () => {
  const skills = await store.load(true)
  if (!creating.value && !selectedId.value && skills.length && !selectedId.value) {
    selectSkill(skills[0])
  }
})

watch(
  () => store.skills,
  (skills) => {
    if (selectedId.value && !skills.some((skill) => skill.id === selectedId.value)) {
      selectedId.value = ''
    }
  },
)

function availabilityText(): string {
  if (store.available === false) return store.error || 'Skills 仓库暂不可用。'
  return store.error || '加载失败，请重试。'
}
</script>

<template>
  <div class="skills-repo" data-testid="skills-repo">
    <header class="skills-repo-head">
      <div>
        <div class="kicker">共享技能仓库</div>
        <h3 class="skills-repo-title">Skills 仓库</h3>
      </div>
      <div class="skills-repo-actions">
        <Button size="sm" data-testid="skills-refresh" :loading="store.loading" :on-click="retryLoad">刷新</Button>
        <Button size="sm" variant="solid" data-testid="skills-add" :disabled="store.available === false" :on-click="startCreate">
          ＋ 新建 skill
        </Button>
      </div>
    </header>

    <ErrorBanner
      v-if="store.available === false || store.error"
      :message="availabilityText()"
      hint="请稍后重试。"
      :on-retry="retryLoad"
      testId="skills-unavailable"
    />

    <div class="skills-repo-body">
      <aside class="skills-repo-list-pane">
        <label class="field skills-search-field">
          <span class="field-label">搜索</span>
          <input
            v-model="store.query"
            class="input"
            type="search"
            data-testid="skills-search"
            placeholder="按名称 / id / 描述过滤"
          />
        </label>
        <div v-if="store.loading && !list.length" class="setup-skeleton" aria-hidden="true">
          <div class="skeleton-line"></div>
          <div class="skeleton-line short"></div>
        </div>
        <EmptyState
          v-else-if="!list.length"
          data-testid="skills-empty"
          title="还没有 skill"
          description="新建第一条 skill。"
        />
        <div v-else class="skills-list" data-testid="skills-list">
          <button
            v-for="skill in list"
            :key="skill.id"
            type="button"
            class="skill-list-row"
            :class="{ active: skill.id === selectedId, disabled: !skill.enabled }"
            data-testid="skill-row"
            :data-skill-id="skill.id"
            :data-enabled="skill.enabled ? 'true' : 'false'"
            @click="selectSkill(skill)"
          >
            <span class="skill-list-main">
              <span class="skill-list-name">
                {{ skill.name }}
                <Tag v-if="skill.defaultSelected" class="skill-flag">默认</Tag>
                <Tag v-if="!skill.enabled" class="skill-flag skill-flag--off">已停用</Tag>
              </span>
              <span v-if="skill.name !== skill.id" class="skill-list-id mono">{{ skill.id }}</span>
              <span v-if="skill.description" class="skill-list-desc">{{ skill.description }}</span>
            </span>
            <span class="skill-list-meta mono">{{ skill.updatedAt ? formatDateTime(skill.updatedAt) : '' }}</span>
          </button>
        </div>
      </aside>

      <div class="skills-repo-editor-pane">
        <EmptyState
          v-if="!editing"
          title="选择或新建 skill"
          description="左侧选择条目进行编辑；Markdown 正文会注入到勾选它的 agent 提示词中。"
        >
          <Button size="sm" variant="solid" data-testid="skills-add-inline" :disabled="store.available === false" :on-click="startCreate">
            ＋ 新建 skill
          </Button>
        </EmptyState>

        <form v-else class="skill-editor" data-testid="skill-editor" @submit.prevent="save">
          <div class="skill-editor-head">
            <div>
              <div class="kicker">{{ creating ? '新建' : '编辑' }}</div>
              <h4 class="skill-editor-title">{{ creating ? '新 skill' : current?.name }}</h4>
            </div>
            <div class="skill-editor-flags">
              <span class="skill-toggle-label">启用</span>
              <button
                class="switch"
                type="button"
                role="switch"
                data-testid="skill-enabled"
                :aria-checked="enabled ? 'true' : 'false'"
                @click="toggleEnabled"
              ></button>
              <span class="skill-toggle-label">创建 leader 时默认选中</span>
              <button
                class="switch"
                type="button"
                role="switch"
                data-testid="skill-default"
                :aria-checked="defaultSelected ? 'true' : 'false'"
                @click="toggleDefault"
              ></button>
            </div>
          </div>

          <div class="form-grid">
            <Field label="slug" hint="仅新建可填：小写字母/数字/连字符（作为 skill id）。">
              <input
                v-model="slug"
                class="input mono"
                data-testid="skill-slug-input"
                :disabled="!creating"
                placeholder="my-skill"
                autocomplete="off"
              />
            </Field>
            <Field label="名称">
              <input v-model="name" class="input" data-testid="skill-name-input" placeholder="例如：回归测试清单" />
            </Field>
          </div>
          <Field label="一句话说明">
            <input v-model="description" class="input" data-testid="skill-description-input" placeholder="列表里展示的摘要（可留空）" />
          </Field>

          <div class="skill-body-block">
            <div class="skill-body-head">
              <span class="field-label">正文（Markdown）</span>
              <div class="skill-body-tabs">
                <button
                  type="button"
                  class="skill-body-tab"
                  :class="{ active: !previewMode }"
                  data-testid="skill-edit-toggle"
                  @click="previewMode = false"
                >编辑</button>
                <button
                  type="button"
                  class="skill-body-tab"
                  :class="{ active: previewMode }"
                  data-testid="skill-preview-toggle"
                  @click="previewMode = true"
                >预览</button>
              </div>
            </div>
            <textarea
              v-if="!previewMode"
              v-model="body"
              class="textarea skill-body-input"
              data-testid="skill-body-input"
              rows="10"
              placeholder="# 标题&#10;&#10;- 要点&#10;- 代码示例：`go test ./...`"
            ></textarea>
            <div
              v-else
              class="skill-preview markdown-preview"
              data-testid="skill-preview"
              v-html="previewHtml"
            ></div>
          </div>

          <p v-if="formError" class="skill-editor-error" data-testid="skill-editor-error" role="alert">{{ formError }}</p>
          <p v-if="savedHint" class="skill-editor-hint">{{ savedHint }}</p>
          <div class="skill-editor-meta mono">
            <span v-if="current?.createdByKind">创建者：{{ current.createdByKind }}{{ current.createdBy ? ` · ${current.createdBy}` : '' }}</span>
            <span v-if="current?.createdAt">创建：{{ formatDateTime(current.createdAt) }}</span>
            <span v-if="current?.updatedAt">更新：{{ formatDateTime(current.updatedAt) }}</span>
          </div>

          <div class="skill-editor-actions">
            <Button v-if="!creating" type="button" variant="quiet" data-testid="skill-delete" :loading="store.deletingId === selectedId" :on-click="remove">
              删除
            </Button>
            <span class="skills-editor-spacer"></span>
            <Button type="button" data-testid="skill-cancel" :on-click="cancelEdit">取消</Button>
            <Button type="submit" variant="solid" data-testid="skill-save" :disabled="!canSave" :loading="store.saving">
              {{ creating ? '创建' : '保存' }}
            </Button>
          </div>
        </form>
      </div>
    </div>
  </div>
</template>

<style scoped>
.skills-repo { display: grid; gap: var(--space-3); }
.skills-repo-head { display: flex; align-items: flex-start; justify-content: space-between; gap: var(--space-4); }
.skills-repo-title { font-family: var(--serif); font-size: 20px; font-weight: 500; margin-top: var(--space-1); }
.skills-repo-note { margin-top: var(--space-1); font-size: 10.5px; color: var(--muted); line-height: 1.6; max-width: 560px; }
.skills-repo-actions { display: flex; gap: var(--space-1-5); flex: 0 0 auto; }
.skills-repo-body { display: grid; grid-template-columns: 280px minmax(0, 1fr); gap: var(--space-4); align-items: start; }
.skills-repo-list-pane { display: grid; gap: var(--space-2); min-width: 0; }
.skills-search-field { gap: var(--space-1); }
.skills-list { display: grid; gap: var(--space-1); }
.skill-list-row { display: flex; align-items: flex-start; gap: var(--space-2); width: 100%; text-align: left; border: 1px solid var(--hair); border-radius: 8px; background: var(--sheet); padding: var(--space-2); color: var(--ink); }
.skill-list-row:hover { border-color: var(--hair-strong); }
.skill-list-row.active { border-color: var(--copper); background: var(--sheet-2); }
.skill-list-row.disabled { opacity: .66; }
.skill-list-main { display: grid; gap: 1px; min-width: 0; flex: 1; }
.skill-list-name { display: flex; align-items: center; gap: var(--space-1); flex-wrap: wrap; font-size: 12px; font-weight: 500; }
.skill-list-id { font-size: 8.5px; color: var(--muted); }
.skill-list-desc { font-size: 10px; color: var(--muted); line-height: 1.5; overflow: hidden; display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; }
.skill-list-meta { font-size: 8px; color: var(--muted); white-space: nowrap; }
.skill-flag { font-size: 8px; }
.skill-flag--off { color: var(--amber); }
.skills-repo-editor-pane { min-width: 0; border-left: 1px solid var(--hair); padding-left: var(--space-4); }
.skill-editor { display: grid; gap: var(--space-2-5); }
.skill-editor-head { display: flex; align-items: flex-start; justify-content: space-between; gap: var(--space-3); }
.skill-editor-title { font-family: var(--serif); font-size: 19px; font-weight: 500; margin-top: var(--space-1); }
.skill-editor-flags { display: flex; align-items: center; gap: var(--space-1-5); flex-wrap: wrap; }
.skill-toggle-label { font-size: 10px; color: var(--muted); }
.skill-body-block { display: grid; gap: var(--space-1-5); }
.skill-body-head { display: flex; align-items: center; justify-content: space-between; gap: var(--space-2); }
.skill-body-tabs { display: flex; gap: var(--space-1); }
.skill-body-tab { border: 1px solid var(--hair); background: var(--sheet); color: var(--muted); border-radius: 4px; font-size: 10px; padding: 2px 8px; }
.skill-body-tab.active { border-color: var(--copper); color: var(--copper); background: var(--sheet-2); }
.skill-body-input { font-family: var(--mono); font-size: 11.5px; line-height: 1.65; min-height: 200px; }
.skill-preview { min-height: 200px; padding: var(--space-2) var(--space-2-5); border: 1px solid var(--hair); border-radius: 6px; background: var(--sheet); font-size: 12px; line-height: 1.7; overflow-wrap: anywhere; }
.skill-preview :deep(h1), .skill-preview :deep(h2), .skill-preview :deep(h3) { font-family: var(--serif); font-weight: 500; margin: var(--space-2) 0 var(--space-1); }
.skill-preview :deep(h1) { font-size: 18px; }
.skill-preview :deep(h2) { font-size: 16px; }
.skill-preview :deep(h3) { font-size: 14px; }
.skill-preview :deep(p) { margin: var(--space-1) 0; }
.skill-preview :deep(ul), .skill-preview :deep(ol) { margin: var(--space-1) 0; padding-left: var(--space-4-5); }
.skill-preview :deep(pre) { background: var(--sheet-2); border: 1px solid var(--hair); border-radius: 6px; padding: var(--space-2); overflow-x: auto; }
.skill-preview :deep(code) { font-family: var(--mono); font-size: 11px; background: var(--sheet-2); padding: 0 3px; border-radius: 3px; }
.skill-preview :deep(blockquote) { margin: var(--space-1) 0; padding-left: var(--space-2-5); border-left: 2px solid var(--hair-strong); color: var(--muted); }
.skill-preview :deep(a) { color: var(--copper); }
.skill-editor-error { color: var(--red); font-size: 11px; line-height: 1.5; }
.skill-editor-hint { color: var(--green); font-size: 11px; line-height: 1.5; }
.skill-editor-meta { display: flex; gap: var(--space-2-5); flex-wrap: wrap; font-size: 8.5px; color: var(--muted); }
.skill-editor-actions { display: flex; align-items: center; gap: var(--space-1-5); }
.skills-editor-spacer { flex: 1; }
@media (max-width: 900px) {
  .skills-repo-body { grid-template-columns: 1fr; }
  .skills-repo-editor-pane { border-left: 0; border-top: 1px solid var(--hair); padding-left: 0; padding-top: var(--space-3); }
}
</style>
