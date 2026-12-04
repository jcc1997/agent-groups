<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import type { Leader, Project, Requirement, Route } from '../../types'
import { boardPages } from '../../data'
import { findLeader, requirementStatusLabel, taskStatusLabel } from '../../lib/project'
import { findKnowledgeFile } from '../../lib/knowledge'
import { routePath } from '../../router'
import BoardContent from '../room/BoardContent.vue'
import Avatar from '../ui/Avatar.vue'
import Button from '../ui/Button.vue'
import CreateDialog from '../ui/CreateDialog.vue'
import Field from '../ui/Field.vue'
import Icon from '../Icon.vue'
import IconButton from '../ui/IconButton.vue'
import NavItem from '../ui/NavItem.vue'
import KnowledgeTree from './KnowledgeTree.vue'
import KnowledgeFileView from './KnowledgeFileView.vue'
import PageHeader from '../ui/PageHeader.vue'
import SplitLayout from '../ui/SplitLayout.vue'

const props = defineProps<{
  route: Route
  projects: Project[]
  leaders: Leader[]
  onNavigate: (path: string) => void
  onCreateProject: (value: { name: string }) => void
}>()

const showCreate = ref(false)
const projectId = computed(() => {
  if (props.route.name === 'project') return props.route.projectId
  if (props.route.name === 'project-settings') return props.route.projectId
  if (props.route.name === 'project-knowledge') return props.route.projectId
  if (props.route.name === 'project-requirement') return props.route.projectId
  return props.projects[0]?.id || ''
})
const project = computed(() => props.projects.find((p) => p.id === projectId.value) || props.projects[0])
const isSettings = computed(() => props.route.name === 'project-settings')
const routeRequirementId = computed(() =>
  props.route.name === 'project-requirement' ? props.route.requirementId : '',
)
const knowledgeFile = computed(() =>
  props.route.name === 'project-knowledge' ? findKnowledgeFile(props.route.fileId) : undefined,
)
function openKnowledge(fileId: string) {
  if (project.value) props.onNavigate(routePath({ name: 'project-knowledge', projectId: project.value.id, fileId }))
}
const view = ref<'overview' | 'requirement' | 'board'>('overview')
const expandedProjects = ref<Record<string, boolean>>({})
const pendingReqId = ref('')
const selectedReqId = ref('')
const expandedTaskId = ref('')
const expandedReqId = ref('')
const boardPageId = ref('p1')

watch(routeRequirementId, (id) => {
  if (id) {
    selectedReqId.value = id
    view.value = 'requirement'
  } else if (props.route.name === 'project') {
    selectedReqId.value = ''
    view.value = 'overview'
  }
}, { immediate: true })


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
function openProjectSettings() {
  if (project.value) props.onNavigate(routePath({ name: 'project-settings', projectId: project.value.id }))
}
function backToProject() {
  if (project.value) props.onNavigate(routePath({ name: 'project', projectId: project.value.id }))
}

watch(projectId, (id) => {
  if (id) expandedProjects.value[id] = true
  const pending = pendingReqId.value
  pendingReqId.value = ''
  expandedTaskId.value = ''
  if (pending && project.value?.requirements.some((req) => req.id === pending)) {
    selectedReqId.value = pending
    view.value = 'requirement'
  } else {
    view.value = 'overview'
    selectedReqId.value = ''
  }
  expandedReqId.value = project.value?.requirements[0]?.id || ''
}, { immediate: true })
watch(selectedReqId, () => {
  expandedTaskId.value = ''
  boardPageId.value = boardPages[0]?.id || 'p1'
})

function selectProject(p: Project) {
  expandedProjects.value[p.id] = true
  props.onNavigate(routePath({ name: 'project', projectId: p.id }))
}
function toggleProject(id: string) {
  expandedProjects.value[id] = !expandedProjects.value[id]
}
function openRequirementFromList(p: Project, req: Requirement) {
  expandedProjects.value[p.id] = true
  if (p.id !== projectId.value) {
    pendingReqId.value = req.id
    props.onNavigate(routePath({ name: 'project', projectId: p.id }))
    return
  }
  selectedReqId.value = req.id
  view.value = 'requirement'
}
function toggleRequirement(id: string) {
  expandedReqId.value = expandedReqId.value === id ? '' : id
}
function openRequirement(req: Requirement) {
  selectedReqId.value = req.id
  view.value = 'requirement'
}
function openBoard() {
  view.value = 'board'
}
function backToOverview() {
  view.value = 'overview'
  selectedReqId.value = ''
}
function backToRequirement() {
  view.value = 'requirement'
}
function toggleTask(id: string) {
  expandedTaskId.value = expandedTaskId.value === id ? '' : id
}
function openTaskFromTree(req: Requirement, task: Requirement['tasks'][number]) {
  selectedReqId.value = req.id
  view.value = 'requirement'
  nextTick(() => {
    expandedTaskId.value = task.id
  })
}
</script>

<template>
  <section class="desktop-project-page">
    <PageHeader title="项目">
      <template #actions><Button :on-click="() => showCreate = true">＋ 创建项目</Button></template>
    </PageHeader>

    <SplitLayout variant="directory" class="project-page">
      <template #index>
        <div class="project-list">
          <div v-for="p in props.projects" :key="p.id" class="project-group">
            <NavItem
              :label="p.name"
              icon="projects"
              :active="p.id === projectId"
              :on-click="() => selectProject(p)"
            >
              <button
                type="button"
                class="project-expand"
                :class="{ open: expandedProjects[p.id] }"
                :aria-label="expandedProjects[p.id] ? '收起需求列表' : '展开需求列表'"
                :aria-expanded="!!expandedProjects[p.id]"
                @click="toggleProject(p.id)"
              >
                <Icon name="chevron-right" :size="13" />
              </button>
            </NavItem>
            <div v-if="expandedProjects[p.id]" class="project-requirements">
              <button
                v-for="req in p.requirements"
                :key="req.id"
                type="button"
                class="project-req"
                :class="{ active: p.id === projectId && view === 'requirement' && selectedReqId === req.id }"
                @click="openRequirementFromList(p, req)"
              >
                <span class="project-req-dot" :class="{ done: req.status === 'done' }"></span>
                <span>{{ req.title }}</span>
              </button>
            </div>
          </div>
        </div>
      </template>

      <div v-if="project" class="project-pane">
        <template v-if="knowledgeFile">
          <div class="detail-bar project-detail-bar">
            <IconButton label="返回项目" :on-click="backToProject">
              <Icon name="arrow-left" :size="15" />
            </IconButton>
            <span class="kicker">知识库</span>
          </div>
          <KnowledgeFileView :file="knowledgeFile" />
        </template>

        <template v-else-if="isSettings">
          <div class="detail-bar project-detail-bar">
            <IconButton label="返回项目" :on-click="backToProject">
              <Icon name="arrow-left" :size="15" />
            </IconButton>
            <span class="kicker">项目设置</span>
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

        <template v-else-if="view === 'overview'">
          <div class="project-head">
            <div>
              <h2 class="project-title">{{ project.name }}</h2>
            </div>
            <Button size="sm" :on-click="openProjectSettings">
              项目设置
            </Button>
          </div>

          <div class="requirement-tree">
            <article
              v-for="req in project.requirements"
              :key="req.id"
              class="requirement-tree-item"
              :class="{ expanded: expandedReqId === req.id }"
            >
              <div class="requirement-tree-row">
                <button
                  type="button"
                  class="requirement-tree-toggle"
                  :aria-expanded="expandedReqId === req.id"
                  aria-label="展开任务"
                  @click="toggleRequirement(req.id)"
                ><Icon name="chevron-right" :size="13" /></button>
                <button type="button" class="requirement-tree-title" @click="openRequirement(req)">
                  {{ req.title }}
                </button>
                <span class="requirement-status" :class="{ done: req.status === 'done' }">{{ requirementStatusLabel(req.status) }}</span>
                <span v-if="leaderOf(req)" class="requirement-tree-owner">
                  <Avatar :name="leaderOf(req)!.name" :seed="leaderOf(req)!.id" size="sm" />
                  {{ leaderOf(req)!.name }}
                </span>
                <span class="requirement-tree-count">{{ req.tasks.length }} 个任务</span>
                <button type="button" class="requirement-tree-detail" @click="openRequirement(req)">
                  详情 <Icon name="chevron-right" :size="13" />
                </button>
              </div>
              <div v-if="expandedReqId === req.id" class="requirement-tree-body">
                <p class="requirement-tree-goal">{{ req.goal }}</p>
                <div class="requirement-tree-tasks">
                  <button
                    v-for="task in req.tasks"
                    :key="task.id"
                    type="button"
                    class="requirement-tree-task"
                    @click="openTaskFromTree(req, task)"
                  >
                    <span class="requirement-tree-task-title">{{ task.title }}</span>
                    <span class="requirement-tree-task-owner">{{ task.owner }}</span>
                    <span class="task-status" :class="task.status">{{ taskStatusLabel(task.status) }}</span>
                  </button>
                </div>
              </div>
            </article>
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

        <template v-else-if="view === 'requirement' && selectedReq">
          <div class="detail-bar project-detail-bar requirement-detail-bar">
            <IconButton label="返回项目" :on-click="backToOverview">
              <Icon name="arrow-left" :size="15" />
            </IconButton>
            <span class="requirement-crumb">需求：{{ project.name }} / {{ selectedReq.title }}</span>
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
          <div class="detail-bar project-detail-bar">
            <IconButton label="返回需求" :on-click="backToRequirement">
              <Icon name="arrow-left" :size="15" />
            </IconButton>
            <span class="kicker">{{ selectedReq.title }}</span>
          </div>
          <BoardContent
            :page-id="boardPageId"
            :title="selectedReq.title + ' · 决议白板'"
            :on-page-change="(id) => boardPageId = id"
          />
        </template>
      </div>
    </SplitLayout>
    <CreateDialog
    v-if="showCreate"
    kind="project"
    :on-close="() => showCreate = false"
    :on-submit="(value) => { props.onCreateProject(value); showCreate = false }"
  />
  </section>
</template>

<style scoped>
/* Desktop only: pointer feedback for rows that are not already covered by the
   shared project/nav hover rules. */
.desktop-project-page .project-req,
.desktop-project-page .requirement-card,
.desktop-project-page .task-summary {
  transition: background .12s var(--ease), border-color .12s var(--ease);
}
.desktop-project-page .task-summary:hover {
  background: var(--sheet-2);
}
</style>
