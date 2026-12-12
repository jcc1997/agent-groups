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
  <div class="create-backdrop skill-backdrop" @click.self="props.onClose">
    <form class="create-dialog skill-editor" @submit.prevent="submit">
      <header class="skill-editor-head">
        <div class="skill-editor-heading">
          <div class="kicker">SKILL REPOSITORY</div>
          <h2>{{ props.skill ? '编辑 skill' : '新增 skill' }}</h2>
        </div>
        <div class="skill-editor-head-aside">
          <span class="skill-status" :class="{ off: !enabled }">{{ enabled ? '启用' : '停用' }}</span>
          <button type="button" class="create-close" aria-label="关闭" @click="props.onClose">×</button>
        </div>
      </header>

      <div class="skill-editor-form">
        <div class="skill-editor-grid">
          <label class="field">
            <span class="field-label">名称</span>
            <input v-model="name" class="input" placeholder="例如：验收证据整理" autofocus />
          </label>
          <label class="field">
            <span class="field-label">一句话说明</span>
            <input v-model="description" class="input" placeholder="列表里看到的一句说明" />
          </label>
        </div>

        <label class="field skill-editor-body">
          <span class="field-label">正文</span>
          <textarea v-model="body" class="textarea" rows="9" placeholder="被选中时注入提示词的建议内容"></textarea>
        </label>

        <div class="skill-editor-options">
          <div class="skill-switch-card">
            <div>
              <b>默认选中</b>
            </div>
            <button
              class="switch"
              :class="{ on: defaultSelected }"
              type="button"
              role="switch"
              :aria-checked="defaultSelected ? 'true' : 'false'"
              @click="defaultSelected = !defaultSelected"
            ></button>
          </div>
          <div class="skill-switch-card">
            <div>
              <b>在仓库启用</b>
            </div>
            <button
              class="switch"
              :class="{ on: enabled }"
              type="button"
              role="switch"
              :aria-checked="enabled ? 'true' : 'false'"
              @click="enabled = !enabled"
            ></button>
          </div>
        </div>

        <div v-if="props.skill" class="skill-editor-meta">
          <span>{{ props.skill.creator }}</span>
          <span class="meta-divider"></span>
          <span>更新于 {{ props.skill.updatedAt }}</span>
        </div>
      </div>

      <footer class="skill-editor-footer">
        <Button v-if="props.skill" type="button" variant="quiet" class="btn-danger" :on-click="remove">删除</Button>
        <span class="topbar-spacer"></span>
        <Button type="button" :on-click="props.onClose">取消</Button>
        <Button type="submit" variant="solid" :disabled="!name.trim() || !description.trim() || !body.trim()">
          {{ props.skill ? '保存' : '创建' }}
        </Button>
      </footer>
    </form>
  </div>
</template>
