<script setup lang="ts">
import { ref } from 'vue'
import type { SkillEntry } from '../../lib/skills'
import Button from '../ui/Button.vue'

const props = defineProps<{
  skill: SkillEntry | null
  onClose: () => void
  onSave: (value: { name: string; description: string; body: string; defaultSelected: boolean; enabled: boolean }) => void
  onDelete: (id: string) => void
}>()

const name = ref(props.skill?.name ?? '')
const description = ref(props.skill?.description ?? '')
const body = ref(props.skill?.body ?? '')
const defaultSelected = ref(props.skill?.defaultSelected ?? false)
const enabled = ref(props.skill?.enabled ?? true)

function submit() {
  if (!name.value.trim() || !description.value.trim() || !body.value.trim()) return
  props.onSave({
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
  <div class="create-backdrop" @click.self="props.onClose">
    <form class="create-dialog skill-editor" @submit.prevent="submit">
      <div class="create-dialog-head">
        <div>
          <div class="kicker">SKILL 仓库</div>
          <h2>{{ props.skill ? '编辑 skill' : '新增 skill' }}</h2>
        </div>
        <button type="button" class="create-close" aria-label="关闭" @click="props.onClose">×</button>
      </div>

      <label class="field">
        <span class="field-label">名称</span>
        <input v-model="name" class="input" placeholder="例如：验收证据整理" autofocus />
      </label>

      <label class="field">
        <span class="field-label">一句话说明</span>
        <input v-model="description" class="input" placeholder="选择列表里展示的短说明" />
      </label>

      <label class="field">
        <span class="field-label">正文（被选中时注入提示词）</span>
        <textarea v-model="body" class="textarea" rows="5" placeholder="建议性内容，不是硬规则"></textarea>
      </label>

      <div class="skill-editor-toggles">
        <label class="skill-toggle">
          <input v-model="defaultSelected" type="checkbox" />
          <span>默认选中（创建 leader 时预选）</span>
        </label>
        <label class="skill-toggle">
          <input v-model="enabled" type="checkbox" />
          <span>仓库内启用</span>
        </label>
      </div>

      <div class="skill-editor-meta">
        <span v-if="props.skill">创建者：{{ props.skill.creator }} · 更新于 {{ props.skill.updatedAt }}</span>
        <span v-else>创建后归入通用仓库，人和 leader 都可引用。</span>
      </div>

      <div class="create-actions skill-editor-actions">
        <Button v-if="props.skill" type="button" variant="quiet" class="btn-danger" :on-click="remove">删除</Button>
        <span class="topbar-spacer"></span>
        <Button type="button" :on-click="props.onClose">取消</Button>
        <Button type="submit" variant="solid" :disabled="!name.trim() || !description.trim() || !body.trim()">
          {{ props.skill ? '保存' : '创建' }}
        </Button>
      </div>
    </form>
  </div>
</template>
