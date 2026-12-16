<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import { getKnowledgeTree } from '../api/knowledge'
import { routePath } from '../router'
import { displayStatus, statusLabel } from '../lib/agent'
import { requirementStatusLabel } from '../lib/status'
import { useAgentsStore } from '../stores/agents'
import { useProjectsStore } from '../stores/projects'
import Icon from './Icon.vue'

/**
 * Global Cmd+K search — leader / project / requirement / knowledge file names.
 * Does NOT include the Secretary (spec §2) and never changes site.
 * Knowledge full-text search is P2 (no global endpoint yet); file names come
 * from the existing per-project tree endpoint and are cached per open.
 */
const props = defineProps<{
  mobile: boolean
  onClose: () => void
  onNavigate: (path: string) => void
}>()

interface SearchEntry {
  type: 'leader' | 'project' | 'requirement' | 'knowledge'
  title: string
  meta: string
  path: string
  key: string
}

const agents = useAgentsStore()
const projectsStore = useProjectsStore()

const query = ref('')
const input = ref<HTMLInputElement | null>(null)
const knowledge = ref<{ projectId: string; projectName: string; path: string; name: string }[]>([])
const loading = ref(false)

onMounted(() => {
  void hydrate()
  void nextTick(() => input.value?.focus())
  window.addEventListener('keydown', onKeydown)
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onKeydown)
})

async function hydrate(): Promise<void> {
  loading.value = true
  try {
    void agents.load()
    await projectsStore.loadProjects()
    void projectsStore.prefetchDetails()
    const rows = await Promise.all(
      projectsStore.projects.map(async (project) => {
        try {
          const tree = await getKnowledgeTree(project.id)
          return tree.files.map((file) => ({
            projectId: project.id,
            projectName: project.name,
            name: file.path.split('/').pop() || file.path,
            path: file.path,
          }))
        } catch {
          return []
        }
      }),
    )
    knowledge.value = rows.flat()
  } finally {
    loading.value = false
  }
}

const leaders = computed(() =>
  agents.agents
    .filter((agent) => agent.role !== 'niuma' && agent.role !== 'secretary')
    .map((agent) => ({ agent, name: agent.name })),
)

const entries = computed<SearchEntry[]>(() => {
  const q = query.value.trim().toLowerCase()
  const match = (...values: (string | undefined)[]) =>
    !q || values.some((value) => value?.toLowerCase().includes(q))
  const leaderEntries: SearchEntry[] = leaders.value
    .filter(({ agent }) => match(agent.name, agent.runtime, agent.status))
    .map(({ agent }) => ({
      type: 'leader',
      title: agent.name,
      meta: `${agent.runtime} · ${statusLabel(displayStatus(agent), agent.statusRaw)}`,
      path: routePath({ name: 'leader', leaderId: agent.id, room: 'direct' }),
      key: `leader:${agent.id}`,
    }))
  const projectEntries: SearchEntry[] = projectsStore.projects
    .filter((project) => match(project.name, project.description))
    .map((project) => ({
      type: 'project',
      title: project.name,
      meta: `${projectsStore.details[project.id]?.requirements?.length ?? 0} 个需求`,
      path: routePath({ name: 'project', projectId: project.id }),
      key: `project:${project.id}`,
    }))
  const requirementEntries: SearchEntry[] = projectsStore.projects.flatMap((project) =>
    (projectsStore.details[project.id]?.requirements ?? [])
      .filter((requirement) => match(requirement.title, requirement.goal))
      .map((requirement) => ({
        type: 'requirement' as const,
        title: requirement.title,
        meta: `${project.name} · ${requirementStatusLabel(requirement.status)}`,
        path: routePath({
          name: 'project-requirement',
          projectId: project.id,
          requirementId: requirement.id,
        }),
        key: `requirement:${requirement.id}`,
      })),
  )
  const knowledgeEntries: SearchEntry[] = knowledge.value
    .filter((file) => match(file.name, file.path, file.projectName))
    .map((file) => ({
      type: 'knowledge',
      title: file.name,
      meta: `${file.projectName} · ${file.path}`,
      path: routePath({
        name: 'project-knowledge',
        projectId: file.projectId,
        fileId: file.path,
      }),
      key: `knowledge:${file.projectId}:${file.path}`,
    }))
  return [...leaderEntries, ...projectEntries, ...requirementEntries, ...knowledgeEntries]
})

const groups = computed(() => [
  { type: 'leader', label: 'Leader', items: entries.value.filter((entry) => entry.type === 'leader') },
  { type: 'project', label: '项目', items: entries.value.filter((entry) => entry.type === 'project') },
  { type: 'requirement', label: '需求', items: entries.value.filter((entry) => entry.type === 'requirement') },
  { type: 'knowledge', label: '知识库', items: entries.value.filter((entry) => entry.type === 'knowledge') },
])

function open(entry: SearchEntry): void {
  props.onNavigate(entry.path)
  props.onClose()
}

function onKeydown(event: KeyboardEvent): void {
  if (event.key === 'Escape') {
    event.preventDefault()
    props.onClose()
  }
}
</script>

<template>
  <div
    class="search-overlay"
    :class="{ 'is-mobile': props.mobile }"
    data-testid="search-overlay"
    @click.self="props.onClose"
  >
    <section class="search-panel" role="dialog" aria-modal="true" aria-label="全局搜索">
      <header class="search-head">
        <button v-if="props.mobile" type="button" class="search-back" aria-label="关闭搜索" @click="props.onClose">
          <Icon name="arrow-left" :size="18" />
        </button>
        <Icon name="search" :size="17" class="search-icon" />
        <input
          ref="input"
          v-model="query"
          class="search-input"
          data-testid="search-input"
          placeholder="搜索 leader、项目、需求、知识库"
          aria-label="全局搜索"
          autocomplete="off"
          spellcheck="false"
        />
        <button v-if="!props.mobile" type="button" class="search-close" aria-label="关闭" @click="props.onClose">Esc</button>
      </header>
      <div v-if="query.trim()" class="search-results">
        <section v-for="group in groups" :key="group.type" class="search-group">
          <template v-if="group.items.length">
            <div class="search-group-label">{{ group.label }}</div>
            <button
              v-for="entry in group.items"
              :key="entry.key"
              type="button"
              class="search-result"
              data-testid="search-result"
              :data-result-type="entry.type"
              @click="open(entry)"
            >
              <span class="search-result-title">{{ entry.title }}</span>
              <span class="search-result-meta">{{ entry.meta }}</span>
              <Icon name="chevron-right" :size="13" />
            </button>
          </template>
        </section>
        <div v-if="!entries.length && !loading" class="search-empty">没有匹配结果。</div>
      </div>
    </section>
  </div>
</template>
