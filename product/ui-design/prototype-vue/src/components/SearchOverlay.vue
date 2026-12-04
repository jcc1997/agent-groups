<script setup lang="ts">
import { computed, nextTick, onMounted, ref } from 'vue'
import type { Leader, Project } from '../types'
import { knowledgeFiles } from '../lib/knowledge'
import { routePath } from '../router'
import Icon from './Icon.vue'

const props = defineProps<{
  mobile: boolean
  leaders: Leader[]
  projects: Project[]
  onClose: () => void
  onNavigate: (path: string) => void
}>()

interface SearchEntry {
  type: 'leader' | 'project' | 'requirement' | 'knowledge'
  title: string
  meta: string
  path: string
}

const query = ref('')
const input = ref<HTMLInputElement | null>(null)
onMounted(() => nextTick(() => input.value?.focus()))

const entries = computed<SearchEntry[]>(() => {
  const q = query.value.trim().toLowerCase()
  const match = (...values: (string | undefined)[]) =>
    !q || values.some((value) => value?.toLowerCase().includes(q))
  const projectId = props.projects[0]?.id || ''
  return [
    ...props.leaders.filter((leader) => match(leader.name, leader.runtime, leader.status)).map((leader) => ({
      type: 'leader' as const,
      title: leader.name,
      meta: `${leader.runtime} · ${leader.status}`,
      path: routePath({ name: 'leader', leaderId: leader.id, room: 'direct' }),
    })),
    ...props.projects.filter((project) => match(project.name)).map((project) => ({
      type: 'project' as const,
      title: project.name,
      meta: `${project.requirements.length} 个需求`,
      path: routePath({ name: 'project', projectId: project.id }),
    })),
    ...props.projects.flatMap((project) =>
      project.requirements
        .filter((requirement) => match(requirement.title, requirement.goal))
        .map((requirement) => ({
          type: 'requirement' as const,
          title: requirement.title,
          meta: `${project.name} · ${requirement.status}`,
          path: routePath({ name: 'project-requirement', projectId: project.id, requirementId: requirement.id }),
        })),
    ),
    ...(projectId
      ? Object.values(knowledgeFiles)
          .filter((file) => match(file.name, file.meta))
          .map((file) => ({
            type: 'knowledge' as const,
            title: file.name,
            meta: file.meta,
            path: routePath({ name: 'project-knowledge', projectId, fileId: file.id }),
          }))
      : []),
  ]
})

const groups = computed(() => [
  { type: 'leader', label: 'Leader', items: entries.value.filter((entry) => entry.type === 'leader') },
  { type: 'project', label: '项目', items: entries.value.filter((entry) => entry.type === 'project') },
  { type: 'requirement', label: '需求', items: entries.value.filter((entry) => entry.type === 'requirement') },
  { type: 'knowledge', label: '知识库', items: entries.value.filter((entry) => entry.type === 'knowledge') },
])

function open(entry: SearchEntry) {
  props.onNavigate(entry.path)
  props.onClose()
}
function onKeydown(event: KeyboardEvent) {
  if (event.key === 'Escape') props.onClose()
}
</script>

<template>
  <div class="search-overlay" :class="{ 'is-mobile': props.mobile }" @click.self="props.onClose" @keydown="onKeydown">
    <section class="search-panel" role="dialog" aria-label="全局搜索">
      <header class="search-head">
        <button v-if="props.mobile" type="button" class="search-back" aria-label="关闭搜索" @click="props.onClose">
          <Icon name="arrow-left" :size="18" />
        </button>
        <Icon name="search" :size="17" class="search-icon" />
        <input ref="input" v-model="query" class="search-input" placeholder="搜索 leader、项目、需求、知识库" />
        <button v-if="!props.mobile" type="button" class="search-close" aria-label="关闭" @click="props.onClose">Esc</button>
      </header>
      <div v-if="query.trim()" class="search-results">
        <section v-for="group in groups" :key="group.type" class="search-group">
          <template v-if="group.items.length">
            <div class="search-group-label">{{ group.label }}</div>
            <button
              v-for="entry in group.items"
              :key="entry.path"
              type="button"
              class="search-result"
              @click="open(entry)"
            >
              <span class="search-result-title">{{ entry.title }}</span>
              <span class="search-result-meta">{{ entry.meta }}</span>
              <Icon name="chevron-right" :size="13" />
            </button>
          </template>
        </section>
        <div v-if="!entries.length" class="search-empty">没有匹配结果。</div>
      </div>
    </section>
  </div>
</template>
