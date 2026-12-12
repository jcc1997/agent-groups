<script setup lang="ts">
import { ref } from 'vue'
import { defaultSkillIds, skillRepo } from '../../lib/skills'
import Button from './Button.vue'

const props = defineProps<{
  kind: 'leader' | 'project'
  onClose: () => void
  onSubmit: (value: { name: string; runtime: string; skills: string[] }) => void
}>()

const name = ref('')
const runtime = ref('DSH')
const skills = ref<string[]>(defaultSkillIds())

function toggleSkill(id: string) {
  const index = skills.value.indexOf(id)
  if (index >= 0) skills.value.splice(index, 1)
  else skills.value.push(id)
}

function submit() {
  const value = name.value.trim()
  if (!value) return
  props.onSubmit({ name: value, runtime: runtime.value, skills: props.kind === 'leader' ? [...skills.value] : [] })
}
</script>

<template>
  <div class="create-backdrop" @click.self="props.onClose">
    <form class="create-dialog" @submit.prevent="submit">
      <div class="create-dialog-head">
        <div>
          <div class="kicker">{{ props.kind === 'leader' ? 'LEADER' : 'PROJECT' }}</div>
          <h2>{{ props.kind === 'leader' ? '创建 leader' : '创建项目' }}</h2>
        </div>
        <button type="button" class="create-close" aria-label="关闭" @click="props.onClose">×</button>
      </div>
      <label class="field">
        <span class="field-label">{{ props.kind === 'leader' ? 'Leader 名字' : '项目名字' }}</span>
        <input v-model="name" class="input" :placeholder="props.kind === 'leader' ? '例如：周 leader' : '例如：家庭账本'" autofocus />
      </label>
      <label v-if="props.kind === 'leader'" class="field">
        <span class="field-label">Runtime</span>
        <select v-model="runtime" class="select">
          <option>DSH</option><option>Codex</option><option>Claude Code</option><option>Pi</option>
        </select>
      </label>
      <div v-if="props.kind === 'leader'" class="create-skills">
        <div class="skill-picker-head">
          <span class="field-label">Skills（默认选中，可增删）</span>
          <span class="config-note">来自通用仓库</span>
        </div>
        <div class="create-skill-list">
          <label v-for="skill in skillRepo" :key="skill.id" class="skill-picker-row" :class="{ disabled: !skill.enabled }">
            <input
              type="checkbox"
              :checked="skills.includes(skill.id)"
              :disabled="!skill.enabled"
              @change="toggleSkill(skill.id)"
            />
            <span class="skill-picker-copy">
              <span class="skill-picker-name">{{ skill.name }}</span>
              <span class="skill-picker-desc">{{ skill.description }}</span>
            </span>
          </label>
        </div>
      </div>
      <div class="create-actions">
        <Button type="button" :on-click="props.onClose">取消</Button>
        <Button type="submit" variant="solid" :disabled="!name.trim()">创建</Button>
      </div>
    </form>
  </div>
</template>
