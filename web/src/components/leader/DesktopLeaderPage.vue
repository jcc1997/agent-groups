<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import type { PageProps } from '../../types'
import type { ReferenceCard } from '../../lib/referenceCards'
import { consumeListFocusPending, markListFocusPending } from '../../lib/listFocusIntent'
import { useLeaderRoom } from '../../composables/useLeaderRoom'
import { useChatScroll } from '../../composables/useChatScroll'
import { useViewport } from '../../composables/useViewport'
import { leaderPresence } from '../../lib/leader'
import {
  bossSiteKind,
  buildLeaderViews,
  buildCoSView,
  isArchivedAgent,
  leaderSiteKinds,
  nodeMetaFor,
  resolveActiveLeaderId,
  cosLatestText,
  cosPresence,
  type LeaderMessage,
  type LeaderView,
} from '../../lib/leaderView'
import { errorMessage } from '../../api/client'
import { listNodes, type ExecutionNode } from '../../api/nodes'
import { roomMemberId, roomMemberIds, roomMemberRole } from '../../api/rooms'
import type { Room } from '../../api/types'
import { roomListKind, type RoomListRow } from '../../lib/roomList'
import { hashTargetId, routePath } from '../../router'
import { usePageSettled } from '../../lib/pageSettled'
import { scrollElementIntoView } from '../../lib/hashScroll'
import { useAgentsStore } from '../../stores/agents'
import { useEventsStore } from '../../stores/events'
import { useMeetingsStore } from '../../stores/meetings'
import { useMetaStore } from '../../stores/meta'
import { useRoomsStore } from '../../stores/rooms'
import { useCoSStore } from '../../stores/cos'
import { useSitesStore } from '../../stores/sites'
import { useSkillsStore } from '../../stores/skills'
import { useUiStore } from '../../stores/ui'
import Button from '../ui/Button.vue'
import Composer from '../ui/Composer.vue'
import EmptyState from '../ui/EmptyState.vue'
import ErrorBanner from '../ui/ErrorBanner.vue'
import Icon from '../Icon.vue'
import IconButton from '../ui/IconButton.vue'
import MessageBubble from '../ui/MessageBubble.vue'
import MessageCard from '../MessageCard.vue'
import PageHeader from '../ui/PageHeader.vue'
import SplitLayout from '../ui/SplitLayout.vue'
import ThreadPanel from '../ui/ThreadPanel.vue'
import AcceptanceCard from '../room/AcceptanceCard.vue'
import RoomActivityLine from '../room/RoomActivityLine.vue'
import LeaderConfig from '../LeaderConfig.vue'
import CreateLeaderDialog from './CreateLeaderDialog.vue'
import DesktopLeaderIndex from './DesktopLeaderIndex.vue'

// `forceFull` is the module-7 hook: when CoS Chat is expanded, pass true to
// occupy the room conversation area with the thread panel even on wide screens.
const props = withDefaults(defineProps<PageProps & { forceFull?: boolean }>(), {
  forceFull: false,
})

const agents = useAgentsStore()
const rooms = useRoomsStore()
const sites = useSitesStore()
const cosStore = useCoSStore()
const skills = useSkillsStore()
const meetings = useMeetingsStore()
const metaStore = useMetaStore()
const events = useEventsStore()
const ui = useUiStore()

const { width, size: viewportSize } = useViewport()
/** 721–900 is a compact page stack: the list page OR the room page, never both. */
const isCompact = computed(() => width.value > 720 && width.value <= 900)
/** Thread panel occupies the conversation area at <= 720px (or via forceFull). */
const THREAD_FULLSCREEN_MAX_WIDTH = 720

/* --------------------------------- data --------------------------------- */

const nodes = ref<ExecutionNode[]>([])
const pageLoaded = ref(false)
const pageError = ref('')
const showCreate = ref(false)
const createError = ref('')
const creating = ref(false)
/** Archived leaders are hidden by default; the index header toggles them in. */
const showArchived = ref(false)

const archivedLeaderCount = computed(
  () =>
    agents.agents.filter(
      (agent) => agent.role !== 'niuma' && agent.role !== 'cos' && isArchivedAgent(agent),
    ).length,
)

const directRoomIds = computed<Record<string, string>>(() => {
  const directIds: Record<string, string> = {}
  for (const agent of agents.agents) {
    if (agent.role === 'niuma' || agent.role === 'cos') continue
    const direct = rooms.roomsOf(agent.id).find((room) => room.kind === 'leader' || room.kind === 'direct')
    if (direct) directIds[agent.id] = direct.id
  }
  return directIds
})

/** All known room summaries (leader + team rooms) for the list and route resolution. */
const roomList = computed<Room[]>(() => Object.values(rooms.roomsById))

/**
 * Every leader, archived included. The detail pane resolves from this list so a
 * routed leader stays reachable even when the rows hide it (archived filter).
 */
const allLeaders = computed<LeaderView[]>(() =>
  buildLeaderViews(agents.agents, nodes.value, directRoomIds.value, { includeArchived: true }),
)

/** Row list: archived leaders follow the header toggle (hidden by default). */
const leaders = computed<LeaderView[]>(() =>
  buildLeaderViews(agents.agents, nodes.value, directRoomIds.value, {
    includeArchived: showArchived.value,
  }),
)

const cosView = computed(() => buildCoSView(cosStore.info, []))
const cosNode = computed(() => nodeMetaFor(nodes.value, cosView.value?.nodeId))
const leaderSites = computed(() => leaderSiteKinds(sites.sites))
const cosUnread = computed(() => (cosView.value?.unreadCount ?? 0) > 0)
const cosPresenceValue = computed(() =>
  cosPresence(cosView.value?.status, bossSiteKind(sites.sites)),
)
const cosLatest = computed(() => cosLatestText(cosView.value))

async function loadNodes(): Promise<void> {
  try {
    nodes.value = await listNodes()
  } catch {
    // Node labels degrade to the raw nodeId / 未分配; this is not a page error.
  }
}

async function loadData(force = false): Promise<void> {
  pageError.value = ''
  try {
    await Promise.allSettled([
      agents.load(force),
      metaStore.load(),
      sites.load(),
      cosStore.load(),
      skills.load(true),
      meetings.load(),
    ])
    if (agents.error) pageError.value = agents.error
    // Preload all room summaries (T7: leader + team rooms with latestMessage
    // and members) and per-leader rooms so the list and /rooms/{room} resolve.
    const list = buildLeaderViews(agents.agents, nodes.value, {}, { includeArchived: true })
    await Promise.allSettled([
      rooms.loadAllRooms(force),
      ...list.map((item) => rooms.loadAgentRooms(item.id, force)),
    ])
    pageLoaded.value = true
  } catch (cause) {
    pageError.value = errorMessage(cause)
  }
}

watch(
  () => events.resyncEpoch,
  () => {
    if (!events.resyncEpoch) return
    // useLeaderRoom appends after the highest loaded seq on reconnect; don't
    // force-reload the page/room window here.
    void loadNodes()
  },
)

/* ----------------------------- route / panes ---------------------------- */

/** Leader id derived from a room summary: member role=leader, direct/team match. */
function roomLeaderId(room: Room | undefined): string {
  if (!room) return ''
  for (const member of room.members ?? []) {
    if (roomMemberRole(member) === 'leader') {
      const id = roomMemberId(member)
      if (id) return id
    }
  }
  if (room.agentId && allLeaders.value.some((item) => item.id === room.agentId)) return room.agentId
  const byDirect = allLeaders.value.find((item) => item.directRoomId === room.id)
  if (byDirect) return byDirect.id
  const memberIds = roomMemberIds(room)
  const byMember = allLeaders.value.find((item) => memberIds.includes(item.id))
  if (byMember) return byMember.id
  const byAgentRooms = allLeaders.value.find((item) =>
    (rooms.roomIdsByAgent[item.id] ?? []).includes(room.id),
  )
  if (byAgentRooms) return byAgentRooms.id
  return room.agentId ?? ''
}

const routeRoom = computed<Room | undefined>(() =>
  props.route.name === 'leader' ? rooms.roomsById[props.route.leaderId] : undefined,
)
const routeRoomListed = computed(() => {
  const room = routeRoom.value
  return room && roomListKind(room) ? room.id : ''
})
// /rooms/{roomId} resolves a leader/team room to its leader; legacy
// /rooms/{leaderId} links still map to that leader's Leader room.
const routeLeaderId = computed(() => {
  if (props.route.name === 'leader-config') return props.route.leaderId
  if (props.route.name !== 'leader') return ''
  const segment = props.route.leaderId
  if (!segment) return ''
  if (routeRoomListed.value) return roomLeaderId(routeRoom.value) || segment
  if (agents.byId.get(segment)?.role === 'leader') return segment
  const directLeader = Object.entries(directRoomIds.value).find(([, roomId]) => roomId === segment)
  if (directLeader) return directLeader[0]
  const roomMatch = allLeaders.value.find((item) => item.directRoomId === segment)
  if (roomMatch) return roomMatch.id
  return segment
})
const activeId = ref(routeLeaderId.value || '')
const paneMode = ref<'closed' | 'narrow' | 'open'>(
  routeLeaderId.value ? 'open' : activeId.value ? 'narrow' : 'closed',
)
const roomRoute = computed(() => props.route.name === 'leader' || props.route.name === 'leader-config')
const viewState = computed<'closed' | 'narrow' | 'open'>(() => {
  if (isCompact.value) return roomRoute.value ? 'open' : 'closed'
  return paneMode.value
})
const compactRoom = computed(() => isCompact.value && roomRoute.value)
// The route wins over the local selection: a deep link or an archive refresh
// must never make the open leader unresolvable.
const selectedId = computed(() => routeLeaderId.value || activeId.value)
const leader = computed<LeaderView | undefined>(() =>
  allLeaders.value.find((item) => item.id === selectedId.value),
)
const activeRoomId = computed(() => {
  if (routeRoomListed.value) return routeRoomListed.value
  return leader.value?.directRoomId || allLeaders.value.find((item) => item.id === activeId.value)?.directRoomId || ''
})
const paneOpen = computed(() => viewState.value !== 'closed')
const paneState = computed<'closed' | 'narrow' | 'open'>(() =>
  leader.value ? viewState.value : roomRoute.value ? 'open' : 'closed',
)

watch(
  leaders,
  (list) => {
    const next = resolveActiveLeaderId(list, activeId.value, routeLeaderId.value)
    if (next === activeId.value) return
    activeId.value = next
    if (!routeLeaderId.value && next && paneMode.value === 'closed' && !isCompact.value) {
      paneMode.value = 'narrow'
    }
  },
  { immediate: true },
)

watch(routeLeaderId, (id) => {
  if (id) activeId.value = id
})

watch(
  () => props.route,
  (next) => {
    if (next.name === 'leader' || next.name === 'leader-config') {
      activeId.value = routeLeaderId.value || next.leaderId
      const pending = consumeListFocusPending()
      paneMode.value = isCompact.value ? 'open' : pending ? 'narrow' : 'open'
    } else if (next.name === 'leaders') {
      // Desktop keeps the selected room as a narrow pane while the list regains focus.
      paneMode.value = activeId.value ? 'narrow' : 'closed'
    }
  },
)

onMounted(() => {
  void loadData()
  void loadNodes()
  if (consumeListFocusPending()) {
    paneMode.value = 'narrow'
    return
  }
  if (props.route.name === 'leader' || props.route.name === 'leader-config') paneMode.value = 'open'
})

function focusList(): void {
  if (isCompact.value || paneMode.value !== 'open') return
  paneMode.value = 'narrow'
}
function onListPointerDown(): void {
  if (isCompact.value || paneMode.value !== 'open') return
  paneMode.value = 'narrow'
}
function clickIndex(event: MouseEvent): void {
  if (isCompact.value || paneMode.value !== 'open') return
  const target = event.target as HTMLElement | null
  if (target?.closest('.leader-row')) return
  paneMode.value = 'narrow'
}
function focusRoom(): void {
  if (paneMode.value === 'closed') return
  paneMode.value = 'open'
  if (props.route.name === 'leaders' && activeRoomId.value) {
    props.onNavigate(routePath({ name: 'leader', leaderId: activeRoomId.value, room: 'direct' }))
  }
}
function selectRoom(row: RoomListRow): void {
  activeId.value = row.leaderId
  if (isCompact.value) {
    if (props.route.name === 'leader' && props.route.leaderId === row.roomId) return
    props.onNavigate(routePath({ name: 'leader', leaderId: row.roomId, room: 'direct' }))
    return
  }
  // Selecting from the list keeps the list focused (narrow); the URL follows
  // the selected room id so reload / back-forward stay on that room.
  paneMode.value = 'narrow'
  if (props.route.name === 'leader' && props.route.leaderId === row.roomId) return
  markListFocusPending()
  props.onNavigate(routePath({ name: 'leader', leaderId: row.roomId, room: 'direct' }))
}
function openAgentInfo(leaderId: string): void {
  if (!leaderId) return
  props.onNavigate(routePath({ name: 'leader-config', leaderId }))
}
function backToList(): void {
  props.onNavigate(routePath({ name: 'leaders' }))
}

/* ------------------------------- leader room ----------------------------- */

const {
  isConfig,
  currentRoomId,
  currentRoom,
  currentMessages,
  threadRoot,
  threadReplies,
  threadMissingId,
  threadFocusReplyId,
  threadOpen,
  threadDraftKey,
  threadDraft,
  threadSummaryFor,
  startThread,
  cancelThread,
  repliesFor,
  updateThreadDraftHtml,
  updateThreadDraft,
  draft,
  updateDraft,
  updateDraftState,
  send,
  sendThread,
  retrySend,
  deleteMessage,
  decidingId,
  decisionError,
  actionError,
  confirmMeeting,
  deferMeeting,
  decideById,
  leaderSkillIds,
  skillOptions,
  composerTokenSources,
  tokenRequest,
  mention,
  loading: roomLoading,
  messagesLoading,
  initialised: roomInitialised,
  error: roomError,
  reload: reloadRoom,
  openConfig,
  backToDirect,
  hasEarlierMessages,
  hasLaterMessages,
  loadingEarlier,
  loadingLaterMessages,
  loadEarlierMessages,
  loadLaterMessages,
  loadAroundMessage,
} = useLeaderRoom({
  route: () => props.route,
  leader: () => leader.value,
  navigate: (path) => props.onNavigate(path),
})

const threadFullscreen = computed(
  () =>
    threadOpen.value &&
    !isConfig.value &&
    (props.forceFull ||
      viewportSize.value === 'small' ||
      width.value <= THREAD_FULLSCREEN_MAX_WIDTH),
)
const threadRootCard = computed(() => threadRoot.value?.card)

/* -------------------------- page settled (T5) --------------------------- */

usePageSettled(() => {
  const routeName = props.route.name
  if (routeName === 'leaders') return pageLoaded.value ? 'ok' : 'pending'
  if (routeName === 'leader-config') {
    if (!pageLoaded.value) return 'pending'
    // Missing leader → not_found. Existing leader: LeaderConfig owns settle
    // (it fetches GET /agents/{id} itself) and reports for this same route.
    return leader.value ? null : 'not_found'
  }
  if (routeName === 'leader') {
    if (!pageLoaded.value) return 'pending'
    if (!leader.value) return 'not_found'
    if (!currentRoomId.value) return roomLoading.value ? 'pending' : 'not_found'
    if (roomLoading.value || messagesLoading.value) return 'pending'
    return roomInitialised.value ? 'ok' : 'pending'
  }
  return 'ok'
})

// Chat scrolling: open on the newest message, follow only from the bottom,
// hint otherwise, and pull one earlier page near the top.
const roomBodyRef = ref<HTMLElement | null>(null)
const {
  pendingNew,
  hasNewMessages,
  scrollToBottom,
  onScroll,
  syncScrollPosition,
  resetToBottom,
  holdNextAppend,
  resetWindowState,
} = useChatScroll({
  el: roomBodyRef,
  count: () => currentMessages.value.length,
  lastId: () => currentMessages.value.at(-1)?.id,
  hasEarlier: () => hasEarlierMessages.value,
  loadingEarlier: () => loadingEarlier.value,
  loadEarlier: () => loadEarlierMessages(),
  autoScroll: () => !isConfig.value,
})

watch(currentRoomId, () => {
  resetToBottom()
  msgTargetHint.value = ''
  handledHashKey = ''
})

/* --------------------------- #msg- deep link ---------------------------- */

const msgTargetHint = ref('')
const flashMessageId = ref('')
let flashTimer: ReturnType<typeof setTimeout> | null = null
let handledHashKey = ''
let resolvingMessageHash = false
const locationHashTick = ref(0)

const activeHash = computed(() => {
  const fromRoute = (props.route as { hash?: string }).hash
  if (typeof fromRoute === 'string' && fromRoute) return fromRoute
  void locationHashTick.value
  return typeof window !== 'undefined' ? window.location.hash : ''
})

const messageHashId = computed(() => {
  const hash = activeHash.value
  if (!hash) return ''
  const target = hashTargetId(hash)
  return target.startsWith('msg-') ? target.slice(4) : ''
})

function onWindowHashChange(): void {
  locationHashTick.value += 1
}

async function focusMessage(id: string): Promise<void> {
  await nextTick()
  const root = roomBodyRef.value
  if (!root) return
  const safeId = id.replace(/\\/g, '\\\\').replace(/"/g, '\\"')
  const target =
    (root.querySelector(`[data-message-id="${safeId}"]`) as HTMLElement | null) ??
    (root.querySelector(`#msg-${safeId.replace(/^#/, '')}`) as HTMLElement | null)
  if (!target) return
  if (typeof target.scrollIntoView === 'function') {
    scrollElementIntoView(target, { behavior: 'smooth', block: 'center' })
  } else {
    root.scrollTop = Math.max(0, target.offsetTop - root.clientHeight / 2)
  }
  flashMessageId.value = id
  if (flashTimer) clearTimeout(flashTimer)
  flashTimer = setTimeout(() => {
    flashMessageId.value = ''
    flashTimer = null
  }, 1400)
  syncScrollPosition()
}

function clearMessageFlash(): void {
  flashMessageId.value = ''
  if (flashTimer) {
    clearTimeout(flashTimer)
    flashTimer = null
  }
}

async function applyMessageHash(): Promise<void> {
  const id = messageHashId.value
  if (!id) {
    msgTargetHint.value = ''
    handledHashKey = ''
    clearMessageFlash()
    return
  }
  // T11b thread deep links take precedence when both query params are present.
  const currentRoute = props.route
  if (currentRoute.name === 'leader' && currentRoute.thread) {
    clearMessageFlash()
    return
  }
  if (!leader.value || !roomInitialised.value || !currentRoomId.value) return
  if (isConfig.value) return
  if (resolvingMessageHash) return
  const key = `${currentRoomId.value}:${activeHash.value}:${id}`
  if (handledHashKey === key) return
  handledHashKey = key
  msgTargetHint.value = ''
  resolvingMessageHash = true
  holdNextAppend()
  try {
    const inWindow = currentMessages.value.some((message) => message.id === id)
    if (inWindow) {
      await focusMessage(id)
      return
    }
    const found = await loadAroundMessage(id)
    if (!found) {
      msgTargetHint.value = '这条消息不存在或还没加载'
      if (hasLaterMessages.value) {
        await rooms.loadMessages(currentRoomId.value)
      }
      await nextTick()
      resetWindowState()
      resetToBottom()
      return
    }
    await focusMessage(id)
  } finally {
    resolvingMessageHash = false
    resetWindowState()
  }
}

watch(
  [
    activeHash,
    messageHashId,
    () => (props.route.name === 'leader' ? props.route.thread : ''),
    () => roomInitialised.value,
    () => currentRoomId.value,
    () => isConfig.value,
  ],
  () => {
    void applyMessageHash()
  },
  { immediate: true, flush: 'post' },
)

function onNewMessagesClick(): void {
  scrollToBottom()
  if (hasLaterMessages.value && !loadingLaterMessages.value) void loadLaterMessages()
}

async function onFocusMessageEvent(event: Event): Promise<void> {
  const detail = (event as CustomEvent<{ id?: string; roomId?: string }>).detail
  const id = detail?.id?.trim() ?? ''
  if (!id || props.route.name !== 'leader' || isConfig.value) return
  if (!roomInitialised.value || !currentRoomId.value) return
  if (currentMessages.value.some((message) => message.id === id)) {
    await focusMessage(id)
    return
  }
  holdNextAppend()
  try {
    const found = await loadAroundMessage(id)
    if (found) await focusMessage(id)
    else msgTargetHint.value = '这条消息不存在或还没加载'
  } finally {
    resetWindowState()
  }
}

function handleRoomScroll(): void {
  onScroll()
  const node = roomBodyRef.value
  if (!node || isConfig.value) return
  if (!hasLaterMessages.value || loadingLaterMessages.value) return
  if (node.clientHeight > 0 && node.scrollHeight - node.scrollTop - node.clientHeight <= 80) {
    void loadLaterMessages()
  }
}

onMounted(() => {
  if (typeof window !== 'undefined') {
    window.addEventListener('hashchange', onWindowHashChange)
    window.addEventListener('ag-focus-message', onFocusMessageEvent)
  }
})
onBeforeUnmount(() => {
  if (typeof window !== 'undefined') {
    window.removeEventListener('hashchange', onWindowHashChange)
    window.removeEventListener('ag-focus-message', onFocusMessageEvent)
  }
  if (flashTimer) {
    clearTimeout(flashTimer)
    flashTimer = null
  }
})

// The Leader config is a long form rendered in the same scroll container as
// the chat timeline: opening it must land on its header (取消 / 重启 / 保存),
// not on the bottom the chat scroller restores on mount.
function landConfigAtTop(): void {
  if (!isConfig.value) return
  void nextTick(() => {
    if (roomBodyRef.value) roomBodyRef.value.scrollTop = 0
  })
}
watch(isConfig, (open) => {
  if (!open) {
    resetToBottom()
    return
  }
  landConfigAtTop()
})
onMounted(landConfigAtTop)

const roomBusy = computed(() => roomLoading.value || messagesLoading.value)
/** Quote an existing reference card back into the composer. */
const composerRef = ref<{ insertReference?: (card: ReferenceCard) => void } | null>(null)
function quoteReference(card: ReferenceCard): void {
  composerRef.value?.insertReference?.(card)
}
const leaderPresenceValue = computed(() =>
  leaderPresence(leader.value?.status, leaderSites.value[leader.value?.id ?? '']),
)
const roomIsTeam = computed(() => {
  const kind = (currentRoom.value?.kind ?? rooms.roomsById[currentRoomId.value]?.kind ?? '').toLowerCase()
  return kind === 'office' || kind === 'work'
})
const roomTitle = computed(() => {
  if (!leader.value) return ''
  return roomIsTeam.value ? `${leader.value.name} 的团队` : leader.value.name
})
const roomStatusText = computed(() => {
  const current = leader.value
  if (!current) return ''
  const status = current.status
  if (status === 'error') return '出错'
  if (status === 'busy' || status === 'starting' || status === 'unreplied' || current.agent?.working === true) {
    return '工作中'
  }
  if (status === 'stopped' || status === 'stalled' || status === 'offline') return '已停止'
  return '空闲'
})

/* ------------------------------- creating ------------------------------- */

interface CreateValue {
  name: string
  runtime: string
  model?: string
  nodeId?: string
  prompt?: string
  skills?: string[]
  personaTemplateId?: string
}

async function createLeader(value: CreateValue): Promise<void> {
  creating.value = true
  createError.value = ''
  try {
    const created = await agents.createLeader({
      name: value.name.trim() || undefined,
      runtime: value.runtime,
      model: value.model?.trim() || undefined,
      nodeId: value.nodeId || undefined,
      prompt: value.prompt?.trim() || undefined,
      personaTemplateId: value.personaTemplateId || undefined,
      skills: value.skills?.length ? value.skills : undefined,
    } as Parameters<typeof agents.createLeader>[0])
    if (!created?.id) throw new Error('创建失败：hub 未返回 leader id。')
    try {
      await agents.start(created.id)
    } catch (cause) {
      ui.toast(`leader 已创建，但启动失败：${errorMessage(cause)}`, 'error')
    }
    showCreate.value = false
    await loadData(true)
    activeId.value = created.id
    const createdRoomId = directRoomIds.value[created.id] || created.id
    props.onNavigate(routePath({ name: 'leader', leaderId: createdRoomId, room: 'direct' }))
  } catch (cause) {
    createError.value = errorMessage(cause)
  } finally {
    creating.value = false
  }
}

/* ------------------------------- timeline -------------------------------- */

function onCardDecide(id: string, status: 'approved' | 'rejected'): void {
  void decideById(id, status)
}
function onCardConfirm(card: Parameters<typeof confirmMeeting>[0]): void {
  void confirmMeeting(card)
}
function onCardDefer(card: Parameters<typeof deferMeeting>[0]): void {
  void deferMeeting(card)
}
function onRetry(localId: string): void {
  void retrySend(localId)
}
function onDelete(localId: string): void {
  deleteMessage(localId)
}
function seedOfMessage(message: LeaderMessage): string {
  if (message.from === 'boss') return '你'
  if (message.from === 'cos') return 'cos'
  if (message.from === 'system') return 'system'
  if (message.authorId && message.authorId !== leader.value?.id) return message.authorId
  return leader.value?.id ?? message.name
}

function roleOfMessage(message: LeaderMessage): string {
  if (message.from === 'boss') return 'Boss'
  if (message.from === 'cos') return 'CoS'
  return ''
}

</script>

<template>
  <section class="leader-page">
    <PageHeader v-if="!compactRoom" title="Leader">
      <template #actions>
        <Button data-testid="create-leader" :on-click="() => (showCreate = true)">＋ 创建 leader</Button>
      </template>
    </PageHeader>

    <ErrorBanner
      v-if="pageError"
      :message="pageError"
      hint="请确认 hub 正在运行，并检查 /api/v1/agents 是否可用。"
      :on-retry="() => loadData(true)"
      test-id="leader-page-error"
    />

    <SplitLayout variant="leader" :state="paneState" :class="{ 'is-compact': isCompact }">
      <template #index>
        <DesktopLeaderIndex
          :rooms="roomList"
          :agents="agents.agents"
          :leaders="allLeaders"
          :leader-sites="leaderSites"
          :cos="cosView"
          :cos-unread="cosUnread"
          :cos-presence="cosPresenceValue"
          :cos-latest-text="cosLatest"
          :cos-node="cosNode"
          :cos-loading="cosStore.loading && !cosStore.loaded"
          :loading="!pageLoaded"
          :active-room-id="activeRoomId"
          :active-id="selectedId"
          :show-archived="showArchived"
          :archived-count="archivedLeaderCount"
          :on-toggle-archived="() => (showArchived = !showArchived)"
          :on-select-room="selectRoom"
          :on-open-agent="openAgentInfo"
          :on-create="() => (showCreate = true)"
          :on-click-index="clickIndex"
          :on-focus-list="focusList"
          :on-pointer-down="onListPointerDown"
        />
      </template>

      <div v-if="compactRoom" class="compact-room-bar">
        <button type="button" class="compact-room-back" aria-label="返回 Leader 列表" @click="backToList">
          <Icon name="arrow-left" :size="16" />
          <span>返回 Leader 列表</span>
        </button>
      </div>

      <section
        v-if="leader && paneOpen"
        class="room"
        :class="{
          'thread-open': threadOpen && !isConfig,
          'thread-fullscreen': threadFullscreen && !isConfig,
        }"
        @focusin="focusRoom"
        @click="focusRoom"
      >
        <header v-show="!threadFullscreen" class="room-head">
          <div class="room-head-inner">
            <div class="room-title-row">
              <div>
                <div class="room-name" data-testid="room-name">{{ roomTitle }}</div>
                <div class="room-meta">
                  <span class="room-presence" :data-presence="leaderPresenceValue">{{ roomStatusText }}</span>
                </div>
              </div>
            </div>
            <IconButton
              v-if="!isConfig"
              class="room-config-entry"
              label="查看 Agent"
              title="查看 Agent"
              data-testid="room-info"
              :on-click="openConfig"
            >
              <Icon name="info" :size="15" />
            </IconButton>
          </div>
        </header>

        <div v-show="!threadFullscreen" ref="roomBodyRef" class="room-body" @scroll.passive="handleRoomScroll">
          <div class="room-inner">
            <LeaderConfig v-if="isConfig" :leader-id="leader.id" :on-back="backToDirect" />

            <template v-else>
              <p v-if="decisionError" class="room-action-error" role="alert">{{ decisionError }}</p>
              <p v-if="actionError" class="room-action-error" role="alert">{{ actionError }}</p>

              <ErrorBanner
                v-if="roomError"
                :message="roomError"
                :on-retry="reloadRoom"
                test-id="leader-room-error"
              />

              <p
                v-if="msgTargetHint"
                class="msg-target-hint"
                data-testid="msg-target-hint"
                role="status"
              >{{ msgTargetHint }}</p>

              <div v-if="roomBusy && !currentMessages.length" class="timeline-skeleton" aria-hidden="true">
                <div v-for="index in 3" :key="index" class="skeleton-msg">
                  <span class="skeleton-avatar"></span>
                  <span class="skeleton-lines">
                    <span class="skeleton-line short"></span>
                    <span class="skeleton-line"></span>
                  </span>
                </div>
              </div>

              <EmptyState
                v-else-if="roomInitialised && !currentMessages.length && !roomError"
                class="room-empty"
                data-testid="room-empty"
                title="还没有消息"
                description="在下面给 Leader 发第一条消息，说明你的目标；它的回复和进展会显示在这里。"
              />

              <div v-if="hasEarlierMessages" class="load-earlier-row">
                <button
                  type="button"
                  class="btn btn-sm load-earlier"
                  data-testid="load-earlier"
                  :disabled="loadingEarlier"
                  @click="loadEarlierMessages"
                >{{ loadingEarlier ? '加载中…' : '加载更早的消息' }}</button>
              </div>

              <div class="timeline">
                <template v-for="message in currentMessages" :key="message.id">
                  <div
                    v-if="message.kind === 'decision'"
                    class="decision-line"
                    :class="{ 'is-msg-target': flashMessageId === message.id }"
                    :id="'msg-' + message.id"
                    :data-message-id="message.id"
                    data-testid="decision-card"
                    :data-decision="message.decision"
                  >
                    <span class="decision-label">{{ message.decision === 'approved' || message.decision === 'accepted' ? '已同意' : '已拒绝' }}</span>
                    <span v-if="message.decisionNote" class="decision-note">{{ message.decisionNote }}</span>
                  </div>
                  <MessageBubble
                    v-else
                    :id="'msg-' + message.id"
                    :class="{ 'is-msg-target': flashMessageId === message.id }"
                    :message-id="message.id"
                    :room-id="currentRoomId"
                    :requests="message.requests"
                    :decisions="message.decisions"
                    :name="message.name"
                    :seed="seedOfMessage(message)"
                    :role="roleOfMessage(message)"
                    :boss-authored="message.bossAuthored"
                    :text="message.text"
                    :content="message.content"
                    :html="message.html"
                    :images="message.images"
                    :mentions="message.mentions"
                    :reference="message.reference"
                    :on-ref-quote="quoteReference"
                    :replies="repliesFor(message)"
                    :thread-enabled="true"
                    :thread-summary="threadSummaryFor(message)"
                    :leader-name="leader.name"
                    :cos-name="cosView?.name || 'CoS'"
                    :at="message.at"
                    :pending="message.pending"
                    :tone="message.from === 'boss' ? 'boss' : message.from === 'cos' ? 'cos' : 'leader'"
                    :on-reply="() => startThread(message)"
                    :on-open-thread="() => startThread(message)"
                    :on-mention="mention"
                  >
                    <MessageCard
                      v-if="message.card"
                      :card="message.card"
                      :leaders="leaders"
                      :cos-name="cosView?.name"
                      :on-decide="onCardDecide"
                      :on-confirm-meeting="onCardConfirm"
                      :on-defer-meeting="onCardDefer"
                    >
                      <template v-if="message.card.kind === 'acceptance'" #acceptance>
                        <AcceptanceCard
                          :card="message.card"
                          :deciding="decidingId === message.id"
                          :error-text="decisionError"
                          :on-accept="() => decideById(message.id, 'approved')"
                          :on-reject="() => decideById(message.id, 'rejected')"
                        />
                      </template>
                    </MessageCard>
                  </MessageBubble>
                  <div v-if="message.failed" class="leader-msg-fail" role="alert">
                    <span>发送失败{{ message.errorText ? `：${message.errorText}` : '' }}</span>
                    <button
                      type="button"
                      class="leader-msg-retry"
                      data-testid="message-retry"
                      @click="onRetry(message.id)"
                    >重发</button>
                    <button
                      type="button"
                      class="leader-msg-retry"
                      data-testid="message-delete"
                      @click="onDelete(message.id)"
                    >删除</button>
                  </div>
                </template>
                <RoomActivityLine
                  v-if="currentRoomId"
                  :room-id="currentRoomId"
                  :leader-id="leader.id"
                  :on-navigate="props.onNavigate"
                />
              </div>
              <div v-if="hasLaterMessages" class="load-earlier-row load-later-row">
                <button
                  type="button"
                  class="btn btn-sm load-earlier"
                  data-testid="load-later"
                  :disabled="loadingLaterMessages"
                  @click="loadLaterMessages"
                >{{ loadingLaterMessages ? '加载中…' : '加载更多消息' }}</button>
              </div>
            </template>
          </div>
          <button
            v-if="hasNewMessages"
            type="button"
            class="new-messages-pill"
            data-testid="new-messages"
            @click="onNewMessagesClick"
          >{{ pendingNew }} 条新消息 ↓</button>
        </div>

        <Composer
          v-if="!isConfig"
          v-show="!threadFullscreen"
          ref="composerRef"
          allow-images
          :model-value="draft.html"
          :initial-images="draft.images"
          :initial-reference="draft.reference"
          :draft-key="currentRoomId"
          :on-update="updateDraft"
          :on-draft-change="updateDraftState"
          :on-send="send"
          :token-sources="composerTokenSources"
          :skill-ids="leaderSkillIds"
          :skill-options="skillOptions"
          :token-request="tokenRequest || undefined"
        />

        <ThreadPanel
          v-if="threadOpen && !isConfig"
          :root="threadRoot"
          :replies="threadReplies"
          :mentions="threadRoot?.mentions"
          :missing-thread-id="threadMissingId"
          :focus-reply-id="threadFocusReplyId"
          :fullscreen="threadFullscreen"
          :force-full="props.forceFull"
          :room-id="currentRoomId"
          :draft="threadDraft"
          :draft-key="threadDraftKey"
          :on-close="cancelThread"
          :on-send="sendThread"
          :on-update-draft-html="updateThreadDraftHtml"
          :on-update-draft-state="updateThreadDraft"
          :on-retry-reply="retrySend"
          :on-delete-reply="deleteMessage"
          :token-sources="composerTokenSources"
          :skill-ids="leaderSkillIds"
          :skill-options="skillOptions"
          :token-request="tokenRequest || undefined"
        >
          <MessageCard
            v-if="threadRoot && threadRootCard"
            :card="threadRootCard"
            :leaders="leaders"
            :cos-name="cosView?.name"
            :on-decide="onCardDecide"
            :on-confirm-meeting="onCardConfirm"
            :on-defer-meeting="onCardDefer"
          >
            <template v-if="threadRootCard.kind === 'acceptance'" #acceptance>
              <AcceptanceCard
                :card="threadRootCard"
                :deciding="decidingId === threadRoot.id"
                :error-text="decisionError"
                :on-accept="() => threadRoot && decideById(threadRoot.id, 'approved')"
                :on-reject="() => threadRoot && decideById(threadRoot.id, 'rejected')"
              />
            </template>
          </MessageCard>
        </ThreadPanel>
      </section>

      <div v-else-if="!leader && roomRoute && pageLoaded" class="leader-room-missing">
        <EmptyState title="没有找到这个房间" description="它可能已被删除，或链接有误。">
          <Button :on-click="backToList">返回房间列表</Button>
        </EmptyState>
      </div>
    </SplitLayout>

    <CreateLeaderDialog
      v-if="showCreate"
      :runtimes="metaStore.runtimes"
      :submitting="creating"
      :error="createError"
      :on-close="() => { showCreate = false; createError = '' }"
      :on-submit="createLeader"
    />
  </section>
</template>

<style scoped>
.msg-target-hint {
  margin: 0 0 var(--space-2);
  font-size: 11px;
  color: var(--muted);
}
:deep(.is-msg-target) {
  border-radius: 6px;
  background: var(--copper-soft);
  box-shadow: 0 0 0 3px rgba(160, 78, 44, .3);
  animation: msg-target-flash 1.4s var(--ease);
}
@keyframes msg-target-flash {
  0%, 25% {
    background: var(--copper-soft);
    box-shadow: 0 0 0 3px rgba(160, 78, 44, .35);
  }
  100% {
    background: var(--copper-soft);
    box-shadow: 0 0 0 0 transparent;
  }
}
.load-later-row { margin-top: var(--space-2); }
.room-unreplied { display: inline-flex; align-items: center; gap: var(--space-1-5); color: var(--amber); }
.room-retry {
  border: 1px solid currentColor;
  border-radius: 3px;
  background: none;
  color: inherit;
  font-size: 9px;
  line-height: 1.5;
  padding: 0 var(--space-1);
  cursor: pointer;
}
.room-action-error { margin: 0 0 var(--space-2); font-size: 11px; color: var(--red); line-height: 1.6; }
.room-empty { padding: var(--space-5) 0; }
.load-earlier-row { display: flex; justify-content: center; margin: var(--space-2) 0; }
.load-earlier { color: var(--muted); }
.leader-msg-fail {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  margin: calc(var(--space-1) * -1) 0 var(--space-3) 44px;
  font-size: 10.5px;
  color: var(--red);
}
.leader-msg-retry {
  border: 1px solid currentColor;
  border-radius: 4px;
  background: none;
  color: inherit;
  font-size: 10px;
  line-height: 1.5;
  padding: 0 var(--space-1-5);
  cursor: pointer;
}
.decision-line {
  display: flex;
  align-items: baseline;
  gap: var(--space-2);
  margin: var(--space-1) 0 var(--space-3) var(--space-4);
  font-size: 10.5px;
  color: var(--muted);
}
.decision-label { font-family: var(--mono); font-size: 8.5px; letter-spacing: .06em; color: var(--copper); }
.decision-note { color: var(--ink-2); }
.leader-room-missing { display: flex; align-items: center; justify-content: center; min-height: 320px; }
</style>
