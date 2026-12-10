<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import type { Requirement, Task } from '../api/types'
import { cancelRequirement, reopenRequirement } from '../api/projects'
import { errorMessage } from '../api/client'
import { requirementStatusLabel, requirementStatusTone, taskStatusLabel, taskStatusTone } from '../lib/status'
import { useAgentsStore } from '../stores/agents'
import { useProjectsStore } from '../stores/projects'
import { useUiStore } from '../stores/ui'
import Button from '../components/ui/Button.vue'
import EmptyState from '../components/ui/EmptyState.vue'
import ErrorBanner from '../components/ui/ErrorBanner.vue'
import Icon from '../components/ui/Icon.vue'
import PageHeader from '../components/ui/PageHeader.vue'
import SplitLayout from '../components/ui/SplitLayout.vue'
import Tag from '../components/ui/Tag.vue'

const route = useRoute()
const router = useRouter()
const store = useProjectsStore()
const agents = useAgentsStore()
const ui = useUiStore()

const projectId = computed(() => String(route.params.id ?? ''))
const project = computed(() => store.details[projectId.value]?.project ?? store.projects.find((item) => item.id === projectId.value))
const requirements = computed<Requirement[]>(() => store.details[projectId.value]?.requirements ?? [])
const loading = computed(() => Boolean(store.detailLoading[projectId.value]))
const error = computed(() => store.detailError[projectId.value] ?? '')

const queryReq = computed(() => {
  const value = route.query.req
  return typeof value === 'string' ? value : ''
})

const selectedReqId = computed(() => {
  if (queryReq.value && requirements.value.some((req) => req.id === queryReq.value)) return queryReq.value
  return requirements.value[0]?.id ?? ''
})
const selectedRequirement = computed(() => requirements.value.find((req) => req.id === selectedReqId.value))
const requirementDetail = computed(() =>
  selectedReqId.value ? store.requirementDetails[selectedReqId.value] : undefined,
)
const tasks = computed<Task[]>(() => requirementDetail.value?.tasks ?? [])
const requirementLoading = computed(() =>
  selectedReqId.value ? Boolean(store.requirementLoading[selectedReqId.value]) : false,
)
const requirementError = computed(() =>
  selectedReqId.value ? store.requirementError[selectedReqId.value] ?? '' : '',
)
const expandedTaskId = ref('')
const actionBusy = ref(false)
const actionError = ref('')

/** N14 boss requirement lifecycle (accepted/closed only can reopen). */
const canCancel = computed(
  () => Boolean(selectedRequirement.value) && selectedRequirement.value?.status !== 'cancelled',
)
const canReopen = computed(
  () =>
    selectedRequirement.value?.status === 'accepted' ||
    selectedRequirement.value?.status === 'closed',
)

async function refreshRequirement(): Promise<void> {
  await store.loadProject(projectId.value, true)
  if (selectedReqId.value) await store.loadRequirement(selectedReqId.value, true)
}

async function cancelSelectedRequirement(): Promise<void> {
  const requirement = selectedRequirement.value
  if (!requirement || actionBusy.value) return
  const result = await ui.confirm({
    title: '取消需求？',
    body: '取消后需求关闭（已取消的需求不能重开，只能新建需求）；原因会写入审计记录。',
    confirmLabel: '取消需求',
    danger: true,
    note: { label: '取消原因（可选）', placeholder: '例如：需求方向调整', required: false },
    noteTestId: 'requirement-reason-input',
    confirmTestId: 'requirement-cancel-confirm',
    cancelTestId: 'requirement-cancel-dismiss',
  })
  if (!result.ok) return
  actionBusy.value = true
  actionError.value = ''
  try {
    await cancelRequirement(requirement.id, result.note)
    await refreshRequirement()
    ui.toast('需求已取消')
  } catch (cause) {
    actionError.value = errorMessage(cause)
    ui.toast(`取消失败：${actionError.value}`, 'error')
  } finally {
    actionBusy.value = false
  }
}

async function reopenSelectedRequirement(): Promise<void> {
  const requirement = selectedRequirement.value
  if (!requirement || actionBusy.value) return
  const result = await ui.confirm({
    title: '重开需求？',
    body: '重开会开启新一轮验收（验收轮次 +1），需求回到进行中；任务与知识库保留。',
    confirmLabel: '重开需求',
    confirmTestId: 'requirement-reopen-confirm',
    cancelTestId: 'requirement-reopen-dismiss',
  })
  if (!result.ok) return
  actionBusy.value = true
  actionError.value = ''
  try {
    await reopenRequirement(requirement.id)
    await refreshRequirement()
    ui.toast('需求已重开，等待新一轮交付/验收')
  } catch (cause) {
    actionError.value = errorMessage(cause)
    ui.toast(`重开失败：${actionError.value}`, 'error')
  } finally {
    actionBusy.value = false
  }
}

function ownerName(agentId?: string): string {
  if (!agentId) return '未指派'
  return agents.byId.get(agentId)?.name ?? agentId
}

function selectRequirement(requirementId: string): void {
  void router.replace({ query: { ...route.query, req: requirementId } })
}

function openKnowledge(): void {
  void router.push({ name: 'project-knowledge', params: { id: projectId.value } })
}

function openBoard(): void {
  if (!selectedReqId.value) return
  void router.push({ name: 'project-board', params: { id: projectId.value, reqId: selectedReqId.value } })
}

function openLeaderRoom(agentId?: string): void {
  if (agentId) void router.push({ name: 'leaders', query: { leader: agentId } })
}

function toggleTask(taskId: string): void {
  expandedTaskId.value = expandedTaskId.value === taskId ? '' : taskId
}

async function loadRequirement(): Promise<void> {
  if (selectedReqId.value) await store.loadRequirement(selectedReqId.value)
}

async function load(): Promise<void> {
  await Promise.all([store.loadProject(projectId.value, true), agents.load()])
  await loadRequirement()
}

onMounted(load)

watch(
  () => projectId.value,
  async () => {
    expandedTaskId.value = ''
    await load()
  },
)

watch(selectedReqId, async (next, previous) => {
  if (!next || next === previous) return
  expandedTaskId.value = ''
  await store.loadRequirement(next)
})
</script>

<template>
  <section class="project-detail-page" data-testid="project-page" :data-project-id="projectId">
    <PageHeader
      :title="project?.name || '项目'"
      :sub="project?.description || '需求树与任务列表（只读）'"
    >
      <template #actions>
        <Button size="sm" :on-click="() => router.push({ name: 'projects' })">返回项目列表</Button>
        <Button size="sm" :on-click="openKnowledge">知识库</Button>
      </template>
    </PageHeader>

    <ErrorBanner
      v-if="error"
      :message="error"
      hint="请确认 GET /api/v1/projects/{id} 可用。"
      :on-retry="load"
    />

    <div v-if="loading && !project" class="project-detail-skeleton" aria-hidden="true">
      <div class="skeleton-line short"></div>
      <div class="skeleton-row"></div>
      <div class="skeleton-row"></div>
    </div>

    <EmptyState
      v-else-if="!project && !loading"
      title="项目不存在"
      description="这个项目可能已被归档或删除。"
    >
      <Button size="sm" :on-click="() => router.push({ name: 'projects' })">返回项目列表</Button>
    </EmptyState>

    <SplitLayout v-else variant="directory">
      <template #index>
        <div class="project-list" role="navigation" aria-label="需求列表">
          <div class="index-head"><span>需求</span><span>{{ String(requirements.length).padStart(2, '0') }}</span></div>
          <EmptyState
            v-if="!requirements.length"
            title="还没有需求"
            description="leader 通过 requirement_create 建好需求后会出现在这里。"
          />
          <button
            v-for="requirement in requirements"
            :key="requirement.id"
            type="button"
            class="project-req"
            :class="{ active: requirement.id === selectedReqId }"
            data-testid="requirement-row"
            :data-requirement-id="requirement.id"
            @click="selectRequirement(requirement.id)"
          >
            <span class="project-req-dot" :class="requirementStatusTone(requirement.status)"></span>
            <span class="requirement-row-title">{{ requirement.title }}</span>
            <span class="requirement-status" :class="requirementStatusTone(requirement.status)">
              {{ requirementStatusLabel(requirement.status) }}
            </span>
          </button>
        </div>
      </template>

      <div v-if="selectedRequirement" class="project-pane">
        <div class="requirement-detail-head">
          <div>
            <div class="kicker">需求</div>
            <h2 class="project-title">{{ selectedRequirement.title }}</h2>
            <div class="requirement-detail-meta">
              <Tag :alert="requirementStatusTone(selectedRequirement.status) === 'bad'">
                {{ requirementStatusLabel(selectedRequirement.status) }}
              </Tag>
              <span class="mono">{{ tasks.length }} 个任务</span>
              <span v-if="selectedRequirement.acceptanceRound" class="mono">
                第 {{ selectedRequirement.acceptanceRound }} 轮验收
              </span>
              <button
                v-if="selectedRequirement.ownerAgentId"
                type="button"
                class="requirement-owner"
                @click="openLeaderRoom(selectedRequirement.ownerAgentId)"
              >
                {{ ownerName(selectedRequirement.ownerAgentId) }} · 打开直聊
              </button>
            </div>
          </div>
          <div class="requirement-actions">
            <Button
              v-if="canCancel"
              size="sm"
              variant="quiet"
              data-testid="requirement-cancel"
              :disabled="actionBusy"
              :on-click="cancelSelectedRequirement"
            >取消需求</Button>
            <Button
              v-if="canReopen"
              size="sm"
              data-testid="requirement-reopen"
              :disabled="actionBusy"
              :on-click="reopenSelectedRequirement"
            >重开需求</Button>
            <Button size="sm" :on-click="openBoard">打开白板</Button>
          </div>
        </div>

        <ErrorBanner
          v-if="actionError"
          :message="actionError"
          :on-retry="refreshRequirement"
        />

        <div class="requirement-facts">
          <section class="requirement-fact">
            <div class="requirement-fact-label">目标</div>
            <p>{{ selectedRequirement.goal || '—' }}</p>
          </section>
          <section class="requirement-fact">
            <div class="requirement-fact-label">验收标准</div>
            <p>{{ selectedRequirement.acceptance || '—' }}</p>
          </section>
          <section class="requirement-fact">
            <div class="requirement-fact-label">硬约束</div>
            <p>{{ selectedRequirement.constraints || '—' }}</p>
          </section>
        </div>

        <ErrorBanner
          v-if="requirementError"
          :message="requirementError"
          :on-retry="loadRequirement"
        />

        <section class="requirement-block">
          <div class="requirement-block-head">
            <h3>任务</h3>
            <span>{{ tasks.length }} 个</span>
          </div>

          <div v-if="requirementLoading && !tasks.length" class="skeleton-row"></div>
          <div v-else-if="!tasks.length" class="doc-text muted">还没有任务；leader 拆分后会出现在这里。</div>
          <div v-else class="task-list">
            <article v-for="task in tasks" :key="task.id" class="task-item">
              <button
                type="button"
                class="task-summary"
                data-testid="task-row"
                :data-task-id="task.id"
                :aria-expanded="expandedTaskId === task.id"
                @click="toggleTask(task.id)"
              >
                <span class="task-title">{{ task.title }}</span>
                <span class="task-meta">
                  <span class="task-owner">{{ ownerName(task.ownerAgentId) }}</span>
                  <span class="task-status" :class="taskStatusTone(task.status)">
                    {{ taskStatusLabel(task.status) }}
                  </span>
                  <Icon name="chevron-right" :size="13" class="task-chevron" :class="{ open: expandedTaskId === task.id }" />
                </span>
              </button>
              <div v-if="expandedTaskId === task.id" class="task-detail">
                <div class="task-detail-grid">
                  <span>负责人</span><b>{{ ownerName(task.ownerAgentId) }}</b>
                  <template v-if="task.branch"><span>分支</span><b class="mono">{{ task.branch }}</b></template>
                  <template v-if="task.mrUrl">
                    <span>MR</span>
                    <b class="mono">
                      <a v-if="/^https?:\/\//.test(task.mrUrl)" :href="task.mrUrl" target="_blank" rel="noopener noreferrer" class="task-link">{{ task.mrUrl }}</a>
                      <template v-else>{{ task.mrUrl }}</template>
                    </b>
                  </template>
                  <template v-if="task.worktree"><span>worktree</span><b class="mono">{{ task.worktree }}</b></template>
                  <template v-if="task.updatedAt"><span>更新时间</span><b>{{ task.updatedAt }}</b></template>
                  <template v-if="task.dependsOn"><span>依赖</span><b class="mono">{{ task.dependsOn }}</b></template>
                </div>
                <p v-if="task.description" class="task-detail-text">{{ task.description }}</p>
              </div>
            </article>
          </div>
        </section>

        <section class="requirement-block requirement-board-card">
          <div>
            <div class="requirement-block-head"><h3>需求决议白板</h3></div>
            <p class="requirement-empty">所有会议共享 · 范围 / 方案 / 风险 / 待讨论</p>
          </div>
          <Button size="sm" :on-click="openBoard">打开白板</Button>
        </section>
      </div>

      <EmptyState
        v-else
        title="选择一个需求"
        description="从左侧需求列表选择后查看目标、验收标准与任务。"
      />
    </SplitLayout>
  </section>
</template>

<style scoped>
.project-detail-skeleton { display: grid; gap: var(--space-2); }
.requirement-detail-head { display: flex; align-items: flex-start; justify-content: space-between; gap: var(--space-4); margin-bottom: var(--space-3); }
.requirement-detail-meta { display: flex; align-items: center; gap: var(--space-2-5); margin-top: var(--space-2); flex-wrap: wrap; font-size: 10px; color: var(--muted); }
.requirement-owner { border: 0; background: none; padding: 0; font-size: 10.5px; color: var(--copper); }
.requirement-actions { display: flex; align-items: center; gap: var(--space-1-5); flex-wrap: wrap; }
[data-testid="requirement-cancel"] { color: var(--red); }
.requirement-row-title { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.project-req { display: flex; align-items: center; gap: var(--space-2); width: 100%; }
.task-chevron { transition: transform .16s var(--ease); }
.task-chevron.open { transform: rotate(90deg); }
</style>
