<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import { getKnowledgeTree } from '../api/knowledge'
import { getIssue } from '../api/projects'
import type { Issue, Task } from '../api/types'
import { routePath } from '../router'
import { displayStatus, statusLabel } from '../lib/agent'
import { issueStatusLabel, taskStatusLabel } from '../lib/status'
import { useAgentsStore } from '../stores/agents'
import { useProjectsStore } from '../stores/projects'
import Icon from './Icon.vue'

/**
 * Global Cmd+K search over the six boss-facing kinds: projects, issues,
 * tasks, leader rooms, agents, and knowledge documents. Meetings were removed
 * from the page frame; CoS has no room entry here (it floats on every page),
 * while every agent (Leader / niuma / CoS) has an Agent entry.
 * Knowledge full-text search is still P2; document entries come from the
 * per-project tree endpoint.
 */
const props = defineProps<{
  mobile: boolean
  onClose: () => void
  onNavigate: (path: string) => void
}>()

type SearchResultType = 'project' | 'issue' | 'task' | 'room' | 'agent' | 'knowledge'

interface SearchEntry {
  type: SearchResultType
  title: string
  meta: string
  path: string
  key: string
}

interface KnowledgeRow {
  projectId: string
  projectName: string
  path: string
  name: string
}

interface LoadedIssue {
  projectId: string
  projectName: string
  issue: Issue
}

interface TaskRow {
  projectId: string
  projectName: string
  issue: Issue
  task: Task
}

const agents = useAgentsStore()
const projectsStore = useProjectsStore()

const query = ref('')
const input = ref<HTMLInputElement | null>(null)
const knowledge = ref<KnowledgeRow[]>([])
const taskRows = ref<TaskRow[]>([])
const loading = ref(false)

onMounted(() => {
  void hydrate()
  void nextTick(() => input.value?.focus())
  window.addEventListener('keydown', onKeydown)
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onKeydown)
})

async function loadKnowledgeRows(): Promise<KnowledgeRow[]> {
  const rows = await Promise.all(
    projectsStore.projects.map(async (project) => {
      try {
        const tree = await getKnowledgeTree(project.id)
        return tree.files.map((file) => ({
          projectId: project.id,
          projectName: project.name,
          path: file.path,
          name: file.path.split('/').pop() || file.path,
        }))
      } catch {
        return []
      }
    }),
  )
  return rows.flat()
}

/** Task entries come from each loaded issue's detail; one failure never drops the rest. */
async function loadTaskRows(): Promise<TaskRow[]> {
  const issues: LoadedIssue[] = []
  for (const project of projectsStore.projects) {
    const detail = projectsStore.details[project.id]
    for (const issue of detail?.issues ?? []) {
      issues.push({ projectId: project.id, projectName: project.name, issue })
    }
  }
  const rows = await Promise.all(
    issues.map(async (row) => {
      try {
        const detail = await getIssue(row.issue.id)
        return detail.tasks.map((task) => ({
          projectId: row.projectId,
          projectName: row.projectName,
          issue: row.issue,
          task,
        }))
      } catch {
        return []
      }
    }),
  )
  return rows.flat()
}

async function hydrate(): Promise<void> {
  loading.value = true
  try {
    await Promise.allSettled([agents.load(), projectsStore.loadProjects()])
    await projectsStore.prefetchDetails()
    const [knowledgeRows, loadedTaskRows] = await Promise.all([loadKnowledgeRows(), loadTaskRows()])
    knowledge.value = knowledgeRows
    taskRows.value = loadedTaskRows
  } finally {
    loading.value = false
  }
}

function agentRoleLabel(role: string): string {
  const raw = (role || '').toLowerCase()
  if (raw === 'cos') return 'CoS'
  if (raw === 'leader') return 'Leader'
  if (raw === 'niuma') return 'niuma'
  return role || 'Agent'
}

const entries = computed<SearchEntry[]>(() => {
  const q = query.value.trim().toLowerCase()
  const match = (...values: (string | undefined)[]) =>
    !q || values.some((value) => value?.toLowerCase().includes(q))

  const projectEntries: SearchEntry[] = projectsStore.projects
    .filter((project) => match(project.name, project.description))
    .map((project) => ({
      type: 'project',
      title: project.name,
      meta: `${projectsStore.details[project.id]?.issues?.length ?? 0} 个 issue`,
      path: routePath({ name: 'project', projectId: project.id }),
      key: `project:${project.id}`,
    }))

  const issueEntries: SearchEntry[] = projectsStore.projects.flatMap((project) =>
    (projectsStore.details[project.id]?.issues ?? [])
      .filter((issue) => match(issue.title, issue.goal))
      .map((issue) => ({
        type: 'issue' as const,
        title: issue.title,
        meta: `${project.name} · ${issueStatusLabel(issue.status)}`,
        path: routePath({
          name: 'project-issue',
          projectId: project.id,
          issueId: issue.id,
        }),
        key: `issue:${issue.id}`,
      })),
  )

  const taskEntries: SearchEntry[] = taskRows.value
    .filter(({ task }) => match(task.title, task.description))
    .map(({ projectId, projectName, issue, task }) => ({
      type: 'task',
      title: task.title,
      meta: `${projectName} · ${issue.title} · ${taskStatusLabel(task.status)}`,
      path: `${routePath({ name: 'project-issue', projectId, issueId: issue.id })}#task-${task.id}`,
      key: `task:${issue.id}:${task.id}`,
    }))

  const roomEntries: SearchEntry[] = agents.agents
    .filter((agent) => agent.role !== 'niuma' && agent.role !== 'cos')
    .filter((agent) =>
      match(
        agent.name,
        agent.runtime,
        statusLabel(displayStatus(agent), agent.statusRaw),
      ),
    )
    .map((agent) => ({
      type: 'room',
      title: agent.name,
      meta: `Leader 房间 · ${agent.runtime || '—'} · ${statusLabel(displayStatus(agent), agent.statusRaw)}`,
      path: routePath({ name: 'leader', leaderId: agent.id, room: 'direct' }),
      key: `room:${agent.id}`,
    }))

  const agentEntries: SearchEntry[] = agents.agents
    .map((agent) => {
      const role = agentRoleLabel(agent.role)
      const status = statusLabel(displayStatus(agent), agent.statusRaw)
      return { agent, role, status }
    })
    .filter(({ agent, role, status }) => match(agent.name, role, agent.runtime, status, agent.id))
    .map(({ agent, role, status }) => ({
      type: 'agent',
      title: agent.name,
      meta: `${role} · ${agent.runtime || '—'} · ${status}`,
      path: routePath({ name: 'leader-config', leaderId: agent.id }),
      key: `agent:${agent.id}`,
    }))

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

  return [
    ...projectEntries,
    ...issueEntries,
    ...taskEntries,
    ...roomEntries,
    ...agentEntries,
    ...knowledgeEntries,
  ]
})

const groups = computed(() => [
  { type: 'project', label: '项目', items: entries.value.filter((entry) => entry.type === 'project') },
  { type: 'issue', label: 'issue', items: entries.value.filter((entry) => entry.type === 'issue') },
  { type: 'task', label: 'task', items: entries.value.filter((entry) => entry.type === 'task') },
  { type: 'room', label: '房间', items: entries.value.filter((entry) => entry.type === 'room') },
  { type: 'agent', label: 'Agent', items: entries.value.filter((entry) => entry.type === 'agent') },
  { type: 'knowledge', label: '文档', items: entries.value.filter((entry) => entry.type === 'knowledge') },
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
          placeholder="搜索项目、issue、task、房间、Agent、文档"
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
