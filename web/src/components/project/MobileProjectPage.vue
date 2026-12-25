<script setup lang="ts">
import { computed, watch } from 'vue'
import { formatDateTime } from '../../lib/format'
import { knowledgeFileName } from '../../lib/projectView'
import { issueFilterEmptyText } from '../../lib/projectFilter'
import { issueOwnerView } from '../../lib/issueOwner'
import { projectStatusLabel, issueStatusLabel, issueStatusTone } from '../../lib/status'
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
import IssueDetail from './IssueDetail.vue'
import IssueFilterBar from './IssueFilterBar.vue'
import { useProjectWorkspace } from './useProjectWorkspace'

/**
 * Mobile projects stack (`/projects` list → `/projects/:id` overview →
 * issue / knowledge file / settings pages) — F slice.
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
  openIssue,
  openProjects,
  openKnowledge,
  openLeader,
  openBoard,
  backToIssue,
  backToProject,
  ownerOf,
  refreshIssue,
  retryProject,
  cancelSelectedIssue,
  reopenSelectedIssue,
  reloadKnowledge,
  reloadFile,
  issuesOf,
  projectDetailLoaded,
  issueDetailOf,
  openCreate,
  closeCreate,
  createProject,
} = ws

const isProjectsRoot = computed(() => routeName.value === 'projects')
const isOverviewRoute = computed(() => routeName.value === 'project')
const isIssueRoute = computed(() => routeName.value === 'project-issue')
const isKnowledgeRoute = computed(() => routeName.value === 'project-knowledge')
const isSettingsRoute = computed(() => routeName.value === 'project-settings')

const rootTestId = computed(() => {
  if (isProjectsRoot.value) return 'projects-page'
  if (isKnowledgeRoute.value) return 'knowledge-page'
  return 'project-page'
})

const showListSkeleton = computed(() => projectsLoading.value && !projects.value.length)
const issueTasksLoading = computed(() => issueLoading.value && !issueDetailOf(issueId.value))
const issuePageError = computed(() => [projectError.value, issueError.value].filter(Boolean).join(' · '))
const issueEmptyText = computed(() =>
  issueFilterEmptyText(issueFilter.value, issues.value.length > 0),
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

function issueCount(pid: string): number {
  return issuesOf(pid).length
}

function doneCount(pid: string): number {
  return issuesOf(pid).filter((item) => issueStatusTone(item.status) === 'done').length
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
            <span v-if="projectDetailLoaded(item.id)" class="mobile-project-card-count">{{ issueCount(item.id) }} 个 issue</span>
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
        <template v-if="issues.length">
          <div class="mobile-issue-toolbar" data-testid="mobile-issue-toolbar">
            <IssueFilterBar
              :model-value="issueFilter"
              @update:model-value="setIssueFilter"
            />
          </div>
          <div v-if="filteredIssues.length" class="issue-grid" data-testid="issue-grid">
            <button
              v-for="req in filteredIssues"
              :key="req.id"
              type="button"
              class="issue-card"
              data-testid="issue-row"
              :data-issue-id="req.id"
              :title="req.title"
              @click="openIssue(req.id)"
            >
              <span class="issue-card-top">
                <span class="issue-title">{{ req.title }}</span>
                <span class="issue-status" :class="issueStatusTone(req.status)">{{ issueStatusLabel(req.status) }}</span>
              </span>
              <span class="issue-card-goal">{{ req.goal || '—' }}</span>
              <span class="issue-owner-meta">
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
              </span>
              <span class="issue-card-foot">
                <span class="issue-card-owner">
                  <Avatar v-if="ownerOf(req)" :name="ownerOf(req)!.name" :seed="ownerOf(req)!.id" size="sm" />
                  {{ issueOwnerView(req).ownerLabel }}
                </span>
                <span>查看详情 <Icon name="chevron-right" :size="13" /></span>
              </span>
            </button>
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
        <div v-else class="doc-section" data-testid="issues-empty">
          <div class="doc-text muted">还没有 issue。</div>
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

    <!-- `/projects/:id/issues/:issueId`: issue detail or its read-only board -->
    <template v-else-if="isIssueRoute">
      <template v-if="boardView && selectedIssue">
        <div class="mobile-project-back">
          <IconButton label="返回 issue" data-testid="board-back" :on-click="backToIssue">
            <Icon name="arrow-left" :size="15" />
          </IconButton>
          <span class="kicker mobile-project-back-label">{{ selectedIssue.title }}</span>
        </div>
        <BoardContent
          :issue-id="selectedIssue.id"
          :title="`${selectedIssue.title} · 决议白板`"
          :page-id="boardPageId || undefined"
          :focus-block-id="boardBlockId || undefined"
          test-id="board-page"
        />
      </template>
      <template v-else-if="selectedIssue">
        <ErrorBanner
          v-if="projectError"
          class="mobile-issue-project-error"
          message="项目加载失败，请重试。"
          :hint="projectError"
          :retrying="projectLoading"
          :on-retry="refreshIssue"
          test-id="project-error"
        />
        <IssueDetail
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
          show-title
          :on-cancel="cancelSelectedIssue"
          :on-reopen="reopenSelectedIssue"
          :on-open-board="openBoard"
          :on-open-leader="openLeader"
          :on-retry="refreshIssue"
        />
      </template>
      <template v-else>
        <ErrorBanner
          v-if="issuePageError"
          message="加载失败，请重试。"
          :hint="issuePageError"
          :retrying="projectLoading || issueLoading"
          :on-retry="refreshIssue"
          test-id="issue-page-error"
        />
        <div v-else-if="projectLoading || issueLoading" class="mobile-project-skeleton" aria-hidden="true" data-testid="issue-loading">
          <div class="mobile-project-skeleton-line title"></div>
          <div class="mobile-project-skeleton-line"></div>
          <div class="mobile-project-skeleton-card"></div>
        </div>
        <EmptyState v-else title="issue 不存在" data-testid="issue-not-found">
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
.issue-grid {
  margin-top: 0;
}
.mobile-issue-toolbar {
  display: flex;
  align-items: center;
  min-width: 0;
  max-width: 100%;
  margin-bottom: var(--space-3);
}
.issue-card {
  color: var(--ink);
  font-family: var(--sans);
}
.issue-card:active {
  background: var(--sheet-2);
}
.issue-card .issue-title {
  min-width: 0;
  overflow-wrap: anywhere;
  text-align: left;
}
.issue-card-goal {
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
  overflow-wrap: anywhere;
}
.issue-card-foot {
  align-items: center;
  gap: var(--space-2);
}
.issue-card-foot > span {
  min-width: 0;
}
.issue-card-owner {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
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
.mobile-issue-project-error {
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
