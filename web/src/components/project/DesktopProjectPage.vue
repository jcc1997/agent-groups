<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { Project, Issue, Task } from '../../api/types'
import { formatDateTime } from '../../lib/format'
import {
  issueFilterEmptyText,
  issueFilterRailEmptyText,
} from '../../lib/projectFilter'
import { issueOwnerView } from '../../lib/issueOwner'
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
import { useProjectWorkspace } from './useProjectWorkspace'

/**
 * Desktop projects workspace (`/projects`, `/projects/:id`,
 * `/projects/:id/issues/:issueId`, `/projects/:id/knowledge/:fileId?`,
 * `/projects/:id/settings`) — F slice.
 *
 * Layout follows the Stage 4 prototype: `项目` page header + persistent project
 * rail (expandable issue list) + route pane. Every value comes from the
 * real boss read APIs (`api/projects`, `api/knowledge`, `api/boards`); boss
 * lifecycle actions (create project, cancel/reopen issue) write through
 * the real endpoints. The project settings pane is read-only because the hub
 * exposes no project-settings write API.
 */
const props = defineProps<PageProps>()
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
  projectDetail,
  issues,
  issueFilter,
  filteredIssues,
  filteredIssuesOf,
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
  openSettings,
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
  issuesOf,
  projectDetailLoaded,
  projectDetailLoading,
  projectDetailError,
  ensureProject,
  ensureIssue,
  issueDetailOf,
  issueLoadingOf,
  issueErrorOf,
  openCreate,
  closeCreate,
  createProject,
} = ws

const expandedProjects = ref<Record<string, boolean>>({})
const expandedReqId = ref('')

const isProjectsRoot = computed(() => routeName.value === 'projects')
const isOverviewRoute = computed(() => routeName.value === 'projects' || routeName.value === 'project')
const isKnowledgeRoute = computed(() => routeName.value === 'project-knowledge')
const isSettingsRoute = computed(() => routeName.value === 'project-settings')
const isIssueRoute = computed(() => routeName.value === 'project-issue')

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
const railEmptyText = computed(() => issueFilterRailEmptyText(issueFilter.value))

function retryProjects(): void {
  void loadProjects(true)
}

function isIssueActive(pid: string, rid: string): boolean {
  return routeName.value === 'project-issue' && projectId.value === pid && issueId.value === rid
}

watch(
  activeProjectId,
  (id) => {
    if (id) expandedProjects.value = { ...expandedProjects.value, [id]: true }
  },
  { immediate: true },
)

function toggleProject(item: Project): void {
  const next = !expandedProjects.value[item.id]
  expandedProjects.value = { ...expandedProjects.value, [item.id]: next }
  if (next && !projectDetailLoaded(item.id)) void ensureProject(item.id)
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
  if (id && !issueDetailOf(id) && !issueLoadingOf(id)) void ensureIssue(id)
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
  if (!issueDetailOf(issue.id)) void ensureIssue(issue.id)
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
        description="项目用来组织一个目标的 issue 与知识库。点「＋ 新建项目」开始，或跟 CoS 说说你想做什么。"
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
          <EmptyState
            v-else-if="!projects.length"
            title="还没有项目"
            description="点右上角「＋ 新建项目」开始，或跟 CoS 说说你想做什么。"
            data-testid="projects-rail-empty"
          />
          <div v-else class="project-filter-row" data-testid="project-filter-row">
            <IssueFilterBar
              :model-value="issueFilter"
              fill
              @update:model-value="setIssueFilter"
            />
          </div>
          <div v-for="item in projects" :key="item.id" class="project-group" :data-project-id="item.id">
            <div class="nav-item" :class="{ active: item.id === activeProjectId }">
              <button
                type="button"
                class="nav-item-main"
                data-testid="project-row"
                :data-project-id="item.id"
                :aria-current="item.id === activeProjectId ? 'page' : undefined"
                :title="item.name"
                @click="openProject(item.id)"
              >
                <Icon name="projects" :size="16" />
                <span>{{ item.name }}</span>
              </button>
              <button
                type="button"
                class="project-expand"
                :class="{ open: Boolean(expandedProjects[item.id]) }"
                :aria-expanded="Boolean(expandedProjects[item.id])"
                :aria-label="expandedProjects[item.id] ? '收起 issue 列表' : '展开 issue 列表'"
                :data-testid="`project-expand-${item.id}`"
                @click="toggleProject(item)"
              >
                <Icon name="chevron-right" :size="13" />
              </button>
            </div>
            <div v-if="expandedProjects[item.id]" class="project-issues">
              <Skeleton
                v-if="projectDetailLoading(item.id) && !issuesOf(item.id).length"
                variant="text"
                :lines="2"
                test-id="project-issues-loading"
              />
              <template v-else-if="projectDetailError(item.id) && !issuesOf(item.id).length">
                <div class="project-issue-hint project-issue-error">{{ projectDetailError(item.id) }}</div>
                <button type="button" class="project-issue-retry" @click="ensureProject(item.id, true)">重试</button>
              </template>
              <EmptyState
                v-else-if="!issuesOf(item.id).length"
                title="还没有 issue"
                description="Leader 会按目标拆 issue 并推进；可以先在 Leader 房间告诉它要做什么。"
                data-testid="project-issues-empty"
              />
              <div
                v-else-if="!filteredIssuesOf(item.id).length"
                class="project-issue-hint project-issue-filter-empty"
                data-testid="rail-filter-empty"
                :data-project-id="item.id"
              >{{ railEmptyText }}</div>
              <button
                v-for="req in filteredIssuesOf(item.id)"
                :key="req.id"
                type="button"
                class="project-req"
                :class="{ active: isIssueActive(item.id, req.id) }"
                data-testid="issue-row"
                :data-issue-id="req.id"
                :data-project-id="item.id"
                :title="req.title"
                @click="openIssue(req.id, item.id)"
              >
                <span class="project-issue-dot" :class="issueStatusTone(req.status)"></span>
                <span class="project-issue-title">{{ req.title }}</span>
              </button>
            </div>
          </div>
        </nav>
      </template>

      <div class="project-pane">
        <!-- Project overview: `/projects` (first project) and `/projects/:id` -->
        <template v-if="isOverviewRoute">
          <ErrorBanner
            v-if="projectError"
            message="项目加载失败，请重试。"
            :hint="projectError"
            :retrying="projectLoading"
            :on-retry="retryProject"
            test-id="project-error"
          />
          <div v-if="projectLoading && !projectDetail" class="project-skeleton" aria-hidden="true" data-testid="project-loading">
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
          <template v-else-if="projectDetail && project">
            <div class="project-head">
              <h2 class="project-title" data-testid="project-title">{{ project.name }}</h2>
              <Button size="sm" data-testid="project-settings-link" :on-click="openSettings">项目设置</Button>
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
                        <button type="button" class="issue-tree-retry" @click="ensureIssue(req.id, true)">重试</button>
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

            <div class="knowledge-section">
              <div class="knowledge-head">
                <div class="doc-label">知识库</div>
                <button
                  type="button"
                  class="knowledge-browse-link"
                  data-testid="knowledge-open-browser"
                  @click="openKnowledge()"
                >全部文件 <Icon name="chevron-right" :size="12" /></button>
              </div>
              <KnowledgeTree
                :files="knowledgeFiles"
                :loading="knowledgeLoading"
                :error="knowledgeError"
                :on-select="selectKnowledgeFile"
                :on-retry="reloadKnowledge"
              />
            </div>
          </template>
        </template>

        <!-- Knowledge browser + file reader: `/projects/:id/knowledge/:fileId?` -->
        <template v-else-if="isKnowledgeRoute">
          <div class="detail-bar project-detail-bar">
            <IconButton label="返回项目" data-testid="project-back" :on-click="backToProject">
              <Icon name="arrow-left" :size="15" />
            </IconButton>
            <span class="kicker">知识库</span>
          </div>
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

        <!-- Read-only project settings: no hub write API exists (no fake save). -->
        <template v-else-if="isSettingsRoute">
          <div class="detail-bar project-detail-bar">
            <IconButton label="返回项目" data-testid="project-back" :on-click="backToProject">
              <Icon name="arrow-left" :size="15" />
            </IconButton>
            <span class="kicker">项目设置</span>
          </div>
          <ErrorBanner
            v-if="projectError"
            message="项目加载失败，请重试。"
            :hint="projectError"
            :retrying="projectLoading"
            :on-retry="retryProject"
            test-id="project-error"
          />
          <div v-if="projectLoading && !projectDetail" class="project-skeleton" aria-hidden="true">
            <div class="project-skeleton-line title"></div>
            <div class="project-skeleton-line"></div>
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
          <template v-else-if="projectDetail && project">
            <h2 class="project-title project-settings-title">{{ project.name }}</h2>
            <p class="project-settings-note">项目内容由 leader 维护，你看到的是最新状态。</p>
            <dl class="project-settings-list" data-testid="project-settings-readonly">
              <div><dt>项目名</dt><dd>{{ project.name }}</dd></div>
              <div><dt>说明</dt><dd>{{ project.description || '—' }}</dd></div>
              <div><dt>状态</dt><dd>{{ project.status === 'active' ? '进行中' : project.status === 'archived' ? '已归档' : project.status }}</dd></div>
              <div><dt>项目 ID</dt><dd class="mono">{{ project.id }}</dd></div>
              <div v-if="project.createdAt"><dt>创建时间</dt><dd>{{ formatDateTime(project.createdAt) }}</dd></div>
              <div v-if="project.updatedAt"><dt>更新时间</dt><dd>{{ formatDateTime(project.updatedAt) }}</dd></div>
              <div v-if="project.archivedAt"><dt>归档时间</dt><dd>{{ formatDateTime(project.archivedAt) }}</dd></div>
            </dl>
          </template>
        </template>

        <!-- Issue detail + read-only board: `/projects/:id/issues/:issueId` -->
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
            <span v-else class="issue-crumb">issue：{{ project?.name || '项目' }} / {{ selectedIssue?.title || '…' }}</span>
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
      </div>
    </SplitLayout>

    <CreateProjectDialog
      v-if="createOpen"
      :submitting="creating"
      :on-close="closeCreate"
      :on-submit="createProject"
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
.project-filter-row {
  margin-bottom: var(--space-2);
}
.project-issue-filter-empty {
  font-size: 10.5px;
}
.project-issue-hint {
  padding: var(--space-1-5) var(--space-2);
  font-size: 10.5px;
  line-height: 1.5;
  color: var(--muted);
  overflow-wrap: anywhere;
}
.project-issue-error {
  color: var(--red);
}
.project-issue-retry,
.issue-tree-retry {
  border: 0;
  background: none;
  padding: var(--space-1) var(--space-2);
  font-size: 10.5px;
  line-height: 1.5;
  color: var(--copper);
  text-decoration: underline;
  text-underline-offset: 2px;
}
.project-issue-title {
  flex: 1 1 auto;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.project-issue-dot.warn {
  background: var(--amber);
}
.project-issue-dot.bad {
  background: var(--red);
}
.project-issue-dot.done {
  background: var(--green);
}
.issue-status.warn {
  color: var(--amber);
}
.issue-status.bad {
  color: var(--red);
}
.issue-status.done {
  color: var(--green);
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
.task-status.warn {
  color: var(--amber);
}
.task-status.bad {
  color: var(--red);
}
.task-status.done {
  color: var(--green);
}
.issue-tree-task {
  grid-template-columns: minmax(0, 1fr) minmax(72px, 104px) 64px;
  font-family: var(--sans);
  color: var(--ink-2);
}
.issue-tree-task:hover {
  background: var(--sheet-2);
}
.issue-tree-task-owner {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.issue-tree-task .task-status {
  justify-self: end;
  white-space: nowrap;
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
.project-head {
  align-items: center;
}
.project-settings-title {
  font-size: 26px;
  line-height: 1.2;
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
.knowledge-browse-link {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  border: 0;
  background: none;
  padding: 0;
  font-family: var(--mono);
  font-size: 9px;
  color: var(--muted);
  white-space: nowrap;
}
.knowledge-browse-link:hover {
  color: var(--copper);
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
  .project-page .project-list {
    padding-right: var(--space-3);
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
  .project-page .project-list {
    padding-right: var(--space-3);
  }
  .project-page .project-list .nav-item-main {
    gap: var(--space-1-5);
    padding: 0 var(--space-1-5);
  }
  .project-page .project-list .nav-item-main > svg {
    display: none;
  }
  .project-page .project-list .project-expand {
    width: var(--space-6);
    height: var(--space-6);
    margin-right: 0;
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
