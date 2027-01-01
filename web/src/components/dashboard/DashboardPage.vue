<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import type { PageProps } from '../../types'
import {
  DASHBOARD_RANGES,
  DEFAULT_DASHBOARD_RANGE,
  DEFAULT_LEAD_TIME_RANGE,
  LEAD_TIME_RANGES,
  fetchLeadTime,
  getDashboardLeaders,
  getDashboardPending,
  getDashboardSeries,
  getDashboardSummary,
  type DashboardLeader,
  type DashboardPendingPage,
  type DashboardPendingRequest,
  type DashboardRange,
  type DashboardSeries,
  type DashboardSummary,
  type LeadTimeApprovalStat,
  type LeadTimeMetrics,
  type LeadTimePendingApproval,
  type LeadTimeRange,
  type LeadTimeSlowItem,
} from '../../api/dashboard'
import { errorMessage } from '../../api/client'
import {
  UPTIME_UNKNOWN_HINT,
  chartRangeLabel,
  dashboardPendingPath,
  formatLeadSeconds,
  formatTokenTotal,
  leadTimeBasisNote,
  leadTimeSlowKindLabel,
  leaderStatusDot,
  leaderStatusLabel,
  leaderUptimeHint,
  leaderUptimeLabel,
  leaderUptimeUnknown,
  maskBeforeDataStart,
  pendingKindLabel,
  pendingMultiProject,
  pendingSummaryText,
  pendingTargetDisplay,
  pendingTargetLabel,
  pendingTotalNote,
  pendingWaitLabel,
  seriesChartValues,
  taskDoneMissingNote,
  tokenDataNote,
} from '../../lib/dashboard'
import { formatMeetingTime } from '../../lib/format'
import {
  DASHBOARD_PROJECT_STORAGE_KEY,
  clearStoredProjectPreference,
  readStoredProjectPreference,
  writeStoredProjectPreference,
} from '../../lib/projectPreference'
import { useEventsStore } from '../../stores/events'
import { useProjectsStore } from '../../stores/projects'
import Button from '../ui/Button.vue'
import DashboardLineChart from './DashboardLineChart.vue'
import LeadTimeTrendChart from './LeadTimeTrendChart.vue'
import EmptyState from '../ui/EmptyState.vue'
import ErrorBanner from '../ui/ErrorBanner.vue'
import Icon from '../ui/Icon.vue'
import PageHeader from '../ui/PageHeader.vue'
import SectionHeader from '../ui/SectionHeader.vue'
import Select from '../ui/Select.vue'
import Skeleton from '../ui/Skeleton.vue'
import StatusDot from '../ui/StatusDot.vue'
import Tag from '../ui/Tag.vue'

const props = defineProps<PageProps>()

const projects = useProjectsStore()
const events = useEventsStore()

type DashboardField = 'summary' | 'leaders' | 'series' | 'pending' | 'leadTime'
type DashboardActivityKind = 'agents' | 'approvals'

// #134: the project filter is remembered across reloads. An empty value is
// 「全部项目」 and is stored too, so switching back to it survives a reload.
const storedProject = readStoredProjectPreference(DASHBOARD_PROJECT_STORAGE_KEY)
const projectId = ref(storedProject.present ? storedProject.value : '')
const range = ref<DashboardRange>(DEFAULT_DASHBOARD_RANGE)
const leadTimeRange = ref<LeadTimeRange>(DEFAULT_LEAD_TIME_RANGE)
const summary = ref<DashboardSummary>({ working: 0, idle: 0, error: 0, stalled: 0, byRole: {} })
const leaders = ref<DashboardLeader[]>([])
const series = ref<DashboardSeries>({
  range: DEFAULT_DASHBOARD_RANGE,
  granularitySeconds: 3 * 60 * 60,
  points: [],
})
const pending = ref<DashboardPendingRequest[]>([])
const pendingTotal = ref(0)
const leadTime = ref<LeadTimeMetrics | null>(null)
const loading = ref(false)
const nowTick = ref(Date.now())

// Each section loads and fails on its own. A section shows a skeleton until its
// field has loaded once, never a default 0 as real data.
const loaded = reactive<Record<DashboardField, boolean>>({
  summary: false,
  leaders: false,
  series: false,
  pending: false,
  leadTime: false,
})

// Errors are per field: a field's error clears only when that field loads again.
const fieldErrors = reactive<Record<DashboardField, string>>({
  summary: '',
  leaders: '',
  series: '',
  pending: '',
  leadTime: '',
})
const retry = (): void => {
  void refresh()
}

let loadSeq = 0
let timer: ReturnType<typeof setInterval> | null = null

const projectOptions = computed(() => [
  { value: '', label: '全部项目' },
  ...projects.projects.map((project) => ({
    value: project.id,
    label: project.name || project.id,
  })),
])

function selectProject(value: string): void {
  projectId.value = value
  writeStoredProjectPreference(DASHBOARD_PROJECT_STORAGE_KEY, value)
}

// A remembered project that no longer exists (deleted) falls back to 全部项目
// and the stale value is dropped; only a loaded project list can tell.
watch(
  [() => projects.loaded, () => projects.projects],
  () => {
    if (!projects.loaded || !projectId.value) return
    if (projects.projects.some((project) => project.id === projectId.value)) return
    projectId.value = ''
    clearStoredProjectPreference(DASHBOARD_PROJECT_STORAGE_KEY)
  },
  { immediate: true },
)

const statusCards = computed(() => {
  const roleParts = (key: 'working' | 'idle' | 'error' | 'stalled'): string => {
    const parts: string[] = []
    for (const [role, counts] of Object.entries(summary.value.byRole ?? {})) {
      const value = counts[key]
      if (value > 0) parts.push(`${roleLabel(role)} ${value}`)
    }
    return parts.length ? `按角色：${parts.join(' · ')}` : ''
  }
  const cards = [
    { key: 'working', label: '工作中', value: summary.value.working, tone: 'working' },
    { key: 'idle', label: '空闲', value: summary.value.idle, tone: 'idle' },
    { key: 'error', label: 'error', value: summary.value.error, tone: 'error' },
    { key: 'stalled', label: 'stalled', value: summary.value.stalled, tone: 'stalled' },
  ] as const
  return cards.map((card) => ({ ...card, tooltip: roleParts(card.key) }))
})

function roleLabel(role: string): string {
  switch (role.trim().toLowerCase()) {
    case 'leader':
      return 'Leader'
    case 'niuma':
      return 'Niuma'
    case 'cos':
      return 'CoS'
    case 'boss':
      return 'Boss'
    default:
      return role
  }
}

const issuePoints = computed(() => seriesChartValues(series.value.points, 'issueThroughput'))
const taskPoints = computed(() => seriesChartValues(series.value.points, 'taskThroughput'))
// Token curve: buckets before the data start are gaps, not 0.
const tokenPoints = computed(() =>
  maskBeforeDataStart(
    seriesChartValues(series.value.points, 'token'),
    series.value.tokenDataStart,
  ),
)
// Captions: token curve before its data start, and done tasks left out of the task curve.
const tokenNote = computed(() =>
  tokenDataNote(series.value.tokenDataStart, series.value.range, nowTick.value),
)
const taskNote = computed(() => taskDoneMissingNote(series.value.taskDoneMissing))
// Only a genuinely unknown runtime counts; a stopped Leader is "未运行", not unknown.
const hasUnknownUptime = computed(() => leaders.value.some(leaderUptimeUnknown))
const pendingTotalText = computed(() => pendingTotalNote(pending.value.length, pendingTotal.value))

const EMPTY_APPROVAL: LeadTimeApprovalStat = {
  count: 0,
  p50Seconds: null,
  p90Seconds: null,
  meanSeconds: null,
}
const leadTimeApprovals = computed(() => {
  const approvals = leadTime.value?.approvals
  return [
    { key: 'handback', label: 'Handback', stat: approvals?.handback ?? EMPTY_APPROVAL },
    { key: 'final_rollup', label: 'Final Rollup', stat: approvals?.finalRollup ?? EMPTY_APPROVAL },
    { key: 'proposal', label: 'Proposal', stat: approvals?.proposal ?? EMPTY_APPROVAL },
  ]
})
const leadTimeBasisText = computed(() => (leadTime.value ? leadTimeBasisNote(leadTime.value.basis) : ''))

function leadTimePendingKey(item: LeadTimePendingApproval): string {
  return item.requestMessageId || `${item.kind}:${item.issueId ?? item.taskId ?? item.createdAt}`
}

function leadTimeTarget(issueNumber?: number, issueTitle?: string, taskId?: string): string {
  const parts: string[] = []
  if (issueNumber !== undefined || issueTitle) {
    parts.push(`#${issueNumber ?? '?'}${issueTitle ? ` ${issueTitle}` : ''}`)
  }
  if (taskId) parts.push(`task ${taskId}`)
  return parts.join(' · ') || '—'
}

function slowItemLabel(item: LeadTimeSlowItem): string {
  const base = leadTimeSlowKindLabel(item.kind)
  return item.approvalKind ? `${base} · ${pendingKindLabel(item.approvalKind)}` : base
}

function leaderResource(leader: DashboardLeader): string {
  const parts = [leader.nodeName, leader.runtime, leader.model].filter(Boolean)
  return parts.length ? parts.join(' · ') : '—'
}

function pendingPath(item: DashboardPendingRequest): string {
  return dashboardPendingPath(item)
}

function pendingSummary(item: DashboardPendingRequest): string {
  const title = (item.title ?? '').trim()
  const summary = pendingSummaryText(item)
  if (!summary || summary === title) return ''
  return summary
}

function pendingWait(item: DashboardPendingRequest): string {
  return pendingWaitLabel(item, nowTick.value)
}

function pendingUnassigned(item: DashboardPendingRequest): boolean {
  if (item.unassigned !== undefined) return item.unassigned
  if (item.projectIds !== undefined) return item.projectIds.length === 0
  return false
}

function pendingKey(item: DashboardPendingRequest): string {
  return (
    item.requestMessageId ||
    `${item.kind}:${item.issueId ?? ''}:${item.taskId ?? item.createdAt ?? ''}`
  )
}

function openPending(item: DashboardPendingRequest): void {
  const path = pendingPath(item)
  if (!path) return
  if (path.startsWith('/')) props.onNavigate(path)
  else window.open(path, '_blank', 'noopener,noreferrer')
}

/**
 * Per-field request counters. Every fetch claims the fields it writes; a
 * response only lands if no newer fetch has claimed that field since. So an
 * older slow response can never overwrite newer data, whichever path it came from.
 */
const fieldSeq: Record<DashboardField, number> = {
  summary: 0,
  leaders: 0,
  series: 0,
  pending: 0,
  leadTime: 0,
}

function claim(...fields: DashboardField[]): Record<DashboardField, number> {
  for (const field of fields) fieldSeq[field] += 1
  return { ...fieldSeq }
}

function isLatest(field: DashboardField, token: number): boolean {
  return fieldSeq[field] === token
}

/**
 * Runs one request for one field. Only the newest claim on that field may write
 * its data, mark it loaded, or set/clear its error, so a stale response never
 * overwrites newer data and a failure is cleared only by that field's next success.
 */
async function settle<T>(
  field: DashboardField,
  token: number,
  job: Promise<T>,
  apply: (value: T) => void,
): Promise<void> {
  try {
    const value = await job
    if (!isLatest(field, token)) return
    apply(value)
    loaded[field] = true
    fieldErrors[field] = ''
  } catch (cause) {
    if (isLatest(field, token)) fieldErrors[field] = errorMessage(cause)
  }
}

function applyPending(page: DashboardPendingPage): void {
  pending.value = page.items
  pendingTotal.value = page.total
}

async function refresh(): Promise<void> {
  const seq = ++loadSeq
  loading.value = true
  const pid = projectId.value || undefined
  const token = claim('summary', 'leaders', 'series', 'pending', 'leadTime')
  await Promise.all([
    settle('summary', token.summary, getDashboardSummary(), (value) => {
      summary.value = value
    }),
    settle('leaders', token.leaders, getDashboardLeaders(pid), (value) => {
      leaders.value = value
    }),
    settle('series', token.series, getDashboardSeries(range.value, pid), (value) => {
      series.value = value
    }),
    settle('pending', token.pending, getDashboardPending(pid), applyPending),
    settle(
      'leadTime',
      token.leadTime,
      fetchLeadTime({ projectId: pid, range: leadTimeRange.value }),
      (value) => {
        leadTime.value = value
      },
    ),
  ])
  if (seq === loadSeq) loading.value = false
}

/** Re-fetch only project-dimensional sections (summary stays global). */
async function reloadScoped(): Promise<void> {
  const pid = projectId.value || undefined
  const token = claim('leaders', 'series', 'pending', 'leadTime')
  await Promise.all([
    settle('leaders', token.leaders, getDashboardLeaders(pid), (value) => {
      leaders.value = value
    }),
    settle('series', token.series, getDashboardSeries(range.value, pid), (value) => {
      series.value = value
    }),
    settle('pending', token.pending, getDashboardPending(pid), applyPending),
    settle(
      'leadTime',
      token.leadTime,
      fetchLeadTime({ projectId: pid, range: leadTimeRange.value }),
      (value) => {
        leadTime.value = value
      },
    ),
  ])
}

/** The Lead time section has its own 7d|30d|all range, independent of the charts range. */
async function reloadLeadTime(): Promise<void> {
  const pid = projectId.value || undefined
  const token = claim('leadTime')
  await settle(
    'leadTime',
    token.leadTime,
    fetchLeadTime({ projectId: pid, range: leadTimeRange.value }),
    (value) => {
      leadTime.value = value
    },
  )
}

/**
 * Live refresh after SSE activity. It never shows the skeleton, touches the
 * loading flag, or resets filters/scroll; it only swaps in the fields it fetched.
 */
async function silentRefresh(kinds: ReadonlySet<DashboardActivityKind>): Promise<void> {
  const fields: DashboardField[] = []
  if (kinds.has('agents')) fields.push('summary', 'leaders')
  if (kinds.has('approvals')) fields.push('pending')
  if (!fields.length) return
  const pid = projectId.value || undefined
  const token = claim(...fields)
  const jobs: Array<Promise<void>> = []
  if (fields.includes('summary')) {
    jobs.push(
      settle('summary', token.summary, getDashboardSummary(), (value) => {
        summary.value = value
      }),
    )
  }
  if (fields.includes('leaders')) {
    jobs.push(
      settle('leaders', token.leaders, getDashboardLeaders(pid), (value) => {
        leaders.value = value
      }),
    )
  }
  if (fields.includes('pending')) {
    jobs.push(settle('pending', token.pending, getDashboardPending(pid), applyPending))
  }
  await Promise.all(jobs)
}

// Coalesce SSE bursts: the first event opens a window; everything arriving in it
// becomes one refresh per kind when the window closes.
const ACTIVITY_COALESCE_MS = 1000
const activityKinds = new Set<DashboardActivityKind>()
let activityTimer: ReturnType<typeof setTimeout> | null = null

function flushActivity(): void {
  activityTimer = null
  const kinds = new Set(activityKinds)
  activityKinds.clear()
  if (kinds.size) void silentRefresh(kinds)
}

function noteActivity(kind: DashboardActivityKind): void {
  activityKinds.add(kind)
  if (activityTimer === null) activityTimer = setTimeout(flushActivity, ACTIVITY_COALESCE_MS)
}

watch(
  () => events.dashboardAgentsSeq,
  () => noteActivity('agents'),
)
watch(
  () => events.dashboardApprovalsSeq,
  () => noteActivity('approvals'),
)

watch(projectId, () => {
  void reloadScoped()
})

watch(range, () => {
  void reloadScoped()
})

watch(leadTimeRange, () => {
  void reloadLeadTime()
})

watch(
  () => events.resyncEpoch,
  (epoch) => {
    if (epoch) void refresh()
  },
)

onMounted(() => {
  if (!projects.loaded) void projects.loadProjects()
  void refresh()
  timer = window.setInterval(() => {
    nowTick.value = Date.now()
  }, 30_000)
})

onBeforeUnmount(() => {
  if (timer) clearInterval(timer)
  timer = null
  // Leaving the page cancels any pending live refresh.
  if (activityTimer !== null) clearTimeout(activityTimer)
  activityTimer = null
  activityKinds.clear()
})
</script>

<template>
  <section class="dash-page" data-testid="dashboard-page">
    <PageHeader title="Dashboard">
      <template #actions>
        <div class="dash-head-actions">
          <Select
            :model-value="projectId"
            :options="projectOptions"
            aria-label="项目筛选"
            data-testid="dash-project-select"
            @update:model-value="selectProject(String($event))"
          />
          <Button
            size="sm"
            data-testid="dash-refresh"
            :loading="loading"
            :on-click="() => void refresh()"
          >
            <Icon name="refresh" :size="13" />
            刷新
          </Button>
        </div>
      </template>
    </PageHeader>

    <!-- A. Agent status counts (global, not affected by the project filter) -->
    <section class="dash-section" data-testid="dash-status">
      <ErrorBanner
        v-if="fieldErrors.summary"
        :message="fieldErrors.summary"
        test-id="dash-error-summary"
        :on-retry="retry"
        :retrying="loading"
      />
      <div v-if="!loaded.summary && !fieldErrors.summary" class="dash-stats" aria-hidden="true">
        <div v-for="index in 4" :key="index" class="dash-stat">
          <Skeleton variant="text" :lines="2" />
        </div>
      </div>
      <div v-else-if="loaded.summary" class="dash-stats">
        <div
          v-for="card in statusCards"
          :key="card.key"
          class="dash-stat"
          :class="`dash-stat--${card.tone}`"
          :data-testid="`dash-status-${card.key}`"
          :title="card.tooltip || card.label"
        >
          <span class="dash-stat__value">{{ card.value }}</span>
          <span class="dash-stat__label">{{ card.label }}</span>
        </div>
      </div>
    </section>

    <!-- B. Leader panel -->
    <section class="dash-section" data-testid="dash-leaders">
      <SectionHeader title="Leader" />
      <ErrorBanner
        v-if="fieldErrors.leaders"
        :message="fieldErrors.leaders"
        test-id="dash-error-leaders"
        :on-retry="retry"
        :retrying="loading"
      />
      <div v-if="!loaded.leaders && !fieldErrors.leaders" class="dash-table-card">
        <Skeleton variant="row" :count="3" />
      </div>
      <EmptyState
        v-else-if="loaded.leaders && !leaders.length"
        compact
        title="暂无 Leader"
        description="到「房间」创建 Leader 后会在这里显示状态与运行时间。"
        data-testid="dash-leaders-empty"
      />
      <div v-else-if="loaded.leaders" class="dash-table-card">
        <div
          class="dash-table-wrap"
          tabindex="0"
          role="region"
          aria-label="Leader 面板"
        >
          <div class="dash-table" role="table" aria-label="Leader 面板">
            <div class="dash-table__row dash-table__row--head" role="row">
              <span role="columnheader">Leader</span>
              <span role="columnheader">状态</span>
              <span role="columnheader">Issue</span>
              <span role="columnheader">Niuma</span>
              <span role="columnheader">节点 / Runtime / 模型</span>
              <span role="columnheader">Token</span>
              <span role="columnheader">运行时间</span>
            </div>
            <div
              v-for="leader in leaders"
              :key="leader.id"
              class="dash-table__row"
              role="row"
              data-testid="dash-leader-row"
              :data-agent-id="leader.id"
            >
              <span class="dash-cell dash-cell--name" role="cell" :title="leader.name">
                <span class="dash-leader-name">{{ leader.name }}</span>
              </span>
              <span class="dash-cell dash-cell--status" role="cell">
                <StatusDot
                  :status="leaderStatusDot(leader.status)"
                  :label="leaderStatusLabel(leader.status, leader.statusRaw)"
                />
                <span>{{ leaderStatusLabel(leader.status, leader.statusRaw) }}</span>
              </span>
              <span class="dash-cell mono" role="cell" data-testid="dash-leader-issues" data-label="Issue">
                {{ leader.issueCount }}
              </span>
              <span class="dash-cell mono" role="cell" data-testid="dash-leader-niumas" data-label="Niuma">
                {{ leader.niumaCount }}
              </span>
              <span class="dash-cell dash-cell--resource" role="cell" :title="leaderResource(leader)" data-label="节点">
                {{ leaderResource(leader) }}
              </span>
              <span
                class="dash-cell mono"
                role="cell"
                data-testid="dash-leader-tokens"
                data-label="Token"
                :title="`${leader.tokenTotal} tokens`"
              >
                {{ formatTokenTotal(leader.tokenTotal) }}
              </span>
              <span
                class="dash-cell mono"
                role="cell"
                data-testid="dash-leader-uptime"
                data-label="运行"
                :title="leaderUptimeHint(leader)"
              >
                {{ leaderUptimeLabel(leader) }}
              </span>
            </div>
          </div>
        </div>
        <p
          v-if="hasUnknownUptime"
          class="dash-note"
          data-testid="dash-leader-uptime-note"
        >
          运行时间「未知」：该 Leader 还没有启动记录，{{ UPTIME_UNKNOWN_HINT }}。
        </p>
      </div>
    </section>

    <!-- C. Three 3h-bucketed line charts -->
    <section class="dash-section" data-testid="dash-charts">
      <div class="dash-section-head dash-section-head--range">
        <SectionHeader title="趋势" />
        <div class="dash-range" role="group" aria-label="时间范围">
          <button
            v-for="option in DASHBOARD_RANGES"
            :key="option"
            type="button"
            class="dash-range__btn"
            :class="{ 'is-active': range === option }"
            :aria-pressed="range === option ? 'true' : 'false'"
            :data-testid="`dash-range-${option}`"
            @click="range = option"
          >
            {{ chartRangeLabel(option) }}
          </button>
        </div>
      </div>
      <ErrorBanner
        v-if="fieldErrors.series"
        :message="fieldErrors.series"
        test-id="dash-error-series"
        :on-retry="retry"
        :retrying="loading"
      />
      <div v-if="!loaded.series && !fieldErrors.series" class="dash-charts">
        <Skeleton variant="card" :count="3" />
      </div>
      <div v-else-if="loaded.series" class="dash-charts">
        <DashboardLineChart
          title="Issue 吞吐"
          :points="issuePoints"
          :range="series.range"
          test-id="dash-chart-issue"
          tone="copper"
        />
        <DashboardLineChart
          title="Task 吞吐"
          :points="taskPoints"
          :range="series.range"
          test-id="dash-chart-task"
          tone="green"
          :note="taskNote"
        />
        <DashboardLineChart
          title="Token 消耗"
          :points="tokenPoints"
          :range="series.range"
          test-id="dash-chart-token"
          tone="ink"
          unit="token"
          :note="tokenNote"
        />
      </div>
    </section>

    <!-- C2. Lead time summary (read-only; own 7d/30d/all range) -->
    <section class="dash-section" data-testid="dash-leadtime">
      <div class="dash-section-head dash-section-head--range">
        <SectionHeader title="Lead time" />
        <div class="dash-range" role="group" aria-label="Lead time 时间范围">
          <button
            v-for="option in LEAD_TIME_RANGES"
            :key="option"
            type="button"
            class="dash-range__btn"
            :class="{ 'is-active': leadTimeRange === option }"
            :aria-pressed="leadTimeRange === option ? 'true' : 'false'"
            :data-testid="`dash-leadtime-range-${option}`"
            @click="leadTimeRange = option"
          >
            {{ chartRangeLabel(option) }}
          </button>
        </div>
      </div>
      <ErrorBanner
        v-if="fieldErrors.leadTime"
        :message="fieldErrors.leadTime"
        test-id="dash-error-leadtime"
        :on-retry="retry"
        :retrying="loading"
      />
      <div v-if="!loaded.leadTime && !fieldErrors.leadTime">
        <Skeleton variant="card" :count="1" />
      </div>
      <template v-else-if="loaded.leadTime && leadTime">
        <div class="dash-leadtime-stats">
          <div class="dash-leadtime-card" data-testid="dash-leadtime-p50">
            <span class="dash-leadtime-card__label">Lead time P50</span>
            <span class="dash-leadtime-card__value">
              {{ formatLeadSeconds(leadTime.leadTime.p50Seconds) }}
            </span>
            <span class="dash-leadtime-card__sub">样本 {{ leadTime.leadTime.count }}</span>
          </div>
          <div class="dash-leadtime-card" data-testid="dash-leadtime-p90">
            <span class="dash-leadtime-card__label">Lead time P90</span>
            <span class="dash-leadtime-card__value">
              {{ formatLeadSeconds(leadTime.leadTime.p90Seconds) }}
            </span>
            <span class="dash-leadtime-card__sub">
              最长 {{ formatLeadSeconds(leadTime.leadTime.maxSeconds) }}
            </span>
          </div>
          <div class="dash-leadtime-card" data-testid="dash-leadtime-mean">
            <span class="dash-leadtime-card__label">Lead time Mean</span>
            <span class="dash-leadtime-card__value">
              {{ formatLeadSeconds(leadTime.leadTime.meanSeconds) }}
            </span>
            <span class="dash-leadtime-card__sub">
              Task 周期 P50 {{ formatLeadSeconds(leadTime.taskCycle.p50Seconds) }}
            </span>
          </div>
        </div>
        <p
          v-if="leadTime.leadTime.count === 0"
          class="dash-note"
          data-testid="dash-leadtime-empty"
        >
          所选范围内暂无可统计的 accepted issue（样本 0）；等待分解与最久等待仍按当前数据展示。
        </p>
        <div class="dash-leadtime-stages" data-testid="dash-leadtime-stages">
          <span data-testid="dash-leadtime-queue">
            <span class="dash-leadtime-stage__label">排队</span>
            P50 {{ formatLeadSeconds(leadTime.stages.queue.p50Seconds) }} · P90
            {{ formatLeadSeconds(leadTime.stages.queue.p90Seconds) }}
            <template v-if="leadTime.stages.queue.missing > 0">
              · {{ leadTime.stages.queue.missing }} 条缺审计
            </template>
          </span>
          <span data-testid="dash-leadtime-deliver">
            <span class="dash-leadtime-stage__label">交付</span>
            P50 {{ formatLeadSeconds(leadTime.stages.deliver.p50Seconds) }} · P90
            {{ formatLeadSeconds(leadTime.stages.deliver.p90Seconds) }}
            <template v-if="leadTime.stages.deliver.missing > 0">
              · {{ leadTime.stages.deliver.missing }} 条缺审计
            </template>
          </span>
          <span data-testid="dash-leadtime-task-cycle">
            <span class="dash-leadtime-stage__label">Task 周期</span>
            P50 {{ formatLeadSeconds(leadTime.taskCycle.p50Seconds) }} · P90
            {{ formatLeadSeconds(leadTime.taskCycle.p90Seconds) }}
            <template v-if="leadTime.taskCycle.missing > 0">
              · {{ leadTime.taskCycle.missing }} 条缺 done_at
            </template>
          </span>
        </div>
        <div class="dash-leadtime-grid">
          <LeadTimeTrendChart
            :buckets="leadTime.leadTime.buckets"
            :range="leadTime.range"
            test-id="dash-leadtime-trend"
          />
          <div class="dash-leadtime-split">
            <div class="dash-leadtime-sub" data-testid="dash-leadtime-approvals">
              <h3 class="dash-leadtime-sub__title">等待分解</h3>
              <div
                v-for="row in leadTimeApprovals"
                :key="row.key"
                class="dash-leadtime-approval"
                :data-testid="`dash-leadtime-approval-${row.key}`"
              >
                <span class="dash-leadtime-approval__label">{{ row.label }}</span>
                <span class="dash-leadtime-approval__value">
                  P50 {{ formatLeadSeconds(row.stat.p50Seconds) }} · P90
                  {{ formatLeadSeconds(row.stat.p90Seconds) }}
                </span>
                <span class="dash-leadtime-approval__count">n={{ row.stat.count }}</span>
              </div>
            </div>
            <div class="dash-leadtime-sub" data-testid="dash-leadtime-pending">
              <h3 class="dash-leadtime-sub__title">当前最久等待</h3>
              <p v-if="!leadTime.approvals.pendingTop.length" class="dash-note">
                当前没有待处理审批。
              </p>
              <ul v-else class="dash-leadtime-list">
                <li
                  v-for="item in leadTime.approvals.pendingTop"
                  :key="leadTimePendingKey(item)"
                  class="dash-leadtime-list__item"
                  data-testid="dash-leadtime-pending-row"
                >
                  <span class="dash-leadtime-list__kind">{{ pendingKindLabel(item.kind) }}</span>
                  <span class="dash-leadtime-list__target">
                    {{ leadTimeTarget(item.issueNumber, item.issueTitle, item.taskId) }}
                  </span>
                  <span class="dash-leadtime-list__seconds">
                    等待 {{ formatLeadSeconds(item.waitSeconds) }}
                  </span>
                </li>
              </ul>
            </div>
            <div class="dash-leadtime-sub" data-testid="dash-leadtime-slowest">
              <h3 class="dash-leadtime-sub__title">最久项</h3>
              <p v-if="!leadTime.slowest.length" class="dash-note">暂无最久项。</p>
              <ul v-else class="dash-leadtime-list">
                <li
                  v-for="(item, index) in leadTime.slowest"
                  :key="`${item.kind}-${item.issueId ?? ''}-${item.taskId ?? ''}-${index}`"
                  class="dash-leadtime-list__item"
                  data-testid="dash-leadtime-slowest-row"
                >
                  <span class="dash-leadtime-list__kind">{{ slowItemLabel(item) }}</span>
                  <span class="dash-leadtime-list__target">
                    {{ leadTimeTarget(item.issueNumber, item.issueTitle, item.taskId) }}
                  </span>
                  <span class="dash-leadtime-list__seconds">
                    {{ formatLeadSeconds(item.seconds) }}
                  </span>
                </li>
              </ul>
            </div>
          </div>
        </div>
        <p v-if="leadTimeBasisText" class="dash-note" data-testid="dash-leadtime-basis">
          {{ leadTimeBasisText }}
        </p>
      </template>
    </section>

    <!-- D. Current pending approvals (read-only; click jumps to the target) -->
    <section class="dash-section" data-testid="dash-pending">
      <SectionHeader title="当前待审批" />
      <ErrorBanner
        v-if="fieldErrors.pending"
        :message="fieldErrors.pending"
        test-id="dash-error-pending"
        :on-retry="retry"
        :retrying="loading"
      />
      <div v-if="!loaded.pending && !fieldErrors.pending" class="dash-table-card">
        <Skeleton variant="row" :count="2" />
      </div>
      <EmptyState
        v-else-if="loaded.pending && !pending.length"
        compact
        title="没有待审批"
        description="Leader 提交 Handback、Final Rollup 或 Proposal 时会出现在这里，点击即可打开。"
        data-testid="dash-pending-empty"
      />
      <template v-else-if="loaded.pending">
        <p
          v-if="pendingTotalText"
          class="dash-note"
          data-testid="dash-pending-total"
        >
          {{ pendingTotalText }}
        </p>
        <ul class="dash-pending-list">
          <li v-for="item in pending" :key="pendingKey(item)">
            <button
              type="button"
              class="dash-pending-row"
              data-testid="dash-pending-row"
              :disabled="!pendingPath(item)"
              @click="openPending(item)"
            >
              <span class="dash-pending-kind">
                <Tag :alert="item.kind === 'final_rollup'">{{ pendingKindLabel(item.kind) }}</Tag>
              </span>
              <span class="dash-pending-main">
                <span
                  class="dash-pending-title"
                  :title="item.title || item.body || '待审批请求'"
                >{{ item.title || item.body || '待审批请求' }}</span>
                <span
                  v-if="pendingSummary(item)"
                  class="dash-pending-summary"
                  :title="pendingSummary(item)"
                >
                  {{ pendingSummary(item) }}
                </span>
                <span class="dash-pending-meta">
                  <span v-if="item.authorName">{{ item.authorName }}</span>
                  <span
                    v-if="pendingTargetDisplay(item)"
                    class="dash-pending-target"
                    data-testid="dash-pending-target"
                    :title="pendingTargetLabel(item)"
                  >
                    {{ pendingTargetDisplay(item) }}
                  </span>
                  <span
                    v-if="pendingMultiProject(item)"
                    class="dash-pending-flag"
                    data-testid="dash-pending-multi"
                  >多项目</span>
                  <span
                    v-if="pendingUnassigned(item)"
                    class="dash-pending-flag"
                    data-testid="dash-pending-unassigned"
                  >未归属</span>
                  <span v-if="item.createdAt">提交 {{ formatMeetingTime(item.createdAt) }}</span>
                  <span>等待 {{ pendingWait(item) }}</span>
                  <span v-if="item.stale">较久未处理</span>
                </span>
              </span>
              <Icon v-if="pendingPath(item)" name="chevron-right" :size="14" class="dash-pending-arrow" />
            </button>
          </li>
        </ul>
      </template>
    </section>
  </section>
</template>

<style scoped>
.dash-page {
  display: grid;
  gap: var(--space-6);
  max-width: var(--layout-content-max);
  margin: 0 auto;
  min-width: 0;
}
.dash-head-actions {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  flex-wrap: wrap;
}
.dash-section {
  display: grid;
  gap: var(--space-3);
  min-width: 0;
}
.dash-section-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
  flex-wrap: wrap;
}
/* T135-1: SectionHeader's .set-head carries a 12px bottom margin meant for
   stacked layouts; in this flex row it dragged the range 6px below the
   title's optical centre. The row owns that bottom spacing instead, so the
   section rhythm (12px margin + 12px grid gap) stays exactly as before. */
.dash-section-head--range {
  margin-bottom: var(--space-3);
}
.dash-section-head--range :deep(.set-head) {
  margin-bottom: 0;
}
.dash-stats {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: var(--space-3);
}
.dash-stat {
  display: grid;
  gap: var(--space-1);
  padding: var(--space-3-5) var(--space-4);
  border: 1px solid var(--hair);
  border-left-width: 3px;
  border-radius: var(--radius-lg);
  background: var(--sheet);
  min-width: 0;
}
.dash-stat--working {
  border-left-color: var(--copper);
}
.dash-stat--idle {
  border-left-color: var(--green);
}
.dash-stat--error {
  border-left-color: var(--red);
}
.dash-stat--stalled {
  border-left-color: var(--amber);
}
.dash-stat__value {
  font-family: var(--serif);
  font-size: var(--font-size-4xl);
  line-height: var(--line-height-1-1);
  color: var(--ink);
}
.dash-stat__label {
  font-family: var(--mono);
  font-size: var(--font-size-xs);
  letter-spacing: 0.06em;
  color: var(--muted);
}
.dash-table-card {
  border: 1px solid var(--hair);
  border-radius: var(--radius-lg);
  background: var(--sheet);
  padding: var(--space-2) var(--space-2);
  min-width: 0;
}
.dash-table-wrap {
  overflow-x: auto;
}
.dash-table-wrap:focus-visible {
  outline: 2px solid var(--copper);
  outline-offset: -2px;
}
.dash-note {
  margin: 0;
  padding: var(--space-2) var(--space-2-5) var(--space-1);
  font-size: var(--font-size-10-5);
  line-height: var(--line-height-base);
  color: var(--muted);
}
.dash-table {
  display: grid;
  min-width: 760px;
}
.dash-table__row {
  display: grid;
  grid-template-columns: minmax(150px, 1.3fr) 96px 64px 72px minmax(170px, 1.6fr) 84px 96px;
  align-items: center;
  gap: var(--space-3);
  padding: var(--space-2-5) var(--space-2-5);
  border-bottom: 1px solid var(--hair);
  min-width: 0;
}
.dash-table__row:last-child {
  border-bottom: 0;
}
.dash-table__row--head {
  font-family: var(--mono);
  font-size: var(--font-size-2xs);
  letter-spacing: 0.08em;
  text-transform: uppercase;
  color: var(--muted);
}
.dash-cell {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--font-size-md);
  color: var(--ink-2);
}
.dash-cell--name {
  color: var(--ink);
  font-weight: var(--font-weight-medium);
}
.dash-cell--status {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1-25);
  font-family: var(--mono);
  font-size: var(--font-size-xs);
  color: var(--muted);
}
.dash-cell--resource {
  font-family: var(--mono);
  font-size: var(--font-size-10-5);
  color: var(--muted);
}
/* T135-1: the range reads as a segmented control in the section head. The
   container outline matches the other dashboard controls (--hair-strong),
   hover fills one surface step, and the active segment uses the copper-soft
   selected fill (docs/ui/tokens.md "选中项底色") instead of a solid --ink
   block, which was the only black fill on an otherwise quiet warm page. */
.dash-range {
  display: inline-flex;
  padding: var(--space-0-5);
  border: 1px solid var(--hair-strong);
  border-radius: var(--radius-md);
  background: var(--sheet);
}
.dash-range__btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  border: 0;
  background: none;
  border-radius: var(--radius-4);
  padding: var(--space-1-25) var(--space-2-5);
  font-family: var(--mono);
  font-size: var(--font-size-sm);
  line-height: var(--line-height-1-3);
  color: var(--muted);
  cursor: pointer;
  transition:
    background-color var(--duration-fast) var(--ease),
    color var(--duration-fast) var(--ease);
}
.dash-range__btn:hover {
  background: var(--sheet-2);
  color: var(--ink);
}
.dash-range__btn:focus-visible {
  outline: 2px solid var(--copper);
  outline-offset: -2px;
}
.dash-range__btn.is-active {
  background: var(--copper-soft);
  color: var(--copper-ink);
  font-weight: var(--font-weight-medium);
}
.dash-range__btn.is-active:hover {
  background: var(--copper-soft);
  color: var(--copper-ink);
}
.dash-charts {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(240px, 1fr));
  gap: var(--space-3);
}
.dash-pending-list {
  list-style: none;
  margin: 0;
  padding: 0;
  border: 1px solid var(--hair);
  border-radius: var(--radius-lg);
  background: var(--sheet);
  overflow: hidden;
}
.dash-pending-list > li + li {
  border-top: 1px solid var(--hair);
}
.dash-pending-row {
  display: flex;
  align-items: center;
  gap: var(--space-2-5);
  width: 100%;
  border: 0;
  background: none;
  padding: var(--space-2-5) var(--space-3);
  text-align: left;
  color: var(--ink);
  cursor: pointer;
}
.dash-pending-row:hover:not(:disabled) {
  background: var(--sheet-2);
}
.dash-pending-row:focus-visible {
  outline: 2px solid var(--copper);
  outline-offset: -2px;
}
.dash-pending-row:disabled {
  cursor: default;
  opacity: var(--disabled-opacity);
}
.dash-pending-main {
  display: grid;
  gap: var(--space-0-5);
  min-width: 0;
  flex: 1;
}
.dash-pending-title {
  font-size: var(--font-size-12-5);
  font-weight: var(--font-weight-medium);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.dash-pending-summary {
  font-size: var(--font-size-sm);
  color: var(--ink-2);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.dash-pending-meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-0-5) var(--space-2);
  font-family: var(--mono);
  font-size: var(--font-size-9-5);
  color: var(--muted);
  min-width: 0;
}
.dash-pending-kind {
  display: inline-flex;
  flex: 0 0 96px;
  width: 96px;
  min-width: 0;
}
.dash-pending-target {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.dash-pending-arrow {
  flex: 0 0 auto;
  color: var(--muted);
}
.dash-pending-flag {
  padding: 0 var(--space-1-5);
  border: 1px solid var(--hair-strong);
  border-radius: var(--radius-xs);
  font-size: var(--font-size-2xs);
  color: var(--ink-2);
}
.dash-leadtime-stats {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: var(--space-3);
}
.dash-leadtime-card {
  display: grid;
  gap: var(--space-1);
  padding: var(--space-3-5) var(--space-4);
  border: 1px solid var(--hair);
  border-radius: var(--radius-lg);
  background: var(--sheet);
  min-width: 0;
}
.dash-leadtime-card__label {
  font-family: var(--mono);
  font-size: var(--font-size-2xs);
  letter-spacing: 0.06em;
  text-transform: uppercase;
  color: var(--muted);
}
.dash-leadtime-card__value {
  font-family: var(--serif);
  font-size: var(--font-size-3xl);
  line-height: var(--line-height-1-1);
  color: var(--ink);
  overflow-wrap: anywhere;
}
.dash-leadtime-card__sub {
  font-family: var(--mono);
  font-size: var(--font-size-9-5);
  color: var(--muted);
}
.dash-leadtime-stages {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-1) var(--space-4);
  font-family: var(--mono);
  font-size: var(--font-size-10-5);
  color: var(--ink-2);
}
.dash-leadtime-stage__label {
  color: var(--muted);
  margin-right: var(--space-1);
}
.dash-leadtime-grid {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
  gap: var(--space-3);
  align-items: start;
}
.dash-leadtime-split {
  display: grid;
  gap: var(--space-3);
  min-width: 0;
}
.dash-leadtime-sub {
  display: grid;
  gap: var(--space-2);
  padding: var(--space-3-5) var(--space-4);
  border: 1px solid var(--hair);
  border-radius: var(--radius-lg);
  background: var(--sheet);
  min-width: 0;
}
.dash-leadtime-sub__title {
  margin: 0;
  font-size: var(--font-size-12-5);
  font-weight: var(--font-weight-medium);
  color: var(--ink);
}
.dash-leadtime-approval {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: var(--space-2);
  font-family: var(--mono);
  font-size: var(--font-size-10-5);
  color: var(--ink-2);
  min-width: 0;
}
.dash-leadtime-approval__label {
  color: var(--ink);
  min-width: 0;
}
.dash-leadtime-approval__value {
  flex: 1;
  text-align: right;
  min-width: 0;
}
.dash-leadtime-approval__count {
  flex: 0 0 auto;
  color: var(--muted);
}
.dash-leadtime-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: grid;
  gap: var(--space-1-5);
}
.dash-leadtime-list__item {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr) auto;
  align-items: baseline;
  gap: var(--space-2);
  font-size: var(--font-size-10-5);
  color: var(--ink-2);
  min-width: 0;
}
.dash-leadtime-list__kind {
  font-family: var(--mono);
  color: var(--muted);
  white-space: nowrap;
}
.dash-leadtime-list__target {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.dash-leadtime-list__seconds {
  font-family: var(--mono);
  color: var(--ink);
  white-space: nowrap;
}
@media (max-width: 720px) {
  .dash-stats {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .dash-leadtime-stats {
    grid-template-columns: minmax(0, 1fr);
  }
  .dash-leadtime-grid {
    grid-template-columns: minmax(0, 1fr);
  }
  /* A-04: the 760px fixed 7-column grid only fits ~2 columns on a phone.
     Stack each leader row into a card with inline labels (header row hidden). */
  .dash-table { min-width: 0; }
  .dash-table__row {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: var(--space-1) var(--space-3);
    padding: var(--space-2-5) var(--space-1);
  }
  /* Must come after the shared row rule so the header row is hidden. */
  .dash-table__row--head { display: none; }
  .dash-cell--name { flex: 1 1 auto; min-width: 0; font-size: 13px; }
  .dash-cell--status { flex: 0 0 auto; }
  .dash-cell--resource { flex: 1 1 100%; order: 5; }
  .dash-cell[data-label]::before {
    content: attr(data-label) " ";
    font-family: var(--mono);
    font-size: 9px;
    color: var(--muted);
  }
}

/* #125 M13: mobile meta font-size floor (<=720) */
@media (max-width: 720px) {
  .dash-stat__label,
  .dash-note,
  .dash-table__row--head,
  .dash-cell--status,
  .dash-cell--resource,
  .dash-range__btn,
  .dash-pending-meta,
  .dash-pending-flag,
  .dash-cell[data-label]::before {
    font-size: 11px;
  }
}
/* issue #136 (<=720): the range segmented control matches the phone control height. */
@media (max-width: 720px) {
  .dash-range__btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    min-height: var(--control-height);
    padding: 0 var(--space-3);
  }
}
</style>
