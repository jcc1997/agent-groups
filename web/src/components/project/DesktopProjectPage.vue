<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import type { Issue, Project } from '../../api/types'
import { formatDateTime } from '../../lib/format'
import {
  issueEmptyDescription,
  issueFilteredEmptyDescription,
} from '../../lib/issueList'
import {
  isArchivedProject,
  projectCountsLabel,
  projectLocationSummary,
} from '../../lib/projectShell'
import type { PageProps } from '../../types'
import CreateProjectDialog from '../projects/CreateProjectDialog.vue'
import Button from '../ui/Button.vue'
import EmptyState from '../ui/EmptyState.vue'
import ErrorBanner from '../ui/ErrorBanner.vue'
import Icon from '../ui/Icon.vue'
import IconButton from '../ui/IconButton.vue'
import PageHeader from '../ui/PageHeader.vue'
import TextInput from '../ui/TextInput.vue'
import KnowledgeTree from './KnowledgeTree.vue'
import DocsPanel from '../docs/DocsPanel.vue'
import CreateIssueDialog from './CreateIssueDialog.vue'
import IssueDetail from './IssueDetail.vue'
import IssueFilterBar from './IssueFilterBar.vue'
import IssueList from './IssueList.vue'
import ProjectPlaybookPanel from './ProjectPlaybookPanel.vue'
import { useProjectWorkspace } from './useProjectWorkspace'
import { useCosChatLayoutStore } from '../../stores/cosChatLayout'
import { useProjectsStore } from '../../stores/projects'
import { isBoardDocPath } from '../../lib/projectDocs'
import { usePageSettled } from '../../lib/pageSettled'
import { routePath } from '../../router'

/**
 * Desktop projects workspace (`/projects`, `/projects/:id`,
 * `/projects/:id/issues/:issueId`, `/projects/:id/playbook`,
 * `/projects/:id/docs`, `/projects/:id/settings`).
 *
 * `/projects` is the project list (`项目` nav entry). Inside a project the pane
 * takes the full width (no middle project column) with a link back to the
 * project list; the docs tab keeps its knowledge tree collapsible so the doc
 * content gets the primary width.
 */
const props = defineProps<PageProps>()
const projectsStore = useProjectsStore()
const ws = useProjectWorkspace(props)

const {
  routeName,
  projectId,
  issueId,
  activeProjectId,
  knowledgeFileId,
  projects,
  projectsLoading,
  projectsLoaded,
  projectsError,
  project,
  issues,
  issueFilters,
  visibleIssues,
  issueTracks,
  issueDetailTracks,
  activeLeaders,
  issueLeaderOptions,
  updateIssueFilter,
  clearIssueFilters,
  projectLoading,
  projectNotFound,
  projectError,
  projectDetailLoaded,
  selectedIssue,
  issueTasks,
  issueLoading,
  issueNotFound,
  issueError,
  issueActionBusy,
  issueActionError,
  issueChanges,
  issueChangesLoading,
  issueChangesError,
  pendingTaskId,
  agents,
  knowledgeFiles,
  knowledgeLoading,
  knowledgeError,
  fileContent,
  fileLoading,
  fileError,
  fileNotFound,
  board,
  boardLoading,
  boardError,
  boardNotFound,
  createOpen,
  creating,
  createIssueOpen,
  creatingIssue,
  loadProjects,
  openProject,
  openIssue,
  openProjects,
  openIssuesTab,
  openPlaybookTab,
  openDocsTab,
  openKnowledge,
  openLeader,
  openPendingRequest,
  updateSelectedIssue,
  editSelectedIssue,
  archiveSelectedIssue,
  overrideSelectedIssueOwner,
  retryIssueChanges,
  backToProject,
  refreshIssue,
  retryProject,
  cancelSelectedIssue,
  reopenSelectedIssue,
  reloadKnowledge,
  reloadFile,
  reloadBoard,
  applyKnowledgeFileSaved,
  issueDetailOf,
  openCreate,
  closeCreate,
  createProject,
  openCreateIssue,
  closeCreateIssue,
  createIssue,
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
/** Docs file list starts open when no file is selected and folds away once a doc opens. */
const treeOpen = ref(true)
const knowledgeQuery = ref('')
watch(
  knowledgeFileId,
  (path) => {
    if (path) treeOpen.value = false
  },
  { immediate: true },
)

const isProjectsRoot = computed(() => routeName.value === 'projects')
const isOverviewRoute = computed(() => routeName.value === 'project')
const isKnowledgeRoute = computed(() => routeName.value === 'project-knowledge')
const chatLayout = useCosChatLayoutStore()
watch(isKnowledgeRoute, (active) => chatLayout.setDocumentActive(active), { immediate: true })
const isSettingsRoute = computed(() => routeName.value === 'project-settings')
const isIssueRoute = computed(() => routeName.value === 'project-issue')
const isPlaybookRoute = computed(() => routeName.value === 'project-playbook')

const rootTestId = computed(() => {
  if (isProjectsRoot.value) return 'projects-page'
  if (isKnowledgeRoute.value) return 'knowledge-page'
  return 'project-page'
})

const currentDocIsBoard = computed(() => isBoardDocPath(knowledgeFileId.value))
const currentDocNotFound = computed(() =>
  currentDocIsBoard.value ? boardNotFound.value : fileNotFound.value,
)

function openDocHash(nodeId: string): void {
  const pid = projectId.value
  const path = knowledgeFileId.value
  if (!pid || !path || !nodeId) return
  const base = routePath({ name: 'project-knowledge', projectId: pid, fileId: path })
  props.onNavigate(`${base}#${encodeURIComponent(nodeId)}`)
}


/* -------------------------- page settled (T5) --------------------------- */

usePageSettled(() => {
  const name = routeName.value
  if (name === 'projects') {
    if (projectsLoaded.value) return 'ok'
    if (projectsLoading.value) return 'pending'
    return projectsError.value ? 'ok' : 'pending'
  }
  const pid = projectId.value
  if (!pid) return 'pending'
  if (projectNotFound.value) return projectLoading.value ? 'pending' : 'not_found'
  if (projectLoading.value) return 'pending'
  const detailLoaded = projectDetailLoaded(pid)
  if (!detailLoaded) {
    if (projectError.value) return 'ok'
    return 'pending'
  }
  switch (name) {
    case 'project':
    case 'project-settings':
      return 'ok'
    case 'project-playbook':
      return playbookLoading.value ? 'pending' : 'ok'
    case 'project-issue': {
      if (issueNotFound.value) return 'not_found'
      if (issueLoading.value) return 'pending'
      if (issueError.value) return 'ok'
      if (!issueId.value) return 'ok'
      return issueDetailOf(issueId.value) ? 'ok' : 'pending'
    }
    case 'project-knowledge': {
      const path = knowledgeFileId.value
      if (!path) return knowledgeLoading.value ? 'pending' : 'ok'
      if (isBoardDocPath(path)) {
        if (boardLoading.value) return 'pending'
        if (boardNotFound.value) return 'not_found'
        return board.value || boardError.value ? 'ok' : 'pending'
      }
      if (fileLoading.value) return 'pending'
      if (fileNotFound.value) return 'not_found'
      return fileContent.value || fileError.value ? 'ok' : 'pending'
    }
    default:
      return 'ok'
  }
})

const showListSkeleton = computed(() => projectsLoading.value && !projects.value.length)
const issueTasksLoading = computed(() => issueLoading.value && !issueDetailOf(issueId.value))
const issuePageError = computed(() => [projectError.value, issueError.value].filter(Boolean).join(' · '))
const issueEmptyCopy = issueEmptyDescription()
const issueFilteredEmptyCopy = issueFilteredEmptyDescription()

const visibleProjects = computed(() =>
  showArchived.value
    ? projects.value
    : projects.value.filter((item) => !isArchivedProject(item)),
)
// Project list rows show per-project issue counts from the project detail;
// on `/projects` itself there is no active project to trigger that load.
watch(
  [isProjectsRoot, () => visibleProjects.value.map((p) => p.id).join(','), () => projectsStore.issueActivity],
  ([root, ids]) => {
    if (!root || !ids) return
    for (const id of ids.split(',')) void projectsStore.refreshProjectCounts(id)
  },
  { immediate: true },
)

const activeTab = computed<'issues' | 'playbook' | 'docs' | ''>(() => {
  if (routeName.value === 'project' || routeName.value === 'project-issue') {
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
  chatLayout.clearDocumentLayout()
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

function openIssueFromList(issue: Issue): void {
  openIssue(issue.id)
}

function selectKnowledgeFile(path: string): void {
  openKnowledge(path)
}
</script>

<template>
  <section
    class="desktop-project-page"
    :class="{ 'is-cos-chat-docked': chatLayout.docDocked }"
    :style="chatLayout.layoutStyle"
    :data-testid="rootTestId"
    :data-route="routeName"
    :data-project-id="activeProjectId || undefined"
    :data-cos-chat-docked="chatLayout.docDocked ? 'true' : 'false'"
    :data-cos-chat-inset="chatLayout.docInset"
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

    <template v-if="isProjectsRoot">
      <ErrorBanner
        v-if="projectsError && !projects.length"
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
        v-else-if="!projects.length"
        title="还没有项目"
        description="项目用来组织一个目标的 issue、Playbook 与知识库。点「＋ 新建项目」开始，或跟 CoS 说说你想做什么。"
        data-testid="projects-empty"
      >
        <Button size="sm" variant="solid" data-testid="projects-create-empty" :on-click="openCreate">＋ 新建项目</Button>
      </EmptyState>

      <nav v-else class="project-list project-list-page" aria-label="项目列表" data-testid="project-rail">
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

        <p
          v-if="!visibleProjects.length"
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
      </nav>
    </template>

    <div v-else class="project-pane">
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
              <button
                type="button"
                class="project-back-list"
                data-testid="project-back-to-list"
                title="返回项目列表并切换项目"
                @click="openProjects"
              >
                <Icon name="arrow-left" :size="13" />
                <span>项目列表</span>
              </button>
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
            <div class="knowledge-browser" :class="{ 'tree-open': treeOpen }">
              <div class="knowledge-browser-bar">
                <div v-if="treeOpen" class="knowledge-search-row">
                  <Icon name="search" :size="13" class="knowledge-search-icon" />
                  <TextInput
                    v-model="knowledgeQuery"
                    size="sm"
                    type="search"
                    class="knowledge-filter"
                    data-testid="knowledge-search"
                    placeholder="搜索文件路径"
                    aria-label="搜索知识库文件"
                    autocomplete="off"
                  />
                </div>
                <button
                  type="button"
                  class="knowledge-tree-toggle"
                  data-testid="knowledge-tree-toggle"
                  :aria-expanded="treeOpen"
                  aria-controls="knowledge-tree-panel"
                  :aria-label="treeOpen ? '收起知识树' : '展开知识树'"
                  :title="treeOpen ? '收起知识树' : '展开知识树'"
                  @click="treeOpen = !treeOpen"
                >
                  <Icon :name="treeOpen ? 'chevron-left' : 'chevron-right'" :size="15" />
                </button>
              </div>
              <aside
                v-show="treeOpen"
                id="knowledge-tree-panel"
                class="knowledge-browser-index"
                aria-label="知识库文件"
              >
                <KnowledgeTree
                  :query="knowledgeQuery"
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
                  description="展开「知识文件」选择文件查看；如果还没有文件，可以先在项目里保存文档，或让 Leader 整理知识库。"
                  data-testid="knowledge-reader-empty"
                />
                <EmptyState
                  v-else-if="currentDocNotFound"
                  title="文件不存在"
                  description="文件可能已被移动或删除；可以返回知识库或项目重新查找。"
                  data-testid="knowledge-file-missing"
                >
                  <Button size="sm" :on-click="() => openKnowledge()">返回知识库</Button>
                  <Button size="sm" :on-click="backToProject">返回项目</Button>
                </EmptyState>
                <DocsPanel
                  v-else
                  :project-id="project.id"
                  :path="knowledgeFileId"
                  :content="fileContent?.content ?? ''"
                  :bytes="fileContent?.bytes ?? 0"
                  :loading="fileLoading"
                  :error="fileError"
                  :board="board"
                  :board-loading="boardLoading"
                  :board-error="boardError"
                  :hash="routeHash"
                  :on-retry-file="reloadFile"
                  :on-retry-board="reloadBoard"
                  :on-reload-file="reloadFile"
                  :on-reload-board="reloadBoard"
                  :on-refresh-tree="reloadKnowledge"
                  :on-file-saved="applyKnowledgeFileSaved"
                  :on-open-hash="openDocHash"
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

          <!-- Issue detail: `/projects/:id/issues/:issueId`. -->
          <template v-else-if="isIssueRoute">
            <div class="detail-bar project-detail-bar issue-detail-bar">
              <IconButton
                label="返回项目"
                data-testid="project-back"
                :on-click="backToProject"
              >
                <Icon name="arrow-left" :size="15" />
              </IconButton>
              <span class="issue-crumb">issue：{{ project.name || '项目' }} / {{ selectedIssue?.title || '…' }}</span>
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

            <IssueDetail
              v-if="selectedIssue"
              :project-id="projectId"
              :issue="selectedIssue"
              :tasks="issueTasks"
              :agents="agents"
              :issues="issues"
              :tracks="issueDetailTracks"
              :hash="routeHash"
              :changes="issueChanges"
              :changes-loading="issueChangesLoading"
              :changes-error="issueChangesError"
              :loading="issueTasksLoading"
              :error="issueError"
              :action-busy="issueActionBusy"
              :action-error="issueActionError"
              :initial-task-id="pendingTaskId"
              :on-cancel="cancelSelectedIssue"
              :on-reopen="reopenSelectedIssue"
              :on-edit-issue="editSelectedIssue"
              :on-archive-issue="archiveSelectedIssue"
              :on-override-owner="overrideSelectedIssueOwner"
              :on-retry-changes="retryIssueChanges"
              :on-open-change-message="openPendingRequest"
              :on-open-leader="openLeader"
              :on-retry="refreshIssue"
              :on-update-issue="updateSelectedIssue"
              :on-open-pending-request="openPendingRequest"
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

          <!-- Issue tab: `/projects/:id/issues` (URL filters + fixed sort). -->
          <template v-else-if="isOverviewRoute">
            <div class="issue-list-toolbar">
              <div class="issue-list-toolbar-copy">
                <h3 class="issue-list-heading">issue</h3>
                <span class="issue-list-count">{{ issues.length }} 个</span>
              </div>
              <Button
                size="sm"
                variant="solid"
                data-testid="issue-create"
                :on-click="openCreateIssue"
              >＋ 新建 issue</Button>
            </div>

            <div class="project-issue-filter-row" data-testid="project-filter-row">
              <IssueFilterBar
                :filters="issueFilters"
                :tracks="issueTracks"
                :leaders="issueLeaderOptions"
                @change="updateIssueFilter"
                @clear="clearIssueFilters"
              />
            </div>

            <IssueList
              v-if="visibleIssues.length"
              :issues="visibleIssues"
              :agents="agents"
              @open="openIssueFromList"
            />

            <EmptyState
              v-else-if="!issues.length"
              class="doc-section issue-list-empty"
              title="还没有 issue"
              :description="issueEmptyCopy"
              data-testid="issues-empty"
            >
              <Button
                size="sm"
                variant="solid"
                data-testid="issue-create-empty"
                :on-click="openCreateIssue"
              >＋ 新建 issue</Button>
            </EmptyState>

            <EmptyState
              v-else
              class="doc-section issue-filter-empty"
              title="当前筛选下没有 issue"
              :description="issueFilteredEmptyCopy"
              data-testid="issues-filter-empty"
            >
              <Button
                size="sm"
                variant="outline"
                data-testid="issues-filter-clear"
                :on-click="clearIssueFilters"
              >清除筛选</Button>
            </EmptyState>
          </template>
        </template>
      </div>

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
    <CreateIssueDialog
      v-if="createIssueOpen && project"
      :tracks="issueTracks"
      :leaders="activeLeaders"
      :issues="issues"
      :submitting="creatingIssue"
      :on-close="closeCreateIssue"
      :on-submit="createIssue"
    />
  </section>
</template>

<style scoped>
.desktop-project-page {
  min-width: 0;
  position: relative;
}
/* CoS Chat right dock: reserve the dock width so the page never sits under it. */
.desktop-project-page.is-cos-chat-docked {
  box-sizing: border-box;
  padding-right: var(--cos-chat-dock-inset, 0px);
  transition: padding-right .24s var(--ease);
}
.project-list-error {
  margin-bottom: var(--space-4);
}
.project-pane {
  min-width: 0;
}
.project-list {
  min-width: 0;
}
.project-list-page {
  border-right: 0;
  padding-right: 0;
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
.project-back-list {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  margin: 0 0 var(--space-1-5);
  padding: 0;
  border: 0;
  background: none;
  font-size: 11px;
  color: var(--muted);
  cursor: pointer;
}
.project-back-list:hover {
  color: var(--ink);
}
.project-back-list .ui-icon,
.project-back-list svg {
  flex: 0 0 auto;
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
.issue-list-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
  margin-bottom: var(--space-3);
}
.issue-list-toolbar-copy {
  display: flex;
  align-items: baseline;
  gap: var(--space-2);
  min-width: 0;
}
.issue-list-heading {
  margin: 0;
  font-family: var(--serif);
  font-size: 16px;
  font-weight: 500;
  color: var(--ink);
}
.issue-list-count {
  font-family: var(--mono);
  font-size: 9px;
  color: var(--muted);
}
.project-issue-filter-row {
  margin-bottom: var(--space-3);
}
.project-issue-filter-empty {
  font-size: 10.5px;
}
.issue-list-empty {
  padding-top: var(--space-5);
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
  grid-template-columns: minmax(0, 1fr);
  gap: var(--space-3) var(--space-5);
  align-items: start;
}
.knowledge-browser.tree-open {
  grid-template-columns: 208px minmax(0, 1fr);
}
.knowledge-browser-bar {
  grid-column: 1 / -1;
  display: flex;
  align-items: center;
  gap: var(--space-1-5);
  min-width: 0;
  min-height: 28px;
}
.knowledge-search-row {
  position: relative;
  display: flex;
  align-items: center;
  flex: 0 0 168px;
  min-width: 0;
}
.knowledge-search-icon {
  position: absolute;
  left: var(--space-2);
  color: var(--muted);
  pointer-events: none;
}
.knowledge-browser-bar .knowledge-filter {
  width: 100%;
  padding-left: calc(var(--space-2) + 19px);
}
.knowledge-tree-toggle {
  flex: 0 0 auto;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  padding: 0;
  border: 1px solid var(--hair);
  border-radius: 6px;
  background: var(--sheet);
  color: var(--ink-2);
  cursor: pointer;
}
.knowledge-tree-toggle:hover {
  border-color: var(--hair-strong);
  background: var(--sheet-2);
  color: var(--ink);
}
.knowledge-tree-toggle:focus-visible {
  outline: 2px solid var(--copper);
  outline-offset: 1px;
}
.knowledge-browser-index,
.knowledge-browser-main {
  min-width: 0;
}
.knowledge-browser-index {
  grid-column: 1;
}
.knowledge-browser-main {
  grid-column: 1;
}
.knowledge-browser.tree-open .knowledge-browser-main {
  grid-column: 2;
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
  .knowledge-browser.tree-open {
    grid-template-columns: 180px minmax(0, 1fr);
    gap: var(--space-4);
  }
  .knowledge-search-row {
    flex-basis: 146px;
  }
}
@media (max-width: 900px) {
  .knowledge-browser.tree-open {
    grid-template-columns: minmax(0, 1fr);
    gap: var(--space-4);
  }
  .knowledge-browser.tree-open .knowledge-browser-main {
    grid-column: 1;
  }
  .knowledge-browser-index {
    padding-bottom: var(--space-3);
    border-bottom: 1px solid var(--hair);
  }
}
</style>
