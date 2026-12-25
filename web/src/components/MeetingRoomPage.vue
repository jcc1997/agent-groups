<script setup lang="ts">
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import { uploadImages } from '../api/images'
import { useRoomDraft } from '../composables/useRoomDraft'
import type { ChatImage } from '../lib/chatImages'
import type { ComposerToken, ComposerTokenSource } from '../lib/composerTokens'
import {
  composeMeetingSource,
  meetingLeaderRoomPath,
  meetingPersonName,
  toViewMeeting,
  toViewMessages,
  type MeetingSource,
  type MeetingViewContext,
} from '../lib/meetingView'
import { routePath } from '../router'
import { useAgentsStore } from '../stores/agents'
import { useEventsStore } from '../stores/events'
import { useMeetingsStore } from '../stores/meetings'
import { useProjectsStore } from '../stores/projects'
import { useRoomsStore } from '../stores/rooms'
import { useCoSStore } from '../stores/cos'
import { useSitesStore } from '../stores/sites'
import { useSkillsStore } from '../stores/skills'
import type {
  BoardViewKind,
  ChatMessage,
  ComposerPayload,
  Meeting,
  PageProps,
} from '../types'
import BoardWorkspace from './BoardWorkspace.vue'
import Icon from './Icon.vue'
import Avatar from './ui/Avatar.vue'
import Button from './ui/Button.vue'
import EmptyState from './ui/EmptyState.vue'
import ErrorBanner from './ui/ErrorBanner.vue'
import PageHeader from './ui/PageHeader.vue'
import Tabs from './ui/Tabs.vue'
import Tag from './ui/Tag.vue'

/**
 * Global meeting room (`/meetings/:meetingId`, mobile panel `/chat`).
 *
 * Real data path:
 *   meetings.loadOne(meetingId) → detail (roomId / participants / issueId)
 *   → rooms.loadRoom(roomId) + rooms.loadMessages(roomId) → timeline
 *   → rooms.sendText / rooms.retry; meeting close via meetings.close;
 *   sites are never written here — the topbar / room head / closed banner only
 *   read the sites store, which refreshes through SSE `site.changed`.
 *
 * `meeting_request` cards and their confirm/defer flow live in the Leader room
 * (C slice); this page only consumes the resulting `open` meeting and
 * `meetings.store` updates. `/meetings/:meetingId` takes the meeting id (not
 * the room id); the room id is read from the meeting detail.
 */
const props = defineProps<PageProps>()

const meetings = useMeetingsStore()
const rooms = useRoomsStore()
const sites = useSitesStore()
const agents = useAgentsStore()
const projects = useProjectsStore()
const cos = useCoSStore()
const skills = useSkillsStore()
const events = useEventsStore()

const meetingId = computed(() => (props.route.name === 'meeting' ? props.route.meetingId : ''))
const boardView = computed<BoardViewKind>(() =>
  props.route.name === 'meeting' ? props.route.boardView || 'board' : 'board',
)

/* -------------------------------------------------------------------------- */
/* Meeting detail (store + SSE), participants and real names                    */
/* -------------------------------------------------------------------------- */

const loading = ref(false)
const loadError = ref<{ kind: 'missing' | 'forbidden' | 'error'; message: string } | null>(null)
let loadSeq = 0

const rawMeeting = computed<MeetingSource | undefined>(() => {
  const id = meetingId.value
  if (!id) return undefined
  return composeMeetingSource(meetings.details[id] as MeetingSource | undefined, meetings.byId.get(id))
})

const viewCtx = computed<MeetingViewContext>(() => ({
  agentName: (id: string) => agents.byId.get(id)?.name,
  cosId: cos.agent?.id,
  cosName: cos.name || undefined,
}))

const meeting = computed<Meeting | undefined>(() =>
  rawMeeting.value ? toViewMeeting(rawMeeting.value, viewCtx.value) : undefined,
)

function participantByRole(role: string): { agentId: string; name?: string } | undefined {
  return (meeting.value?.participants ?? []).find((participant) => participant.role === role)
}

const cosId = computed(
  () => cos.agent?.id || participantByRole('cos')?.agentId || '',
)
const cosName = computed(
  () => cos.name || participantByRole('cos')?.name || 'CoS',
)

const roomId = computed(() => rawMeeting.value?.roomId || '')
const room = computed(() => (roomId.value ? rooms.roomsById[roomId.value] : undefined))
const closed = computed(
  () => meeting.value?.status === 'closed' || room.value?.status === 'closed',
)
const isOpen = computed(() => meeting.value?.status === 'open' && !closed.value)

function classifyLoadError(message: string): 'missing' | 'forbidden' | 'error' {
  const text = (message || '').toLowerCase()
  if (text.includes('not found') || text.includes('不存在') || text.includes('找不到') || text.includes('not_found')) {
    return 'missing'
  }
  if (text.includes('forbidden') || text.includes('无权') || text.includes('permission') || text.includes('member')) {
    return 'forbidden'
  }
  return 'error'
}

const loadState = computed<
  'loading' | 'missing' | 'forbidden' | 'error' | 'requested' | 'unavailable' | 'ready'
>(() => {
  const current = meeting.value
  if (!current) {
    if (loading.value || !loadError.value) return 'loading'
    return loadError.value.kind
  }
  if (current.status === 'cancelled') return 'missing'
  if (current.status === 'requested') return 'requested'
  if (!current.roomId) return 'unavailable'
  return 'ready'
})

async function loadMeeting(force = false): Promise<void> {
  const id = meetingId.value
  if (!id) return
  const seq = ++loadSeq
  loading.value = true
  loadError.value = null
  try {
    const detail = await meetings.loadOne(id, force)
    if (seq !== loadSeq) return
    if (!detail) {
      const message = meetings.detailError[id] || '会议加载失败，请重试。'
      loadError.value = { kind: classifyLoadError(message), message }
    }
  } finally {
    if (seq === loadSeq) loading.value = false
  }
}

/* -------------------------------------------------------------------------- */
/* Room + timeline (rooms store / real API)                                     */
/* -------------------------------------------------------------------------- */

const chatLoading = ref(false)
let roomSeq = 0

const viewMessages = computed<ChatMessage[]>(() => {
  const id = roomId.value
  if (!id) return []
  return toViewMessages(rooms.messagesOf(id), viewCtx.value)
})
const messages = computed<ChatMessage[]>(() => viewMessages.value)
const messagesLoading = computed(
  () => chatLoading.value || Boolean(roomId.value && rooms.loadingMessages[roomId.value]),
)
const chatError = computed(() => {
  const id = roomId.value
  if (!id) return ''
  return rooms.roomError[id] || rooms.messagesError[id] || ''
})
// The room opens on its newest window; older history stays reachable instead
// of being silently truncated (the store backfills forward from seq 0).
const hasEarlierMessages = computed(() => (roomId.value ? rooms.hasEarlierMessages(roomId.value) : false))
const loadingEarlier = computed(() => Boolean(roomId.value && rooms.loadingEarlier[roomId.value]))
async function loadEarlierMessages(): Promise<void> {
  const id = roomId.value
  if (id) await rooms.loadEarlier(id)
}

async function loadRoomAndMessages(showSkeleton = true): Promise<void> {
  const id = roomId.value
  if (!id) return
  const seq = ++roomSeq
  if (showSkeleton) chatLoading.value = true
  try {
    await Promise.allSettled([rooms.loadRoom(id), rooms.loadMessages(id)])
  } finally {
    if (seq === roomSeq) chatLoading.value = false
  }
}

function retryRoom(): void {
  void loadRoomAndMessages(true)
}

/* -------------------------------------------------------------------------- */
/* Project / issue (header + board)                                       */
/* -------------------------------------------------------------------------- */

const issueId = computed(() => meeting.value?.issueId || '')
const discussionOnly = computed(() => !issueId.value)
const issueDetail = computed(() => {
  const id = issueId.value
  return id ? projects.issueDetails[id]?.issue : undefined
})
const boardTitle = computed(() => issueDetail.value?.title || '')
const projectId = computed(
  () => meeting.value?.projectId || issueDetail.value?.projectId || '',
)
const projectName = computed(() => {
  const id = projectId.value
  if (!id) return ''
  return projects.projects.find((project) => project.id === id)?.name || projects.details[id]?.project.name || ''
})

/* -------------------------------------------------------------------------- */
/* Members / mention candidates / skills                                        */
/* -------------------------------------------------------------------------- */

interface InvitedMember {
  id: string
  name: string
  role: string
}

const invitedMembers = computed<InvitedMember[]>(() => {
  const current = meeting.value
  if (!current) return []
  const byId = new Map((current.participants ?? []).map((participant) => [participant.agentId, participant]))
  return current.participantIds.map((id) => ({
    id,
    name: meetingPersonName(current, id) || agents.byId.get(id)?.name || id,
    role: byId.get(id)?.role || 'leader',
  }))
})
const participantNames = computed(() => invitedMembers.value.map((member) => member.name))
const memberSummary = computed(() => {
  const names = participantNames.value
  const cosLabel = cosName.value
  return names.length ? `你、${names.join('、')} + ${cosLabel}` : `你 + ${cosLabel}`
})

/** @ candidates = current meeting members (invited leaders/niuma + CoS; no self/duplicates). */
const mentionSources = computed<ComposerTokenSource[]>(() => {
  const items: ComposerToken[] = []
  const seen = new Set<string>()
  for (const member of invitedMembers.value) {
    if (!member.id || member.id === 'boss' || seen.has(member.id)) continue
    seen.add(member.id)
    items.push({
      type: 'mention',
      id: member.id,
      label: member.name,
      description: member.role === 'niuma' ? 'Niuma' : 'Leader',
    })
  }
  const cosAgentId = cosId.value
  if (cosAgentId && !seen.has(cosAgentId)) {
    seen.add(cosAgentId)
    items.push({ type: 'mention', id: cosAgentId, label: 'CoS', description: '助理 / 文书' })
  }
  return items.length ? [{ type: 'mention', label: '成员', items }] : []
})

/** /skill candidates = union of the meeting participants' + cos's selected skills. */
const meetingSkillIds = computed<string[]>(() => {
  const ids = new Set<string>()
  for (const member of invitedMembers.value) {
    for (const skillId of agents.byId.get(member.id)?.effectiveConfig?.skills ?? []) ids.add(skillId)
  }
  for (const skillId of cos.skills ?? []) ids.add(skillId)
  return [...ids]
})
const skillOptions = computed(() =>
  skills.skills.map((skill) => ({
    id: skill.id,
    name: skill.name,
    description: skill.description,
    enabled: skill.enabled,
  })),
)

/* -------------------------------------------------------------------------- */
/* Header / closed banner / site (read-only from stores)                        */
/* -------------------------------------------------------------------------- */

const headerSub = computed(() => {
  const current = meeting.value
  if (!current) return ''
  const created = current.createdAt ? `创建于 ${current.createdAt}` : ''
  const ended =
    (current.status === 'closed' || closed.value) && current.closedAt
      ? `结束于 ${current.closedAt}`
      : ''
  return [created, ended].filter(Boolean).join(' · ')
})

const bossWasInRoom = ref(false)
watch(
  [isOpen, () => sites.bossSiteId, roomId],
  ([open, bossSite, currentRoom]) => {
    if (open && currentRoom && bossSite === currentRoom) bossWasInRoom.value = true
  },
  { immediate: true },
)

/**
 * Only when the boss was actually in this meeting room (observed through the
 * sites store) and the sites store has since moved away from this room do we
 * show where the site went back to. The site itself is never written locally.
 */
const closedSiteNote = computed(() => {
  if (!closed.value || !bossWasInRoom.value) return ''
  const currentSite = sites.bossSiteId
  if (!currentSite || currentSite === roomId.value) return ''
  const label = sites.bossSiteLabel
  return label ? `你的 site 已回到 ${label}` : ''
})

/* -------------------------------------------------------------------------- */
/* Draft persistence (per room)                                                 */
/* -------------------------------------------------------------------------- */

const {
  draft,
  draftKey,
  updateDraftHtml,
  updateDraft: updateDraftState,
  clearDraft,
} = useRoomDraft(() => roomId.value || `meeting:${meetingId.value}`)
function updateDraft(value: string): void {
  updateDraftHtml(value)
}

/* -------------------------------------------------------------------------- */
/* Send / retry                                                                 */
/* -------------------------------------------------------------------------- */

const sendError = ref('')

async function send(payload: ComposerPayload): Promise<string | null> {
  const id = roomId.value
  if (!id || closed.value) return '房间不可用。'
  const text = payload.text.trim()
  if (!text && !payload.images.length && !payload.imageRefs?.length && !payload.reference) {
    return '消息不能为空。'
  }
  sendError.value = ''
  const images: ChatImage[] = [...(payload.imageRefs ?? [])]
  if (payload.images.length) {
    const uploaded = await uploadImages(payload.images)
    if (uploaded.error) {
      // Pre-send failure: keep the composer/draft content for another try.
      sendError.value = uploaded.error
      updateDraftHtml(payload.html || payload.text)
      return uploaded.error
    }
    images.push(...uploaded.images)
  }
  const mentions = (payload.mentions || []).filter((agentId) => agentId && agentId !== 'boss')
  const options: { mentions?: string[]; images?: ChatImage[]; reference?: typeof payload.reference } = {}
  if (mentions.length) options.mentions = mentions
  if (images.length) options.images = images
  if (payload.reference) options.reference = payload.reference
  await rooms.sendText(id, text, options)
  // Once sendText has run, any failure is already a failed optimistic message
  // in the conversation (reason + retry/delete). Clear the composer/draft so
  // the same content is not sent twice; pre-send/upload errors above return
  // their error string and keep the input.
  clearDraft()
  return null
}

async function retrySend(localId: string): Promise<void> {
  const id = roomId.value
  if (!id) return
  sendError.value = ''
  const result = await rooms.retry(id, localId)
  if (result) sendError.value = result
}

function deleteMessage(localId: string): void {
  const id = roomId.value
  if (id) rooms.deleteLocal(id, localId)
}

/* -------------------------------------------------------------------------- */
/* Navigation / mobile panel / close confirm                                    */
/* -------------------------------------------------------------------------- */

function backToList(): void {
  props.onNavigate(routePath({ name: 'meetings' }))
}

function setView(id: string): void {
  if (!meetingId.value) return
  props.onNavigate(routePath({ name: 'meeting', meetingId: meetingId.value, boardView: id as BoardViewKind }))
}

function goConfirmLeaderRoom(): void {
  const path = meeting.value ? meetingLeaderRoomPath(meeting.value, cosId.value) : null
  props.onNavigate(path || routePath({ name: 'meetings' }))
}

const confirmingClose = ref(false)
const closing = ref(false)
const closeError = ref('')

function focusCloseControl(testId: 'meeting-close-cancel' | 'meeting-close-submit'): void {
  void nextTick(() => {
    document.querySelector<HTMLElement>(`[data-testid="${testId}"]`)?.focus()
  })
}

function openCloseConfirm(): void {
  if (!isOpen.value || closing.value) return
  closeError.value = ''
  if (sites.bossSiteId === roomId.value) bossWasInRoom.value = true
  confirmingClose.value = true
  focusCloseControl('meeting-close-cancel')
}

function cancelClose(): void {
  if (closing.value) return
  confirmingClose.value = false
  closeError.value = ''
}

async function confirmClose(): Promise<void> {
  const id = meetingId.value
  if (!id || closing.value) return
  if (sites.bossSiteId === roomId.value) bossWasInRoom.value = true
  closing.value = true
  closeError.value = ''
  const { error } = await meetings.close(id)
  if (error) {
    closing.value = false
    closeError.value = error
    focusCloseControl('meeting-close-submit')
    return
  }
  closing.value = false
  confirmingClose.value = false
  // Refresh the closed room / meeting detail; site changes arrive via SSE site.changed.
  if (roomId.value) void rooms.loadRoom(roomId.value)
  await meetings.loadOne(id, true)
}

/* -------------------------------------------------------------------------- */
/* Lifecycle / real-time refresh                                                */
/* -------------------------------------------------------------------------- */

watch(
  meetingId,
  (id) => {
    loadSeq += 1
    roomSeq += 1
    chatLoading.value = false
    confirmingClose.value = false
    closing.value = false
    closeError.value = ''
    sendError.value = ''
    bossWasInRoom.value = false
    loadError.value = null
    if (id) void loadMeeting(true)
  },
  { immediate: true },
)

watch(
  roomId,
  (id) => {
    if (!id) {
      chatLoading.value = false
      return
    }
    void loadRoomAndMessages(true)
  },
  { immediate: true },
)

watch(
  issueId,
  (id) => {
    if (id) void projects.loadIssue(id)
  },
  { immediate: true },
)

// SSE reconnect catch-up (events store bumps resyncEpoch after a gap).
watch(
  () => events.resyncEpoch,
  () => {
    if (!meetingId.value) return
    void loadMeeting(true)
    if (roomId.value) {
      void rooms.loadRoom(roomId.value)
      void rooms.syncMessages(roomId.value)
    }
  },
)

onMounted(() => {
  void meetings.load()
  void agents.load()
  void sites.load()
  void projects.loadProjects()
  void cos.load()
  void skills.load()
})
</script>

<template>
  <section
    class="leader-page meeting-page"
    data-testid="meeting-page"
    :data-state="loadState"
    :data-meeting-id="meetingId"
  >
    <!-- Loading: header skeleton + content skeleton (never flashes empty state) -->
    <template v-if="loadState === 'loading'">
      <PageHeader v-if="!props.mobile" title="会议" />
      <div class="meeting-page-skeleton" aria-hidden="true">
        <div class="meeting-skeleton-title"></div>
        <div class="meeting-skeleton-sub"></div>
        <div class="meeting-skeleton-block"></div>
        <div class="meeting-skeleton-block tall"></div>
      </div>
    </template>

    <!-- Not found (invalid id / cancelled request) -->
    <template v-else-if="loadState === 'missing'">
      <PageHeader v-if="!props.mobile" title="会议" />
      <div class="meeting-state">
        <EmptyState title="找不到这场会议" data-testid="meeting-missing">
          <Button :on-click="backToList">返回会议列表</Button>
        </EmptyState>
      </div>
    </template>

    <!-- Forbidden / non-member defence -->
    <template v-else-if="loadState === 'forbidden'">
      <PageHeader v-if="!props.mobile" title="会议" />
      <div class="meeting-state">
        <EmptyState title="无权查看该会议" data-testid="meeting-forbidden">
          <Button :on-click="backToList">返回会议列表</Button>
        </EmptyState>
      </div>
    </template>

    <!-- Meeting detail failed to load -->
    <template v-else-if="loadState === 'error'">
      <PageHeader v-if="!props.mobile" title="会议" />
      <div class="meeting-state">
        <ErrorBanner
          message="会议加载失败，请重试。"
          :hint="loadError?.message"
          :retrying="loading"
          :on-retry="() => loadMeeting(true)"
          test-id="meeting-load-error"
        />
        <div class="meeting-state-actions">
          <Button :on-click="backToList">返回会议列表</Button>
        </div>
      </div>
    </template>

    <!-- Requested (not confirmed yet): never enters a room, no room/composer -->
    <template v-else-if="meeting && loadState === 'requested'">
      <PageHeader v-if="!props.mobile" :title="meeting.title || '会议'" :sub="headerSub" />
      <div class="meeting-state" data-testid="meeting-requested">
        <EmptyState title="这场会议还在等待确认">
          <Button variant="solid" data-testid="meeting-requested-go" :on-click="goConfirmLeaderRoom">去 Leader 房间确认 →</Button>
          <Button :on-click="backToList">返回会议列表</Button>
        </EmptyState>
      </div>
    </template>

    <!-- Open/closed meeting without a roomId: never guess a room, show retry -->
    <template v-else-if="meeting && loadState === 'unavailable'">
      <PageHeader v-if="!props.mobile" :title="meeting.title || '会议'" :sub="headerSub" />
      <div class="meeting-state">
        <ErrorBanner
          message="会议加载失败，请重试。"
          :retrying="loading"
          :on-retry="() => loadMeeting(true)"
          test-id="meeting-load-error"
        />
        <div class="meeting-state-actions">
          <Button :on-click="backToList">返回会议列表</Button>
        </div>
      </div>
    </template>

    <!-- Open / closed meeting room -->
    <template v-else-if="meeting">
      <PageHeader v-if="!props.mobile" :title="meeting.title || '会议'" :sub="headerSub">
        <template #actions>
          <Button variant="quiet" :on-click="backToList">← 会议列表</Button>
          <Button
            v-if="isOpen"
            data-testid="meeting-close"
            :disabled="closing"
            :on-click="openCloseConfirm"
          >结束会议</Button>
        </template>
      </PageHeader>

      <!-- Inline confirm: consequences only, no minutes gate. -->
      <div
        v-if="confirmingClose && isOpen"
        class="meeting-close-confirm"
        role="alertdialog"
        aria-label="确认结束会议"
        data-testid="meeting-close-confirm"
        @keydown.esc.stop.prevent="cancelClose"
      >
        <div class="meeting-close-copy">
          <b>结束会议？</b>
          <span>结束后成员回到会前所在房间；会议记录保留为只读。</span>
          <p v-if="closeError" class="meeting-close-error" role="alert" data-testid="meeting-close-error">
            结束会议失败，请重试。<span v-if="closeError !== '结束会议失败，请重试。'" class="meeting-close-error-detail">{{ closeError }}</span>
          </p>
        </div>
        <div class="meeting-close-actions">
          <Button
            size="sm"
            variant="quiet"
            data-testid="meeting-close-cancel"
            :disabled="closing"
            :on-click="cancelClose"
          >取消</Button>
          <Button
            size="sm"
            variant="solid"
            data-testid="meeting-close-submit"
            :loading="closing"
            :on-click="confirmClose"
          >确认结束</Button>
        </div>
      </div>

      <section
        class="room meeting-room-host"
        data-testid="meeting-room"
        :data-room-id="roomId"
        :data-room-status="closed ? 'closed' : 'open'"
      >
        <header class="room-head meeting-room-head">
          <div class="room-head-inner">
            <div class="meeting-room-top">
              <div class="meeting-participants" aria-label="会议成员">
                <span class="meeting-avatar"><Avatar name="你" seed="你" size="sm" /></span>
                <span v-for="member in invitedMembers" :key="member.id" class="meeting-avatar">
                  <Avatar :name="member.name" :seed="member.id" size="sm" />
                </span>
                <span class="meeting-avatar"><Avatar :name="cosName" seed="cos" size="sm" /></span>
                <span class="meeting-participant-copy">
                  <b>{{ memberSummary }}</b>
                  <span v-if="projectName">{{ projectName }}</span>
                </span>
              </div>
              <div class="meeting-room-side">
                <Tag v-if="discussionOnly">无关联 issue · 仅讨论</Tag>
                <Tag v-if="isOpen" alert>进行中</Tag>
                <span class="meeting-room-site mono"><Icon name="site" :size="12" /> {{ sites.bossSiteText }}</span>
                <Button
                  v-if="props.mobile && isOpen"
                  size="sm"
                  data-testid="meeting-close"
                  :disabled="closing"
                  :on-click="openCloseConfirm"
                >结束会议</Button>
              </div>
            </div>
            <div v-if="props.mobile && !discussionOnly" class="meeting-room-tabs">
              <Tabs
                :items="[{ id: 'board', label: '白板' }, { id: 'chat', label: '讨论' }]"
                :model-value="boardView"
                :on-select="setView"
              />
            </div>
          </div>
        </header>

        <div v-if="closed" class="meeting-closed-banner" data-testid="meeting-closed" role="status">
          <span class="meeting-closed-title"><span class="dot closed"></span>已结束 · 只读</span>
          <span class="meeting-closed-summary">{{ meeting.minutes || '未生成纪要' }}</span>
          <span v-if="closedSiteNote" class="meeting-closed-site mono">{{ closedSiteNote }}</span>
        </div>

        <div class="room-body meeting-room-body">
          <div class="room-inner">
            <BoardWorkspace
              :issue-id="issueId || undefined"
              :board-title="boardTitle"
              :room-id="roomId"
              :view="boardView"
              :readonly="closed"
              :discussion-only="discussionOnly"
              :messages="messages"
              :messages-loading="messagesLoading"
              :messages-error="chatError"
              :on-retry-messages="retryRoom"
              :draft="draft.html"
              :initial-images="draft.images"
              :initial-reference="draft.reference"
              :draft-key="draftKey"
              :on-update-draft="updateDraft"
              :on-draft-change="updateDraftState"
              :on-send="send"
              :on-delete-send="deleteMessage"
              :token-sources="mentionSources"
              :skill-ids="meetingSkillIds"
              :skill-options="skillOptions"
              :on-retry-send="retrySend"
              :send-error="sendError"
              :has-earlier="hasEarlierMessages"
              :loading-earlier="loadingEarlier"
              :on-load-earlier="loadEarlierMessages"
            />
          </div>
        </div>
      </section>
    </template>
  </section>
</template>

<style scoped>
.meeting-state {
  display: grid;
  gap: var(--space-3);
  margin-top: var(--space-2);
}
.meeting-state-actions {
  display: flex;
  gap: var(--space-2);
}
.meeting-close-copy {
  min-width: 0;
}
.meeting-close-error {
  margin: var(--space-1-5) 0 0;
  font-size: 10.5px;
  line-height: 1.5;
  color: var(--red);
}
.meeting-close-error-detail {
  margin-left: var(--space-1);
  color: var(--muted);
  font-size: 10px;
  overflow-wrap: anywhere;
}
.meeting-page-skeleton {
  display: grid;
  gap: var(--space-2-5);
}
.meeting-skeleton-title,
.meeting-skeleton-sub,
.meeting-skeleton-block {
  border-radius: 8px;
  background: var(--sheet-2);
  animation: meeting-page-pulse 1.3s ease-in-out infinite;
}
.meeting-skeleton-title {
  width: 32%;
  height: 34px;
}
.meeting-skeleton-sub {
  width: 18%;
  height: 10px;
  margin-bottom: var(--space-2);
}
.meeting-skeleton-block {
  height: 120px;
}
.meeting-skeleton-block.tall {
  height: 280px;
}
@keyframes meeting-page-pulse {
  0%,
  100% {
    opacity: 0.55;
  }
  50% {
    opacity: 1;
  }
}
@media (prefers-reduced-motion: reduce) {
  .meeting-skeleton-title,
  .meeting-skeleton-sub,
  .meeting-skeleton-block {
    animation: none;
  }
}
</style>
