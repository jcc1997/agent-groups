<script setup lang="ts">
import { computed, onMounted, watch } from 'vue'
import { onBeforeRouteLeave } from 'vue-router'
import type { ChatMessage } from '../api/types'
import { excerpt } from '../lib/format'
import {
  meetingInitiatorName,
  meetingLeaderRoomPath,
  meetingParticipantNames,
  meetingPersonName,
  toViewMeetings,
  type MeetingViewContext,
} from '../lib/meetingView'
import { routePath } from '../router'
import { useAgentsStore } from '../stores/agents'
import { useMeetingsStore } from '../stores/meetings'
import { useProjectsStore } from '../stores/projects'
import { useRoomsStore } from '../stores/rooms'
import { useSecretaryStore } from '../stores/secretary'
import type { Meeting, PageProps } from '../types'
import Icon from './Icon.vue'
import Avatar from './ui/Avatar.vue'
import Button from './ui/Button.vue'
import ErrorBanner from './ui/ErrorBanner.vue'
import PageHeader from './ui/PageHeader.vue'
import UnreadPill from './ui/UnreadPill.vue'

/**
 * Global meetings list (`/meetings`): 待你确认 → 进行中 → 已结束.
 *
 * Real data only: `meetings` store (`GET /api/v1/meetings`, kept live by SSE
 * `meeting.created` / `meeting.updated`), agents/projects/secretary stores for
 * names, rooms store for the latest discussion excerpt of open meetings.
 * Status is carried by the section heading (no per-tile status tag, no page
 * subtitle, no helper copy, no create button).
 */
const props = defineProps<PageProps>()
const meetings = useMeetingsStore()
const agents = useAgentsStore()
const projects = useProjectsStore()
const rooms = useRoomsStore()
const secretary = useSecretaryStore()

const secretaryName = computed(() => secretary.name || 'Secretary')

const viewCtx = computed<MeetingViewContext>(() => ({
  agentName: (id: string) => agents.byId.get(id)?.name,
  secretaryId: secretary.agent?.id,
  secretaryName: secretary.name || undefined,
}))

const pending = computed<Meeting[]>(() => toViewMeetings(meetings.pending, viewCtx.value))
const openMeetings = computed<Meeting[]>(() => toViewMeetings(meetings.open, viewCtx.value))
const closedMeetings = computed<Meeting[]>(() => toViewMeetings(meetings.closed, viewCtx.value))

const showSkeleton = computed(() => !meetings.loaded && !meetings.error)
const loadFailed = computed(() => !meetings.loaded && Boolean(meetings.error))

function pad2(count: number): string {
  return String(count).padStart(2, '0')
}

/* -------------------------------------------------------------------------- */
/* Real data helpers                                                          */
/* -------------------------------------------------------------------------- */

const previewRequested = new Set<string>()

function previewText(message: ChatMessage): string {
  const text = typeof message.text === 'string' ? message.text.trim() : ''
  if (text) return text
  const card = message.card
  if (!card) return ''
  for (const key of ['title', 'text', 'summary', 'why'] as const) {
    const value = card[key]
    if (typeof value === 'string' && value.trim()) return value.trim()
  }
  return ''
}

/** Newest discussion message of an open meeting, loaded from the real room API. */
function lastDiscussion(meeting: Meeting): string {
  const roomId = meeting.roomId
  if (!roomId) return '会议已开始'
  const messages = rooms.messagesOf(roomId)
  for (let index = messages.length - 1; index >= 0; index -= 1) {
    const text = previewText(messages[index]).replace(/\s+/g, ' ').trim()
    if (text) return excerpt(text, 84)
  }
  return '会议已开始'
}

/** Unread room messages for a meeting entry (same boss cursor as the nav dot). */
function unreadOf(meeting: Meeting): number {
  return rooms.unreadOf(meeting.roomId)
}

/** Fetch the newest message previews for open meeting rooms (once per room). */
function ensureOpenPreviews(): void {
  // Wait for room summaries: an unread room must never be "read" by a preview.
  if (!rooms.allRoomsLoaded) return
  for (const meeting of openMeetings.value) {
    const roomId = meeting.roomId
    if (!roomId || previewRequested.has(roomId)) continue
    if (rooms.loadingMessages[roomId]) continue
    // GET messages advances the boss read cursor, which would clear the entry's
    // red dot. Keep the dot; the tile shows "N 条未读" instead of a preview.
    if (unreadOf(meeting) > 0) continue
    previewRequested.add(roomId)
    if (!rooms.messagesOf(roomId).length) void rooms.loadMessages(roomId, { limit: 100 })
  }
}

function projectName(id?: string): string {
  if (!id) return ''
  return projects.projects.find((project) => project.id === id)?.name || projects.details[id]?.project.name || ''
}

function memberLabel(meeting: Meeting): string {
  const names = meetingParticipantNames(meeting)
  if (!names.length) return secretaryName.value
  return `${names.join('、')} + ${secretaryName.value}`
}

function pendingInvitees(meeting: Meeting): string {
  const names = meetingParticipantNames(meeting)
  if (!names.length) return secretaryName.value
  return `${names.join('、')} + ${secretaryName.value}`
}

function initiatorLabel(meeting: Meeting): string {
  const name = meetingInitiatorName(meeting)
  return name ? `${name} 发起` : '会议请求'
}

/* -------------------------------------------------------------------------- */
/* Navigation                                                                 */
/* -------------------------------------------------------------------------- */

function goConfirm(meeting: Meeting): void {
  props.onNavigate(meetingLeaderRoomPath(meeting, secretary.agent?.id) || '/leaders')
}

function openMeeting(meeting: Meeting): void {
  props.onNavigate(routePath({ name: 'meeting', meetingId: meeting.id }))
}

/* -------------------------------------------------------------------------- */
/* List scroll preservation (returning from a meeting keeps the list position) */
/* -------------------------------------------------------------------------- */

const SCROLL_KEY = 'ag.meetings.scroll'
let scrollRestored = false

function saveScroll(): void {
  const main = document.querySelector<HTMLElement>('.main')
  if (!main) return
  try {
    sessionStorage.setItem(SCROLL_KEY, String(main.scrollTop))
  } catch {
    // storage unavailable: nothing to restore
  }
}

function restoreScroll(): void {
  if (scrollRestored || showSkeleton.value) return
  scrollRestored = true
  let saved = 0
  try {
    saved = Number(sessionStorage.getItem(SCROLL_KEY) || '0')
  } catch {
    saved = 0
  }
  if (!saved) return
  requestAnimationFrame(() => {
    const main = document.querySelector<HTMLElement>('.main')
    if (main) main.scrollTop = saved
  })
}

onBeforeRouteLeave(() => {
  saveScroll()
})

/* -------------------------------------------------------------------------- */
/* Load / retry                                                               */
/* -------------------------------------------------------------------------- */

function retry(): void {
  void meetings.load(true)
}

watch(
  () => `${openMeetings.value.map((meeting) => `${meeting.id}:${meeting.roomId || ''}`).join('|')}|${rooms.allRoomsLoaded}`,
  () => ensureOpenPreviews(),
  { immediate: true },
)

watch(showSkeleton, () => restoreScroll(), { flush: 'post' })

onMounted(() => {
  void meetings.load()
  void agents.load()
  void projects.loadProjects()
  void secretary.load()
  void rooms.loadAllRooms()
  ensureOpenPreviews()
  restoreScroll()
})
</script>

<template>
  <section class="meetings-page leader-page" data-testid="meetings-page">
    <PageHeader title="会议" />

    <div v-if="showSkeleton" class="meetings-loading" data-testid="meetings-loading" aria-busy="true">
      <div class="meeting-list-zone">
        <div class="meeting-zone-label"><span>进行中</span><span class="meeting-skeleton-count"></span></div>
        <div class="meeting-grid">
          <div class="meeting-tile meeting-tile-skeleton" aria-hidden="true">
            <span class="meeting-skeleton-line short"></span>
            <span class="meeting-skeleton-line title"></span>
            <span class="meeting-skeleton-line"></span>
            <span class="meeting-skeleton-line medium"></span>
          </div>
        </div>
      </div>
      <div class="meeting-list-zone">
        <div class="meeting-zone-label"><span>已结束</span><span class="meeting-skeleton-count"></span></div>
        <div class="meeting-grid">
          <div v-for="n in 2" :key="n" class="meeting-tile meeting-tile-skeleton" aria-hidden="true">
            <span class="meeting-skeleton-line short"></span>
            <span class="meeting-skeleton-line title"></span>
            <span class="meeting-skeleton-line"></span>
            <span class="meeting-skeleton-line medium"></span>
          </div>
        </div>
      </div>
    </div>

    <ErrorBanner
      v-else-if="loadFailed"
      message="会议加载失败，请重试。"
      :hint="meetings.error"
      :retrying="meetings.loading"
      :on-retry="retry"
      test-id="meetings-error"
    />

    <template v-else>
      <section v-if="pending.length" class="meeting-pending-zone" data-testid="meeting-section-pending">
        <div class="meeting-zone-label"><span>待你确认</span><span>{{ pad2(pending.length) }}</span></div>
        <article
          v-for="meeting in pending"
          :key="meeting.id"
          class="meeting-pending-card"
          data-testid="meeting-request-row"
          :data-meeting-id="meeting.id"
          :data-status="meeting.status"
        >
          <div class="meeting-pending-main">
            <div class="meeting-pending-kicker"><Icon name="meetings" :size="12" /> {{ initiatorLabel(meeting) }}</div>
            <h3>{{ meeting.title }}</h3>
            <p v-if="meeting.agenda">{{ meeting.agenda }}</p>
            <div class="meeting-pending-meta">参会人：{{ pendingInvitees(meeting) }}</div>
          </div>
          <Button variant="solid" size="sm" data-testid="meeting-request-go" :on-click="() => goConfirm(meeting)">去 Leader 房间确认 →</Button>
        </article>
      </section>

      <section class="meeting-list-zone" data-testid="meeting-section-open">
        <div class="meeting-zone-label"><span>进行中</span><span>{{ pad2(openMeetings.length) }}</span></div>
        <div v-if="openMeetings.length" class="meeting-grid">
          <button
            v-for="meeting in openMeetings"
            :key="meeting.id"
            type="button"
            class="meeting-tile is-open"
            data-testid="meeting-row"
            :data-meeting-id="meeting.id"
            :data-status="meeting.status"
            :data-unread="unreadOf(meeting) > 0 ? 'true' : undefined"
            @click="openMeeting(meeting)"
          >
            <span class="meeting-tile-top">
              <span class="meeting-time">{{ meeting.createdAt }}</span>
              <UnreadPill v-if="unreadOf(meeting) > 0" :count="unreadOf(meeting)" test-id="meeting-unread" />
            </span>
            <span class="meeting-tile-title">{{ meeting.title }}</span>
            <span class="meeting-tile-desc">{{ unreadOf(meeting) > 0 ? `${unreadOf(meeting)} 条未读消息` : lastDiscussion(meeting) }}</span>
            <span class="meeting-tile-foot">
              <span class="meeting-people">
                <span v-for="id in meeting.participantIds" :key="id" class="meeting-avatar">
                  <Avatar :name="meetingPersonName(meeting, id)" :seed="id" size="sm" />
                </span>
                <span class="meeting-avatar"><Avatar :name="secretaryName" seed="secretary" size="sm" /></span>
                <span class="meeting-people-names">{{ memberLabel(meeting) }}</span>
              </span>
              <span v-if="projectName(meeting.projectId)" class="meeting-project mono">{{ projectName(meeting.projectId) }}</span>
            </span>
          </button>
        </div>
        <p v-else class="meeting-empty-line">还没有进行中的会议。</p>
      </section>

      <section class="meeting-list-zone" data-testid="meeting-section-closed">
        <div class="meeting-zone-label"><span>已结束</span><span>{{ pad2(closedMeetings.length) }}</span></div>
        <div v-if="closedMeetings.length" class="meeting-grid">
          <button
            v-for="meeting in closedMeetings"
            :key="meeting.id"
            type="button"
            class="meeting-tile is-closed"
            data-testid="meeting-row"
            :data-meeting-id="meeting.id"
            :data-status="meeting.status"
            @click="openMeeting(meeting)"
          >
            <span class="meeting-tile-top"><span class="meeting-time">{{ meeting.closedAt || meeting.createdAt }}</span></span>
            <span class="meeting-tile-title">{{ meeting.title }}</span>
            <span class="meeting-tile-desc">{{ meeting.minutes || '未生成纪要' }}</span>
            <span class="meeting-tile-foot">
              <span class="meeting-people">
                <span v-for="id in meeting.participantIds" :key="id" class="meeting-avatar">
                  <Avatar :name="meetingPersonName(meeting, id)" :seed="id" size="sm" />
                </span>
                <span class="meeting-avatar"><Avatar :name="secretaryName" seed="secretary" size="sm" /></span>
                <span class="meeting-people-names">{{ memberLabel(meeting) }}</span>
              </span>
              <span class="meeting-project mono">只读</span>
            </span>
          </button>
        </div>
        <p v-else class="meeting-empty-line">还没有已结束的会议。</p>
      </section>
    </template>
  </section>
</template>

<style scoped>
.meetings-loading {
  display: block;
}
.meeting-tile-skeleton {
  cursor: default;
  pointer-events: none;
  gap: var(--space-2);
}
.meeting-tile-skeleton:hover {
  border-color: var(--hair);
  background: var(--sheet);
  transform: none;
}
.meeting-skeleton-line {
  display: block;
  height: 11px;
  border-radius: 5px;
  background: var(--sheet-2);
  animation: meeting-skeleton-pulse 1.3s ease-in-out infinite;
}
.meeting-skeleton-line.short {
  width: 24%;
  height: 9px;
}
.meeting-skeleton-line.title {
  width: 52%;
  height: 22px;
  margin: var(--space-1) 0;
}
.meeting-skeleton-line.medium {
  width: 68%;
}
.meeting-skeleton-count {
  display: inline-block;
  width: 18px;
  height: 8px;
  border-radius: 4px;
  background: var(--sheet-2);
  animation: meeting-skeleton-pulse 1.3s ease-in-out infinite;
}
@keyframes meeting-skeleton-pulse {
  0%,
  100% {
    opacity: 0.55;
  }
  50% {
    opacity: 1;
  }
}
@media (prefers-reduced-motion: reduce) {
  .meeting-skeleton-line,
  .meeting-skeleton-count {
    animation: none;
  }
}
</style>
