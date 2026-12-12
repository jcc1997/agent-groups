<script setup lang="ts">
import { computed, ref } from 'vue'
import type { SkillEntry } from '../../lib/skills'
import { isValidSlug, skillRepo } from '../../lib/skills'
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
</script>

<template>
  <div class="create-backdrop skill-backdrop" @click.self="props.onClose">
    <form class="create-dialog skill-editor doc-editor" @submit.prevent="submit">
      <header class="doc-head">
        <span class="doc-kicker">SKILL REPOSITORY</span>
        <div class="doc-head-aside">
          <span class="skill-status" :class="{ off: !enabled }">{{ enabled ? '启用' : '停用' }}</span>
          <button type="button" class="create-close" aria-label="关闭" @click="props.onClose">×</button>
        </div>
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
          <input v-model="description" class="doc-summary-input" placeholder="一句话说明" />
        </div>
        <div class="doc-content">
          <span class="doc-label">正文</span>
          <textarea v-model="body" class="doc-body" rows="12" placeholder="写正文…"></textarea>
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
