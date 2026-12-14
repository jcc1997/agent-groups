<script setup lang="ts">
import { computed, ref } from 'vue'
import type { NiumaMember } from '../../lib/skills'
import { skillRepo } from '../../lib/skills'
import Button from '../ui/Button.vue'

const props = defineProps<{
  mode: 'create' | 'edit'
  member: NiumaMember | null
  onClose: () => void
  onSubmit: (value: { name: string; prompt: string; skills: string[] }) => void
}>()

const name = ref(props.member?.name ?? '')
const prompt = ref(props.member?.prompt ?? '')
const query = ref('')
const selected = ref<string[]>([...(props.member?.skills ?? [])])

const visible = computed(() => {
  const q = query.value.trim().toLowerCase()
  if (!q) return skillRepo
  return skillRepo.filter((skill) =>
    `${skill.name} ${skill.description} ${skill.creator}`.toLowerCase().includes(q),
  )
})

function toggle(id: string) {
  const index = selected.value.indexOf(id)
  if (index >= 0) selected.value.splice(index, 1)
  else selected.value.push(id)
}

function submit() {
  if (!name.value.trim() || !prompt.value.trim()) return
  props.onSubmit({ name: name.value.trim(), prompt: prompt.value.trim(), skills: [...selected.value] })
}
</script>

<template>
  <div class="create-backdrop" @click.self="props.onClose">
    <form class="create-dialog niuma-dialog" @submit.prevent="submit">
      <div class="create-dialog-head">
        <div>
          <div class="kicker">NIUMA</div>
          <h2>{{ props.mode === 'create' ? '创建 niuma' : '配置 niuma' }}</h2>
        </div>
        <button type="button" class="create-close" aria-label="关闭" @click="props.onClose">×</button>
      </div>

      <label class="field">
        <span class="field-label">名字</span>
        <input v-model="name" class="input" placeholder="例如：阿岚" autofocus />
      </label>

      <label class="field">
        <span class="field-label">专属 prompt</span>
        <textarea v-model="prompt" class="textarea" rows="3" placeholder="这个 niuma 的职责与工作方式，例如：负责实现与自测，小步提交，交付可运行代码和证据"></textarea>
      </label>

      <div class="skill-picker-head">
        <span class="field-label">该 niuma 使用的 skills</span>
        <input v-model="query" class="input skill-picker-search" placeholder="搜索仓库" />
      </div>
      <div class="skill-picker">
        <label v-for="skill in visible" :key="skill.id" class="skill-picker-row" :class="{ disabled: !skill.enabled }">
          <input
            type="checkbox"
            :checked="selected.includes(skill.id)"
            :disabled="!skill.enabled"
            @change="toggle(skill.id)"
          />
          <span class="skill-picker-copy">
            <span class="skill-picker-name">{{ skill.name }}<span class="skill-picker-tag">{{ skill.creator }}</span></span>
            <span class="skill-picker-desc">{{ skill.description }}</span>
          </span>
        </label>
        <div v-if="!visible.length" class="skill-repo-empty">没有匹配的 skill</div>
      </div>

      <div class="create-actions">
        <Button type="button" :on-click="props.onClose">取消</Button>
        <Button type="submit" variant="solid" :disabled="!name.trim() || !prompt.trim()">
          {{ props.mode === 'create' ? '创建' : '保存并热更' }}
        </Button>
      </div>
    </form>
  </div>
</template>
