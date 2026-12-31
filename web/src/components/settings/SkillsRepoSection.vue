<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import type { Skill } from '../../api/types'
import { formatShortTime } from '../../lib/settingsView'
import { useAgentsStore } from '../../stores/agents'
import { useEventsStore } from '../../stores/events'
import { useSkillsStore } from '../../stores/skills'
import Button from '../ui/Button.vue'
import EmptyState from '../ui/EmptyState.vue'
import ErrorBanner from '../ui/ErrorBanner.vue'
import Icon from '../ui/Icon.vue'
import Skeleton from '../ui/Skeleton.vue'
import Tag from '../ui/Tag.vue'
import TextInput from '../ui/TextInput.vue'
import SkillEditorDialog from '../skills/SkillEditorDialog.vue'

/**
 * Settings → 06 Skills 仓库. Flat shared repository + search + the full real
 * document-style editor dialog (create/edit slug/name/description/body,
 * Markdown preview, defaultSelected, enabled, delete).
 */
const store = useSkillsStore()
const events = useEventsStore()
const agents = useAgentsStore()
const editing = ref<Skill | null>(null)
const editorOpen = ref(false)

const list = computed(() => store.filtered)

const creatorLabels: Record<string, string> = {
  platform: '平台自带',
  boss: '老板',
  leader: 'Leader',
  cos: 'CoS',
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

function metaText(skill: Skill): string {
  const parts: string[] = []
  const updated = formatShortTime(skill.updatedAt || skill.createdAt)
  if (updated) parts.push(updated)
  parts.push(`已选 ${usageCount(skill.id)} 个 agent`)
  return parts.join(' · ')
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

watch(
  () => events.resyncEpoch,
  (epoch) => {
    if (epoch) void store.load(true)
  },
)
</script>

<template>
  <div class="skills-repo" data-testid="skills-repo">
    <ErrorBanner
      v-if="store.available === false || store.error"
      :message="store.available === false ? 'Skills 仓库暂不可用。' : store.error"
      hint="请稍后重试。"
      :on-retry="retryLoad"
      test-id="skills-unavailable"
    />

    <p class="skills-repo-note" data-testid="skills-ownership-note">
      归属：平台自带 / 老板 / Leader / CoS。平台自带由平台提供，内置条目不可被 leader / CoS 改删；boss 可管理全部条目。
      “默认选中”仅 boss 在这里设置，用于新建 leader 的默认勾选；leader / CoS 自建 skill 不能设为全局默认。
    </p>
    <div class="skill-repo-toolbar">
      <div class="skill-search">
        <Icon name="search" :size="14" aria-hidden="true" />
        <TextInput
          v-model="store.query"
          type="search"
          class="skill-repo-search"
          data-testid="skills-search"
          placeholder="搜索名称 / 说明 / 创建者"
          aria-label="搜索 skill"
        />
      </div>
      <Button size="sm" data-testid="skills-add" :disabled="store.available === false" :on-click="openCreate">
        ＋ 新增 skill
      </Button>
    </div>

    <Skeleton
      v-if="store.loading && !list.length"
      variant="row"
      :count="4"
      test-id="skills-loading"
    />
    <EmptyState
      v-else-if="!list.length"
      :title="store.query ? '没有匹配的 skill' : '还没有 skill'"
      :description="
        store.query
          ? '换个关键词，或清空搜索查看仓库全部 skill。'
          : 'Skill 让 agent 复用一套做法；点右上角「＋ 新增 skill」创建第一个。'
      "
      data-testid="skills-empty"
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
        :data-created-by-kind="skill.createdByKind || ''"
        :data-default-selected="skill.defaultSelected ? 'true' : 'false'"
        @click="openEdit(skill)"
      >
        <span class="skill-repo-main">
          <span class="def-k">
            {{ skill.name }}
            <span class="skill-slug">{{ skill.slug || skill.id }}</span>
            <Tag v-if="creatorLabel(skill)" data-testid="skill-row-owner-tag">{{ creatorLabel(skill) }}</Tag>
            <Tag v-if="skill.defaultSelected" data-testid="skill-row-default-tag" title="仅 boss 可设的全局默认勾选">默认选中（boss）</Tag>
            <Tag v-if="!skill.enabled">已停用</Tag>
          </span>
          <span v-if="skill.description" class="def-d">{{ skill.description }}</span>
        </span>
        <span class="skill-repo-meta mono">{{ metaText(skill) }}</span>
      </button>
    </div>

    <SkillEditorDialog v-if="editorOpen" :skill="editing" :on-close="closeEditor" :on-saved="() => store.load(true)" />
  </div>
</template>

<style scoped>
.skills-repo {
  display: grid;
  gap: var(--space-2);
}
.skills-repo-note {
  margin: 0;
  font-size: var(--font-size-sm);
  line-height: var(--line-height-1-65);
  color: var(--muted);
}
.skills-repo .skill-repo-toolbar {
  margin-top: 0;
}
.skills-repo .skill-repo-row {
  cursor: pointer;
  font: inherit;
}
.skills-repo .skill-repo-row .def-k {
  display: inline-flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--space-1-5);
}
.skills-repo .skill-repo-row .def-d {
  margin-top: 0;
}
@media (max-width: 720px) {
  .skills-repo .skill-repo-row {
    align-items: flex-start;
    flex-direction: column;
    gap: var(--space-1-5);
  }
  .skills-repo .skill-repo-meta {
    white-space: normal;
  }
}
</style>
