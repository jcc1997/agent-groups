<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { Project, Requirement, Task } from '../../api/types'
import { formatDateTime } from '../../lib/format'
import {
  requirementFilterEmptyText,
  requirementFilterRailEmptyText,
} from '../../lib/projectFilter'
import { requirementOwnerView } from '../../lib/requirementOwner'
import { requirementStatusLabel, requirementStatusTone, taskStatusLabel, taskStatusTone } from '../../lib/status'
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
import SplitLayout from '../ui/SplitLayout.vue'
import KnowledgeFileView from './KnowledgeFileView.vue'
import KnowledgeTree from './KnowledgeTree.vue'
import RequirementDetail from './RequirementDetail.vue'
import RequirementFilterBar from './RequirementFilterBar.vue'
import { useProjectWorkspace } from './useProjectWorkspace'

/**
 * Desktop projects workspace (`/projects`, `/projects/:id`,
 * `/projects/:id/requirement/:requirementId`, `/projects/:id/knowledge/:fileId?`,
 * `/projects/:id/settings`) — F slice.
 *
 * Layout follows the Stage 4 prototype: `项目` page header + persistent project
 * rail (expandable requirement list) + route pane. Every value comes from the
 * real boss read APIs (`api/projects`, `api/knowledge`, `api/boards`); boss
 * lifecycle actions (create project, cancel/reopen requirement) write through
 * the real endpoints. The project settings pane is read-only because the hub
 * exposes no project-settings write API.
 */
const props = defineProps<PageProps>()
const ws = useProjectWorkspace(props, { rootOverview: true })

const {
  routeName,
  projectId,
  requirementId,
  activeProjectId,
  knowledgeFileId,
  projects,
  projectsLoading,
  projectsError,
  project,
  projectDetail,
  requirements,
  requirementFilter,
  filteredRequirements,
  filteredRequirementsOf,
  setRequirementFilter,
  projectLoading,
  projectError,
  selectedRequirement,
  requirementTasks,
  requirementLoading,
  requirementError,
  requirementActionBusy,
  requirementActionError,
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
  openRequirement,
  openProjects,
  openSettings,
  openKnowledge,
  openLeader,
  openBoard,
  backToRequirement,
  backToProject,
  ownerOf,
  agentById,
  refreshRequirement,
  retryProject,
  cancelSelectedRequirement,
  reopenSelectedRequirement,
  reloadKnowledge,
  reloadFile,
  requirementsOf,
  projectDetailLoaded,
  projectDetailLoading,
  projectDetailError,
  ensureProject,
  ensureRequirement,
  requirementDetailOf,
  requirementLoadingOf,
  requirementErrorOf,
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
const isRequirementRoute = computed(() => routeName.value === 'project-requirement')

const rootTestId = computed(() => {
  if (isProjectsRoot.value) return 'projects-page'
  if (isKnowledgeRoute.value) return 'knowledge-page'
  return 'project-page'
})

const showListSkeleton = computed(() => projectsLoading.value && !projects.value.length)
const showSplit = computed(() => !isProjectsRoot.value || projects.value.length > 0 || Boolean(activeProjectId.value))
const requirementTasksLoading = computed(() => requirementLoading.value && !requirementDetailOf(requirementId.value))
const requirementPageError = computed(() => [projectError.value, requirementError.value].filter(Boolean).join(' · '))
const requirementEmptyText = computed(() =>
  requirementFilterEmptyText(requirementFilter.value, requirements.value.length > 0),
)
const railEmptyText = computed(() => requirementFilterRailEmptyText(requirementFilter.value))

function retryProjects(): void {
  void loadProjects(true)
}

function isRequirementActive(pid: string, rid: string): boolean {
  return routeName.value === 'project-requirement' && projectId.value === pid && requirementId.value === rid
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

function treeTasks(reqId: string): Task[] {
  return requirementDetailOf(reqId)?.tasks ?? []
}

function ensureExpandedRequirement(): void {
  if (!isOverviewRoute.value) return
  const list = filteredRequirements.value
  if (!list.length) {
    expandedReqId.value = ''
    return
  }
  if (!expandedReqId.value || !list.some((item) => item.id === expandedReqId.value)) {
    expandedReqId.value = list[0].id
  }
  const id = expandedReqId.value
  if (id && !requirementDetailOf(id) && !requirementLoadingOf(id)) void ensureRequirement(id)
}

watch(
  () => [routeName.value, activeProjectId.value, requirementFilter.value, filteredRequirements.value.map((item) => item.id).join('|')] as const,
  () => {
    ensureExpandedRequirement()
  },
  { immediate: true },
)

function toggleRequirement(requirement: Requirement): void {
  if (expandedReqId.value === requirement.id) {
    expandedReqId.value = ''
    return
  }
  expandedReqId.value = requirement.id
  if (!requirementDetailOf(requirement.id)) void ensureRequirement(requirement.id)
}

function openTaskFromTree(requirement: Requirement, task: Task): void {
  openRequirement(requirement.id, activeProjectId.value, task.id)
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
      <EmptyState v-else title="还没有项目" data-testid="projects-empty">
        <Button size="sm" variant="solid" data-testid="projects-create-empty" :on-click="openCreate">＋ 新建项目</Button>
      </EmptyState>
    </template>

    <SplitLayout v-else class="project-page" variant="directory">
      <template #index>
        <nav class="project-list" aria-label="项目列表" data-testid="project-rail">
          <div v-if="!projects.length" class="project-req-hint">{{ projectsLoading ? '加载中…' : '还没有项目' }}</div>
          <div v-else class="project-filter-row" data-testid="project-filter-row">
            <RequirementFilterBar
              :model-value="requirementFilter"
              fill
              @update:model-value="setRequirementFilter"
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
                :aria-label="expandedProjects[item.id] ? '收起需求列表' : '展开需求列表'"
                :data-testid="`project-expand-${item.id}`"
                @click="toggleProject(item)"
              >
                <Icon name="chevron-right" :size="13" />
              </button>
            </div>
            <div v-if="expandedProjects[item.id]" class="project-requirements">
              <div
                v-if="projectDetailLoading(item.id) && !requirementsOf(item.id).length"
                class="project-req-hint"
                data-testid="project-requirements-loading"
              >加载中…</div>
              <template v-else-if="projectDetailError(item.id) && !requirementsOf(item.id).length">
                <div class="project-req-hint project-req-error">{{ projectDetailError(item.id) }}</div>
                <button type="button" class="project-req-retry" @click="ensureProject(item.id, true)">重试</button>
              </template>
              <div v-else-if="!requirementsOf(item.id).length" class="project-req-hint">还没有需求</div>
              <div
                v-else-if="!filteredRequirementsOf(item.id).length"
                class="project-req-hint project-req-filter-empty"
                data-testid="rail-filter-empty"
                :data-project-id="item.id"
              >{{ railEmptyText }}</div>
              <button
                v-for="req in filteredRequirementsOf(item.id)"
                :key="req.id"
                type="button"
                class="project-req"
                :class="{ active: isRequirementActive(item.id, req.id) }"
                data-testid="requirement-row"
                :data-requirement-id="req.id"
                :data-project-id="item.id"
                :title="req.title"
                @click="openRequirement(req.id, item.id)"
              >
                <span class="project-req-dot" :class="requirementStatusTone(req.status)"></span>
                <span class="project-req-title">{{ req.title }}</span>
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
          <EmptyState v-else-if="!project && !projectError" title="项目不存在" data-testid="project-not-found">
            <Button size="sm" :on-click="openProjects">返回项目列表</Button>
          </EmptyState>
          <template v-else-if="projectDetail && project">
            <div class="project-head">
              <h2 class="project-title" data-testid="project-title">{{ project.name }}</h2>
              <Button size="sm" data-testid="project-settings-link" :on-click="openSettings">项目设置</Button>
            </div>

            <template v-if="requirements.length">
              <div v-if="filteredRequirements.length" class="requirement-tree" data-testid="requirement-tree">
                <article
                  v-for="req in filteredRequirements"
                  :key="req.id"
                  class="requirement-tree-item"
                  :class="{ expanded: expandedReqId === req.id }"
                  :data-requirement-id="req.id"
                >
                  <div class="requirement-tree-row" data-testid="requirement-tree-row" :data-requirement-id="req.id">
                    <button
                      type="button"
                      class="requirement-tree-toggle"
                      :aria-expanded="expandedReqId === req.id"
                      aria-label="展开任务"
                      @click="toggleRequirement(req)"
                    ><Icon name="chevron-right" :size="13" /></button>
                    <button type="button" class="requirement-tree-title" :title="req.title" @click="openRequirement(req.id)">
                      {{ req.title }}
                    </button>
                    <span class="requirement-status" :class="requirementStatusTone(req.status)">{{ requirementStatusLabel(req.status) }}</span>
                    <span
                      class="requirement-tree-owner"
                      :class="{ 'requirement-tree-owner--stale': requirementOwnerView(req).status !== 'active' }"
                    >
                      <Avatar v-if="ownerOf(req)" :name="ownerOf(req)!.name" :seed="ownerOf(req)!.id" size="sm" />
                      {{ requirementOwnerView(req).ownerLabel }}
                    </span>
                    <span
                      class="owner-state-chip"
                      :class="`owner-tone-${requirementOwnerView(req).statusTone}`"
                      data-testid="requirement-owner-status"
                    >{{ requirementOwnerView(req).statusLabel }}</span>
                    <span
                      v-if="requirementOwnerView(req).inFlight"
                      class="requirement-inflight-chip"
                      :class="{ protected: requirementOwnerView(req).protectedInFlight }"
                      data-testid="requirement-inflight"
                    >{{ requirementOwnerView(req).inFlightLabel }}</span>
                    <button type="button" class="requirement-tree-detail" @click="openRequirement(req.id)">
                      详情 <Icon name="chevron-right" :size="13" />
                    </button>
                  </div>
                  <div v-if="expandedReqId === req.id" class="requirement-tree-body">
                    <p class="requirement-tree-goal">{{ req.goal || '—' }}</p>
                    <div class="requirement-tree-tasks">
                      <div
                        v-if="requirementLoadingOf(req.id) && !requirementDetailOf(req.id)"
                        class="requirement-tree-hint"
                      >加载中…</div>
                      <template v-else-if="requirementErrorOf(req.id) && !requirementDetailOf(req.id)">
                        <div class="requirement-tree-hint requirement-tree-error">{{ requirementErrorOf(req.id) }}</div>
                        <button type="button" class="requirement-tree-retry" @click="ensureRequirement(req.id, true)">重试</button>
                      </template>
                      <div v-else-if="!treeTasks(req.id).length" class="requirement-tree-hint">还没有任务。</div>
                      <template v-else>
                        <button
                          v-for="task in treeTasks(req.id)"
                          :key="task.id"
                          type="button"
                          class="requirement-tree-task"
                          data-testid="task-row"
                          :data-task-id="task.id"
                          :title="task.title"
                          @click="openTaskFromTree(req, task)"
                        >
                          <span class="requirement-tree-task-title">{{ task.title }}</span>
                          <span class="requirement-tree-task-owner">{{ ownerName(task.ownerAgentId) }}</span>
                          <span class="task-status" :class="taskStatusTone(task.status)">{{ taskStatusLabel(task.status) }}</span>
                        </button>
                      </template>
                    </div>
                  </div>
                </article>
              </div>
              <div v-else class="doc-section requirement-filter-empty" data-testid="requirements-filter-empty">
                <div class="doc-text muted">{{ requirementEmptyText }}</div>
                <button
                  v-if="requirementFilter !== 'all'"
                  type="button"
                  class="requirement-filter-show-all"
                  data-testid="requirements-filter-show-all"
                  @click="setRequirementFilter('all')"
                >查看全部需求</button>
              </div>
            </template>
            <div v-else class="doc-section" data-testid="requirements-empty">
              <div class="doc-text muted">还没有需求。</div>
            </div>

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
                data-testid="knowledge-reader-empty"
              />
              <EmptyState
                v-else-if="fileNotFound"
                title="文件不存在"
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
          <EmptyState v-else-if="!project && !projectError" title="项目不存在" data-testid="project-not-found">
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

        <!-- Requirement detail + read-only board: `/projects/:id/requirement/:reqId` -->
        <template v-else-if="isRequirementRoute">
          <div class="detail-bar project-detail-bar requirement-detail-bar">
            <IconButton
              :label="boardView && selectedRequirement ? '返回需求' : '返回项目'"
              :data-testid="boardView && selectedRequirement ? 'board-back' : 'project-back'"
              :on-click="boardView && selectedRequirement ? backToRequirement : backToProject"
            >
              <Icon name="arrow-left" :size="15" />
            </IconButton>
            <span v-if="boardView && selectedRequirement" class="kicker">{{ selectedRequirement.title }}</span>
            <span v-else class="requirement-crumb">需求：{{ project?.name || '项目' }} / {{ selectedRequirement?.title || '…' }}</span>
          </div>

          <ErrorBanner
            v-if="projectError && selectedRequirement"
            class="requirement-project-error"
            message="项目加载失败，请重试。"
            :hint="projectError"
            :retrying="projectLoading"
            :on-retry="refreshRequirement"
            test-id="project-error"
          />

          <template v-if="boardView && selectedRequirement">
            <BoardContent
              :requirement-id="selectedRequirement.id"
              :title="`${selectedRequirement.title} · 决议白板`"
              :page-id="boardPageId || undefined"
              :focus-block-id="boardBlockId || undefined"
              test-id="board-page"
            />
          </template>

          <RequirementDetail
            v-else-if="selectedRequirement"
            :project-id="projectId"
            :requirement="selectedRequirement"
            :tasks="requirementTasks"
            :agents="agents"
            :loading="requirementTasksLoading"
            :error="requirementError"
            :action-busy="requirementActionBusy"
            :action-error="requirementActionError"
            :can-cancel="canCancel"
            :can-reopen="canReopen"
            :initial-task-id="pendingTaskId"
            :on-cancel="cancelSelectedRequirement"
            :on-reopen="reopenSelectedRequirement"
            :on-open-board="openBoard"
            :on-open-leader="openLeader"
            :on-retry="refreshRequirement"
          />

          <template v-else>
            <ErrorBanner
              v-if="requirementPageError"
              message="加载失败，请重试。"
              :hint="requirementPageError"
              :retrying="projectLoading || requirementLoading"
              :on-retry="refreshRequirement"
              test-id="requirement-page-error"
            />
            <div v-else-if="projectLoading || requirementLoading" class="project-skeleton" aria-hidden="true" data-testid="requirement-loading">
              <div class="project-skeleton-line title"></div>
              <div class="project-skeleton-line"></div>
              <div class="project-skeleton-row"></div>
            </div>
            <EmptyState v-else title="需求不存在" data-testid="requirement-not-found">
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
.project-req-filter-empty {
  font-size: 10.5px;
}
.project-req-hint {
  padding: var(--space-1-5) var(--space-2);
  font-size: 10.5px;
  line-height: 1.5;
  color: var(--muted);
  overflow-wrap: anywhere;
}
.project-req-error {
  color: var(--red);
}
.project-req-retry,
.requirement-tree-retry {
  border: 0;
  background: none;
  padding: var(--space-1) var(--space-2);
  font-size: 10.5px;
  line-height: 1.5;
  color: var(--copper);
  text-decoration: underline;
  text-underline-offset: 2px;
}
.project-req-title {
  flex: 1 1 auto;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.project-req-dot.warn {
  background: var(--amber);
}
.project-req-dot.bad {
  background: var(--red);
}
.project-req-dot.done {
  background: var(--green);
}
.requirement-status.warn {
  color: var(--amber);
}
.requirement-status.bad {
  color: var(--red);
}
.requirement-status.done {
  color: var(--green);
}
.requirement-tree-hint {
  padding: var(--space-1-5) 0;
  font-size: 11px;
  line-height: 1.5;
  color: var(--muted);
}
.requirement-tree-error {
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
.requirement-tree-task {
  grid-template-columns: minmax(0, 1fr) minmax(72px, 104px) 64px;
  font-family: var(--sans);
  color: var(--ink-2);
}
.requirement-tree-task:hover {
  background: var(--sheet-2);
}
.requirement-tree-task-owner {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.requirement-tree-task .task-status {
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
.requirement-crumb {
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
