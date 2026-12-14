<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import type { Skill } from '../../api/types'
import { useAgentsStore } from '../../stores/agents'
import { useSkillsStore } from '../../stores/skills'
import Button from '../ui/Button.vue'
import EmptyState from '../ui/EmptyState.vue'
import ErrorBanner from '../ui/ErrorBanner.vue'
import Icon from '../ui/Icon.vue'
import Tag from '../ui/Tag.vue'
import TextInput from '../ui/TextInput.vue'
import SkillEditorDialog from '../skills/SkillEditorDialog.vue'

/**
 * Settings → Skills 仓库（prototype: flat list + editor dialog）：
 * 共享仓库的平铺列表 + 搜索 + 点行打开编辑弹窗；没有常驻编辑器列。
 */
const store = useSkillsStore()
const agents = useAgentsStore()
const editing = ref<Skill | null>(null)
const editorOpen = ref(false)

const list = computed(() => store.filtered)

const creatorLabels: Record<string, string> = {
  platform: '平台',
  boss: 'boss',
  leader: 'leader',
}

function shortTime(ts?: string): string {
  if (!ts) return ''
  const date = new Date(ts)
  if (Number.isNaN(date.getTime())) return ts
  const pad = (value: number) => String(value).padStart(2, '0')
  return `${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}`
}

function creatorLabel(skill: Skill): string {
  const kind = skill.createdByKind ?? ''
  return creatorLabels[kind] ?? kind
}

function usageCount(skillId: string): number {
  return agents.agents.filter((agent) => {
    const ids = agent.effectiveConfig?.skills
    return Array.isArray(ids) && ids.includes(skillId)
  }).length
}

function openCreate(): void {
  editing.value = null
  editorOpen.value = true
}

function openEdit(skill: Skill): void {
  editing.value = skill
  editorOpen.value = true
}

function closeEditor(): void {
  editorOpen.value = false
  editing.value = null
}

async function retryLoad(): Promise<void> {
  await store.load(true)
}

onMounted(async () => {
  await Promise.all([store.load(true), agents.load()])
})
</script>

<template>
  <div class="skills-repo" data-testid="skills-repo">
    <ErrorBanner
      v-if="store.available === false || store.error"
      :message="store.available === false ? 'Skills 仓库暂不可用。' : store.error"
      hint="请稍后重试。"
      :on-retry="retryLoad"
      testId="skills-unavailable"
    />

    <div class="skill-repo-toolbar">
      <div class="skill-search">
        <Icon name="search" :size="14" class="skill-search-icon" aria-hidden="true" />
        <TextInput
          v-model="store.query"
          type="search"
          class="skill-repo-search"
          data-testid="skills-search"
          placeholder="搜索名称 / 说明 / 创建者"
        />
      </div>
      <Button size="sm" variant="solid" data-testid="skills-add" :disabled="store.available === false" :on-click="openCreate">
        ＋ 新增 skill
      </Button>
    </div>

    <div v-if="store.loading && !list.length" class="setup-skeleton" aria-hidden="true">
      <div class="skeleton-line"></div>
      <div class="skeleton-line short"></div>
    </div>
    <EmptyState
      v-else-if="!list.length"
      data-testid="skills-empty"
      :title="store.query ? '没有匹配的 skill' : '还没有 skill'"
      :description="store.query ? '换个关键词试试。' : '新建第一条 skill。'"
    />
    <div v-else class="skill-repo-list" data-testid="skills-list">
      <button
        v-for="skill in list"
        :key="skill.id"
        type="button"
        class="skill-repo-row"
        :class="{ disabled: !skill.enabled }"
        data-testid="skill-row"
        :data-skill-id="skill.id"
        :data-enabled="skill.enabled ? 'true' : 'false'"
        @click="openEdit(skill)"
      >
        <span class="skill-repo-main">
          <span class="skill-repo-title">
            <span class="skill-repo-name">{{ skill.name }}</span>
            <span class="skill-repo-slug mono">{{ skill.slug || skill.id }}</span>
            <Tag v-if="creatorLabel(skill)" class="skill-repo-tag">{{ creatorLabel(skill) }}</Tag>
            <Tag v-if="skill.defaultSelected" class="skill-repo-tag">默认选中</Tag>
            <Tag v-if="!skill.enabled" class="skill-repo-tag skill-repo-tag--off">已停用</Tag>
          </span>
          <span v-if="skill.description" class="skill-repo-desc">{{ skill.description }}</span>
        </span>
        <span class="skill-repo-meta mono">
          {{ shortTime(skill.updatedAt) }} · 已选 {{ usageCount(skill.id) }} 个 agent
        </span>
      </button>
    </div>

    <SkillEditorDialog v-if="editorOpen" :skill="editing" :on-close="closeEditor" :on-saved="() => store.load(true)" />
  </div>
</template>

<style scoped>
/* Flat repository rows — prototype styles/skills.css
   "shared skill repository (Settings)". */
.skills-repo { display: grid; gap: var(--space-3); }
.skill-repo-toolbar { display: flex; align-items: center; gap: var(--space-2); flex-wrap: wrap; }
.skill-repo-toolbar .btn { height: 40px; flex: 0 0 auto; white-space: nowrap; }
.skill-search { position: relative; flex: 1; min-width: 0; }
.skill-search-icon { position: absolute; left: var(--space-3); top: 50%; transform: translateY(-50%); color: var(--muted); font-size: 14px; pointer-events: none; }
.skill-repo-search { height: 40px; padding-left: var(--space-7); }
.skill-repo-list { display: grid; gap: var(--space-1-5); }
.skill-repo-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-4);
  width: 100%;
  border: 1px solid var(--hair);
  border-radius: 6px;
  background: var(--sheet);
  padding: var(--space-2-5) var(--space-3);
  text-align: left;
  color: var(--ink);
}
.skill-repo-row:hover { border-color: var(--hair-strong); background: var(--sheet-2); }
.skill-repo-row.disabled { opacity: .66; }
.skill-repo-main { display: grid; gap: var(--space-0-75); min-width: 0; flex: 1; }
.skill-repo-title { display: flex; align-items: center; gap: var(--space-2); flex-wrap: wrap; min-width: 0; }
.skill-repo-name { font-size: 12.5px; font-weight: 600; line-height: 1.45; }
.skill-repo-slug { font-size: 9px; color: var(--muted); }
.skill-repo-tag { font-size: 8px; }
.skill-repo-tag--off { color: var(--amber); }
.skill-repo-desc { color: var(--muted); font-size: 11.5px; line-height: 1.55; }
.skill-repo-meta { color: var(--muted); font-size: 10px; white-space: nowrap; align-self: center; flex: 0 0 auto; }
@media (max-width: 720px) {
  .skill-repo-toolbar { align-items: stretch; flex-direction: column; }
  .skill-repo-row { flex-direction: column; align-items: flex-start; gap: var(--space-1-5); }
  .skill-repo-meta { white-space: normal; }
}
</style>
