<script setup lang="ts">
import { computed, nextTick, ref } from 'vue'
import type { SkillEntry } from '../../lib/skills'
import { isValidSlug, skillRepo } from '../../lib/skills'
import { renderMarkdown } from '../../lib/markdown'
import Button from '../ui/Button.vue'

const props = defineProps<{
  skill: SkillEntry | null
  onClose: () => void
  onSave: (value: { slug: string; name: string; description: string; body: string; defaultSelected: boolean; enabled: boolean }) => void
  onDelete: (id: string) => void
}>()

const slug = ref(props.skill?.id ?? '')
const name = ref(props.skill?.name ?? '')
const description = ref(props.skill?.description ?? '')
const body = ref(props.skill?.body ?? '')
const defaultSelected = ref(props.skill?.defaultSelected ?? false)
const enabled = ref(props.skill?.enabled ?? true)
const bodyMode = ref<'edit' | 'preview'>('edit')
const bodyInput = ref<HTMLTextAreaElement | null>(null)

const previewHtml = computed(() => renderMarkdown(body.value))

const slugError = computed(() => {
  if (props.skill) return ''
  const value = slug.value.trim()
  if (!value) return '需要标识'
  if (!isValidSlug(value)) return '只用小写字母、数字和连字符'
  if (skillRepo.some((skill) => skill.id === value)) return '标识已被使用'
  return ''
})

const canSave = computed(() =>
  Boolean(slug.value.trim() && name.value.trim() && description.value.trim() && body.value.trim()) && !slugError.value,
)

function submit() {
  if (!canSave.value) return
  props.onSave({
    slug: slug.value.trim(),
    name: name.value.trim(),
    description: description.value.trim(),
    body: body.value.trim(),
    defaultSelected: defaultSelected.value,
    enabled: enabled.value,
  })
}

function remove() {
  if (props.skill) props.onDelete(props.skill.id)
}

function insertMarkdown(prefix: string, suffix = '', placeholder = '文字') {
  const input = bodyInput.value
  if (!input) return
  const start = input.selectionStart
  const end = input.selectionEnd
  const selected = body.value.slice(start, end) || placeholder
  body.value = `${body.value.slice(0, start)}${prefix}${selected}${suffix}${body.value.slice(end)}`
  nextTick(() => {
    input.focus()
    const cursor = start + prefix.length + selected.length
    input.setSelectionRange(cursor, cursor)
  })
}
</script>

<template>
  <div class="create-backdrop skill-backdrop" @click.self="props.onClose">
    <form class="create-dialog skill-editor doc-editor" @submit.prevent="submit">
      <header class="doc-head">
        <span class="doc-kicker">SKILL REPOSITORY</span>
        <button type="button" class="create-close" aria-label="关闭" @click="props.onClose">×</button>
      </header>

      <div class="doc-page">
        <input v-model="name" class="doc-title" placeholder="未命名 skill" autofocus />
        <div class="doc-slug-row">
          <span class="doc-slug-prefix">skill /</span>
          <template v-if="props.skill">
            <span class="doc-slug">{{ props.skill.id }}</span>
          </template>
          <template v-else>
            <input v-model="slug" class="doc-slug-input" placeholder="boss-in-sync" />
            <span v-if="slugError" class="doc-error">{{ slugError }}</span>
          </template>
        </div>
        <div class="doc-summary">
          <span class="doc-label">描述</span>
          <input v-model="description" class="doc-summary-input" placeholder="描述" />
        </div>
        <div class="doc-content">
          <div class="doc-section-head">
            <span class="doc-section-label">正文</span>
            <div class="md-tabs" role="tablist" aria-label="正文模式">
              <button
                type="button"
                role="tab"
                :aria-selected="bodyMode === 'edit' ? 'true' : 'false'"
                :class="{ active: bodyMode === 'edit' }"
                @click="bodyMode = 'edit'"
              >
                编辑
              </button>
              <button
                type="button"
                role="tab"
                :aria-selected="bodyMode === 'preview' ? 'true' : 'false'"
                :class="{ active: bodyMode === 'preview' }"
                @click="bodyMode = 'preview'"
              >
                预览
              </button>
            </div>
          </div>
          <div v-if="bodyMode === 'edit'" class="md-toolbar">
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
            v-if="bodyMode === 'edit'"
            ref="bodyInput"
            v-model="body"
            class="md-input"
            rows="12"
            placeholder="用 Markdown 写正文…"
          ></textarea>
          <div v-else class="md-preview">
            <div v-if="body.trim()" v-html="previewHtml"></div>
            <p v-else class="md-empty">还没有正文</p>
          </div>
        </div>
      </div>

      <div class="doc-meta-row">
        <label class="doc-switch">
          <span>默认选中</span>
          <button
            class="switch"
            :class="{ on: defaultSelected }"
            type="button"
            role="switch"
            :aria-checked="defaultSelected ? 'true' : 'false'"
            @click="defaultSelected = !defaultSelected"
          ></button>
        </label>
        <label class="doc-switch">
          <span>在仓库启用</span>
          <button
            class="switch"
            :class="{ on: enabled }"
            type="button"
            role="switch"
            :aria-checked="enabled ? 'true' : 'false'"
            @click="enabled = !enabled"
          ></button>
        </label>
        <span v-if="props.skill" class="doc-meta">{{ props.skill.creator }} · 更新于 {{ props.skill.updatedAt }}</span>
      </div>

      <footer class="doc-footer">
        <Button v-if="props.skill" type="button" variant="quiet" class="btn-danger" :on-click="remove">删除</Button>
        <span class="topbar-spacer"></span>
        <Button type="button" :on-click="props.onClose">取消</Button>
        <Button type="submit" variant="solid" :disabled="!canSave">{{ props.skill ? '保存' : '创建' }}</Button>
      </footer>
    </form>
  </div>
</template>
