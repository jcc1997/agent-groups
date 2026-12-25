<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import type { Project, Issue, Task } from '../../api/types'
import { formatDateTime } from '../../lib/format'
import { issueFilterEmptyText } from '../../lib/projectFilter'
import { issueOwnerView } from '../../lib/issueOwner'
import {
  isArchivedProject,
  projectCountsLabel,
  projectLocationSummary,
} from '../../lib/projectShell'
import { issueStatusLabel, issueStatusTone, taskStatusLabel, taskStatusTone } from '../../lib/status'
import type { PageProps } from '../../types'
import BoardContent from '../room/BoardContent.vue'
import CreateProjectDialog from '../projects/CreateProjectDialog.vue'
import Avatar from '../ui/Avatar.vue'
import Button from '../ui/Button.vue'
import EmptyState from '../ui/EmptyState.vue'
import ErrorBanner from '../ui/ErrorBanner.vue'
import Icon from '../ui/Icon.vue'
import IconButton from '../ui/IconButton.vue'
import PageHeader from '../ui/PageHeader.vue'
import Skeleton from '../ui/Skeleton.vue'
import SplitLayout from '../ui/SplitLayout.vue'
import KnowledgeFileView from './KnowledgeFileView.vue'
import KnowledgeTree from './KnowledgeTree.vue'
import IssueDetail from './IssueDetail.vue'
import IssueFilterBar from './IssueFilterBar.vue'
import ProjectPlaybookPanel from './ProjectPlaybookPanel.vue'
import { useProjectWorkspace } from './useProjectWorkspace'
import { useProjectsStore } from '../../stores/projects'

/**
 * Desktop projects workspace (`/projects`, `/projects/:id`,
 * `/projects/:id/issues/:issueId`, `/projects/:id/playbook`,
 * `/projects/:id/docs`, `/projects/:id/settings`) — F slice.
 *
 * Left rail lists projects only (counts, archived toggle); the pane holds the
 * project header/actions, per-project tabs (issue / Playbook / 文档), and the
 * existing issue/knowledge views until T6b/T7 replace their contents.
 */
const props = defineProps<PageProps>()
const projectsStore = useProjectsStore()
const ws = useProjectWorkspace(props, { rootOverview: true })

const {
  routeName,
  projectId,
  issueId,
  activeProjectId,
  knowledgeFileId,
  projects,
  projectsLoading,
  projectsError,
  project,
  issues,
  issueFilter,
  filteredIssues,
  setIssueFilter,
  projectLoading,
  projectError,
  selectedIssue,
  issueTasks,
  issueLoading,
  issueError,
  issueActionBusy,
  issueActionError,
  boardView,
  boardPageId,
  boardBlockId,
  pendingTaskId,
  canCancel,
  canReopen,
  agents,
  knowledgeFiles,
  knowledgeLoading,
  knowledgeError,
  fileContent,
  fileLoading,
  fileError,
  fileNotFound,
  createOpen,
  creating,
  loadProjects,
  openProject,
  openIssue,
  openProjects,
  openIssuesTab,
  openPlaybookTab,
  openDocsTab,
  openKnowledge,
  openLeader,
  openBoard,
  backToIssue,
  backToProject,
  ownerOf,
  agentById,
  refreshIssue,
  retryProject,
  cancelSelectedIssue,
  reopenSelectedIssue,
  reloadKnowledge,
  reloadFile,
  issueDetailOf,
  issueLoadingOf,
  issueErrorOf,
  openCreate,
  closeCreate,
  createProject,
  editOpen,
  savingEdit,
  openEdit,
  closeEdit,
  updateProject,
  formNodes,
  archiveProject,
  unarchiveProject,
  routeHash,
  playbookContent,
  playbookUpdatedAt,
  playbookLoading,
  playbookError,
  savePlaybook,
  retryPlaybook,
} = ws

const showArchived = ref(false)
const menuOpen = ref(false)
const menuWrapRef = ref<HTMLElement | null>(null)
const expandedReqId = ref('')

const isProjectsRoot = computed(() => routeName.value === 'projects')
const isOverviewRoute = computed(() => routeName.value === 'projects' || routeName.value === 'project')
const isKnowledgeRoute = computed(() => routeName.value === 'project-knowledge')
const isSettingsRoute = computed(() => routeName.value === 'project-settings')
const isIssueRoute = computed(() => routeName.value === 'project-issue')
const isPlaybookRoute = computed(() => routeName.value === 'project-playbook')

const rootTestId = computed(() => {
  if (isProjectsRoot.value) return 'projects-page'
  if (isKnowledgeRoute.value) return 'knowledge-page'
  return 'project-page'
})

const showListSkeleton = computed(() => projectsLoading.value && !projects.value.length)
const showSplit = computed(() => !isProjectsRoot.value || projects.value.length > 0 || Boolean(activeProjectId.value))
const issueTasksLoading = computed(() => issueLoading.value && !issueDetailOf(issueId.value))
const issuePageError = computed(() => [projectError.value, issueError.value].filter(Boolean).join(' · '))
const issueEmptyText = computed(() =>
  issueFilterEmptyText(issueFilter.value, issues.value.length > 0),
)

const visibleProjects = computed(() =>
  showArchived.value
    ? projects.value
    : projects.value.filter((item) => !isArchivedProject(item)),
)

const activeTab = computed<'issues' | 'playbook' | 'docs' | ''>(() => {
  if (
    routeName.value === 'projects' ||
    routeName.value === 'project' ||
    routeName.value === 'project-issue'
  ) {
    return 'issues'
  }
  if (routeName.value === 'project-playbook') return 'playbook'
  if (routeName.value === 'project-knowledge') return 'docs'
  return ''
})

const locationSummary = computed(() =>
  projectLocationSummary(project.value, formNodes.value),
)

const headerDescription = computed(() => project.value?.description || '还没有说明')

function countsLabel(item: Project): string {
  return projectCountsLabel(projectsStore.details[item.id]?.issues)
}

function retryProjects(): void {
  void loadProjects(true)
}

function toggleMenu(): void {
  menuOpen.value = !menuOpen.value
}

function onDocumentPointerDown(event: PointerEvent): void {
  if (!menuOpen.value) return
  const target = event.target as Node | null
  if (target && menuWrapRef.value?.contains(target)) return
  menuOpen.value = false
}

function onDocumentKeydown(event: KeyboardEvent): void {
  if (event.key === 'Escape') menuOpen.value = false
}

onMounted(() => {
  document.addEventListener('pointerdown', onDocumentPointerDown)
  window.addEventListener('keydown', onDocumentKeydown)
})

onBeforeUnmount(() => {
  document.removeEventListener('pointerdown', onDocumentPointerDown)
  window.removeEventListener('keydown', onDocumentKeydown)
})

function openEditFromMenu(): void {
  menuOpen.value = false
  openEdit()
}

function onArchiveClick(): void {
  menuOpen.value = false
  const current = project.value
  if (!current) return
  void (isArchivedProject(current) ? unarchiveProject(current) : archiveProject(current))
}

function ownerName(agentId?: string): string {
  return agentById(agentId)?.name ?? (agentId || '未指派')
}

function treeTasks(id: string): Task[] {
  return issueDetailOf(id)?.tasks ?? []
}

function ensureExpandedIssue(): void {
  if (!isOverviewRoute.value) return
  const list = filteredIssues.value
  if (!list.length) {
    expandedReqId.value = ''
    return
  }
  if (!expandedReqId.value || !list.some((item) => item.id === expandedReqId.value)) {
    expandedReqId.value = list[0].id
  }
  const id = expandedReqId.value
  if (id && !issueDetailOf(id) && !issueLoadingOf(id)) {
    void ensureIssueDetail(id)
  }
}

async function ensureIssueDetail(id: string): Promise<void> {
  const currentRouteName = routeName.value
  if (currentRouteName !== 'project' && currentRouteName !== 'projects') return
  // Lazy-load issue detail through the projects store (used by the inline tree).
  const store = projectsStore
  await store.loadIssue(id)
}

watch(
  () => [routeName.value, activeProjectId.value, issueFilter.value, filteredIssues.value.map((item) => item.id).join('|')] as const,
  () => {
    ensureExpandedIssue()
  },
  { immediate: true },
)

function toggleIssue(issue: Issue): void {
  if (expandedReqId.value === issue.id) {
    expandedReqId.value = ''
    return
  }
  expandedReqId.value = issue.id
  if (!issueDetailOf(issue.id)) void ensureIssueDetail(issue.id)
}

function openTaskFromTree(issue: Issue, task: Task): void {
  openIssue(issue.id, activeProjectId.value, task.id)
}

function selectKnowledgeFile(path: string): void {
  openKnowledge(path)
}
</script>

<template>
  <section
    class="desktop-project-page"
    :data-testid="rootTestId"
    :data-route="routeName"
    :data-project-id="activeProjectId || undefined"
  >
    <PageHeader title="项目">
      <template #actions>
        <Button size="sm" variant="solid" data-testid="projects-create" :on-click="openCreate">＋ 新建项目</Button>
      </template>
    </PageHeader>

    <ErrorBanner
      v-if="projectsError && projects.length"
      class="project-list-error"
      message="项目列表加载失败，请重试。"
      :hint="projectsError"
      :retrying="projectsLoading"
      :on-retry="retryProjects"
      test-id="projects-error"
    />

    <template v-if="!showSplit">
      <ErrorBanner
        v-if="projectsError"
        message="项目列表加载失败，请重试。"
        :hint="projectsError"
        :retrying="projectsLoading"
        :on-retry="retryProjects"
        test-id="projects-error"
      />
      <div v-else-if="showListSkeleton" class="project-skeleton" aria-hidden="true" data-testid="projects-loading">
        <div class="project-skeleton-line title"></div>
        <div class="project-skeleton-row"></div>
        <div class="project-skeleton-row"></div>
      </div>
      <EmptyState
        v-else
        title="还没有项目"
        description="项目用来组织一个目标的 issue、Playbook 与知识库。点「＋ 新建项目」开始，或跟 CoS 说说你想做什么。"
        data-testid="projects-empty"
      >
        <Button size="sm" variant="solid" data-testid="projects-create-empty" :on-click="openCreate">＋ 新建项目</Button>
      </EmptyState>
    </template>

    <SplitLayout v-else class="project-page" variant="directory">
      <template #index>
        <nav class="project-list" aria-label="项目列表" data-testid="project-rail">
          <Skeleton
            v-if="!projects.length && projectsLoading"
            variant="text"
            :lines="3"
            test-id="project-rail-loading"
          />
          <template v-else>
            <div class="project-rail-head">
              <span class="project-rail-label">项目</span>
              <label class="project-archived-toggle">
                <input
                  v-model="showArchived"
                  type="checkbox"
                  data-testid="project-show-archived"
                />
                <span>显示已归档</span>
              </label>
            </div>

            <EmptyState
              v-if="!projects.length"
              title="还没有项目"
              description="点右上角「＋ 新建项目」开始，或跟 CoS 说说你想做什么。"
              data-testid="projects-rail-empty"
            />
            <p
              v-else-if="!visibleProjects.length"
              class="project-rail-empty"
              data-testid="project-rail-empty"
            >没有显示的项目；勾选「显示已归档」可查看已归档项目。</p>

            <div
              v-for="item in visibleProjects"
              :key="item.id"
              class="project-group"
              :data-project-id="item.id"
            >
              <button
                type="button"
                class="project-row-item"
                :class="{ active: item.id === activeProjectId }"
                data-testid="project-row"
                :data-project-id="item.id"
                :data-archived="isArchivedProject(item) ? 'true' : undefined"
                :aria-current="item.id === activeProjectId ? 'page' : undefined"
                :title="item.name"
                @click="openProject(item.id)"
              >
                <span class="project-row-main">
                  <span class="project-row-name" :title="item.name">{{ item.name }}</span>
                  <span class="project-row-counts" data-testid="project-row-counts">{{ countsLabel(item) }}</span>
                </span>
                <span
                  v-if="isArchivedProject(item)"
                  class="project-archived-tag"
                  data-testid="project-row-archived-tag"
                >已归档</span>
              </button>
            </div>
          </template>
        </nav>
      </template>

      <div class="project-pane">
        <ErrorBanner
          v-if="projectError"
          message="项目加载失败，请重试。"
          :hint="projectError"
          :retrying="projectLoading"
          :on-retry="retryProject"
          test-id="project-error"
        />

        <div
          v-if="projectLoading && !project && !projectError"
          class="project-skeleton"
          aria-hidden="true"
          data-testid="project-loading"
        >
          <div class="project-skeleton-line title"></div>
          <div class="project-skeleton-line"></div>
          <div class="project-skeleton-row"></div>
          <div class="project-skeleton-row"></div>
        </div>

        <EmptyState
          v-else-if="!project && !projectError"
          title="项目不存在"
          description="项目可能已被归档、删除，或链接有误。可以返回项目列表重新选择。"
          data-testid="project-not-found"
        >
          <Button size="sm" :on-click="openProjects">返回项目列表</Button>
        </EmptyState>

        <template v-else-if="project">
          <header class="project-panel-head">
            <div class="project-panel-copy">
              <div class="project-title-row">
                <h2 class="project-title" data-testid="project-title" :title="project.name">{{ project.name }}</h2>
                <span
                  v-if="isArchivedProject(project)"
                  class="project-archived-tag"
                  data-testid="project-archived-tag"
                >已归档</span>
              </div>
              <p class="project-desc" data-testid="project-description">{{ headerDescription }}</p>
              <p class="project-location" data-testid="project-location">
                <span class="project-location-label">位置</span>
                <span class="project-location-text">{{ locationSummary }}</span>
              </p>
            </div>
            <div ref="menuWrapRef" class="project-menu-wrap">
              <button
                type="button"
                class="project-menu-button"
                data-testid="project-menu"
                aria-label="项目操作"
                aria-haspopup="menu"
                :aria-expanded="menuOpen"
                @click="toggleMenu"
              >⋯</button>
              <div
                v-if="menuOpen"
                class="project-menu"
                role="menu"
                data-testid="project-menu-list"
              >
                <button
                  type="button"
                  class="project-menu-item"
                  role="menuitem"
                  data-testid="project-edit"
                  @click="openEditFromMenu"
                >编辑项目</button>
                <button
                  type="button"
                  class="project-menu-item"
                  role="menuitem"
                  data-testid="project-archive"
                  @click="onArchiveClick"
                >{{ isArchivedProject(project) ? '取消归档' : '归档项目' }}</button>
              </div>
            </div>
          </header>

          <nav class="project-tabs" role="tablist" aria-label="项目内容" data-testid="project-tabs">
            <button
              type="button"
              class="project-tab"
              :class="{ active: activeTab === 'issues' }"
              role="tab"
              :aria-selected="activeTab === 'issues'"
              data-testid="project-tab-issues"
              @click="openIssuesTab(project.id)"
            >issue</button>
            <button
              type="button"
              class="project-tab"
              :class="{ active: activeTab === 'playbook' }"
              role="tab"
              :aria-selected="activeTab === 'playbook'"
              data-testid="project-tab-playbook"
              @click="openPlaybookTab(project.id)"
            >Playbook</button>
            <button
              type="button"
              class="project-tab"
              :class="{ active: activeTab === 'docs' }"
              role="tab"
              :aria-selected="activeTab === 'docs'"
              data-testid="project-tab-docs"
              @click="openDocsTab(project.id)"
            >文档</button>
          </nav>

          <!-- Playbook tab: `/projects/:id/playbook` (also supports #frame deep links). -->
          <ProjectPlaybookPanel
            v-if="isPlaybookRoute"
            :project-id="project.id"
            :content="playbookContent"
            :updated-at="playbookUpdatedAt"
            :loading="playbookLoading"
            :error="playbookError"
            :route-hash="routeHash"
            :on-save="savePlaybook"
            :on-retry="retryPlaybook"
            :on-navigate="props.onNavigate"
          />

          <!-- Docs tab: `/projects/:id/docs/:fileId?` (existing knowledge browser kept). -->
          <template v-else-if="isKnowledgeRoute">
            <div class="knowledge-browser">
              <aside class="knowledge-browser-index" aria-label="知识库文件">
                <KnowledgeTree
                  searchable
                  :files="knowledgeFiles"
                  :selected-path="knowledgeFileId"
                  :loading="knowledgeLoading"
                  :error="knowledgeError"
                  :on-select="selectKnowledgeFile"
                  :on-retry="reloadKnowledge"
                />
              </aside>
              <div class="knowledge-browser-main">
                <EmptyState
                  v-if="!knowledgeFileId"
                  title="选择一个知识文件"
                  description="从左侧文件树选择文件查看；如果还没有文件，可以先在项目里保存文档，或让 Leader 整理知识库。"
                  data-testid="knowledge-reader-empty"
                />
                <EmptyState
                  v-else-if="fileNotFound"
                  title="文件不存在"
                  description="文件可能已被移动或删除；可以返回知识库或项目重新查找。"
                  data-testid="knowledge-file-missing"
                >
                  <Button size="sm" :on-click="() => openKnowledge()">返回知识库</Button>
                  <Button size="sm" :on-click="backToProject">返回项目</Button>
                </EmptyState>
                <KnowledgeFileView
                  v-else
                  :path="knowledgeFileId"
                  :content="fileContent?.content ?? ''"
                  :bytes="fileContent?.bytes ?? 0"
                  :loading="fileLoading"
                  :error="fileError"
                  :on-retry="reloadFile"
                />
              </div>
            </div>
          </template>

          <!-- Legacy read-only project settings: `/projects/:id/settings`. -->
          <template v-else-if="isSettingsRoute">
            <div class="detail-bar project-detail-bar">
              <IconButton label="返回项目" data-testid="project-back" :on-click="backToProject">
                <Icon name="arrow-left" :size="15" />
              </IconButton>
              <span class="kicker">项目设置</span>
            </div>
            <p class="project-settings-note">项目内容由 leader 维护，你看到的是最新状态。</p>
            <dl class="project-settings-list" data-testid="project-settings-readonly">
              <div><dt>项目名</dt><dd>{{ project.name }}</dd></div>
              <div><dt>说明</dt><dd>{{ project.description || '—' }}</dd></div>
              <div><dt>位置</dt><dd>{{ locationSummary }}</dd></div>
              <div><dt>状态</dt><dd>{{ project.status === 'active' ? '进行中' : project.status === 'archived' ? '已归档' : project.status }}</dd></div>
              <div><dt>项目 ID</dt><dd class="mono">{{ project.id }}</dd></div>
              <div v-if="project.createdAt"><dt>创建时间</dt><dd>{{ formatDateTime(project.createdAt) }}</dd></div>
              <div v-if="project.updatedAt"><dt>更新时间</dt><dd>{{ formatDateTime(project.updatedAt) }}</dd></div>
              <div v-if="project.archivedAt"><dt>归档时间</dt><dd>{{ formatDateTime(project.archivedAt) }}</dd></div>
            </dl>
          </template>

          <!-- Issue detail + read-only board: `/projects/:id/issues/:issueId`. -->
          <template v-else-if="isIssueRoute">
            <div class="detail-bar project-detail-bar issue-detail-bar">
              <IconButton
                :label="boardView && selectedIssue ? '返回 issue' : '返回项目'"
                :data-testid="boardView && selectedIssue ? 'board-back' : 'project-back'"
                :on-click="boardView && selectedIssue ? backToIssue : backToProject"
              >
                <Icon name="arrow-left" :size="15" />
              </IconButton>
              <span v-if="boardView && selectedIssue" class="kicker">{{ selectedIssue.title }}</span>
              <span v-else class="issue-crumb">issue：{{ project.name || '项目' }} / {{ selectedIssue?.title || '…' }}</span>
            </div>

            <ErrorBanner
              v-if="projectError && selectedIssue"
              class="issue-project-error"
              message="项目加载失败，请重试。"
              :hint="projectError"
              :retrying="projectLoading"
              :on-retry="refreshIssue"
              test-id="project-error"
            />

            <template v-if="boardView && selectedIssue">
              <BoardContent
                :issue-id="selectedIssue.id"
                :title="`${selectedIssue.title} · 决议白板`"
                :page-id="boardPageId || undefined"
                :focus-block-id="boardBlockId || undefined"
                test-id="board-page"
              />
            </template>

            <IssueDetail
              v-else-if="selectedIssue"
              :project-id="projectId"
              :issue="selectedIssue"
              :tasks="issueTasks"
              :agents="agents"
              :loading="issueTasksLoading"
              :error="issueError"
              :action-busy="issueActionBusy"
              :action-error="issueActionError"
              :can-cancel="canCancel"
              :can-reopen="canReopen"
              :initial-task-id="pendingTaskId"
              :on-cancel="cancelSelectedIssue"
              :on-reopen="reopenSelectedIssue"
              :on-open-board="openBoard"
              :on-open-leader="openLeader"
              :on-retry="refreshIssue"
            />

            <template v-else>
              <ErrorBanner
                v-if="issuePageError"
                message="加载失败，请重试。"
                :hint="issuePageError"
                :retrying="projectLoading || issueLoading"
                :on-retry="refreshIssue"
                test-id="issue-page-error"
              />
              <div v-else-if="projectLoading || issueLoading" class="project-skeleton" aria-hidden="true" data-testid="issue-loading">
                <div class="project-skeleton-line title"></div>
                <div class="project-skeleton-line"></div>
                <div class="project-skeleton-row"></div>
              </div>
              <EmptyState
                v-else
                title="issue 不存在"
                description="这个 issue 可能已被删除、取消，或链接所属项目不对；可以返回项目或项目列表。"
                data-testid="issue-not-found"
              >
                <Button size="sm" :on-click="backToProject">返回项目</Button>
                <Button size="sm" :on-click="openProjects">返回项目列表</Button>
              </EmptyState>
            </template>
          </template>

          <!-- Issue tab overview (old issue list content kept until T6b). -->
          <template v-else-if="isOverviewRoute">
            <div class="project-issue-filter-row" data-testid="project-filter-row">
              <IssueFilterBar
                :model-value="issueFilter"
                @update:model-value="setIssueFilter"
              />
            </div>
            <template v-if="issues.length">
              <div v-if="filteredIssues.length" class="issue-tree" data-testid="issue-tree">
                <article
                  v-for="req in filteredIssues"
                  :key="req.id"
                  class="issue-tree-item"
                  :class="{ expanded: expandedReqId === req.id }"
                  :data-issue-id="req.id"
                >
                  <div class="issue-tree-row" data-testid="issue-tree-row" :data-issue-id="req.id">
                    <button
                      type="button"
                      class="issue-tree-toggle"
                      :aria-expanded="expandedReqId === req.id"
                      aria-label="展开任务"
                      @click="toggleIssue(req)"
                    ><Icon name="chevron-right" :size="13" /></button>
                    <button type="button" class="issue-tree-title" :title="req.title" @click="openIssue(req.id)">
                      {{ req.title }}
                    </button>
                    <span class="issue-status" :class="issueStatusTone(req.status)">{{ issueStatusLabel(req.status) }}</span>
                    <span
                      class="issue-tree-owner"
                      :class="{ 'issue-tree-owner--stale': issueOwnerView(req).status !== 'active' }"
                    >
                      <Avatar v-if="ownerOf(req)" :name="ownerOf(req)!.name" :seed="ownerOf(req)!.id" size="sm" />
                      {{ issueOwnerView(req).ownerLabel }}
                    </span>
                    <span
                      class="owner-state-chip"
                      :class="`owner-tone-${issueOwnerView(req).statusTone}`"
                      data-testid="issue-owner-status"
                    >{{ issueOwnerView(req).statusLabel }}</span>
                    <span
                      v-if="issueOwnerView(req).inFlight"
                      class="issue-inflight-chip"
                      :class="{ protected: issueOwnerView(req).protectedInFlight }"
                      data-testid="issue-inflight"
                    >{{ issueOwnerView(req).inFlightLabel }}</span>
                    <button type="button" class="issue-tree-detail" @click="openIssue(req.id)">
                      详情 <Icon name="chevron-right" :size="13" />
                    </button>
                  </div>
                  <div v-if="expandedReqId === req.id" class="issue-tree-body">
                    <p class="issue-tree-goal">{{ req.goal || '—' }}</p>
                    <div class="issue-tree-tasks">
                      <Skeleton
                        v-if="issueLoadingOf(req.id) && !issueDetailOf(req.id)"
                        variant="text"
                        :lines="2"
                        test-id="issue-tree-tasks-loading"
                      />
                      <template v-else-if="issueErrorOf(req.id) && !issueDetailOf(req.id)">
                        <div class="issue-tree-hint issue-tree-error">{{ issueErrorOf(req.id) }}</div>
                        <button type="button" class="issue-tree-retry" @click="ensureIssueDetail(req.id)">重试</button>
                      </template>
                      <EmptyState
                        v-else-if="!treeTasks(req.id).length"
                        title="还没有任务"
                        description="Leader 会把这个 issue 拆成任务并派给 niuma；可以在任务出现前先确认 issue 的目标。"
                        data-testid="issue-tree-tasks-empty"
                      />
                      <template v-else>
                        <button
                          v-for="task in treeTasks(req.id)"
                          :key="task.id"
                          type="button"
                          class="issue-tree-task"
                          data-testid="task-row"
                          :data-task-id="task.id"
                          :title="task.title"
                          @click="openTaskFromTree(req, task)"
                        >
                          <span class="issue-tree-task-title">{{ task.title }}</span>
                          <span class="issue-tree-task-owner">{{ ownerName(task.ownerAgentId) }}</span>
                          <span class="task-status" :class="taskStatusTone(task.status)">{{ taskStatusLabel(task.status) }}</span>
                        </button>
                      </template>
                    </div>
                  </div>
                </article>
              </div>
              <div v-else class="doc-section issue-filter-empty" data-testid="issues-filter-empty">
                <div class="doc-text muted">{{ issueEmptyText }}</div>
                <button
                  v-if="issueFilter !== 'all'"
                  type="button"
                  class="issue-filter-show-all"
                  data-testid="issues-filter-show-all"
                  @click="setIssueFilter('all')"
                >查看全部 issue</button>
              </div>
            </template>
            <EmptyState
              v-else
              class="doc-section"
              title="还没有 issue"
              description="issue 是项目的推进单位：Leader 会按目标拆出 issue、派任务并验收。可以先在 Leader 房间说明目标，或跟 CoS 说说你想做什么。"
              data-testid="issues-empty"
            />
          </template>
        </template>
      </div>
    </SplitLayout>

    <CreateProjectDialog
      v-if="createOpen"
      mode="create"
      :nodes="formNodes"
      :submitting="creating"
      :on-close="closeCreate"
      :on-submit="createProject"
    />
    <CreateProjectDialog
      v-if="editOpen && project"
      mode="edit"
      :initial="project"
      :nodes="formNodes"
      :submitting="savingEdit"
      :on-close="closeEdit"
      :on-submit="updateProject"
    />
  </section>
</template>

<style scoped>
.desktop-project-page {
  min-width: 0;
}
.project-list-error {
  margin-bottom: var(--space-4);
}
.project-page.ui-split {
  grid-template-columns: 220px minmax(0, 1fr);
  gap: var(--space-9);
}
.project-list {
  min-width: 0;
}
.project-rail-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  margin-bottom: var(--space-2);
  padding-bottom: var(--space-1-5);
  border-bottom: 1px solid var(--hair);
}
.project-rail-label {
  font-family: var(--mono);
  font-size: 9px;
  letter-spacing: .08em;
  color: var(--muted);
}
.project-archived-toggle {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  font-size: 10px;
  color: var(--muted);
  white-space: nowrap;
  cursor: pointer;
}
.project-archived-toggle input {
  margin: 0;
  accent-color: var(--copper);
}
.project-rail-empty {
  margin: var(--space-2) 0;
  padding: 0 var(--space-1);
  font-size: 10.5px;
  line-height: 1.55;
  color: var(--muted);
}
.project-group {
  border-bottom: 1px solid var(--hair);
  min-width: 0;
}
.project-row-item {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  width: 100%;
  min-width: 0;
  border: 0;
  background: none;
  padding: var(--space-2-25) var(--space-1-5);
  text-align: left;
  color: var(--ink-2);
  cursor: pointer;
}
.project-row-item:hover {
  background: var(--sheet-2);
}
.project-row-item.active {
  background: var(--sheet-2);
  color: var(--ink);
}
.project-row-main {
  display: grid;
  gap: 2px;
  flex: 1 1 auto;
  min-width: 0;
}
.project-row-name {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 12.5px;
  font-weight: 500;
  color: var(--ink);
}
.project-row-counts {
  font-family: var(--mono);
  font-size: 8.5px;
  line-height: 1.4;
  color: var(--muted);
  white-space: nowrap;
}
.project-archived-tag {
  flex: 0 0 auto;
  display: inline-flex;
  align-items: center;
  padding: 0 4px;
  border: 1px solid var(--hair-strong);
  border-radius: 3px;
  font-family: var(--mono);
  font-size: 8px;
  line-height: 1.5;
  color: var(--muted);
  white-space: nowrap;
}
.project-panel-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--space-3);
  min-width: 0;
}
.project-panel-copy {
  min-width: 0;
}
.project-title-row {
  display: flex;
  align-items: baseline;
  gap: var(--space-2);
  min-width: 0;
}
.project-title {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-family: var(--serif);
  font-size: 26px;
  font-weight: 500;
  line-height: 1.2;
}
.project-desc {
  margin: var(--space-1-5) 0 0;
  font-size: 12px;
  line-height: 1.6;
  color: var(--ink-2);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.project-location {
  display: flex;
  align-items: baseline;
  gap: var(--space-1-5);
  margin: var(--space-1-5) 0 0;
  font-size: 11px;
  line-height: 1.55;
  color: var(--muted);
  min-width: 0;
}
.project-location-label {
  flex: 0 0 auto;
  font-family: var(--mono);
  font-size: 8.5px;
  letter-spacing: .06em;
}
.project-location-text {
  min-width: 0;
  overflow-wrap: anywhere;
}
.project-menu-wrap {
  position: relative;
  flex: 0 0 auto;
}
.project-menu-button {
  width: 28px;
  height: 28px;
  border: 1px solid transparent;
  border-radius: 6px;
  background: none;
  color: var(--muted);
  font-size: 17px;
  line-height: 1;
  cursor: pointer;
}
.project-menu-button:hover,
.project-menu-button[aria-expanded='true'] {
  background: var(--sheet-2);
  border-color: var(--hair);
  color: var(--ink);
}
.project-menu {
  position: absolute;
  top: calc(100% + 4px);
  right: 0;
  z-index: 20;
  min-width: 128px;
  padding: var(--space-1);
  border: 1px solid var(--hair-strong);
  border-radius: 8px;
  background: var(--sheet);
  box-shadow: 0 8px 20px rgba(20, 18, 14, 0.12);
  display: grid;
  gap: 2px;
}
.project-menu-item {
  width: 100%;
  border: 0;
  border-radius: 5px;
  background: none;
  padding: var(--space-1-5) var(--space-2);
  text-align: left;
  font-size: 11.5px;
  color: var(--ink-2);
  white-space: nowrap;
  cursor: pointer;
}
.project-menu-item:hover {
  background: var(--sheet-2);
  color: var(--ink);
}
.project-tabs {
  display: flex;
  align-items: center;
  gap: var(--space-4-5);
  margin: var(--space-4) 0 var(--space-4);
  border-bottom: 1px solid var(--hair);
  overflow-x: auto;
}
.project-tab {
  border: 0;
  border-bottom: 2px solid transparent;
  background: none;
  padding: var(--space-1-75) var(--space-0-75) var(--space-2);
  font-size: 12px;
  color: var(--muted);
  white-space: nowrap;
  cursor: pointer;
}
.project-tab:hover {
  color: var(--ink);
}
.project-tab.active {
  color: var(--ink);
  border-bottom-color: var(--copper);
  font-weight: 600;
}
.project-issue-filter-row {
  margin-bottom: var(--space-3);
}
.project-issue-filter-empty {
  font-size: 10.5px;
}
.issue-tree-hint {
  padding: var(--space-1-5) 0;
  font-size: 11px;
  line-height: 1.5;
  color: var(--muted);
}
.issue-tree-error {
  color: var(--red);
}
.project-detail-bar {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  margin-bottom: var(--space-4);
  padding-bottom: var(--space-3);
  border-bottom: 1px solid var(--hair);
  min-height: var(--space-8);
}
.project-detail-bar .icon-btn {
  margin-left: calc(var(--space-1) * -1);
}
.project-detail-bar > .kicker {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  text-transform: none;
  letter-spacing: 0.02em;
}
.issue-crumb {
  min-width: 0;
}
.project-settings-note {
  margin: var(--space-1) 0 var(--space-4);
  font-size: 11px;
  line-height: 1.6;
  color: var(--muted);
}
.project-settings-list {
  display: grid;
  margin: 0;
  border-top: 1px solid var(--hair);
  max-width: 720px;
}
.project-settings-list > div {
  display: grid;
  grid-template-columns: 96px minmax(0, 1fr);
  gap: var(--space-3);
  padding: var(--space-2-75) 0;
  border-bottom: 1px solid var(--hair);
}
.project-settings-list dt {
  font-family: var(--mono);
  font-size: 9px;
  letter-spacing: 0.04em;
  color: var(--muted);
  padding-top: 2px;
}
.project-settings-list dd {
  margin: 0;
  font-size: 12.5px;
  line-height: 1.65;
  color: var(--ink);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.knowledge-browser {
  display: grid;
  grid-template-columns: 224px minmax(0, 1fr);
  gap: var(--space-7);
  align-items: start;
}
.knowledge-browser-index,
.knowledge-browser-main {
  min-width: 0;
}
.knowledge-browser-index .knowledge-widget :deep(.knowledge-tree) {
  margin-top: var(--space-2-5);
}
.project-skeleton {
  display: grid;
  gap: var(--space-2-5);
}
.project-skeleton-line,
.project-skeleton-row {
  border-radius: 6px;
  background: var(--sheet-2);
  animation: project-pulse 1.3s ease-in-out infinite;
}
.project-skeleton-line {
  height: 13px;
  width: 56%;
}
.project-skeleton-line.title {
  height: 24px;
  width: 38%;
  margin-bottom: var(--space-2);
}
.project-skeleton-row {
  height: 42px;
}
@keyframes project-pulse {
  0%,
  100% {
    opacity: 0.55;
  }
  50% {
    opacity: 1;
  }
}
@media (prefers-reduced-motion: reduce) {
  .project-skeleton-line,
  .project-skeleton-row {
    animation: none;
  }
}
@media (max-width: 1100px) {
  .project-page.ui-split {
    grid-template-columns: 176px minmax(0, 1fr);
    gap: var(--space-5);
  }
  .knowledge-browser {
    grid-template-columns: 170px minmax(0, 1fr);
    gap: var(--space-4);
  }
}
@media (max-width: 900px) {
  .project-page.ui-split {
    grid-template-columns: 168px minmax(0, 1fr);
    gap: var(--space-3-5);
  }
  .knowledge-browser {
    grid-template-columns: minmax(0, 1fr);
    gap: var(--space-4);
  }
  .knowledge-browser-index {
    padding-bottom: var(--space-3);
    border-bottom: 1px solid var(--hair);
  }
}
</style>
