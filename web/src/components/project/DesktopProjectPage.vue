<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import type { Issue, Project } from '../../api/types'
import { useViewport } from '../../composables/useViewport'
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
import ListFilterBar, { type ListFilterItem } from '../ui/ListFilterBar.vue'
import ListSurface from '../ui/ListSurface.vue'
import ListToolbar from '../ui/ListToolbar.vue'
import Skeleton from '../ui/Skeleton.vue'
import StatusPill from '../ui/StatusPill.vue'
import TextInput from '../ui/TextInput.vue'
import KnowledgeTree from './KnowledgeTree.vue'
import DocsPanel from '../docs/DocsPanel.vue'
import CreateIssueDialog from './CreateIssueDialog.vue'
import IssueDetail from './IssueDetail.vue'
import IssueFilterBar from './IssueFilterBar.vue'
import IssueList from './IssueList.vue'
import ProjectHeader from './ProjectHeader.vue'
import ProjectPlaybookPanel from './ProjectPlaybookPanel.vue'
import { useProjectWorkspace } from './useProjectWorkspace'
import { useProjectsStore } from '../../stores/projects'
import { isBoardDocPath } from '../../lib/projectDocs'
import { deriveProjectHeader } from '../../lib/projectHeader'
import { usePageSettled } from '../../lib/pageSettled'
import {
  isProjectIssueRoute,
  isProjectKnowledgeRoute,
  isProjectOverviewRoute,
  isProjectPlaybookRoute,
  isProjectsRootRoute,
  isProjectSettingsRoute,
} from '../../lib/routeTable'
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
  retryIssueAction,
  issueChanges,
  issueChangesLoading,
  issueChangesError,
  issueRelatedDocs,
  addSelectedIssueDoc,
  removeSelectedIssueDoc,
  openRelatedDoc,
  pendingTaskId,
  agents,
  createOpen,
  creating,
  createIssueOpen,
  creatingIssue,
  loadProjects,
  openProject,
  openIssue,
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
  refreshIssue,
  retryProject,
  cancelSelectedIssue,
  reopenSelectedIssue,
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

// Document session (C5): sole owner of the knowledge tree/file/board state.
// The page only reads projections for layout/settle and hands the session to
// DocsPanel; no document rules or callbacks live here.
const documentSession = ws.document
const {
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
} = documentSession

function retryKnowledge(): Promise<void> {
  return documentSession.reloadKnowledge()
}

/** `/projects` filter: `active` hides archived projects (default), `all` shows them too. */
const archivedFilter = ref<'active' | 'all'>('active')
const showArchived = computed(() => archivedFilter.value === 'all')
const projectFilterItems = computed<ListFilterItem[]>(() => [
  {
    key: 'archived',
    label: '状态',
    value: archivedFilter.value,
    options: [
      { value: 'active', label: '未归档' },
      { value: 'all', label: '全部（含已归档）' },
    ],
    testId: 'project-show-archived',
    ariaLabel: '项目状态',
    maxWidth: '180px',
  },
])

function updateProjectFilter(_key: string, value: string): void {
  archivedFilter.value = value === 'all' ? 'all' : 'active'
}
const menuOpen = ref(false)
const menuWrapRef = ref<HTMLElement | null>(null)
/** Docs file tree is persistent on the left (172) and only folds via the toggle.
 *  Phones (<=720) start collapsed (issue #125 A-12) so the doc is visible first. */
const { size: viewportSize } = useViewport()
const treeOpen = ref(viewportSize.value !== 'small')
const knowledgeQuery = ref('')

const isProjectsRoot = computed(() => isProjectsRootRoute(props.route))
const isOverviewRoute = computed(() => isProjectOverviewRoute(props.route))
const isKnowledgeRoute = computed(() => isProjectKnowledgeRoute(props.route))
const isSettingsRoute = computed(() => isProjectSettingsRoute(props.route))
const isIssueRoute = computed(() => isProjectIssueRoute(props.route))
const isPlaybookRoute = computed(() => isProjectPlaybookRoute(props.route))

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
  const route = props.route
  if (isProjectsRootRoute(route)) {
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
  if (isProjectPlaybookRoute(route)) {
    return playbookLoading.value ? 'pending' : 'ok'
  }
  if (isProjectIssueRoute(route)) {
    if (issueNotFound.value) return 'not_found'
    if (issueLoading.value) return 'pending'
    if (issueError.value) return 'ok'
    if (!issueId.value) return 'ok'
    return issueDetailOf(issueId.value) ? 'ok' : 'pending'
  }
  if (isProjectKnowledgeRoute(route)) {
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
  // The project overview and project settings settle once the project detail loads.
  return 'ok'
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

const locationSummary = computed(() =>
  projectLocationSummary(project.value, formNodes.value),
)

/** Data for the current surface is still loading (keeps the header boxes, skips placeholder copy). */
const headerLoading = computed(() => {
  if (isProjectsRoot.value) return projectsLoading.value && !projectsLoaded.value
  if (!project.value) return true
  if (isOverviewRoute.value || isSettingsRoute.value) return !projectDetailLoaded(activeProjectId.value)
  if (isProjectIssueRoute(props.route)) {
    return !selectedIssue.value && (issueLoading.value || projectLoading.value)
  }
  return false
})

/**
 * The single source for the project-area page header (docs/ui/page-header.md).
 * Route switches only change this model; the header DOM persists.
 */
const headerModel = computed(() =>
  deriveProjectHeader(props.route, {
    projectName: project.value?.name,
    projectDescription: project.value?.description,
    projectArchived: Boolean(project.value) && isArchivedProject(project.value),
    issueNumber: selectedIssue.value?.number,
    issueTitle: selectedIssue.value?.title,
    issueNotFound: issueNotFound.value,
    loading: headerLoading.value,
  }),
)

function onHeaderBack(to: string): void {
  props.onNavigate(to)
}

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
    :data-testid="rootTestId"
    :data-route="routeName"
    :data-project-id="activeProjectId || undefined"
  >
    <ProjectHeader
      :model="headerModel"
      :on-back="onHeaderBack"
    >
      <div v-if="headerModel.actions.settingsMenu && project" ref="menuWrapRef" class="project-menu-wrap">
        <button
          type="button"
          class="project-menu-button"
          data-testid="project-menu"
          aria-label="项目设置"
          title="项目设置"
          aria-haspopup="menu"
          :aria-expanded="menuOpen"
          @click="toggleMenu"
        >
          <Icon name="settings" :size="16" />
        </button>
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
    </ProjectHeader>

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
      <Skeleton v-else-if="showListSkeleton" variant="row" :count="2" test-id="projects-loading" />
      <EmptyState
        v-else-if="!projects.length"
        class="ui-list-empty"
        title="还没有项目"
        description="项目用来组织一个目标的 issue、Playbook 与知识库。点「＋ 新建项目」开始，或跟 CoS 说说你想做什么。"
        data-testid="projects-empty"
      >
        <Button size="sm" variant="solid" data-testid="projects-create-empty" :on-click="openCreate">＋ 新建项目</Button>
      </EmptyState>

      <template v-else>
        <ListToolbar title="列表" :count="projects.length">
          <Button
            size="sm"
            variant="solid"
            data-testid="projects-create"
            :on-click="openCreate"
          >＋ 新建项目</Button>
        </ListToolbar>
        <div class="project-list-filter">
          <ListFilterBar
            :items="projectFilterItems"
            test-id="project-filter"
            aria-label="筛选项目"
            @change="updateProjectFilter"
          />
        </div>

        <ListSurface
          v-if="visibleProjects.length"
          tag="nav"
          class="project-list project-list-page"
          :scroll="false"
          aria-label="项目列表"
          test-id="project-rail"
        >
          <div class="ui-list-head project-list-head" aria-hidden="true" data-testid="project-list-head">
            <span>项目</span>
          </div>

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
                <span class="project-row-title">
                  <span class="project-row-name" :title="item.name">{{ item.name }}</span>
                  <StatusPill
                    v-if="isArchivedProject(item)"
                    tone="archived"
                    shape="badge"
                    data-testid="project-row-archived-tag"
                  >已归档</StatusPill>
                </span>
                <span class="project-row-counts" data-testid="project-row-counts">{{ countsLabel(item) }}</span>
              </span>
            </button>
          </div>
        </ListSurface>

        <EmptyState
          v-else
          class="ui-list-empty project-rail-empty"
          title="没有显示的项目"
          description="「状态」选择「全部（含已归档）」可查看已归档项目。"
          data-testid="project-rail-empty"
        />
      </template>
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

        <Skeleton
          v-if="projectLoading && !project && !projectError"
          variant="row"
          :count="2"
          test-id="project-loading"
        />

        <EmptyState
          v-else-if="!project && !projectError"
          title="项目不存在"
          description="项目可能已被归档、删除，或链接有误。可以用左上角的返回按钮回到项目列表重新选择。"
          data-testid="project-not-found"
        />

        <template v-else-if="project">
          <!-- Playbook page: `/projects/:id/playbook` (also supports #frame deep links). -->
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
            <div class="knowledge-browser" :class="{ 'tree-open': treeOpen, 'tree-closed': !treeOpen }">
              <aside
                id="knowledge-tree-panel"
                class="knowledge-browser-index"
                aria-label="知识库文件"
                :aria-hidden="treeOpen ? 'false' : 'true'"
                :inert="treeOpen ? undefined : true"
              >
                <div class="knowledge-index-head">
                  <div class="knowledge-search-row">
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
                    <Icon name="chevron-left" :size="15" />
                  </button>
                </div>
                <KnowledgeTree
                  :query="knowledgeQuery"
                  :files="knowledgeFiles"
                  :selected-path="knowledgeFileId"
                  :loading="knowledgeLoading"
                  :error="knowledgeError"
                  :on-select="selectKnowledgeFile"
                  :on-retry="retryKnowledge"
                />
              </aside>
              <div class="knowledge-browser-main">
                <button
                  v-if="!treeOpen"
                  type="button"
                  class="knowledge-tree-toggle knowledge-tree-restore"
                  data-testid="knowledge-tree-toggle"
                  :aria-expanded="treeOpen"
                  aria-controls="knowledge-tree-panel"
                  aria-label="展开知识树"
                  title="展开知识树"
                  @click="treeOpen = true"
                >
                  <Icon name="chevron-right" :size="15" />
                </button>
                <EmptyState
                  v-if="!knowledgeFileId"
                  title="选择一个知识文件"
                  description="展开「知识文件」选择文件查看；如果还没有文件，可以先在项目里保存文档，或让 Leader 整理知识库。"
                  data-testid="knowledge-reader-empty"
                />
                <EmptyState
                  v-else-if="currentDocNotFound"
                  title="文件不存在"
                  description="文件可能已被移动或删除；可以在左侧「知识文件」里选择其他文件查看。"
                  data-testid="knowledge-file-missing"
                />
                <DocsPanel
                  v-else
                  :session="documentSession"
                  :hash="routeHash"
                  :on-open-hash="openDocHash"
                />
              </div>
            </div>
          </template>

          <!-- Legacy read-only project settings: `/projects/:id/settings`. -->
          <template v-else-if="isSettingsRoute">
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
            <ErrorBanner
              v-if="projectError && selectedIssue"
              class="issue-project-error"
              message="项目加载失败，请重试。"
              :hint="projectError"
              retry-label="刷新"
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
              :on-retry-action="retryIssueAction"
              :on-update-issue="updateSelectedIssue"
              :on-open-pending-request="openPendingRequest"
              :related-docs="issueRelatedDocs"
              :on-add-related-doc="addSelectedIssueDoc"
              :on-remove-related-doc="removeSelectedIssueDoc"
              :on-open-related-doc="openRelatedDoc"
            />

            <template v-else>
              <ErrorBanner
                v-if="issuePageError"
                message="加载失败，请重试。"
                :hint="issuePageError"
                retry-label="刷新"
                :retrying="projectLoading || issueLoading"
                :on-retry="refreshIssue"
                test-id="issue-page-error"
              />
              <Skeleton
                v-else-if="projectLoading || issueLoading"
                variant="text"
                :lines="3"
                test-id="issue-loading"
              />
              <EmptyState
                v-else
                title="issue 不存在"
                description="这个 issue 可能已被删除、取消，或链接所属项目不对；可以用左上角的返回按钮回到项目。"
                data-testid="issue-not-found"
              />
            </template>
          </template>

          <!-- Project home: one issue-list section, then Playbook / Docs entry cards. -->
          <template v-else-if="isOverviewRoute">
            <section
              class="project-issue-list-section"
              data-testid="project-issue-list"
              aria-label="列表"
            >
              <ListToolbar title="列表" :count="issues.length">
                <Button
                  size="sm"
                  variant="solid"
                  data-testid="issue-create"
                  :on-click="openCreateIssue"
                >＋ 新建 issue</Button>
              </ListToolbar>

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
                class="ui-list-empty issue-list-empty"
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
                class="ui-list-empty issue-filter-empty"
                title="没有匹配的 issue"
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
            </section>

            <section class="project-entries" data-testid="project-entries" aria-label="项目入口">
              <button
                type="button"
                class="project-entry-card"
                data-testid="project-tab-playbook"
                @click="openPlaybookTab(project.id)"
              >
                <span class="project-entry-title">Playbook</span>
                <span class="project-entry-desc">项目的 Track、Frame、Brief、Handback、Rollup 与 Proposal</span>
                <Icon name="chevron-right" :size="14" class="project-entry-arrow" />
              </button>
              <button
                type="button"
                class="project-entry-card"
                data-testid="project-tab-docs"
                @click="openDocsTab(project.id)"
              >
                <span class="project-entry-title">文档</span>
                <span class="project-entry-desc">项目知识库、文档与白板</span>
                <Icon name="chevron-right" :size="14" class="project-entry-arrow" />
              </button>
            </section>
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
.project-list-error {
  margin-bottom: var(--space-4);
}
.project-pane {
  min-width: 0;
}
/* The project rail is a ListSurface. app.css still carries legacy `.project-list`
   rules (flex chip rail under 720px, 18px right padding on desktop). Only the
   layout is cancelled here; the surface keeps its own four borders. */
.project-list {
  min-width: 0;
}
.project-list.project-list-page {
  display: block;
  padding: 0;
}
.project-list-filter {
  margin-bottom: var(--space-3);
}
.project-list-head {
  display: block;
  min-width: 0;
}
.project-row-item {
  display: block;
  min-width: 0;
}
.project-group {
  border-bottom: 1px solid var(--hair);
  min-width: 0;
}
.project-group:last-child {
  border-bottom: 0;
}
.project-row-item {
  width: 100%;
  min-width: 0;
  min-height: var(--list-row-min-height);
  border: 0;
  background: none;
  padding: var(--list-row-py) var(--list-row-px);
  text-align: left;
  color: var(--ink-2);
  cursor: pointer;
  transition: background .12s var(--ease);
}
.project-row-item:hover {
  background: var(--list-row-hover);
}
.project-row-item.active {
  background: var(--list-row-hover);
  color: var(--ink);
}
.project-row-item:focus-visible {
  outline: 2px solid var(--copper);
  outline-offset: -2px;
}
.project-row-main {
  display: grid;
  gap: var(--space-0-5);
  min-width: 0;
}
.project-row-title {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  min-width: 0;
}
.project-row-title > .ui-status-pill {
  flex: 0 0 auto;
}
.project-row-name {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--list-title-size);
  font-weight: var(--list-title-weight);
  color: var(--ink);
}
.project-row-counts {
  font-family: var(--mono);
  font-size: var(--list-badge-size);
  line-height: var(--line-height-snug);
  color: var(--muted);
  white-space: nowrap;
}
.project-menu-wrap {
  position: relative;
  flex: 0 0 auto;
}
/* Project settings menu: same 40px circular ghost control as the back button. */
.project-menu-button {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 40px;
  height: 40px;
  padding: 0;
  border: 1px solid transparent;
  border-radius: var(--radius-pill);
  background: transparent;
  color: var(--ink-2);
  line-height: var(--line-height-1);
  cursor: pointer;
  transition:
    background 0.15s var(--ease),
    color 0.15s var(--ease);
}
.project-menu-button:hover,
.project-menu-button[aria-expanded='true'] {
  background: var(--sheet-2);
  color: var(--ink);
}
.project-menu-button:focus-visible {
  outline: 2px solid var(--copper);
  outline-offset: 2px;
}
.project-menu {
  position: absolute;
  top: calc(100% + 4px);
  right: 0;
  z-index: 20;
  min-width: 128px;
  padding: var(--space-1);
  border: 1px solid var(--hair-strong);
  border-radius: var(--radius-lg);
  background: var(--sheet);
  box-shadow: 0 8px 20px rgba(20, 18, 14, 0.12);
  display: grid;
  gap: var(--space-0-5);
}
.project-menu-item {
  width: 100%;
  border: 0;
  border-radius: var(--radius-sm);
  background: none;
  padding: var(--space-1-5) var(--space-2);
  text-align: left;
  font-size: var(--font-size-11-5);
  color: var(--ink-2);
  white-space: nowrap;
  cursor: pointer;
}
.project-menu-item:hover {
  background: var(--sheet-2);
  color: var(--ink);
}
.project-issue-list-section {
  min-width: 0;
  /* Stable list area even with zero or a couple of issues. */
  min-height: 320px;
}
.project-entries {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--space-3);
  margin-top: var(--space-6);
}
.project-entry-card {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  grid-template-areas:
    'title arrow'
    'desc arrow';
  align-items: center;
  column-gap: var(--space-3);
  row-gap: var(--space-1);
  min-width: 0;
  padding: var(--space-3-5) var(--space-4);
  border: 1px solid var(--hair);
  border-radius: var(--radius-xl);
  background: var(--sheet);
  text-align: left;
  cursor: pointer;
  transition: border-color .15s var(--ease), background .15s var(--ease);
}
.project-entry-card:hover,
.project-entry-card:focus-visible {
  border-color: var(--copper);
  background: var(--sheet-2);
}
.project-entry-title {
  grid-area: title;
  font-family: var(--serif);
  font-size: var(--font-size-18);
  font-weight: var(--font-weight-medium);
  line-height: var(--line-height-1-25);
  color: var(--ink);
}
.project-entry-desc {
  grid-area: desc;
  min-width: 0;
  font-size: var(--font-size-11-5);
  line-height: var(--line-height-1-55);
  color: var(--muted);
}
.project-entry-arrow {
  grid-area: arrow;
  color: var(--muted);
}
.project-entry-card:hover .project-entry-arrow {
  color: var(--ink);
}
.project-issue-filter-row {
  margin-bottom: var(--space-3);
}
.issue-tree-hint {
  padding: var(--space-1-5) 0;
  font-size: var(--font-size-sm);
  line-height: var(--line-height-base);
  color: var(--muted);
}
.issue-tree-error {
  color: var(--red);
}
.project-settings-note {
  margin: var(--space-1) 0 var(--space-4);
  font-size: var(--font-size-sm);
  line-height: var(--line-height-relaxed);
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
  font-size: var(--font-size-2xs);
  letter-spacing: 0.04em;
  color: var(--muted);
  padding-top: var(--space-0-5);
}
.project-settings-list dd {
  margin: 0;
  font-size: var(--font-size-12-5);
  line-height: var(--line-height-1-65);
  color: var(--ink);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.knowledge-browser {
  display: grid;
  grid-template-columns: 0 minmax(0, 1fr);
  column-gap: 0;
  row-gap: var(--space-3);
  align-items: start;
  transition:
    grid-template-columns 0.22s var(--ease),
    column-gap 0.22s var(--ease);
}
.knowledge-browser.tree-open {
  grid-template-columns: 224px minmax(0, 1fr);
  column-gap: var(--space-5);
}
/* Search lives at the top of the left tree panel; no standalone page-width bar. */
.knowledge-index-head {
  display: flex;
  align-items: center;
  gap: var(--space-1-5);
  margin-bottom: var(--space-2);
  min-width: 0;
}
.knowledge-search-row {
  position: relative;
  display: flex;
  align-items: center;
  flex: 1 1 auto;
  min-width: 0;
}
.knowledge-search-icon {
  position: absolute;
  left: var(--space-2);
  color: var(--muted);
  pointer-events: none;
}
.knowledge-browser-index .knowledge-filter {
  width: 100%;
  padding-left: calc(var(--space-2) + 19px);
}
/* 187: same 40px circular ghost look as the project back button. */
.knowledge-tree-toggle {
  flex: 0 0 auto;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 40px;
  height: 40px;
  padding: 0;
  border: 1px solid transparent;
  border-radius: var(--radius-pill);
  background: transparent;
  color: var(--ink-2);
  cursor: pointer;
  transition:
    background 0.15s var(--ease),
    color 0.15s var(--ease);
}
/* 240: the collapse button beside the search box matches the sm input height
   (28px); the icon stays 15px. The collapsed restore button keeps 40px. */
.knowledge-index-head .knowledge-tree-toggle {
  width: 28px;
  height: 28px;
}
.knowledge-tree-toggle:hover {
  background: var(--sheet-2);
  color: var(--ink);
}
.knowledge-tree-toggle:focus-visible {
  outline: 2px solid var(--copper);
  outline-offset: 2px;
}
.knowledge-browser-index,
.knowledge-browser-main {
  min-width: 0;
}
/* Collapsed tree stays mounted so width + opacity animate instead of jumping. */
.knowledge-browser-index {
  grid-column: 1;
  overflow: hidden;
  opacity: 0;
  pointer-events: none;
  transition: opacity 0.18s var(--ease);
}
.knowledge-browser-main {
  position: relative;
  grid-column: 2;
  padding-left: 0;
  transition: padding-left 0.22s var(--ease);
}
/* 207: no right-side divider; spacing separates the tree from the document. */
.knowledge-browser.tree-open .knowledge-browser-index {
  opacity: 1;
  pointer-events: auto;
}
/* Collapsed tree: the 40px restore icon sits at the content top-left. */
.knowledge-browser.tree-closed .knowledge-browser-main {
  padding-left: 52px;
}
.knowledge-tree-restore {
  position: absolute;
  top: 0;
  left: 0;
}
@media (prefers-reduced-motion: reduce) {
  .knowledge-browser,
  .knowledge-browser-index,
  .knowledge-browser-main,
  .knowledge-tree-toggle {
    transition: none;
  }
}
@media (max-width: 1100px) {
  .knowledge-browser.tree-open {
    grid-template-columns: 190px minmax(0, 1fr);
    column-gap: var(--space-4);
  }
}
@media (max-width: 900px) {
  .project-entries {
    grid-template-columns: minmax(0, 1fr);
  }
  .knowledge-browser,
  .knowledge-browser.tree-open {
    grid-template-columns: minmax(0, 1fr);
    column-gap: 0;
    row-gap: 0;
  }
  .knowledge-browser-index,
  .knowledge-browser.tree-open .knowledge-browser-index {
    grid-column: 1;
    grid-row: 1;
    max-height: 0;
    opacity: 0;
    transition:
      max-height 0.22s var(--ease),
      opacity 0.18s var(--ease);
  }
  .knowledge-browser.tree-open .knowledge-browser-index {
    max-height: 420px;
    margin-bottom: var(--space-3);
    padding-bottom: var(--space-3);
    opacity: 1;
  }
  .knowledge-browser-main,
  .knowledge-browser.tree-open .knowledge-browser-main {
    grid-column: 1;
    grid-row: 2;
  }
  /* #125 A-12/M15: on phones the collapsed tree's restore button sits above
     the document instead of taking 52px off the content width. */
  .knowledge-browser.tree-closed .knowledge-browser-main { padding-left: 0; }
  .knowledge-browser.tree-closed .knowledge-tree-restore {
    position: static;
    margin: 0 0 var(--space-1);
  }
}

/* #125 M13: mobile meta font-size floor (<=720) */
@media (max-width: 720px) {
  .project-settings-list dt {
    font-size: 11px;
  }
}
/* issue #136 (<=720): project settings menu button matches the phone control height. */
@media (max-width: 720px) {
  .project-menu-button { width: var(--control-height); height: var(--control-height); }
}
</style>
