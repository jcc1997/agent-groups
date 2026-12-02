<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { Leader, Project, Requirement, Route } from '../../types'
import { boardPages } from '../../data'
import { findLeader, requirementStatusLabel, taskStatusLabel } from '../../lib/project'
import { findKnowledgeFile } from '../../lib/knowledge'
import { routePath } from '../../router'
import BoardContent from '../room/BoardContent.vue'
import Avatar from '../ui/Avatar.vue'
import Button from '../ui/Button.vue'
import Field from '../ui/Field.vue'
import Icon from '../Icon.vue'
import IconButton from '../ui/IconButton.vue'
import PageHeader from '../ui/PageHeader.vue'
import KnowledgeTree from './KnowledgeTree.vue'
import KnowledgeFileView from './KnowledgeFileView.vue'

const props = defineProps<{
  route: Route
  projects: Project[]
  leaders: Leader[]
  onNavigate: (path: string) => void
}>()

/** Mobile is a page stack: `#/projects` is the list, `#/projects/:id` is detail. */
const projectId = computed(() => {
  if (props.route.name === 'project') return props.route.projectId
  if (props.route.name === 'project-settings') return props.route.projectId
  if (props.route.name === 'project-knowledge') return props.route.projectId
  if (props.route.name === 'project-requirement') return props.route.projectId
  return ''
})
const isRoot = computed(() => props.route.name === 'projects')
const project = computed(() => props.projects.find((p) => p.id === projectId.value))
const isSettings = computed(() => props.route.name === 'project-settings')
const knowledgeFile = computed(() =>
  props.route.name === 'project-knowledge' ? findKnowledgeFile(props.route.fileId) : undefined,
)
function openKnowledge(fileId: string) {
  if (project.value) props.onNavigate(routePath({ name: 'project-knowledge', projectId: project.value.id, fileId }))
}
const view = ref<'overview' | 'requirement' | 'board'>('overview')
const selectedReqId = ref('')
const expandedTaskId = ref('')
const boardPageId = ref(boardPages[0]?.id || 'p1')

const selectedReq = computed<Requirement | undefined>(() =>
  project.value?.requirements.find((req) => req.id === selectedReqId.value),
)
const reqLeader = computed(() => findLeader(props.leaders, selectedReq.value?.leaderId))
function leaderOf(req: Requirement) {
  return findLeader(props.leaders, req.leaderId)
}
function openLeader(leaderId?: string) {
  if (leaderId) props.onNavigate(routePath({ name: 'leader', leaderId, room: 'direct' }))
}

/** A route change means a new page in the stack; internal views reset. */
watch(
  () => [props.route.name, projectId.value, props.route.name === 'project-requirement' ? props.route.requirementId : ''] as const,
  () => {
    const requirementId = props.route.name === 'project-requirement' ? props.route.requirementId : ''
    view.value = requirementId ? 'requirement' : 'overview'
    selectedReqId.value = requirementId
    expandedTaskId.value = ''
    boardPageId.value = boardPages[0]?.id || 'p1'
  },
  { immediate: true },
)
watch(selectedReqId, () => {
  expandedTaskId.value = ''
  boardPageId.value = boardPages[0]?.id || 'p1'
})

function openProject(p: Project) {
  props.onNavigate(routePath({ name: 'project', projectId: p.id }))
}
function backToProject() {
  if (project.value) props.onNavigate(routePath({ name: 'project', projectId: project.value.id }))
}
function openProjectSettings() {
  if (project.value) props.onNavigate(routePath({ name: 'project-settings', projectId: project.value.id }))
}
function openRequirement(req: Requirement) {
  if (!project.value) return
  props.onNavigate(routePath({ name: 'project-requirement', projectId: project.value.id, requirementId: req.id }))
}
function openBoard() {
  view.value = 'board'
}
function backToOverview() {
  if (project.value) props.onNavigate(routePath({ name: 'project', projectId: project.value.id }))
}
function backToRequirement() {
  view.value = 'requirement'
}
function toggleTask(id: string) {
  expandedTaskId.value = expandedTaskId.value === id ? '' : id
}
function doneCount(p: Project) {
  return p.requirements.filter((req) => req.status === 'done').length
}
</script>

<template>
  <section class="mobile-project-page">
    <PageHeader v-if="isRoot" title="项目">
      <template #actions><Button>＋ 创建项目</Button></template>
    </PageHeader>

    <template v-if="isRoot">
      <div v-if="props.projects.length" class="mobile-project-list">
        <button
          v-for="p in props.projects"
          :key="p.id"
          type="button"
          class="mobile-project-card"
          @click="openProject(p)"
        >
          <span class="mobile-project-card-head">
            <span class="mobile-project-card-name">{{ p.name }}</span>
            <span class="mobile-project-card-count">{{ p.requirements.length }} 个需求</span>
          </span>
          <span class="mobile-project-card-foot">
            <span>{{ doneCount(p) }} 个已完成</span>
            <Icon name="chevron-right" :size="16" />
          </span>
        </button>
      </div>
      <div v-else class="doc-section"><div class="doc-text muted">还没有项目。</div></div>
    </template>

    <template v-else-if="project">
      <template v-if="knowledgeFile">
        <div class="mobile-project-back">
          <IconButton label="返回项目" :on-click="backToProject">
            <Icon name="arrow-left" :size="15" />
          </IconButton>
          <span class="kicker mobile-project-back-label">知识库 / {{ knowledgeFile.name }}</span>
        </div>
        <KnowledgeFileView :file="knowledgeFile" />
      </template>

      <template v-else-if="isSettings">
        <div class="mobile-project-back">
          <IconButton label="返回项目" :on-click="backToProject">
            <Icon name="arrow-left" :size="15" />
          </IconButton>
          <span class="kicker mobile-project-back-label">项目设置</span>
        </div>
        <h2 class="project-title">{{ project.name }}</h2>
        <p class="project-sub">设置只影响这个项目；归档后从列表隐藏。</p>
        <div class="form-grid project-form-grid">
          <Field label="项目名"><input class="input" :value="project.name" /></Field>
          <Field label="描述"><input class="input" :value="project.description || ''" /></Field>
        </div>
        <div class="brief-actions">
          <Button>取消</Button><Button variant="solid">保存</Button>
        </div>
      </template>

      <template v-else-if="view === 'requirement' && selectedReq">
        <div class="mobile-project-back">
          <IconButton label="返回项目" :on-click="backToOverview">
            <Icon name="arrow-left" :size="15" />
          </IconButton>
          <span class="requirement-crumb mobile-project-back-label">需求：{{ project.name }} / {{ selectedReq.title }}</span>
        </div>

        <header class="requirement-detail-head">
          <div class="requirement-detail-meta">
            <button v-if="reqLeader" type="button" class="requirement-leader" @click="openLeader(reqLeader.id)">
              <Avatar :name="reqLeader.name" :seed="reqLeader.id" size="md" />
              <span class="requirement-leader-copy">
                <b>{{ reqLeader.name }}</b>
                <small>负责 leader · {{ reqLeader.runtime }} · {{ reqLeader.status }}</small>
              </span>
              <span class="requirement-leader-go">打开房间 <Icon name="chevron-right" :size="13" /></span>
            </button>
            <span class="requirement-status-pill" :class="{ done: selectedReq.status === 'done' }">{{ requirementStatusLabel(selectedReq.status) }}</span>
            <span class="requirement-task-count">{{ selectedReq.tasks.length }} 个任务</span>
          </div>
        </header>

        <div class="requirement-facts">
          <section class="requirement-fact"><div class="requirement-fact-label">目标</div><p>{{ selectedReq.goal }}</p></section>
          <section class="requirement-fact"><div class="requirement-fact-label">验收标准</div><p>{{ selectedReq.criteria }}</p></section>
          <section class="requirement-fact"><div class="requirement-fact-label">硬约束</div><p>{{ selectedReq.constraints }}</p></section>
        </div>

        <section class="requirement-block">
          <div class="requirement-block-head">
            <h3>任务</h3><span>{{ selectedReq.tasks.length }} 个</span>
          </div>
          <div class="task-list">
            <article v-for="task in selectedReq.tasks" :key="task.id" class="task-item">
              <button
                type="button"
                class="task-summary"
                :aria-expanded="expandedTaskId === task.id"
                @click="toggleTask(task.id)"
              >
                <span class="task-title">{{ task.title }}</span>
                <span class="task-meta">
                  <span>{{ task.owner }}</span>
                  <span class="task-status" :class="task.status">{{ taskStatusLabel(task.status) }}</span>
                  <Icon name="chevron-right" :size="13" class="task-chevron" />
                </span>
              </button>
              <div v-if="expandedTaskId === task.id" class="task-detail">
                <div class="task-detail-grid">
                  <span>负责人</span><b>{{ task.owner }}</b>
                  <span>更新时间</span><b>{{ task.at }}</b>
                  <span v-if="task.mr">MR</span><b v-if="task.mr">{{ task.mr }}</b>
                  <span v-if="task.branch">分支</span><b v-if="task.branch" class="mono">{{ task.branch }}</b>
                </div>
                <p v-if="task.detail" class="task-detail-text">{{ task.detail }}</p>
              </div>
            </article>
          </div>
        </section>

        <section class="requirement-block">
          <div class="requirement-block-head"><h3>验收记录</h3></div>
          <p class="requirement-empty">尚未验收；leader 自验后在这里生成记录。</p>
        </section>

        <section class="requirement-block requirement-board-card">
          <div>
            <div class="requirement-block-head"><h3>需求决议白板</h3></div>
            <p class="requirement-empty">所有会议共享 · 范围 / 方案 / 风险 / 待讨论</p>
          </div>
          <Button size="sm" :on-click="openBoard">打开白板</Button>
        </section>
      </template>

      <template v-else-if="view === 'board' && selectedReq">
        <div class="mobile-project-back">
          <IconButton label="返回需求" :on-click="backToRequirement">
            <Icon name="arrow-left" :size="15" />
          </IconButton>
          <span class="kicker mobile-project-back-label">{{ selectedReq.title }}</span>
        </div>
        <BoardContent
          :page-id="boardPageId"
          :title="selectedReq.title + ' · 决议白板'"
          :on-page-change="(id) => boardPageId = id"
        />
      </template>

      <template v-else>
        <div class="project-head mobile-project-head">
          <div>
            <h2 class="project-title">{{ project.name }}</h2>
          </div>
          <Button size="sm" :on-click="openProjectSettings">
            项目设置
          </Button>
        </div>

        <div class="requirement-grid">
          <button
            v-for="req in project.requirements"
            :key="req.id"
            type="button"
            class="requirement-card"
            @click="openRequirement(req)"
          >
            <div class="requirement-card-top">
              <span class="requirement-title">{{ req.title }}</span>
              <span class="requirement-status" :class="{ done: req.status === 'done' }">{{ requirementStatusLabel(req.status) }}</span>
            </div>
            <p class="requirement-card-goal">{{ req.goal }}</p>
            <div class="requirement-card-foot">
              <span class="requirement-card-owner">
                <Avatar v-if="leaderOf(req)" :name="leaderOf(req)!.name" :seed="leaderOf(req)!.id" size="sm" />
                {{ leaderOf(req)?.name || '未分配 leader' }} · {{ req.tasks.length }} 个任务
              </span>
              <span>查看详情 <Icon name="chevron-right" :size="13" /></span>
            </div>
          </button>
        </div>
        <div v-if="!project.requirements.length" class="doc-section"><div class="doc-text muted">还没有需求。</div></div>

        <div class="knowledge-section">
          <div class="knowledge-head">
            <div class="doc-label">知识库</div>
            <span>项目文档与决策记录</span>
          </div>
          <KnowledgeTree :selected-id="route.name === 'project-knowledge' ? route.fileId : ''" :on-select-file="openKnowledge" />
        </div>
      </template>
    </template>

    <div v-else class="doc-section">
      <div class="doc-text muted">没有找到这个项目。</div>
      <div class="brief-actions">
        <Button :on-click="() => props.onNavigate(routePath({ name: 'projects' }))">返回项目列表</Button>
      </div>
    </div>
  </section>
</template>

<style scoped>
/* Mobile only: a self-contained touch list. Cards use a border + gap so rows
   read as separate targets without any hover affordance. */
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
  font-family: var(--serif);
  font-size: 20px;
  font-weight: 500;
}
.mobile-project-card-count {
  flex: 0 0 auto;
  font-family: var(--mono);
  font-size: 9px;
  color: var(--muted);
  white-space: nowrap;
}
.mobile-project-card-desc {
  color: var(--muted);
  font-size: 12.5px;
  line-height: 1.6;
}
.mobile-project-card-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  color: var(--muted);
  font-family: var(--mono);
  font-size: 9px;
}
.mobile-project-back {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  margin-bottom: var(--space-4);
  padding-bottom: var(--space-3);
  border-bottom: 1px solid var(--hair);
}
.mobile-project-back-label {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.mobile-project-head {
  flex-wrap: wrap;
  margin-bottom: var(--space-2);
}
.mobile-project-head .project-title {
  font-size: 24px;
  line-height: 1.15;
}
.mobile-project-page .requirement-card:active,
.mobile-project-page .requirement-leader:active,
.mobile-project-page .task-summary:active {
  background: var(--sheet-2);
}
</style>
