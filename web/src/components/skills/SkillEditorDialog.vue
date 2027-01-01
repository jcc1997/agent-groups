<script setup lang="ts">
import { computed, nextTick, ref } from 'vue'
import type { Skill, SkillInput } from '../../api/types'
import { isValidSkillSlug } from '../../api/skills'
import { useModalFocus } from '../../composables/useModalFocus'
import { useSkillsStore } from '../../stores/skills'
import { useUiStore } from '../../stores/ui'
import Button from '../ui/Button.vue'
import MarkdownView from '../ui/MarkdownView.vue'
import Switch from '../ui/Switch.vue'

/**
 * Document-style skill editor (prototype: skills/SkillEditorDialog.vue +
 * styles/skills.css "document-style skill editor"). Large paper-like sheet,
 * editable title, inline slug, bordered description summary and a Markdown
 * body that fills the remaining height; switches/meta/footer stay pinned.
 */
const props = defineProps<{
  skill: Skill | null
  onClose: () => void
  onSaved: () => void
}>()

const dialogRef = ref<HTMLFormElement | null>(null)
const { dialogAttrs } = useModalFocus({
  container: dialogRef,
  titleId: 'skill-editor-dialog-title',
  initialFocus: '[data-testid="skill-name-input"]',
  onEscape: () => props.onClose(),
})

const store = useSkillsStore()
const ui = useUiStore()
const creating = !props.skill

const slug = ref(props.skill?.slug || props.skill?.id || 'my-skill')
const name = ref(props.skill?.name ?? '')
const description = ref(props.skill?.description ?? '')
const body = ref(props.skill?.body ?? '')
const enabled = ref(props.skill?.enabled ?? true)
const defaultSelected = ref(props.skill?.defaultSelected ?? false)
const previewMode = ref(false)
const error = ref('')
const bodyInput = ref<HTMLTextAreaElement | null>(null)

const creatorLabels: Record<string, string> = {
  platform: '平台自带',
  boss: '老板',
  leader: 'Leader',
  cos: 'CoS',
}

const ownerLabel = computed(() => {
  const kind = props.skill?.createdByKind ?? ''
  if (!kind) return ''
  return creatorLabels[kind] ?? kind
})

const slugError = computed(() => {
  const value = slug.value.trim()
  if (!value) return '需要 slug 标识'
  if (!isValidSkillSlug(value)) return '只用小写字母、数字和连字符'
  const taken = store.skills.some((item) => item.id === value && item.id !== props.skill?.id)
  if (taken) return '该 slug 已被占用'
  return ''
})

const canSave = computed(
  () =>
    !store.saving &&
    Boolean(name.value.trim()) &&
    Boolean(description.value.trim()) &&
    Boolean(body.value.trim()) &&
    !slugError.value,
)

function shortTime(ts?: string): string {
  if (!ts) return ''
  const date = new Date(ts)
  if (Number.isNaN(date.getTime())) return ts
  const pad = (value: number) => String(value).padStart(2, '0')
  return `${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}`
}

const metaText = computed(() => {
  const skill = props.skill
  if (!skill) return ''
  const kind = skill.createdByKind ?? ''
  const creator = creatorLabels[kind] ?? kind
  const parts: string[] = []
  if (creator) parts.push(`归属：${creator}${skill.createdBy ? ` · ${skill.createdBy}` : ''}`)
  if (skill.updatedAt) parts.push(`更新于 ${shortTime(skill.updatedAt)}`)
  else if (skill.createdAt) parts.push(`创建于 ${shortTime(skill.createdAt)}`)
  return parts.join(' · ')
})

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
  if (!description.value.trim()) {
    error.value = '请填写描述。'
    return
  }
  if (!body.value.trim()) {
    error.value = '请填写正文（Markdown）。'
    return
  }
  if (slugError.value) {
    error.value = slugError.value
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

function insertMarkdown(prefix: string, suffix = '', placeholder = '文字'): void {
  const textarea = bodyInput.value
  if (!textarea) return
  const start = textarea.selectionStart
  const end = textarea.selectionEnd
  const selected = body.value.slice(start, end) || placeholder
  body.value = `${body.value.slice(0, start)}${prefix}${selected}${suffix}${body.value.slice(end)}`
  nextTick(() => {
    textarea.focus()
    const cursor = start + prefix.length + selected.length
    textarea.setSelectionRange(cursor, cursor)
  })
}

function showPreview(): void {
  previewMode.value = true
}

function showEditor(): void {
  previewMode.value = false
  nextTick(() => bodyInput.value?.focus())
}
</script>

<template>
  <div class="create-backdrop skill-backdrop" @click.self="props.onClose">
    <form
      ref="dialogRef"
      v-bind="dialogAttrs"
      class="create-dialog skill-editor doc-editor"
      tabindex="-1"
      data-testid="skill-editor"
      @submit.prevent="save"
    >
      <header class="doc-head">
        <h2 id="skill-editor-dialog-title" class="sr-only">{{ creating ? '新建 skill' : '编辑 skill' }}</h2>
        <span class="doc-kicker">SKILL REPOSITORY</span>
        <button type="button" class="create-close" aria-label="关闭" @click="props.onClose">×</button>
      </header>

      <div class="doc-page">
        <input
          v-model="name"
          class="doc-title"
          data-testid="skill-name-input"
          placeholder="未命名 skill"
          autocomplete="off"
          aria-label="skill 名称"
        />

        <div class="doc-slug-row">
          <span class="doc-slug-prefix">skill /</span>
          <input
            v-model="slug"
            class="doc-slug-input"
            data-testid="skill-slug-input"
            placeholder="my-skill"
            autocomplete="off"
            aria-label="skill slug"
          />
          <span v-if="slugError" class="doc-error">{{ slugError }}</span>
        </div>

        <div class="doc-summary">
          <label class="doc-label" for="skill-summary-input">描述</label>
          <input
            id="skill-summary-input"
            v-model="description"
            class="doc-summary-input"
            data-testid="skill-description-input"
            placeholder="一句话说明这个 skill 解决什么问题"
            autocomplete="off"
          />
        </div>

        <div class="doc-content">
          <div class="doc-section-head">
            <span class="doc-section-label">正文</span>
            <div class="md-tabs" role="tablist" aria-label="正文模式">
              <button
                type="button"
                role="tab"
                class="md-tab"
                :class="{ active: !previewMode }"
                :aria-selected="!previewMode ? 'true' : 'false'"
                data-testid="skill-edit-toggle"
                @click="showEditor"
              >
                编辑
              </button>
              <button
                type="button"
                role="tab"
                class="md-tab"
                :class="{ active: previewMode }"
                :aria-selected="previewMode ? 'true' : 'false'"
                data-testid="skill-preview-toggle"
                @click="showPreview"
              >
                预览
              </button>
            </div>
          </div>
          <div v-if="!previewMode" class="md-toolbar">
            <div class="md-tools">
              <button type="button" title="标题" aria-label="插入标题" @click="insertMarkdown('## ')">H</button>
              <button type="button" title="加粗" aria-label="加粗" @click="insertMarkdown('**', '**', '加粗')"><b>B</b></button>
              <button type="button" title="列表" aria-label="插入列表" @click="insertMarkdown('- ', '', '列表项')">•</button>
              <button type="button" title="代码" aria-label="插入代码" @click="insertMarkdown('`', '`', '代码')">`</button>
              <button type="button" title="链接" aria-label="插入链接" @click="insertMarkdown('[', '](https://)', '链接')">↗</button>
            </div>
            <span class="md-mode">MARKDOWN</span>
          </div>

          <textarea
            v-if="!previewMode"
            ref="bodyInput"
            v-model="body"
            class="md-input"
            data-testid="skill-body-input"
            rows="12"
            placeholder="用 Markdown 写正文…&#10;&#10;## 什么时候用&#10;- 要点&#10;- 代码示例：`go test ./...`"
            aria-label="skill 正文"
          ></textarea>
          <div v-else class="md-preview markdown-preview" data-testid="skill-preview">
            <MarkdownView v-if="body.trim()" :source="body" />
            <p v-else class="md-empty">还没有正文</p>
          </div>
        </div>
      </div>

      <div class="doc-meta-row">
        <span v-if="ownerLabel" class="doc-owner" data-testid="skill-owner-tag" :data-created-by-kind="props.skill?.createdByKind || ''">归属：{{ ownerLabel }}</span>
        <label class="doc-switch" title="仅 boss 可设默认选中；leader / CoS 自建 skill 不能设为全局默认">
          <span>默认选中</span>
          <Switch v-model="defaultSelected" data-testid="skill-default" aria-label="默认选中" />
        </label>
        <label class="doc-switch">
          <span>在仓库启用</span>
          <Switch v-model="enabled" data-testid="skill-enabled" aria-label="在仓库启用" />
        </label>
        <span v-if="metaText" class="doc-meta">{{ metaText }}</span>
      </div>
      <p class="doc-owner-note" data-testid="skill-default-hint">
        “默认选中”仅 boss 在设置页可设，用于新建 leader 的默认勾选；leader / CoS 自建 skill 不会成为全局默认。boss 可管理全部条目（含平台自带），内置 skill 由平台自带、leader / CoS 不可改删。
      </p>

      <footer class="doc-footer">
        <Button
          v-if="!creating"
          type="button"
          variant="quiet"
          class="btn-danger"
          data-testid="skill-delete"
          :loading="store.deletingId === props.skill?.id"
          :on-click="remove"
        >
          删除
        </Button>
        <p v-if="error" class="doc-save-error" data-testid="skill-editor-error" role="alert">{{ error }}</p>
        <span class="doc-spacer"></span>
        <Button type="button" data-testid="skill-cancel" :on-click="props.onClose">取消</Button>
        <Button type="submit" variant="solid" data-testid="skill-save" :disabled="!canSave" :loading="store.saving">
          {{ creating ? '创建' : '保存' }}
        </Button>
      </footer>
    </form>
  </div>
</template>

<style scoped>
.sr-only {
  position: absolute;
  width: 1px;
  height: 1px;
  padding: 0;
  margin: calc(var(--space-0-25) * -1);
  overflow: hidden;
  clip: rect(0, 0, 0, 0);
  white-space: nowrap;
  border: 0;
}

/* ---- document-style skill editor (prototype styles/skills.css) ---- */
.skill-backdrop {
  padding: var(--space-4);
}

.create-dialog.doc-editor {
  width: min(860px, 100%);
  height: min(880px, calc(100vh - var(--space-8)));
  max-height: none;
  padding: 0;
  gap: 0;
  overflow: hidden;
  display: flex;
  flex-direction: column;
}

/* head */
.doc-head {
  flex: 0 0 auto;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-4);
  padding: var(--space-3) var(--space-6);
  border-bottom: 1px solid var(--hair);
}
.doc-kicker {
  font-family: var(--mono);
  font-size: var(--font-size-2xs);
  letter-spacing: 0.14em;
  text-transform: uppercase;
  color: var(--muted);
}

/* paper page */
.doc-page {
  flex: 1;
  min-height: 0;
  overflow: auto;
  padding: var(--space-6);
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}
.doc-title {
  width: 100%;
  border: 0;
  background: transparent;
  font-family: var(--serif);
  font-size: 36px;
  line-height: var(--line-height-tight);
  font-weight: var(--font-weight-medium);
  color: var(--ink);
  padding: 0;
  outline: none;
}
.doc-title::placeholder {
  color: var(--hair-strong);
}
.doc-slug-row {
  display: flex;
  align-items: center;
  gap: var(--space-1);
  font-family: var(--mono);
  font-size: var(--font-size-sm);
  color: var(--muted);
  min-height: var(--space-4);
}
.doc-slug-prefix {
  color: var(--muted);
  flex: 0 0 auto;
}
.doc-slug-input {
  border: 0;
  border-bottom: 1px dashed var(--hair-strong);
  background: transparent;
  padding: 0 0 var(--space-0-25);
  font-family: var(--mono);
  font-size: var(--font-size-sm);
  color: var(--ink-2);
  min-width: 160px;
  outline: none;
}
.doc-slug-input:focus {
  border-bottom-style: solid;
  border-bottom-color: var(--copper);
}
.doc-error {
  color: var(--red);
  font-size: var(--font-size-xs);
  margin-left: var(--space-2);
}
.doc-label {
  font-family: var(--mono);
  font-size: var(--font-size-2xs);
  letter-spacing: 0.12em;
  text-transform: uppercase;
  color: var(--muted);
}
.doc-summary {
  display: grid;
  gap: var(--space-1);
  padding: var(--space-2-5) var(--space-3);
  border: 1px solid var(--hair);
  border-radius: var(--radius-md);
  background: var(--sheet-2);
}
.doc-summary-input {
  width: 100%;
  border: 0;
  background: transparent;
  font-size: var(--font-size-lg);
  color: var(--ink-2);
  padding: 0;
  outline: none;
}
.doc-summary-input::placeholder {
  color: var(--muted);
}
.doc-content {
  display: flex;
  flex-direction: column;
  flex: 1;
  min-height: 0;
  border-top: 1px solid var(--hair);
  padding-top: var(--space-3);
  margin-top: var(--space-2);
}

/* markdown section: label + tabs, then toolbar */
.doc-section-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
  flex: 0 0 auto;
  padding-bottom: var(--space-2);
}
.doc-section-label {
  font-size: var(--font-size-12-5);
  font-weight: var(--font-weight-semibold);
  line-height: var(--line-height-1-45);
  color: var(--ink);
}
.md-tabs {
  display: flex;
  align-items: center;
  gap: var(--space-1);
}
.md-tabs button {
  border: 0;
  background: transparent;
  color: var(--muted);
  font-size: var(--font-size-md);
  padding: var(--space-0-5) var(--space-2);
  border-radius: var(--radius-4);
}
.md-tabs button:hover {
  color: var(--ink);
}
.md-tabs button.active {
  color: var(--ink);
  background: var(--sheet-2);
}
.md-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
  flex: 0 0 auto;
  padding-bottom: var(--space-2);
}
.md-tools {
  display: flex;
  align-items: center;
  gap: var(--space-0-5);
}
.md-tools button {
  width: 26px;
  height: 26px;
  border: 1px solid transparent;
  border-radius: var(--radius-4);
  background: transparent;
  color: var(--muted);
  font-family: var(--mono);
  font-size: var(--font-size-11-5);
  line-height: var(--line-height-1);
}
.md-tools button:hover {
  color: var(--ink);
  border-color: var(--hair);
  background: var(--sheet-2);
}
.md-mode {
  font-family: var(--mono);
  font-size: var(--font-size-8);
  letter-spacing: 0.14em;
  color: var(--muted);
}

/* markdown body */
.md-input {
  flex: 1;
  width: 100%;
  min-height: 280px;
  border: 0;
  background: transparent;
  color: var(--ink-2);
  font-family: var(--mono);
  font-size: var(--font-size-12-5);
  line-height: var(--line-height-1-8);
  padding: var(--space-1) 0 var(--space-3);
  outline: none;
  resize: none;
}
.md-input::placeholder {
  color: var(--muted);
}
.md-preview {
  flex: 1;
  min-height: 280px;
  overflow: auto;
  padding: var(--space-1) 0 var(--space-3);
  font-size: var(--font-size-xl);
  line-height: var(--line-height-1-8);
  color: var(--ink-2);
}
.md-preview :deep(h1),
.md-preview :deep(h2),
.md-preview :deep(h3),
.md-preview :deep(h4) {
  font-family: var(--serif);
  font-weight: var(--font-weight-medium);
  color: var(--ink);
  margin: var(--space-3) 0 var(--space-1-5);
}
.md-preview :deep(h1) {
  font-size: var(--font-size-24);
}
.md-preview :deep(h2) {
  font-size: var(--font-size-20);
}
.md-preview :deep(h3) {
  font-size: var(--font-size-17);
}
.md-preview :deep(h4) {
  font-size: var(--font-size-15);
}
.md-preview :deep(p) {
  margin: 0 0 var(--space-2-5);
}
.md-preview :deep(ul),
.md-preview :deep(ol) {
  margin: 0 0 var(--space-2-5);
  padding-left: var(--space-5);
}
.md-preview :deep(li) {
  margin-bottom: var(--space-0-5);
}
.md-preview :deep(code) {
  font-family: var(--mono);
  font-size: var(--font-size-11-5);
  background: var(--sheet-3);
  border-radius: var(--radius-xs);
  padding: var(--space-0-25) var(--space-0-75);
}
.md-preview :deep(pre) {
  margin: 0 0 var(--space-2-5);
  padding: var(--space-2-5);
  border: 1px solid var(--hair);
  border-radius: var(--radius-md);
  background: var(--sheet-2);
  overflow: auto;
}
.md-preview :deep(pre code) {
  background: transparent;
  padding: 0;
  font-size: var(--font-size-11-5);
}
.md-preview :deep(blockquote) {
  margin: 0 0 var(--space-2-5);
  padding-left: var(--space-3);
  border-left: 2px solid var(--hair-strong);
  color: var(--muted);
}
.md-preview :deep(a) {
  color: var(--copper);
  text-decoration: underline;
}
.md-preview :deep(hr) {
  border: 0;
  border-top: 1px solid var(--hair);
  margin: var(--space-4) 0;
}
.md-preview :deep(strong) {
  color: var(--ink);
}
.md-empty {
  color: var(--muted);
  font-size: var(--font-size-md);
}

/* meta + footer */
.doc-meta-row {
  flex: 0 0 auto;
  display: flex;
  align-items: center;
  gap: var(--space-5);
  flex-wrap: wrap;
  padding: var(--space-3) var(--space-6);
  border-top: 1px solid var(--hair);
}
.doc-switch {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  font-size: var(--font-size-md);
  color: var(--ink-2);
  cursor: pointer;
}
.doc-meta {
  font-family: var(--mono);
  font-size: var(--font-size-xs);
  color: var(--muted);
  margin-left: auto;
}
.doc-footer {
  flex: 0 0 auto;
  display: flex;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-3) var(--space-6);
  border-top: 1px solid var(--hair);
  background: var(--sheet);
}
.doc-save-error {
  min-width: 0;
  color: var(--red);
  font-size: var(--font-size-sm);
}
.doc-spacer {
  flex: 1;
}

@media (max-width: 720px) {
  .skill-backdrop {
    padding: 0;
  }
  .create-dialog.doc-editor {
    width: 100%;
    height: calc(100vh - var(--space-2));
    max-height: calc(100vh - var(--space-2));
    border-radius: var(--radius-14) var(--radius-14) 0 0;
  }
  .doc-page {
    padding: var(--space-5) var(--space-4);
  }
  .doc-head,
  .doc-meta-row,
  .doc-footer {
    padding-left: var(--space-4);
    padding-right: var(--space-4);
  }
  .doc-title {
    font-size: var(--font-size-4xl);
  }
  .md-input,
  .md-preview {
    min-height: 220px;
  }
  .doc-meta {
    margin-left: 0;
    width: 100%;
  }
  .doc-footer {
    padding-bottom: calc(var(--space-3) + var(--safe-bottom, 0px));
  }
}
.doc-owner { font-family: var(--mono); font-size: var(--font-size-2xs); color: var(--ink-2); border: 1px solid var(--hair); border-radius: var(--radius-xs); padding: var(--space-0-25) var(--space-1-25); white-space: nowrap; }
.doc-owner-note { margin: 0; padding: var(--space-1-5) var(--space-6); font-size: var(--font-size-xs); line-height: var(--line-height-1-55); color: var(--muted); }

/* #125 M13: mobile meta font-size floor (<=720) */
@media (max-width: 720px) {
  .md-mode {
    font-size: 11px;
  }
}
</style>
