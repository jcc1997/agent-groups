<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import type { PageProps } from '../../types'
import type { ReferenceCard } from '../../lib/referenceCards'
import { leaderProjectId } from '../../lib/issueRefs'
import { consumeListFocusPending, markListFocusPending } from '../../lib/listFocusIntent'
import { useLeaderRoom } from '../../composables/useLeaderRoom'
import { useChatScroll } from '../../composables/useChatScroll'
import { useViewport } from '../../composables/useViewport'
import {
  LEADER_PRESENCE_ICON,
  LEADER_PRESENCE_LABEL,
  leaderPresence,
} from '../../lib/leader'
import {
  buildLeaderViews,
  buildCoSView,
  isArchivedAgent,
  resolveActiveLeaderId,
  type LeaderMessage,
  type LeaderView,
} from '../../lib/leaderView'
import { errorMessage } from '../../api/client'
import { listNodes, type ExecutionNode } from '../../api/nodes'
import type { Room } from '../../api/types'
import {
  directRoomOfLeader,
  isListedRoomKind,
  leaderIdForDirectRoom,
  resolveRoomLeader,
  roomMemberDisplayName,
  roomMemberId,
} from '../../lib/roomIdentity'
import type { RoomListRow } from '../../lib/roomList'
import {
  isLeaderConfigRoute,
  isLeaderDetailRoute,
  isRoomRoute,
  isRoomsIndexRoute,
} from '../../lib/routeTable'
import { hashTargetId, routePath } from '../../router'
import { usePageSettled } from '../../lib/pageSettled'
import { scrollElementIntoView } from '../../lib/hashScroll'
import { buildMessageStream } from '../../lib/messageStream'
import { useAgentsStore } from '../../stores/agents'
import { useEventsStore } from '../../stores/events'
import { useMetaStore } from '../../stores/meta'
import { useRoomsStore } from '../../stores/rooms'
import { useCoSStore } from '../../stores/cos'
import { useSkillsStore } from '../../stores/skills'
import { useUiStore } from '../../stores/ui'
import Button from '../ui/Button.vue'
import Composer from '../ui/Composer.vue'
import EmptyState from '../ui/EmptyState.vue'
import ErrorBanner from '../ui/ErrorBanner.vue'
import Icon from '../ui/Icon.vue'
import IconButton from '../ui/IconButton.vue'
import MessageBubble from '../ui/MessageBubble.vue'
import MessageDateDivider from '../ui/MessageDateDivider.vue'
import PageHeader from '../ui/PageHeader.vue'
import SplitLayout from '../ui/SplitLayout.vue'
import TeamAvatar from '../ui/TeamAvatar.vue'
import ThreadPanel from '../ui/ThreadPanel.vue'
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
const cosStore = useCoSStore()
const skills = useSkillsStore()
const metaStore = useMetaStore()
const events = useEventsStore()
const ui = useUiStore()

const { width, size: viewportSize } = useViewport()
/** 721–900 is a compact page stack: the list page OR the room page, never both. */
const isCompact = computed(() => width.value > 720 && width.value <= 900)
/** One pane at a time: the 721–900 compact stack and the <=720 phone layout. */
const singlePane = computed(() => isCompact.value || width.value <= 720)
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
    const direct = directRoomOfLeader(rooms.roomsOf(agent.id), agent, {
      allowLeaderFieldFallback: false,
    })
    if (direct) directIds[agent.id] = direct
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
      cosStore.load(),
      skills.load(true),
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
  return resolveRoomLeader(room, allLeaders.value, {
    profile: 'route',
    roomIdsByAgent: rooms.roomIdsByAgent,
  })
}

const routeRoom = computed<Room | undefined>(() =>
  isRoomRoute(props.route) ? rooms.roomsById[props.route.leaderId] : undefined,
)
const routeRoomListed = computed(() => {
  const room = routeRoom.value
  return room && isListedRoomKind(room) ? room.id : ''
})
// /rooms/{roomId} resolves a leader/team room to its leader; legacy
// /rooms/{leaderId} links still map to that leader's Leader room.
const routeLeaderId = computed(() => {
  if (isLeaderConfigRoute(props.route)) return props.route.leaderId
  if (!isRoomRoute(props.route)) return ''
  const segment = props.route.leaderId
  if (!segment) return ''
  if (routeRoomListed.value) return roomLeaderId(routeRoom.value) || segment
  if (agents.byId.get(segment)?.role === 'leader') return segment
  const directLeaderId = leaderIdForDirectRoom(directRoomIds.value, allLeaders.value, segment)
  if (directLeaderId !== null) return directLeaderId
  return segment
})
const activeId = ref(routeLeaderId.value || '')
const paneMode = ref<'closed' | 'narrow' | 'open'>(
  routeLeaderId.value ? 'open' : activeId.value ? 'narrow' : 'closed',
)
const roomRoute = computed(() => isLeaderDetailRoute(props.route))
const viewState = computed<'closed' | 'narrow' | 'open'>(() => {
  if (singlePane.value) return roomRoute.value ? 'open' : 'closed'
  return paneMode.value
})
// The compact room shell (no page header, back-to-list bar) also applies on
// phones (<=720): there the list page and the room are a single pane too.
const compactRoom = computed(() => roomRoute.value && width.value <= 900)
// The route wins over the local selection: a deep link or an archive refresh
// must never make the open leader unresolvable.
const selectedId = computed(() => routeLeaderId.value || activeId.value)
const leader = computed<LeaderView | undefined>(() =>
  allLeaders.value.find((item) => item.id === selectedId.value),
)
// Project context for `#11` issue links in this room: only the leader's bound
// default project; unbound leaders keep references as plain text.
const roomProjectId = computed(() => leaderProjectId(leader.value?.agent))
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
    if (isLeaderDetailRoute(next)) {
      activeId.value = routeLeaderId.value || next.leaderId
      const pending = consumeListFocusPending()
      paneMode.value = singlePane.value ? 'open' : pending ? 'narrow' : 'open'
    } else if (isRoomsIndexRoute(next)) {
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
  if (isLeaderDetailRoute(props.route)) paneMode.value = 'open'
})

function focusList(): void {
  // Phones/compact are single-pane: the list is a separate route, so focusing
  // the list must not flip the open room away on a reload or restore.
  if (singlePane.value || paneMode.value !== 'open') return
  paneMode.value = 'narrow'
}
function onListPointerDown(): void {
  if (singlePane.value || paneMode.value !== 'open') return
  paneMode.value = 'narrow'
}
function clickIndex(event: MouseEvent): void {
  if (singlePane.value || paneMode.value !== 'open') return
  const target = event.target as HTMLElement | null
  if (target?.closest('.leader-row')) return
  paneMode.value = 'narrow'
}
function focusRoom(): void {
  if (paneMode.value === 'closed') return
  paneMode.value = 'open'
  if (isRoomsIndexRoute(props.route) && activeRoomId.value) {
    props.onNavigate(routePath({ name: 'leader', leaderId: activeRoomId.value, room: 'direct' }))
  }
}
function selectRoom(row: RoomListRow): void {
  activeId.value = row.leaderId
  if (singlePane.value) {
    if (isRoomRoute(props.route) && props.route.leaderId === row.roomId) return
    props.onNavigate(routePath({ name: 'leader', leaderId: row.roomId, room: 'direct' }))
    return
  }
  // Selecting from the list keeps the list focused (narrow); the URL follows
  // the selected room id so reload / back-forward stay on that room.
  paneMode.value = 'narrow'
  if (isRoomRoute(props.route) && props.route.leaderId === row.roomId) return
  markListFocusPending()
  props.onNavigate(routePath({ name: 'leader', leaderId: row.roomId, room: 'direct' }))
}
function backToList(): void {
  props.onNavigate(routePath({ name: 'leaders' }))
}

/* ------------------------------- leader room ----------------------------- */

const {
  isConfig,
  currentRoomId,
  currentRoom,
  isTeamRoom,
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
  leaderQuoteTarget,
  quoteMessage,
  cancelQuote,
  updateThreadDraftHtml,
  updateThreadDraft,
  draft,
  updateDraft,
  updateDraftState,
  send,
  sendThread,
  retrySend,
  deleteMessage,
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

const roomIsTeam = isTeamRoom
const streamEntries = computed(() =>
  buildMessageStream(currentMessages.value, {
    hasThread: (message) =>
      roomIsTeam.value && (repliesFor(message)?.length ?? 0) > 0,
  }),
)
const streamEntryById = computed(
  () => new Map(streamEntries.value.map((entry) => [entry.message.id, entry])),
)
function streamEntryOf(message: LeaderMessage) {
  return streamEntryById.value.get(message.id)
}
const threadFullscreen = computed(
  () =>
    isTeamRoom.value &&
    threadOpen.value &&
    !isConfig.value &&
    (props.forceFull ||
      viewportSize.value === 'small' ||
      width.value <= THREAD_FULLSCREEN_MAX_WIDTH),
)

/* -------------------------- page settled (T5) --------------------------- */

usePageSettled(() => {
  if (isRoomsIndexRoute(props.route)) return pageLoaded.value ? 'ok' : 'pending'
  if (isLeaderConfigRoute(props.route)) {
    if (!pageLoaded.value) return 'pending'
    // Missing leader → not_found. Existing leader: LeaderConfig owns settle
    // (it fetches GET /agents/{id} itself) and reports for this same route.
    return leader.value ? null : 'not_found'
  }
  if (isRoomRoute(props.route)) {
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
  leaveBottom,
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
    // The scroller may still sit at the bottom of the replaced window while
    // the smooth scroll runs; stop following it so a resize callback cannot
    // snap back to the end before the animation reaches the target.
    leaveBottom()
    scrollElementIntoView(target, { behavior: 'smooth', block: 'center' })
  } else {
    root.scrollTop = Math.max(0, target.offsetTop - root.clientHeight / 2)
    syncScrollPosition()
  }
  flashMessageId.value = id
  if (flashTimer) clearTimeout(flashTimer)
  flashTimer = setTimeout(() => {
    flashMessageId.value = ''
    flashTimer = null
    // The smooth scroll has settled. If it caused no scroll event (target was
    // already in place), refresh atBottom/pending from the real position.
    syncScrollPosition()
  }, 1400)
}

function clearMessageFlash(): void {
  flashMessageId.value = ''
  if (flashTimer) {
    clearTimeout(flashTimer)
    flashTimer = null
    syncScrollPosition()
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
  if (roomIsTeam.value && isRoomRoute(currentRoute) && currentRoute.thread) {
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
    () => (isRoomRoute(props.route) ? props.route.thread : ''),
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
  if (!id || !isRoomRoute(props.route) || isConfig.value) return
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
  // Replacing the window for a deep link can clamp scrollTop to the bottom of
  // the shorter around window before the smooth scroll to the target runs;
  // that programmatic scroll must not auto-load later pages. The explicit
  // "加载更多消息" button still works, and the guard lifts once focus clears.
  if (resolvingMessageHash || flashMessageId.value) return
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
const leaderPresenceValue = computed(() => leaderPresence(leader.value?.status))
const roomTitle = computed(() => {
  if (!leader.value) return ''
  return roomIsTeam.value ? `${leader.value.name} 的 Office` : leader.value.name
})
/** Named team members for the room-header team avatar grid. */
const roomMembers = computed(() => {
  const room = currentRoom.value
  if (!room) return []
  const out: { id: string; name: string }[] = []
  for (const member of room.members ?? []) {
    const id = roomMemberId(member)
    if (!id || id === 'boss' || id === 'cos') continue
    const name =
      roomMemberDisplayName(member) ||
      agents.byId.get(id)?.name ||
      (id === leader.value?.id ? leader.value?.name : '') ||
      ''
    if (!name || out.some((item) => item.id === id)) continue
    out.push({ id, name })
  }
  if (!out.length && leader.value) out.push({ id: leader.value.id, name: leader.value.name })
  return out.slice(0, 4)
})
/** Single-line quote chip for the Leader-room reply-as-reference composer. */
const leaderQuoteChip = computed(() => {
  const quote = roomIsTeam.value ? null : leaderQuoteTarget.value
  if (!quote) return undefined
  const excerpt = quote.text.length > 60 ? `${quote.text.slice(0, 59)}…` : quote.text || '…'
  return { name: quote.name, label: '引用', excerpt, onCancel: cancelQuote }
})
/** Shared room header: status is an icon (shape + tone), not a text line. */
const leaderPresenceIcon = computed(() => LEADER_PRESENCE_ICON[leaderPresenceValue.value])
const leaderPresenceText = computed(() => LEADER_PRESENCE_LABEL[leaderPresenceValue.value])
const leaderHeaderModel = computed(() => leader.value?.model?.trim() || 'runtime 默认')
/** Room settings entry belongs to the Leader room only (Office rooms have none). */
const showRoomInfo = computed(() => !isConfig.value && !roomIsTeam.value)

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
    <PageHeader v-if="!compactRoom" title="房间">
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

    <SplitLayout
      variant="leader"
      :state="paneState"
      :collapsed="paneState === 'open' && !isCompact"
      :class="{ 'is-compact': isCompact }"
    >
      <template #index>
        <DesktopLeaderIndex
          :rooms="roomList"
          :agents="agents.agents"
          :leaders="allLeaders"
          :loading="!pageLoaded"
          :active-room-id="activeRoomId"
          :active-id="selectedId"
          :collapsed="paneState === 'open' && !isCompact"
          :show-archived="showArchived"
          :archived-count="archivedLeaderCount"
          :on-toggle-archived="() => (showArchived = !showArchived)"
          :on-select-room="selectRoom"
          :on-create="() => (showCreate = true)"
          :on-click-index="clickIndex"
          :on-focus-list="focusList"
          :on-search-expand="focusList"
          :on-pointer-down="onListPointerDown"
        />
      </template>

      <div v-if="compactRoom" class="compact-room-bar">
        <button type="button" class="compact-room-back" aria-label="返回房间列表" @click="backToList">
          <Icon name="arrow-left" :size="16" />
          <span>返回房间列表</span>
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
          <div class="room-head-inner" :class="{ 'room-head-inner--with-entry': showRoomInfo }">
            <div class="room-head-row" data-testid="room-head-row">
              <TeamAvatar
                v-if="roomIsTeam"
                class="room-head-avatar"
                :members="roomMembers"
                :name="leader.name"
                :seed="leader.id"
                :title="roomTitle"
                size="lg"
              />
              <span class="room-name" data-testid="room-name" :title="roomTitle">{{ roomTitle }}</span>
              <!-- Phone-only line break: name on its own readable row, meta below. -->
              <span class="room-head-break" aria-hidden="true"></span>
              <!-- Office rooms are not agents with a running status: only the
                   Leader room shows the status icon. -->
              <span
                v-if="!roomIsTeam"
                class="room-head-status"
                data-testid="room-status"
                :data-presence="leaderPresenceValue"
                :data-status-icon="leaderPresenceIcon"
                :title="`状态：${leaderPresenceText}`"
                :aria-label="`状态：${leaderPresenceText}`"
                role="img"
              ><Icon :name="leaderPresenceIcon" :size="15" /></span>
              <!-- Office rooms are teams, not agents: name only, no node /
                   runtime / model metadata (177). -->
              <template v-if="!roomIsTeam">
                <span class="room-head-sep" aria-hidden="true">·</span>
                <span
                  class="room-head-node"
                  data-testid="room-head-node"
                  :title="leader.nodeTitle"
                >{{ leader.nodeLabel }}</span>
                <span class="room-head-sep" aria-hidden="true">·</span>
                <span class="room-head-runtime" data-testid="room-head-runtime">{{ leader.runtime }}</span>
                <span class="room-head-sep" aria-hidden="true">·</span>
                <span
                  class="room-head-model"
                  data-testid="room-head-model"
                  :title="leader.model ? `模型：${leader.model}` : '未指定模型，使用 runtime 默认'"
                >{{ leaderHeaderModel }}</span>
              </template>
            </div>
            <IconButton
              v-if="showRoomInfo"
              class="room-config-entry"
              label="设置"
              title="设置"
              data-testid="room-info"
              :on-click="openConfig"
            >
              <Icon name="gear" :size="15" />
            </IconButton>
          </div>
        </header>

        <div v-show="!threadFullscreen" ref="roomBodyRef" class="room-body" @scroll.passive="handleRoomScroll">
          <div class="room-inner">
            <LeaderConfig v-if="isConfig" :leader-id="leader.id" :on-back="backToDirect" />

            <template v-else>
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
                  <MessageDateDivider
                    v-if="streamEntryOf(message)?.dateLabel"
                    :label="streamEntryOf(message)?.dateLabel || ''"
                  />
                  <MessageBubble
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
                    :issue-project-id="roomProjectId"
                    :reference="message.reference"
                    :quote="roomIsTeam ? undefined : message.quote"
                    :on-ref-quote="quoteReference"
                    :replies="roomIsTeam ? repliesFor(message) : undefined"
                    :thread-enabled="roomIsTeam"
                    :thread-summary="roomIsTeam ? threadSummaryFor(message) : undefined"
                    :leader-name="leader.name"
                    :cos-name="cosView?.name || 'CoS'"
                    :at="message.at"
                    :ts="message.ts"
                    :is-latest="streamEntryOf(message)?.isLatest ?? false"
                    :show-header="streamEntryOf(message)?.showHeader ?? true"
                    :group-id="streamEntryOf(message)?.groupId ?? message.id"
                    :pending="message.pending"
                    :tone="message.from === 'boss' ? 'boss' : message.from === 'cos' ? 'cos' : 'leader'"
                    :on-reply="roomIsTeam ? () => startThread(message) : undefined"
                    :on-open-thread="roomIsTeam ? () => startThread(message) : undefined"
                    :on-quote="roomIsTeam ? undefined : () => quoteMessage(message)"
                    :on-mention="mention"
                  />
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
          :input-label="roomIsTeam ? '给团队房间发消息' : `给 ${leader.name} 发消息`"
          allow-images
          :model-value="draft.html"
          :initial-images="draft.images"
          :initial-reference="draft.reference"
          :draft-key="currentRoomId"
          :on-update="updateDraft"
          :on-draft-change="updateDraftState"
          :on-send="send"
          :reply-to="leaderQuoteChip"
          :token-sources="composerTokenSources"
          :skill-ids="leaderSkillIds"
          :skill-options="skillOptions"
          :token-request="tokenRequest || undefined"
        />

        <ThreadPanel
          v-if="roomIsTeam && threadOpen && !isConfig"
          :root="threadRoot"
          :replies="threadReplies"
          :mentions="threadRoot?.mentions"
          :missing-thread-id="threadMissingId"
          :focus-reply-id="threadFocusReplyId"
          :fullscreen="threadFullscreen"
          :force-full="props.forceFull"
          :room-id="currentRoomId"
          :issue-project-id="roomProjectId"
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
        />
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
  font-size: var(--font-size-sm);
  color: var(--muted);
}
:deep(.is-msg-target) {
  border-radius: var(--radius-md);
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
  border-radius: var(--radius-xs);
  background: none;
  color: inherit;
  font-size: var(--font-size-2xs);
  line-height: var(--line-height-base);
  padding: 0 var(--space-1);
  cursor: pointer;
}
.room-action-error { margin: 0 0 var(--space-2); font-size: var(--font-size-sm); color: var(--red); line-height: var(--line-height-relaxed); }
.room-empty { padding: var(--space-5) 0; }
.load-earlier-row { display: flex; justify-content: center; margin: var(--space-2) 0; }
.load-earlier { color: var(--muted); }
.leader-msg-fail {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  margin: calc(var(--space-1) * -1) 0 var(--space-3) var(--space-11);
  font-size: var(--font-size-10-5);
  color: var(--red);
}
.leader-msg-retry {
  border: 1px solid currentColor;
  border-radius: var(--radius-4);
  background: none;
  color: inherit;
  font-size: var(--font-size-xs);
  line-height: var(--line-height-base);
  padding: 0 var(--space-1-5);
  cursor: pointer;
}
.leader-room-missing { display: flex; align-items: center; justify-content: center; min-height: 320px; }
.room-head-avatar { flex: 0 0 auto; }
/* Shared Leader / Office room header: one compact row (Leader: name, status
   icon, node, runtime, model; Office: avatar + name only). The row keeps the
   same card inset as the message area (176): 14px/20px on desktop, 12px/16px
   on mobile, so the header row aligns with .room-body on every side. */
.room-head { padding: var(--space-3) var(--space-4); }
@media (min-width: 721px) {
  .room-head { padding: var(--space-3-5) var(--space-5); }
}
.room-head-row {
  display: flex;
  align-items: center;
  gap: var(--space-1-75);
  min-width: 0;
  white-space: nowrap;
  overflow: hidden;
}
.room-head-inner--with-entry .room-head-row { padding-right: var(--space-8-5); }
.room-head-row .room-name {
  flex: 0 1 auto;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.room-head-status {
  display: inline-flex;
  align-items: center;
  flex: 0 0 auto;
  line-height: 0;
}
.room-head-status[data-presence='idle'] { color: var(--green); }
.room-head-status[data-presence='working'] { color: var(--copper); }
.room-head-status[data-presence='stopped'] { color: var(--muted); }
.room-head-status :deep(svg) { display: block; }
.room-head-sep {
  flex: 0 0 auto;
  font-family: var(--mono);
  font-size: var(--font-size-xs);
  color: var(--hair-strong);
}
.room-head-node,
.room-head-runtime,
.room-head-model {
  font-family: var(--mono);
  font-size: var(--room-meta-size);
  color: var(--muted);
  letter-spacing: .03em;
  line-height: var(--line-height-snug);
}
.room-head-node { flex: 0 1 auto; min-width: 0; overflow: hidden; text-overflow: ellipsis; }
.room-head-runtime,
.room-head-model { flex: 0 0 auto; }
.room-head-model { color: var(--ink-2); }
.room-head-break { display: none; }

/* Phones (<=720): the room name gets its own readable row, the node/runtime/
   model meta wraps below it instead of squeezing the name to one character. */
@media (max-width: 720px) {
  .room-head-row {
    flex-wrap: wrap;
    white-space: normal;
    overflow: visible;
    row-gap: var(--space-0-5);
  }
  .room-head-break { display: block; flex: 0 0 100%; height: 0; }
  .room-head-row .room-name {
    flex: 1 1 auto;
    white-space: normal;
    overflow: visible;
    text-overflow: clip;
    overflow-wrap: anywhere;
    font-size: var(--font-size-2xl);
    line-height: var(--line-height-snug);
  }
  .room-head-node,
  .room-head-runtime,
  .room-head-model { white-space: nowrap; }
  .room-head-inner--with-entry .room-head-row { padding-right: var(--space-12); }
  .room-head-inner .room-config-entry { width: 44px; height: 44px; }
}

/* #125 M13: mobile meta font-size floor (<=720) */
@media (max-width: 720px) {
  .leader-msg-fail {
    font-size: 11px;
  }
}
</style>
