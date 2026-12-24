<script setup lang="ts">
import { computed, watch } from 'vue'
import { formatDateTime } from '../../lib/format'
import { knowledgeFileName } from '../../lib/projectView'
import { requirementFilterEmptyText } from '../../lib/projectFilter'
import { requirementOwnerView } from '../../lib/requirementOwner'
import { projectStatusLabel, requirementStatusLabel, requirementStatusTone } from '../../lib/status'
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
import KnowledgeFileView from './KnowledgeFileView.vue'
import KnowledgeTree from './KnowledgeTree.vue'
import RequirementDetail from './RequirementDetail.vue'
import RequirementFilterBar from './RequirementFilterBar.vue'
import { useProjectWorkspace } from './useProjectWorkspace'

/**
 * Mobile projects stack (`/projects` list → `/projects/:id` overview →
 * requirement / knowledge file / settings pages) — F slice.
 *
 * The shared mobile shell owns the detail context bar, so detail pages render
 * content only; `/projects` keeps the page header + create action. Real data,
 * real errors and real loading states come from `useProjectWorkspace`.
 */
const props = defineProps<PageProps>()
const ws = useProjectWorkspace(props)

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
  prefetchProjects,
  openProject,
  openRequirement,
  openProjects,
  openKnowledge,
  openLeader,
  openBoard,
  backToRequirement,
  backToProject,
  ownerOf,
  refreshRequirement,
  retryProject,
  cancelSelectedRequirement,
  reopenSelectedRequirement,
  reloadKnowledge,
  reloadFile,
  requirementsOf,
  projectDetailLoaded,
  requirementDetailOf,
  openCreate,
  closeCreate,
  createProject,
} = ws

const isProjectsRoot = computed(() => routeName.value === 'projects')
const isOverviewRoute = computed(() => routeName.value === 'project')
const isRequirementRoute = computed(() => routeName.value === 'project-requirement')
const isKnowledgeRoute = computed(() => routeName.value === 'project-knowledge')
const isSettingsRoute = computed(() => routeName.value === 'project-settings')

const rootTestId = computed(() => {
  if (isProjectsRoot.value) return 'projects-page'
  if (isKnowledgeRoute.value) return 'knowledge-page'
  return 'project-page'
})

const showListSkeleton = computed(() => projectsLoading.value && !projects.value.length)
const requirementTasksLoading = computed(() => requirementLoading.value && !requirementDetailOf(requirementId.value))
const requirementPageError = computed(() => [projectError.value, requirementError.value].filter(Boolean).join(' · '))
const requirementEmptyText = computed(() =>
  requirementFilterEmptyText(requirementFilter.value, requirements.value.length > 0),
)
const knowledgeBaseName = computed(() => knowledgeFileName(knowledgeFileId.value))

watch(
  () => [routeName.value, projects.value.length] as const,
  ([name, count]) => {
    if (name === 'projects' && count) prefetchProjects()
  },
  { immediate: true },
)

function retryProjects(): void {
  void loadProjects(true)
}

function requirementCount(pid: string): number {
  return requirementsOf(pid).length
}

function doneCount(pid: string): number {
  return requirementsOf(pid).filter((item) => requirementStatusTone(item.status) === 'done').length
}

function selectKnowledgeFile(path: string): void {
  openKnowledge(path)
}
</script>

<template>
  <section
    class="mobile-project-page"
    :data-testid="rootTestId"
    :data-route="routeName"
    :data-project-id="activeProjectId || undefined"
  >
    <!-- `/projects`: project list -->
    <template v-if="isProjectsRoot">
      <PageHeader title="项目">
        <template #actions>
          <Button size="sm" variant="solid" data-testid="projects-create" :on-click="openCreate">＋ 新建项目</Button>
        </template>
      </PageHeader>

      <ErrorBanner
        v-if="projectsError"
        message="项目列表加载失败，请重试。"
        :hint="projectsError"
        :retrying="projectsLoading"
        :on-retry="retryProjects"
        test-id="projects-error"
      />
      <div v-else-if="showListSkeleton" class="mobile-project-skeleton" aria-hidden="true" data-testid="projects-loading">
        <div v-for="index in 3" :key="index" class="mobile-project-skeleton-card"></div>
      </div>
      <EmptyState v-else-if="!projects.length" title="还没有项目" data-testid="projects-empty">
        <Button size="sm" variant="solid" data-testid="projects-create-empty" :on-click="openCreate">＋ 新建项目</Button>
      </EmptyState>
      <div v-else class="mobile-project-list">
        <button
          v-for="item in projects"
          :key="item.id"
          type="button"
          class="mobile-project-card"
          data-testid="project-row"
          :data-project-id="item.id"
          :title="item.name"
          @click="openProject(item.id)"
        >
          <span class="mobile-project-card-head">
            <span class="mobile-project-card-name">{{ item.name }}</span>
            <span v-if="projectDetailLoaded(item.id)" class="mobile-project-card-count">{{ requirementCount(item.id) }} 个需求</span>
          </span>
          <span class="mobile-project-card-foot">
            <span>{{ projectDetailLoaded(item.id) ? `${doneCount(item.id)} 个已完成` : '' }}</span>
            <Icon name="chevron-right" :size="16" />
          </span>
        </button>
      </div>
    </template>

    <!-- `/projects/:id`: project overview -->
    <template v-else-if="isOverviewRoute">
      <ErrorBanner
        v-if="projectError"
        message="项目加载失败，请重试。"
        :hint="projectError"
        :retrying="projectLoading"
        :on-retry="retryProject"
        test-id="project-error"
      />
      <div v-if="projectLoading && !projectDetail" class="mobile-project-skeleton" aria-hidden="true" data-testid="project-loading">
        <div class="mobile-project-skeleton-line title"></div>
        <div class="mobile-project-skeleton-card"></div>
        <div class="mobile-project-skeleton-card"></div>
      </div>
      <EmptyState v-else-if="!project && !projectError" title="项目不存在" data-testid="project-not-found">
        <Button size="sm" :on-click="openProjects">返回项目列表</Button>
      </EmptyState>
      <template v-else-if="projectDetail && project">
        <template v-if="requirements.length">
          <div class="mobile-requirement-toolbar" data-testid="mobile-requirement-toolbar">
            <RequirementFilterBar
              :model-value="requirementFilter"
              @update:model-value="setRequirementFilter"
            />
          </div>
          <div v-if="filteredRequirements.length" class="requirement-grid" data-testid="requirement-grid">
            <button
              v-for="req in filteredRequirements"
              :key="req.id"
              type="button"
              class="requirement-card"
              data-testid="requirement-row"
              :data-requirement-id="req.id"
              :title="req.title"
              @click="openRequirement(req.id)"
            >
              <span class="requirement-card-top">
                <span class="requirement-title">{{ req.title }}</span>
                <span class="requirement-status" :class="requirementStatusTone(req.status)">{{ requirementStatusLabel(req.status) }}</span>
              </span>
              <span class="requirement-card-goal">{{ req.goal || '—' }}</span>
              <span class="requirement-owner-meta">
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
              </span>
              <span class="requirement-card-foot">
                <span class="requirement-card-owner">
                  <Avatar v-if="ownerOf(req)" :name="ownerOf(req)!.name" :seed="ownerOf(req)!.id" size="sm" />
                  {{ requirementOwnerView(req).ownerLabel }}
                </span>
                <span>查看详情 <Icon name="chevron-right" :size="13" /></span>
              </span>
            </button>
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
              class="mobile-knowledge-all"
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

    <!-- `/projects/:id/requirement/:reqId`: requirement detail or its read-only board -->
    <template v-else-if="isRequirementRoute">
      <template v-if="boardView && selectedRequirement">
        <div class="mobile-project-back">
          <IconButton label="返回需求" data-testid="board-back" :on-click="backToRequirement">
            <Icon name="arrow-left" :size="15" />
          </IconButton>
          <span class="kicker mobile-project-back-label">{{ selectedRequirement.title }}</span>
        </div>
        <BoardContent
          :requirement-id="selectedRequirement.id"
          :title="`${selectedRequirement.title} · 决议白板`"
          :page-id="boardPageId || undefined"
          :focus-block-id="boardBlockId || undefined"
          test-id="board-page"
        />
      </template>
      <template v-else-if="selectedRequirement">
        <ErrorBanner
          v-if="projectError"
          class="mobile-requirement-project-error"
          message="项目加载失败，请重试。"
          :hint="projectError"
          :retrying="projectLoading"
          :on-retry="refreshRequirement"
          test-id="project-error"
        />
        <RequirementDetail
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
          show-title
          :on-cancel="cancelSelectedRequirement"
          :on-reopen="reopenSelectedRequirement"
          :on-open-board="openBoard"
          :on-open-leader="openLeader"
          :on-retry="refreshRequirement"
        />
      </template>
      <template v-else>
        <ErrorBanner
          v-if="requirementPageError"
          message="加载失败，请重试。"
          :hint="requirementPageError"
          :retrying="projectLoading || requirementLoading"
          :on-retry="refreshRequirement"
          test-id="requirement-page-error"
        />
        <div v-else-if="projectLoading || requirementLoading" class="mobile-project-skeleton" aria-hidden="true" data-testid="requirement-loading">
          <div class="mobile-project-skeleton-line title"></div>
          <div class="mobile-project-skeleton-line"></div>
          <div class="mobile-project-skeleton-card"></div>
        </div>
        <EmptyState v-else title="需求不存在" data-testid="requirement-not-found">
          <Button size="sm" :on-click="backToProject">返回项目</Button>
        </EmptyState>
      </template>
    </template>

    <!-- `/projects/:id/knowledge/:fileId?`: knowledge list or file reader -->
    <template v-else-if="isKnowledgeRoute">
      <template v-if="!knowledgeFileId">
        <KnowledgeTree
          searchable
          :files="knowledgeFiles"
          :loading="knowledgeLoading"
          :error="knowledgeError"
          :on-select="selectKnowledgeFile"
          :on-retry="reloadKnowledge"
        />
      </template>
      <template v-else>
        <div class="mobile-project-crumb mobile-knowledge-crumb">
          <button
            type="button"
            class="mobile-crumb-link"
            data-testid="knowledge-back-to-list"
            @click="() => openKnowledge()"
          >知识库</button>
          <span class="kicker mobile-project-back-label">/ {{ knowledgeBaseName }}</span>
        </div>
        <EmptyState v-if="fileNotFound" title="文件不存在" data-testid="knowledge-file-missing">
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
      </template>
    </template>

    <!-- `/projects/:id/settings`: read-only real fields -->
    <template v-else-if="isSettingsRoute">
      <ErrorBanner
        v-if="projectError"
        message="项目加载失败，请重试。"
        :hint="projectError"
        :retrying="projectLoading"
        :on-retry="retryProject"
        test-id="project-error"
      />
      <div v-if="projectLoading && !projectDetail" class="mobile-project-skeleton" aria-hidden="true">
        <div class="mobile-project-skeleton-line title"></div>
        <div class="mobile-project-skeleton-line"></div>
        <div class="mobile-project-skeleton-card"></div>
      </div>
      <EmptyState v-else-if="!project && !projectError" title="项目不存在" data-testid="project-not-found">
        <Button size="sm" :on-click="openProjects">返回项目列表</Button>
      </EmptyState>
      <template v-else-if="projectDetail && project">
        <div class="mobile-project-crumb"><span class="kicker">项目设置</span></div>
        <h2 class="project-title mobile-settings-title">{{ project.name }}</h2>
        <p class="project-settings-note">项目内容由 leader 维护，你看到的是最新状态。</p>
        <dl class="project-settings-list" data-testid="project-settings-readonly">
          <div><dt>项目名</dt><dd>{{ project.name }}</dd></div>
          <div><dt>说明</dt><dd>{{ project.description || '—' }}</dd></div>
          <div><dt>状态</dt><dd>{{ projectStatusLabel(project.status) }}</dd></div>
          <div><dt>项目 ID</dt><dd class="mono">{{ project.id }}</dd></div>
          <div v-if="project.createdAt"><dt>创建时间</dt><dd>{{ formatDateTime(project.createdAt) }}</dd></div>
          <div v-if="project.updatedAt"><dt>更新时间</dt><dd>{{ formatDateTime(project.updatedAt) }}</dd></div>
          <div v-if="project.archivedAt"><dt>归档时间</dt><dd>{{ formatDateTime(project.archivedAt) }}</dd></div>
        </dl>
      </template>
    </template>

    <CreateProjectDialog
      v-if="createOpen"
      :submitting="creating"
      :on-close="closeCreate"
      :on-submit="createProject"
    />
  </section>
</template>

<style scoped>
.mobile-project-page {
  display: block;
  width: 100%;
  max-width: var(--layout-content-max);
  margin: 0 auto;
}
.mobile-project-page button {
  touch-action: manipulation;
}
.mobile-project-list {
  display: grid;
  gap: var(--space-2-5);
}
.mobile-project-card {
  display: grid;
  gap: var(--space-2);
  width: 100%;
  padding: var(--space-3-75) var(--space-4);
  border: 1px solid var(--hair);
  border-radius: 12px;
  background: var(--sheet);
  color: var(--ink);
  text-align: left;
}
.mobile-project-card:active {
  border-color: var(--hair-strong);
  background: var(--sheet-2);
}
.mobile-project-card:focus-visible {
  outline: 2px solid var(--copper);
  outline-offset: 2px;
}
.mobile-project-card-head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: var(--space-3);
}
.mobile-project-card-name {
  min-width: 0;
  font-family: var(--serif);
  font-size: 20px;
  font-weight: 500;
  line-height: 1.25;
  overflow-wrap: anywhere;
}
.mobile-project-card-count {
  flex: 0 0 auto;
  font-family: var(--mono);
  font-size: 9px;
  color: var(--muted);
  white-space: nowrap;
}
.mobile-project-card-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
  color: var(--muted);
  font-family: var(--mono);
  font-size: 9px;
  min-height: 16px;
}
.mobile-project-back {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  margin-bottom: var(--space-4);
  padding-bottom: var(--space-3);
  border-bottom: 1px solid var(--hair);
}
.mobile-project-back .icon-btn {
  margin-left: calc(var(--space-1) * -1);
}
.mobile-project-crumb {
  display: flex;
  align-items: center;
  gap: var(--space-1-5);
  margin-bottom: var(--space-4);
  padding-bottom: var(--space-3);
  border-bottom: 1px solid var(--hair);
  min-width: 0;
}
.mobile-project-back-label {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  text-transform: none;
  letter-spacing: 0.02em;
}
.mobile-crumb-link {
  border: 0;
  background: none;
  padding: 0;
  font-family: var(--mono);
  font-size: 10px;
  letter-spacing: 0.03em;
  color: var(--copper);
  white-space: nowrap;
}
.mobile-knowledge-all {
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
.mobile-knowledge-all:hover {
  color: var(--copper);
}
.requirement-grid {
  margin-top: 0;
}
.mobile-requirement-toolbar {
  display: flex;
  align-items: center;
  min-width: 0;
  max-width: 100%;
  margin-bottom: var(--space-3);
}
.requirement-card {
  color: var(--ink);
  font-family: var(--sans);
}
.requirement-card:active {
  background: var(--sheet-2);
}
.requirement-card .requirement-title {
  min-width: 0;
  overflow-wrap: anywhere;
  text-align: left;
}
.requirement-card-goal {
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
  overflow-wrap: anywhere;
}
.requirement-card-foot {
  align-items: center;
  gap: var(--space-2);
}
.requirement-card-foot > span {
  min-width: 0;
}
.requirement-card-owner {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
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
.mobile-settings-title {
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
}
.project-settings-list > div {
  display: grid;
  grid-template-columns: 88px minmax(0, 1fr);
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
.mobile-knowledge-crumb {
  margin-bottom: var(--space-3);
}
.mobile-project-skeleton {
  display: grid;
  gap: var(--space-2-5);
}
.mobile-project-skeleton-card {
  height: 78px;
  border-radius: 12px;
  background: var(--sheet-2);
  animation: mobile-project-pulse 1.3s ease-in-out infinite;
}
.mobile-project-skeleton-line {
  height: 13px;
  width: 62%;
  border-radius: 5px;
  background: var(--sheet-2);
  animation: mobile-project-pulse 1.3s ease-in-out infinite;
}
.mobile-project-skeleton-line.title {
  height: 22px;
  width: 42%;
  margin-bottom: var(--space-1);
}
.mobile-requirement-project-error {
  margin-bottom: var(--space-3);
}
@keyframes mobile-project-pulse {
  0%,
  100% {
    opacity: 0.55;
  }
  50% {
    opacity: 1;
  }
}
@media (prefers-reduced-motion: reduce) {
  .mobile-project-skeleton-card,
  .mobile-project-skeleton-line {
    animation: none;
  }
}
</style>
