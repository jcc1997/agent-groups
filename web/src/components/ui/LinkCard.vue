<script lang="ts">
/**
 * Module + localStorage cache of link targets already fetched for cards.
 * Re-mounting a room (or reopening its thread) renders the known title/status
 * synchronously instead of flashing the bare `#id` fallback while refreshing.
 */
interface CachedLinkData {
  projects: [string, ProjectDetail][]
  issues: [string, IssueDetail][]
  trees: [string, KnowledgeTree][]
}

const LINK_CACHE_KEY = 'ag:link-card-cache:v1'
const LINK_CACHE_MAX = 40

const linkCache = {
  projects: new Map<string, ProjectDetail>(),
  issues: new Map<string, IssueDetail>(),
  trees: new Map<string, KnowledgeTree>(),
}

let cacheHydrated = false

function hydrateLinkCache(): void {
  if (cacheHydrated) return
  cacheHydrated = true
  try {
    if (typeof localStorage === 'undefined') return
    const raw = localStorage.getItem(LINK_CACHE_KEY)
    if (!raw) return
    const parsed = JSON.parse(raw) as Partial<CachedLinkData>
    for (const [id, detail] of parsed.projects ?? []) {
      if (id && detail && !linkCache.projects.has(id)) linkCache.projects.set(id, detail)
    }
    for (const [id, detail] of parsed.issues ?? []) {
      if (id && detail && !linkCache.issues.has(id)) linkCache.issues.set(id, detail)
    }
    for (const [id, tree] of parsed.trees ?? []) {
      if (id && tree && !linkCache.trees.has(id)) linkCache.trees.set(id, tree)
    }
  } catch {
    // Corrupt or unavailable storage: fall back to live fetches only.
  }
}

function rememberLinkData<K, V>(map: Map<K, V>, key: K, value: V): void {
  map.delete(key)
  map.set(key, value)
  while (map.size > LINK_CACHE_MAX) {
    const oldest = map.keys().next().value
    if (oldest === undefined) break
    map.delete(oldest)
  }
  persistLinkCache()
}

function persistLinkCache(): void {
  try {
    if (typeof localStorage === 'undefined') return
    const payload: CachedLinkData = {
      projects: [...linkCache.projects.entries()],
      issues: [...linkCache.issues.entries()],
      trees: [...linkCache.trees.entries()],
    }
    localStorage.setItem(LINK_CACHE_KEY, JSON.stringify(payload))
  } catch {
    // Storage full/unavailable: the in-memory cache still prevents flicker.
  }
}
</script>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { getKnowledgeTree } from '../../api/knowledge'
import { getIssue, getProject, type IssueDetail, type ProjectDetail } from '../../api/projects'
import type { Issue, KnowledgeTree, Project, Task } from '../../api/types'
import {
  docTitleFromPath,
  formatIssueRef,
  parseLinkTarget,
} from '../../lib/linkCards'
import { issueStatusLabel, taskStatusLabel } from '../../lib/status'
import { useAgentsStore } from '../../stores/agents'
import { useEventsStore } from '../../stores/events'
import { useProjectsStore } from '../../stores/projects'
import Icon from './Icon.vue'

/**
 * One-row link card for Hub-internal links in chat (`content: [{type:'link'}]`).
 *
 * Issue/task/doc links show live title + status/owner (or path for docs) read
 * from the projects store when loaded, falling back to an API fetch cached on
 * this component instance. Relevant SSE activity (knowledge/board/issue/task)
 * coalesces into a single refresh so cards do not stay on stale one-shot data.
 * Missing/archived targets render disabled with「已经删除或归档」. Unknown
 * URLs stay an ordinary safe <a>.
 */
const props = defineProps<{ url: string }>()

interface InternalCard {
  kind: 'issue' | 'task' | 'doc'
  path: string
  icon: string
  title: string
  fullTitle: string
  statusRaw: string
  statusLabel: string
  ownerName: string
  docPath: string
  unavailable: boolean
}

const router = useRouter()
const projects = useProjectsStore()
const agents = useAgentsStore()
const events = useEventsStore()

const target = computed(() => parseLinkTarget(props.url))

const localProject = ref<ProjectDetail | null>(null)
const localIssue = ref<IssueDetail | null>(null)
const localTree = ref<KnowledgeTree | null>(null)
const projectState = ref<'idle' | 'loading' | 'ok' | 'error'>('idle')
const issueState = ref<'idle' | 'loading' | 'ok' | 'error'>('idle')
const treeState = ref<'idle' | 'loading' | 'ok' | 'error'>('idle')
let loadToken = 0

async function loadProjectPart(projectId: string, token: number): Promise<void> {
  if (projects.details[projectId]) {
    projectState.value = 'ok'
    return
  }
  const cached = linkCache.projects.get(projectId)
  if (cached) {
    // Render the cached title/status right away; refresh below without a loading flash.
    localProject.value = cached
    projectState.value = 'ok'
  } else {
    projectState.value = 'loading'
  }
  try {
    const detail = await getProject(projectId)
    rememberLinkData(linkCache.projects, projectId, detail)
    if (token !== loadToken) return
    localProject.value = detail
    projects.applyProjectUpdate(detail.project)
    projectState.value = 'ok'
  } catch {
    if (token !== loadToken) return
    projectState.value = 'error'
  }
}

async function loadIssuePart(issueId: string, token: number): Promise<void> {
  if (projects.issueDetails[issueId]) {
    issueState.value = 'ok'
    return
  }
  const cached = linkCache.issues.get(issueId)
  if (cached) {
    localIssue.value = cached
    issueState.value = 'ok'
  } else {
    issueState.value = 'loading'
  }
  try {
    const detail = await getIssue(issueId)
    rememberLinkData(linkCache.issues, issueId, detail)
    if (token !== loadToken) return
    localIssue.value = detail
    issueState.value = 'ok'
  } catch {
    if (token !== loadToken) return
    issueState.value = 'error'
  }
}

async function loadTreePart(projectId: string, token: number): Promise<void> {
  const cached = linkCache.trees.get(projectId)
  if (cached) {
    localTree.value = cached
    treeState.value = 'ok'
  } else {
    treeState.value = 'loading'
  }
  try {
    const tree = await getKnowledgeTree(projectId)
    rememberLinkData(linkCache.trees, projectId, tree)
    if (token !== loadToken) return
    localTree.value = tree
    treeState.value = 'ok'
  } catch {
    if (token !== loadToken) return
    treeState.value = 'error'
  }
}

function loadTarget(): void {
  const token = ++loadToken
  hydrateLinkCache()
  localProject.value = null
  localIssue.value = null
  localTree.value = null
  projectState.value = 'idle'
  issueState.value = 'idle'
  treeState.value = 'idle'
  const t = target.value
  if (t.kind === 'external' || t.kind === 'unsafe') return
  const requests: Promise<void>[] = [loadProjectPart(t.projectId, token)]
  if (t.kind === 'task') requests.push(loadIssuePart(t.issueId, token))
  if (t.kind === 'doc') requests.push(loadTreePart(t.projectId, token))
  void Promise.all(requests)
}

/* --------------------------- SSE live refresh --------------------------- */

let disposed = false
let refreshScheduled = false
let refreshRunning = false
let refreshPending = false

watch(
  () => props.url,
  () => {
    refreshPending = false
    loadTarget()
  },
  { immediate: true },
)

async function refreshStoredProject(projectId: string, token: number): Promise<void> {
  const detail = await projects.loadProject(projectId, true)
  if (detail) rememberLinkData(linkCache.projects, projectId, detail)
  if (token !== loadToken) return
  if (detail) {
    projectState.value = 'ok'
    localProject.value = detail
  } else {
    projectState.value = 'error'
  }
}

async function refreshLocalProject(projectId: string, token: number): Promise<void> {
  try {
    const detail = await getProject(projectId)
    rememberLinkData(linkCache.projects, projectId, detail)
    if (token !== loadToken) return
    localProject.value = detail
    projects.applyProjectUpdate(detail.project)
    projectState.value = 'ok'
  } catch {
    if (token !== loadToken) return
    projectState.value = 'error'
  }
}

async function refreshStoredIssue(issueId: string, token: number): Promise<void> {
  const detail = await projects.loadIssue(issueId, true)
  if (detail) rememberLinkData(linkCache.issues, issueId, detail)
  if (token !== loadToken) return
  if (detail) {
    issueState.value = 'ok'
    localIssue.value = detail
  } else {
    issueState.value = 'error'
  }
}

async function refreshLocalIssue(issueId: string, token: number): Promise<void> {
  try {
    const detail = await getIssue(issueId)
    rememberLinkData(linkCache.issues, issueId, detail)
    if (token !== loadToken) return
    localIssue.value = detail
    issueState.value = 'ok'
  } catch {
    if (token !== loadToken) return
    issueState.value = 'error'
  }
}

async function refreshTreePart(projectId: string, token: number): Promise<void> {
  try {
    const tree = await getKnowledgeTree(projectId)
    rememberLinkData(linkCache.trees, projectId, tree)
    if (token !== loadToken) return
    localTree.value = tree
    treeState.value = 'ok'
  } catch {
    if (token !== loadToken) return
    treeState.value = 'error'
  }
}

async function refreshTargetData(): Promise<void> {
  if (disposed) return
  const t = target.value
  if (t.kind !== 'issue' && t.kind !== 'task' && t.kind !== 'doc') return
  const token = ++loadToken
  const jobs: Promise<void>[] = []
  if (projects.details[t.projectId]) {
    jobs.push(refreshStoredProject(t.projectId, token))
  } else {
    jobs.push(refreshLocalProject(t.projectId, token))
  }
  if (t.kind === 'task') {
    if (projects.issueDetails[t.issueId]) {
      jobs.push(refreshStoredIssue(t.issueId, token))
    } else {
      jobs.push(refreshLocalIssue(t.issueId, token))
    }
  }
  if (t.kind === 'doc') {
    jobs.push(refreshTreePart(t.projectId, token))
  }
  await Promise.all(jobs)
}

/** Coalesce rapid SSE events into one refresh; one follow-up while in flight. */
function scheduleRefresh(): void {
  if (disposed) return
  if (refreshRunning) {
    refreshPending = true
    return
  }
  if (refreshScheduled) return
  refreshScheduled = true
  void Promise.resolve().then(async () => {
    refreshScheduled = false
    if (disposed) return
    refreshRunning = true
    try {
      await refreshTargetData()
    } finally {
      refreshRunning = false
      if (refreshPending && !disposed) {
        refreshPending = false
        scheduleRefresh()
      }
    }
  })
}

watch(
  () => events.knowledgeActivity,
  (event) => {
    if (!event || disposed) return
    const t = target.value
    if (t.kind !== 'doc' || t.projectId !== event.projectId) return
    scheduleRefresh()
  },
)

watch(
  () => events.boardActivity,
  (event) => {
    if (!event || disposed) return
    const t = target.value
    if (t.kind !== 'doc' || t.projectId !== event.projectId) return
    scheduleRefresh()
  },
)

watch(
  () => events.resyncEpoch,
  (epoch) => {
    if (epoch > 0) scheduleRefresh()
  },
)

watch(
  () => projects.issueActivity,
  (event) => {
    if (!event || disposed) return
    const t = target.value
    if (t.kind !== 'issue' && t.kind !== 'task') return
    if (t.projectId !== event.projectId) return
    if (event.issueId && event.issueId !== t.issueId) return
    scheduleRefresh()
  },
)

onBeforeUnmount(() => {
  disposed = true
  refreshPending = false
  loadToken += 1
})

function normalizeDocPath(path: string): string {
  return path.replace(/^\/+/, '').replace(/\/+$/, '')
}

function agentName(id: string): string {
  return agents.byId.get(id)?.name?.trim() || id
}

function issueOwnerName(issue: Issue): string {
  return issue.ownerName?.trim() || (issue.ownerAgentId ? agentName(issue.ownerAgentId) : '')
}

function taskOwnerName(task: Task): string {
  return task.ownerAgentId ? agentName(task.ownerAgentId) : ''
}

const internalCard = computed<InternalCard | null>(() => {
  const t = target.value
  if (t.kind !== 'issue' && t.kind !== 'task' && t.kind !== 'doc') return null

  const project: Project | undefined =
    projects.details[t.projectId]?.project ??
    projects.projects.find((item) => item.id === t.projectId) ??
    localProject.value?.project
  const projectArchived = Boolean(project && (project.status === 'archived' || project.archivedAt))

  const storeIssue: Issue | undefined =
    t.kind === 'doc'
      ? undefined
      : projects.issueDetails[t.issueId]?.issue ??
        projects.details[t.projectId]?.issues.find((item) => item.id === t.issueId)
  const issue: Issue | undefined =
    t.kind === 'doc'
      ? undefined
      : storeIssue ??
        localProject.value?.issues.find((item) => item.id === t.issueId) ??
        localIssue.value?.issue

  const storeDetail = t.kind === 'task' ? projects.issueDetails[t.issueId] : undefined
  const tasks = t.kind === 'task' ? storeDetail?.tasks ?? localIssue.value?.tasks ?? [] : []
  // Deep links use the `#task-{number}` anchor rendered by IssueDetail; older
  // links may still carry the task id after `#task-`.
  const task =
    t.kind === 'task'
      ? tasks.find((item) => item.id === t.taskId) ??
        tasks.find((item) => (item.number ?? 0) > 0 && String(item.number) === t.taskId)
      : undefined

  const docFile =
    t.kind === 'doc' && localTree.value
      ? localTree.value.files.find(
          (file) => normalizeDocPath(file.path) === normalizeDocPath(t.docPath),
        )
      : undefined

  let unavailable = false
  if (projectState.value === 'error') {
    unavailable = true
  } else if (t.kind === 'issue') {
    if (issue) unavailable = projectArchived || issue.status === 'archived'
    else unavailable = projectState.value === 'ok'
  } else if (t.kind === 'task') {
    if (issueState.value === 'error') unavailable = true
    else if (task) unavailable = projectArchived
    else unavailable = issueState.value === 'ok'
  } else if (treeState.value === 'error') {
    unavailable = true
  } else if (treeState.value === 'ok') {
    unavailable = !docFile || projectArchived
  }

  if (t.kind === 'issue') {
    const title = issue?.title?.trim() || formatIssueRef(t.issueId)
    return {
      kind: 'issue',
      path: t.path,
      icon: 'book',
      title,
      fullTitle: title,
      statusRaw: issue?.status ?? '',
      statusLabel: issue ? issueStatusLabel(issue.status) : '',
      ownerName: issue ? issueOwnerName(issue) : '',
      docPath: '',
      unavailable,
    }
  }
  if (t.kind === 'task') {
    const title = task?.title?.trim() || formatIssueRef(t.taskId)
    return {
      kind: 'task',
      path: t.path,
      icon: 'task',
      title,
      fullTitle: title,
      statusRaw: task?.status ?? '',
      statusLabel: task ? taskStatusLabel(task.status) : '',
      ownerName: task ? taskOwnerName(task) : '',
      docPath: '',
      unavailable,
    }
  }
  return {
    kind: 'doc',
    path: t.route,
    icon: 'file',
    title: docTitleFromPath(t.docPath),
    fullTitle: t.docPath,
    statusRaw: '',
    statusLabel: '',
    ownerName: '',
    docPath: t.docPath,
    unavailable,
  }
})

const external = computed(() => (target.value.kind === 'external' ? target.value : null))
const unsupported = computed(() => (target.value.kind === 'unsafe' ? target.value.raw : ''))

function openCard(event: MouseEvent): void {
  const card = internalCard.value
  if (!card || card.unavailable) return
  event.stopPropagation()
  if (event.metaKey || event.ctrlKey) {
    window.open(card.path, '_blank', 'noopener')
    return
  }
  if (router) void router.push(card.path)
}

function onAuxClick(event: MouseEvent): void {
  const card = internalCard.value
  if (!card || card.unavailable || event.button !== 1) return
  event.preventDefault()
  event.stopPropagation()
  window.open(card.path, '_blank', 'noopener')
}
</script>

<template>
  <button
    v-if="internalCard"
    type="button"
    class="link-card"
    :class="[`link-card--${internalCard.kind}`, { 'is-unavailable': internalCard.unavailable }]"
    data-testid="link-card"
    :data-kind="internalCard.kind"
    :data-unavailable="internalCard.unavailable ? 'true' : undefined"
    :disabled="internalCard.unavailable"
    :title="internalCard.fullTitle"
    :aria-disabled="internalCard.unavailable ? 'true' : undefined"
    :aria-label="internalCard.unavailable ? `${internalCard.title}：已经删除或归档` : `打开 ${internalCard.title}`"
    @click="openCard"
    @auxclick="onAuxClick"
  >
    <span class="link-card-icon" aria-hidden="true"><Icon :name="internalCard.icon" :size="15" /></span>
    <span class="link-card-title" data-testid="link-card-title" :title="internalCard.fullTitle">{{ internalCard.title }}</span>
    <span class="link-card-meta" data-testid="link-card-meta">
      <template v-if="internalCard.unavailable">已经删除或归档</template>
      <template v-else-if="internalCard.kind === 'doc'">{{ internalCard.docPath }}</template>
      <template v-else>
        <span
          v-if="internalCard.statusLabel"
          class="link-card-status"
          data-testid="link-card-status"
          :data-status="internalCard.statusRaw"
        >{{ internalCard.statusLabel }}</span>
        <span v-if="internalCard.ownerName" class="link-card-owner" data-testid="link-card-owner">{{ internalCard.ownerName }}</span>
      </template>
    </span>
    <span v-if="!internalCard.unavailable" class="link-card-chevron" aria-hidden="true">›</span>
  </button>
  <a
    v-else-if="external"
    class="link-card link-card--external"
    data-testid="link-card"
    data-kind="external"
    :href="external.href"
    target="_blank"
    rel="noopener noreferrer"
    :title="external.href"
    @click.stop
  >
    <span class="link-card-icon" aria-hidden="true"><Icon name="link" :size="15" /></span>
    <span class="link-card-title" data-testid="link-card-title" :title="external.href">{{ external.label }}</span>
    <span class="link-card-chevron" aria-hidden="true">›</span>
  </a>
  <span
    v-else
    class="link-card link-card--unsupported is-unavailable"
    data-testid="link-card"
    data-kind="external"
    data-unavailable="true"
    :title="unsupported"
  >
    <span class="link-card-icon" aria-hidden="true"><Icon name="link" :size="15" /></span>
    <span class="link-card-title" data-testid="link-card-title">{{ unsupported || '无效链接' }}</span>
    <span class="link-card-meta">无法打开</span>
  </span>
</template>

<style scoped>
.link-card {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  width: 100%;
  max-width: 440px;
  min-width: 0;
  padding: var(--space-2) var(--space-2-5);
  border: 1px solid var(--hair-strong);
  border-radius: var(--radius-lg);
  background: var(--sheet);
  color: var(--ink);
  font-family: var(--sans);
  font-size: var(--font-size-lg);
  line-height: var(--line-height-1-35);
  text-align: left;
  text-decoration: none;
  cursor: pointer;
}
button.link-card {
  appearance: none;
}
.link-card:hover:not(:disabled) { background: var(--sheet-2); }
.link-card:focus-visible { outline: var(--focus-outline); outline-offset: -2px; }
.link-card-icon {
  flex: 0 0 auto;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 18px;
  height: 18px;
  color: var(--copper-ink);
}
.link-card-title {
  flex: 1 1 auto;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-family: var(--serif);
  font-size: var(--font-size-13-5);
  color: var(--ink);
}
.link-card-meta {
  flex: 0 1 auto;
  display: inline-flex;
  align-items: baseline;
  gap: var(--space-2);
  max-width: 48%;
  min-width: 0;
  font-family: var(--mono);
  font-size: var(--font-size-xs);
  line-height: var(--line-height-1-45);
  color: var(--muted);
  white-space: nowrap;
}
.link-card-meta > span {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
}
.link-card-status { color: var(--ink-2); }
.link-card-chevron { flex: 0 0 auto; color: var(--muted); }
.link-card.is-unavailable,
.link-card:disabled {
  border-color: var(--hair);
  background: var(--sheet-2);
  color: var(--muted);
  cursor: not-allowed;
}
.link-card.is-unavailable .link-card-title,
.link-card:disabled .link-card-title,
.link-card.is-unavailable .link-card-icon,
.link-card:disabled .link-card-icon {
  color: var(--muted);
}
</style>
