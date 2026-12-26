import { computed, ref, watch } from 'vue'
import { retryAgent } from '../api/agents'
import { approveAcceptance, rejectAcceptance } from '../api/acceptances'
import { errorMessage } from '../api/client'
import { uploadImages } from '../api/images'
import { listRooms, roomMemberDisplayName, roomMemberIds, roomMemberRole } from '../api/rooms'
import type { ChatMessage } from '../api/types'
import { useRoomDraft } from './useRoomDraft'
import type { ChatImage } from '../lib/chatImages'
import type { LeaderMessage, LeaderView, MessageViewContext } from '../lib/leaderView'
import { buildCoSView, messageViews } from '../lib/leaderView'
import { buildThreadSummary, type ThreadSummary } from '../lib/threadSummary'
import { routePath } from '../router'
import { useAgentsStore } from '../stores/agents'
import { useEventsStore } from '../stores/events'
import { useMeetingsStore } from '../stores/meetings'
import { useRoomsStore } from '../stores/rooms'
import { useCoSStore } from '../stores/cos'
import { useSkillsStore } from '../stores/skills'
import { useUiStore } from '../stores/ui'
import type {
  ComposerPayload,
  ComposerToken,
  MeetingRequestCard,
  Message,
  RoomKind,
  Route,
  ThreadReply,
} from '../types'

/* -------------------------------------------------------------------------- */
/* Small shared helpers                                                        */
/* -------------------------------------------------------------------------- */

function meetingStatusFromStore(
  meetings: ReturnType<typeof useMeetingsStore>,
  meetingId?: string,
): 'pending' | 'confirmed' | 'declined' | undefined {
  if (!meetingId) return undefined
  const meeting = meetings.byId.get(meetingId)
  if (!meeting) return undefined
  if (meeting.status === 'requested') return 'pending'
  if (meeting.status === 'cancelled') return 'declined'
  return 'confirmed'
}

function mentionIdsFromPayload(payload: ComposerPayload, extra: ComposerToken[] = []): string[] {
  const ids = new Set<string>()
  for (const id of payload.mentions ?? []) if (id) ids.add(id)
  const text = (payload.text ?? '').toLowerCase()
  for (const candidate of extra) {
    if (!candidate.id) continue
    if (candidate.label && text.includes(`@${candidate.label.toLowerCase()}`)) ids.add(candidate.id)
    if (text.includes(`@${candidate.id.toLowerCase()}`)) ids.add(candidate.id)
  }
  return [...ids]
}

/* -------------------------------------------------------------------------- */
/* Leader workspace (single direct room; acceptance rooms are legacy-only)    */
/* -------------------------------------------------------------------------- */

export interface LeaderRoomOptions {
  route: () => Route
  leader: () => LeaderView | undefined
  navigate: (path: string) => void
}

export function useLeaderRoom(options: LeaderRoomOptions) {
  const { route, navigate } = options
  const leader = computed(() => options.leader())

  const agents = useAgentsStore()
  const rooms = useRoomsStore()
  const cosStore = useCoSStore()
  const meetings = useMeetingsStore()
  const skillsStore = useSkillsStore()
  const ui = useUiStore()
  const events = useEventsStore()

  /* ------------------------------ route/room ----------------------------- */

  const isConfig = computed(() => route().name === 'leader-config')
  const leaderId = computed(() => leader.value?.id ?? '')

  const leaderRooms = computed(() => (leaderId.value ? rooms.roomsOf(leaderId.value) : []))

  const directRoomId = computed(() => {
    const current = leader.value
    if (!current) return ''
    const direct = leaderRooms.value.find((item) => item.kind === 'leader' || item.kind === 'direct')
    return direct?.id ?? current.directRoomId ?? ''
  })

  // Route /rooms/{room} carries a room id (T7: leader or office room). Legacy
  // /rooms/{leaderId} links still fall back to the Leader's direct room.
  const routeRoomId = computed(() => {
    const current = route()
    if (current.name !== 'leader') return ''
    const id = current.leaderId
    if (!id) return ''
    const room = rooms.roomsById[id]
    if (!room) return ''
    const kind = (room.kind ?? '').toLowerCase()
    return kind === 'leader' || kind === 'direct' || kind === 'office' || kind === 'work' ? id : ''
  })

  // One room view per route: Leader room or team room.
  const roomsTabs = computed<RoomKind[]>(() => ['direct'])
  const currentRoomId = computed(() => routeRoomId.value || directRoomId.value)
  const currentRoom = computed(() => (currentRoomId.value ? rooms.roomsById[currentRoomId.value] : undefined))

  /* --------------------------- messages / decisions ---------------------- */

  const nameOf = (agentId: string): string | undefined => agents.byId.get(agentId)?.name

  function contextFor(roomId: string): MessageViewContext {
    return {
      leaderId: leaderId.value,
      leaderName: leader.value?.name ?? 'leader',
      cosName: cosStore.name || 'CoS',
      decisions: roomId ? rooms.decisionsOf(roomId) : new Map(),
      meetingStatus: (meetingId) => meetingStatusFromStore(meetings, meetingId),
      nameOf,
    }
  }

  const directMessageViews = computed(() => {
    const rid = currentRoomId.value
    if (!rid) return { top: [] as LeaderMessage[], repliesByRoot: new Map<string, ThreadReply[]>() }
    return messageViews(rooms.messagesOf(rid), contextFor(rid))
  })

  const messages = computed<LeaderMessage[]>(() => directMessageViews.value.top)
  const currentMessages = computed<LeaderMessage[]>(() => messages.value)

  // Older history is not silently dropped when the room opens on its newest
  // window: the view can offer an explicit "load earlier" action.
  const hasEarlierMessages = computed(() =>
    currentRoomId.value ? rooms.hasEarlierMessages(currentRoomId.value) : false,
  )
  const loadingEarlier = computed(() =>
    Boolean(currentRoomId.value && rooms.loadingEarlier[currentRoomId.value]),
  )
  async function loadEarlierMessages(): Promise<void> {
    const roomId = currentRoomId.value
    if (roomId) await rooms.loadEarlier(roomId)
  }

  const hasLaterMessages = computed(() =>
    currentRoomId.value ? rooms.hasLaterMessages(currentRoomId.value) : false,
  )
  const loadingLaterMessages = computed(() =>
    Boolean(currentRoomId.value && rooms.loadingMessages[currentRoomId.value]),
  )
  async function loadLaterMessages(): Promise<void> {
    const roomId = currentRoomId.value
    if (roomId) await rooms.loadAfter(roomId)
  }
  async function loadAroundMessage(messageId: string): Promise<boolean> {
    const roomId = currentRoomId.value
    if (!roomId || !messageId) return false
    return rooms.loadAround(roomId, { messageId })
  }

  /* ------------------------------- drafts -------------------------------- */

  // Structured per-room draft (scope = direct room id): text, draft images and
  // quoted reference all survive switching rooms and refreshes.
  const { draft, updateDraftHtml, updateDraft: updateDraftState, clearDraft } = useRoomDraft(
    () => currentRoomId.value,
  )
  function updateDraft(value: string): void {
    updateDraftHtml(value)
  }

  /* ------------------------------- threads -------------------------------- */

  const threadTarget = ref<Message | null>(null)
  const threadRoot = computed<LeaderMessage | undefined>(() => {
    const target = threadTarget.value
    if (!target) return undefined
    return currentMessages.value.find((message) => message.id === target.id) ?? (target as LeaderMessage)
  })
  const threadReplies = computed<ThreadReply[]>(() => (threadRoot.value ? repliesFor(threadRoot.value) : []))
  // Thread drafts get their own scope so they never overwrite the room draft
  // or another thread's draft.
  const threadDraftKey = computed(() => {
    const rid = currentRoomId.value
    const root = threadRoot.value
    return rid && root ? `room:${rid}:thread:${root.id}` : ''
  })
  const {
    draft: threadDraft,
    updateDraftHtml: updateThreadDraftHtml,
    updateDraft: updateThreadDraft,
    clearDraft: clearThreadDraft,
  } = useRoomDraft(() => threadDraftKey.value)

  const threadMissingId = ref('')
  const threadFocusReplyId = ref('')
  const threadOpen = computed(() => Boolean(threadRoot.value || threadMissingId.value))
  // Closing a panel whose route query has not echoed back yet (static-route
  // callers) must not reopen it when room loading settles on the same id.
  let dismissedRouteThreadId = ''

  // `?thread={id}` drives the panel through the route prop; `threadTarget`
  // stays the local root state so mock/unwired route callers keep working.
  const routeLeaderId = computed(() => {
    const current = route()
    return current.name === 'leader' ? current.leaderId : ''
  })
  const routeThreadId = computed(() => {
    const current = route()
    return current.name === 'leader' ? current.thread ?? '' : ''
  })

  function clearThreadState(): void {
    threadTarget.value = null
    threadMissingId.value = ''
    threadFocusReplyId.value = ''
  }

  function resolveThreadInLoaded(id: string): { root: LeaderMessage; replyId: string } | null {
    const top = currentMessages.value
    const root = top.find((message) => message.id === id)
    if (root) return { root, replyId: '' }
    for (const candidate of top) {
      const reply = candidate.replies?.find((item) => item.id === id)
      if (reply) return { root: candidate, replyId: reply.id }
    }
    // Replies whose root is still in the window but not yet attached (or
    // loaded via raw store) resolve through the reply's threadRootId.
    const rid = currentRoomId.value
    if (rid) {
      const raw = rooms
        .messagesOf(rid)
        .find((message) => message.id === id && Boolean(message.threadRootId))
      if (raw?.threadRootId) {
        const rawRoot = top.find((message) => message.id === raw.threadRootId)
        if (rawRoot) return { root: rawRoot, replyId: raw.id }
      }
    }
    return null
  }

  function canReportMissingThread(): boolean {
    if (!leaderId.value || loading.value || messagesLoading.value) return false
    return initialised.value || Boolean(error.value)
  }

  function applyRouteThread(id: string): void {
    if (!id) {
      clearThreadState()
      return
    }
    const found = resolveThreadInLoaded(id)
    if (found) {
      threadMissingId.value = ''
      if (threadTarget.value?.id !== found.root.id) threadTarget.value = found.root
      threadFocusReplyId.value = found.replyId
      return
    }
    // T12 integration point: a deep-linked id outside the loaded window must
    // not fail silently. T12's position loading should load around the id and
    // let this resolve; until then the panel shows an explicit missing hint.
    if (!canReportMissingThread()) return
    threadTarget.value = null
    threadFocusReplyId.value = ''
    threadMissingId.value = id
  }

  function currentRoomPath(): string {
    const current = route()
    return currentRoomId.value || (current.name === 'leader' ? current.leaderId : '')
  }

  function startThread(message: Message): void {
    dismissedRouteThreadId = ''
    threadMissingId.value = ''
    threadFocusReplyId.value = ''
    threadTarget.value = message
    const current = route()
    const targetRoomId = currentRoomPath()
    if (!targetRoomId) return
    if (
      current.name === 'leader' &&
      current.leaderId === targetRoomId &&
      routeThreadId.value === message.id
    ) {
      return
    }
    navigate(
      routePath({ name: 'leader', leaderId: targetRoomId, room: 'direct', thread: message.id }),
    )
  }
  function cancelThread(): void {
    dismissedRouteThreadId = routeThreadId.value
    clearThreadState()
    const targetRoomId = currentRoomPath()
    if (!targetRoomId) return
    navigate(routePath({ name: 'leader', leaderId: targetRoomId, room: 'direct' }))
  }
  function repliesFor(message: Message): ThreadReply[] {
    return message.replies ?? []
  }
  function threadSummaryFor(message: Message): ThreadSummary {
    const rid = currentRoomId.value
    const allMessages = rid ? rooms.messagesOf(rid) : []
    return buildThreadSummary(message, {
      messages: allMessages,
      leaderName: leader.value?.name,
      cosName: cosStore.name || 'CoS',
    })
  }

  /* ------------------------------ mention/@ ------------------------------- */

  const mentionCandidates = computed<ComposerToken[]>(() => {
    const current = leader.value
    if (!current) return []
    const out: ComposerToken[] = []
    const seen = new Set<string>()
    const cosId = cosStore.id
    const room = currentRoom.value
    const roomKind = (room?.kind ?? '').toLowerCase()
    const isTeamRoom = roomKind === 'office' || roomKind === 'work'
    const memberIds = roomMemberIds(room)
    const memberInfo = new Map<string, { role: string; displayName: string }>()
    for (const member of room?.members ?? []) {
      const id = typeof member === 'string' ? member : member.agentId || member.id || ''
      if (!id) continue
      memberInfo.set(id, {
        role: roomMemberRole(member),
        displayName: roomMemberDisplayName(member),
      })
    }
    // Leader rooms always contain the cos (M7); team rooms only when the
    // room summary lists cos as a member.
    if (cosId && (!isTeamRoom || memberIds.includes(cosId))) {
      out.push({ type: 'mention', id: cosId, label: 'CoS', description: '助理 / 文书' })
      seen.add(cosId)
    }
    const ids = new Set<string>(memberIds)
    ids.add(current.id)
    for (const id of ids) {
      if (!id || id === 'boss' || id === 'cos' || seen.has(id)) continue
      const agent = agents.byId.get(id)
      const info = memberInfo.get(id)
      const isLeader = agent?.role === 'leader' || id === current.id || info?.role === 'leader'
      if (!agent && !isLeader && !info?.displayName) continue
      const label = agent?.name ?? info?.displayName ?? (isLeader ? current.name : id)
      const description = isLeader
        ? 'Leader'
        : agent?.role === 'niuma' || info?.role === 'niuma'
          ? `niuma · ${agent?.roleTemplate || '通用'}`
          : agent?.role || info?.role || ''
      out.push({ type: 'mention', id, label, description: description || undefined })
      seen.add(id)
    }
    return out
  })

  const composerTokenSources = computed(() => [
    { type: 'mention', label: '成员', items: mentionCandidates.value },
  ])

  const tokenRequest = ref<{ token: ComposerToken; nonce: number } | null>(null)
  function mention(name: string): void {
    const cosId = cosStore.id
    let token: ComposerToken | undefined
    if (cosId && (name === cosStore.name || name === 'CoS' || name === '幕僚长' || name === '助理')) {
      token = { type: 'mention', id: cosId, label: 'CoS', description: '助理 / 文书' }
    } else {
      token = mentionCandidates.value.find((item) => item.label === name || item.id === name)
    }
    if (token) tokenRequest.value = { token, nonce: Date.now() }
  }

  /* --------------------------- skills / composer -------------------------- */

  // An empty `skillIds` makes the shared Composer fall back to every repo skill;
  // a sentinel keeps `/skill` limited to the leader's own selected skills.
  const leaderSkillIds = computed(() => {
    const ids = leader.value?.skillIds ?? []
    return ids.length ? ids : ['__none__']
  })
  const skillOptions = computed(() =>
    skillsStore.skills.map((skill) => ({
      id: skill.id,
      name: skill.name,
      description: skill.description,
      enabled: skill.enabled,
    })),
  )

  /* ------------------------------- loading -------------------------------- */

  const loading = ref(false)
  let loadSeq = 0
  const initialised = ref(false)

  const messagesLoading = computed(() => {
    if (loading.value) return true
    const rid = currentRoomId.value
    if (!rid) return false
    return Boolean(rooms.loadingMessages[rid])
  })

  const error = computed(() => {
    if (!leaderId.value) return ''
    return (
      rooms.agentRoomsError[leaderId.value] ||
      rooms.roomError[currentRoomId.value] ||
      rooms.messagesError[currentRoomId.value] ||
      ''
    )
  })

  async function load(loadOptions: { force?: boolean } = {}): Promise<void> {
    const current = leader.value
    if (!current) return
    const seq = ++loadSeq
    loading.value = true
    try {
      await Promise.allSettled([
        rooms.loadAgentRooms(current.id, loadOptions.force === true),
        rooms.loadAllRooms(loadOptions.force === true),
      ])
      if (seq !== loadSeq) return
      const targetId = currentRoomId.value
      if (targetId) {
        if (!rooms.roomsById[targetId] || loadOptions.force) await rooms.loadRoom(targetId)
        if (seq !== loadSeq) return
        await rooms.loadMessages(targetId)
        if (seq !== loadSeq) return
      }
      // GET messages marks the room read for the boss cursor; refresh the
      // derived unread counts so the list row / cos pin clear.
      void agents.load(true)
      void cosStore.load(true)
      initialised.value = true
    } finally {
      if (seq === loadSeq) loading.value = false
    }
  }

  async function reload(): Promise<void> {
    await load({ force: true })
  }

  // Reload when the leader or the routed room changes (Leader room <-> team room).
  watch(
    [() => leader.value?.id ?? '', () => currentRoomId.value],
    ([nextLeaderId], previous) => {
      if (!nextLeaderId) return
      if (previous && previous[0] !== nextLeaderId) clearThreadState()
      void load()
    },
    { immediate: true },
  )

  // Route query drives open/close. Only close on an actual transition away
  // from a thread URL (or leaving the room page): static-route callers keep
  // local panel state when no query mutation is reflected back.
  watch(
    [routeLeaderId, routeThreadId],
    ([leaderRoute, id], previous) => {
      const previousId = previous?.[1] ?? ''
      const previousLeader = previous?.[0] ?? ''
      if (id !== previousId || leaderRoute !== previousLeader) dismissedRouteThreadId = ''
      if (!id) {
        if (previousId || !leaderRoute) clearThreadState()
        return
      }
      applyRouteThread(id)
    },
    { immediate: true },
  )

  // Retry deep-link resolution once room messages finish loading/refresh.
  watch([currentMessages, initialised, loading, messagesLoading, error], () => {
    const id = routeThreadId.value
    if (id && id !== dismissedRouteThreadId) applyRouteThread(id)
  })

  // Reconnect catch-up: append what arrived after the highest loaded seq
  // (loadAfter merges without replacing the window or clearing optimistic tail
  // messages). Never force-reload the whole room window here.
  watch(
    () => events.resyncEpoch,
    () => {
      if (!leaderId.value) return
      const roomId = currentRoomId.value
      if (!roomId) return
      if (latestMessagesLoaded()) void rooms.loadAfter(roomId)
      else void load()
    },
  )

  function latestMessagesLoaded(): boolean {
    const roomId = currentRoomId.value
    return Boolean(roomId && (rooms.latestSeqOf(roomId) > 0 || rooms.messagesOf(roomId).length > 0))
  }

  /* -------------------------------- sending ------------------------------- */

  function mentionsFor(payload: ComposerPayload): string[] {
    return mentionIdsFromPayload(payload, mentionCandidates.value)
  }

  type SendOutcome =
    | { error: string }
    | { failedInRoom: true }
    | { ok: true }

  // Leader rooms and team (office) rooms share this send path; messages POST
  // to the routed room id. Backend 3-T6 (Boss speaking as CoS in team rooms
  // with a Boss marker) is not wired here yet.
  async function sendTo(
    targetRoomId: string,
    payload: ComposerPayload,
    threadRootId?: string,
  ): Promise<SendOutcome> {
    if (
      !payload.text.trim() &&
      !payload.images.length &&
      !payload.imageRefs?.length &&
      !payload.reference
    ) {
      return { error: '消息不能为空。' }
    }
    if (!targetRoomId) return { error: '房间还没有准备好，稍后再试。' }
    // Pre-send failures (validation/upload) keep the composer content so the
    // user can retry without losing the draft.
    const images: ChatImage[] = [...(payload.imageRefs ?? [])]
    if (payload.images.length) {
      const uploaded = await uploadImages(payload.images)
      if (uploaded.error) return { error: uploaded.error }
      images.push(...uploaded.images)
    }
    const mentions = mentionsFor(payload)
    const result = await rooms.sendText(targetRoomId, payload.text, {
      mentions: mentions.length ? mentions : undefined,
      threadRootId,
      images: images.length ? images : undefined,
      reference: payload.reference,
    })
    // Once sendText has run, any failure is already an optimistic failed
    // message in the conversation (with reason + retry/delete).
    return result ? { failedInRoom: true } : { ok: true }
  }

  async function send(payload: ComposerPayload): Promise<string | null> {
    const outcome = await sendTo(currentRoomId.value, payload)
    if ('error' in outcome) {
      // Pre-send failure: keep the composer/draft content for another try.
      updateDraftHtml(payload.html || payload.text)
      ui.toast(`发送失败：${outcome.error}`, 'error')
      return outcome.error
    }
    // Confirmed or failed in the room: clear composer + draft either way so
    // the same content is not left duplicated in the input.
    clearDraft()
    return null
  }

  async function sendThread(payload: ComposerPayload): Promise<string | null> {
    const rootId = threadRoot.value?.id
    if (!rootId) return 'thread 还没有准备好，稍后再试。'
    const outcome = await sendTo(currentRoomId.value, payload, rootId)
    if ('error' in outcome) {
      // Pre-send failure (validation/upload) keeps the thread draft editable.
      updateThreadDraftHtml(payload.html || payload.text)
      ui.toast(`发送失败：${outcome.error}`, 'error')
      return outcome.error
    }
    // Confirmed or failed in the room: clear the thread composer/draft either
    // way; a failed optimistic reply stays in the thread with retry/delete.
    clearThreadDraft()
    return null
  }

  async function retrySend(localId: string): Promise<string | null> {
    const rid = currentRoomId.value
    if (!rid) return '房间还没有准备好。'
    const result = await rooms.retry(rid, localId)
    if (result) ui.toast(`重试失败：${result}`, 'error')
    return result
  }

  /** Delete one failed/pending local message (store + outbox; Hub untouched). */
  function deleteMessage(localId: string): void {
    const rid = currentRoomId.value
    if (rid) rooms.deleteLocal(rid, localId)
  }

  /* ------------------------------- decision ------------------------------- */

  const decidingId = ref('')
  const decisionError = ref('')
  const actionError = ref('')
  const confirmingMeetingId = ref('')

  watch(
    [() => leader.value?.id ?? '', () => currentRoomId.value],
    ([nextLeaderId, nextRoomId], previous) => {
      if (!previous || (previous[0] === nextLeaderId && previous[1] === nextRoomId)) return
      decisionError.value = ''
      actionError.value = ''
      clearThreadState()
    },
  )

  function messageForCard(cardId: string): LeaderMessage | undefined {
    return messages.value.find(
      (message) => message.id === cardId || message.card?.id === cardId,
    )
  }

  async function decide(message: LeaderMessage, decision: 'approved' | 'rejected'): Promise<void> {
    const card = message.card
    if (!card || decidingId.value) return
    const isAcceptance = card.kind === 'acceptance'
    const approved = decision === 'approved'
    const result = await ui.confirm(
      isAcceptance
        ? {
            title: approved ? '验收通过？' : '打回这次验收？',
            body: approved
              ? '验收通过后 issue 将关闭，leader 的团队会停止。'
              : '请说明需要修改什么，leader 会收到。',
            confirmLabel: approved ? '通过' : '打回',
            danger: !approved,
            note: approved
              ? { label: '说明（可选）', placeholder: '可以补充一句给 leader 的说明', required: false }
              : { label: '需要修改什么', placeholder: '例如：登录页在移动端仍然溢出', required: true },
            confirmTestId: approved ? 'acceptance-confirm-accept' : 'acceptance-confirm-reject',
            noteTestId: 'decision-note',
          }
        : {
            title: approved ? '同意这次审批？' : '拒绝这次审批？',
            body: approved ? '同意后 leader 会继续执行。' : '拒绝会立即回传给 leader，请说明原因。',
            confirmLabel: approved ? '同意' : '拒绝',
            danger: !approved,
            note: approved
              ? { label: '说明（可选）', placeholder: '可以补充一句给 leader 的说明', required: false }
              : { label: '拒绝原因', placeholder: '例如：先不要改工作区外的文件', required: true },
            confirmTestId: approved ? 'decision-confirm-approve' : 'decision-confirm-reject',
            noteTestId: 'decision-note',
          },
    )
    if (!result.ok) return
    decidingId.value = message.id
    decisionError.value = ''
    // Acceptance decisions update the card itself through the acceptance
    // outcome API (no standalone decision message); approval cards keep the
    // room decision message.
    let error: string | null = null
    if (isAcceptance) {
      try {
        const acceptanceId = card.id || message.id
        if (approved) await approveAcceptance(acceptanceId, result.note)
        else await rejectAcceptance(acceptanceId, result.note ?? '')
      } catch (cause) {
        error = errorMessage(cause)
      }
    } else {
      const rid = currentRoomId.value
      if (!rid) return
      error = await rooms.sendDecision(rid, {
        refMessageId: card.id || message.id,
        decision,
        note: result.note,
      })
    }
    if (error) {
      decisionError.value = '裁决失败，请重试。'
      ui.toast(`裁决失败：${error}`, 'error')
      decidingId.value = ''
      return
    }
    ui.toast(
      isAcceptance
        ? approved
          ? '验收已通过'
          : '已打回，leader 会收到原因'
        : approved
          ? '已同意，leader 会继续执行'
          : '已拒绝，leader 会收到原因',
    )
    try {
      await load({ force: true })
    } finally {
      decidingId.value = ''
    }
  }

  async function decideById(id: string, status: 'approved' | 'rejected'): Promise<void> {
    const message = messageForCard(id)
    if (message) await decide(message, status)
  }

  /* --------------------------- meeting request card ---------------------- */

  async function confirmMeeting(card: MeetingRequestCard): Promise<void> {
    actionError.value = ''
    if (!card.meetingId) {
      actionError.value = '会议请求缺少会议 ID，无法确认。'
      ui.toast(actionError.value, 'error')
      return
    }
    confirmingMeetingId.value = card.meetingId
    const { result, error } = await meetings.confirm(card.meetingId)
    confirmingMeetingId.value = ''
    if (error || !result?.roomId || !result.meetingId) {
      actionError.value = error ? `确认会议失败：${error}` : '确认会议失败，请重试。'
      ui.toast(actionError.value, 'error')
      return
    }
    navigate(`/meetings/${encodeURIComponent(result.meetingId)}`)
  }

  async function deferMeeting(card: MeetingRequestCard): Promise<void> {
    actionError.value = ''
    if (!card.meetingId) {
      actionError.value = '会议请求缺少会议 ID，无法暂缓。'
      ui.toast(actionError.value, 'error')
      return
    }
    const { error } = await meetings.close(card.meetingId)
    if (error) {
      actionError.value = `暂缓会议请求失败：${error}`
      ui.toast(actionError.value, 'error')
      return
    }
    ui.toast('已暂缓会议请求', 'info')
    const rid = currentRoomId.value
    if (rid) await rooms.loadMessages(rid)
  }

  /* ------------------------------ unreplied ------------------------------ */

  const retryingUnreplied = ref(false)
  const unreplied = computed(() => {
    const current = leader.value
    if (!current) return false
    if (current.status === 'unreplied') return true
    const turn = current.agent?.lastTurn?.status
    return turn === 'deliveredNoReply' || turn === 'no_reply'
  })

  async function retryUnreplied(): Promise<string | null> {
    const current = leader.value
    if (!current || retryingUnreplied.value) return null
    retryingUnreplied.value = true
    try {
      await retryAgent(current.id)
      await agents.load(true)
      ui.toast('已重试，等待 leader 回复')
      return null
    } catch (cause) {
      const message = errorMessage(cause)
      ui.toast(`重试失败：${message}`, 'error')
      return message
    } finally {
      retryingUnreplied.value = false
    }
  }

  /* ------------------------------- navigation ---------------------------- */

  function openConfig(): void {
    if (!leaderId.value) return
    navigate(routePath({ name: 'leader-config', leaderId: leaderId.value }))
  }
  function backToDirect(): void {
    const targetRoomId = currentRoomId.value || directRoomId.value || leaderId.value
    if (!targetRoomId) return
    navigate(routePath({ name: 'leader', leaderId: targetRoomId, room: 'direct' }))
  }

  return {
    isConfig,
    rooms: roomsTabs,
    leaderId,
    directRoomId,
    directRoom: computed(() => (directRoomId.value ? rooms.roomsById[directRoomId.value] : undefined)),
    currentRoomId,
    currentRoom,
    messages,
    currentMessages,
    hasEarlierMessages,
    hasLaterMessages,
    loadingEarlier,
    loadingLaterMessages,
    loadEarlierMessages,
    loadLaterMessages,
    loadAroundMessage,
    threadTarget,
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
    updateThreadDraftState: updateThreadDraft,
    clearThreadDraft,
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
    confirmingMeetingId,
    decide,
    decideById,
    messageForCard,
    leaderSkillIds,
    skillOptions,
    composerTokenSources,
    tokenRequest,
    mention,
    loading,
    messagesLoading,
    initialised,
    error,
    reload,
    load,
    unreplied,
    retryingUnreplied,
    retryUnreplied,
    openConfig,
    backToDirect,
  }
}

/* -------------------------------------------------------------------------- */
/* Boss room (cos ↔ boss, persistent singleton)                          */
/* -------------------------------------------------------------------------- */

export function useBossRoom() {
  const agents = useAgentsStore()
  const rooms = useRoomsStore()
  const cosStore = useCoSStore()
  const meetings = useMeetingsStore()
  const skillsStore = useSkillsStore()
  const ui = useUiStore()
  const events = useEventsStore()

  const loading = ref(false)
  const initialised = ref(false)
  const error = ref('')
  const resolvedRoomId = ref('')
  /** First unread seq from this open's newest-page response (CoS Chat divider). */
  const unreadFromSeq = ref(0)
  const bossRoomId = computed(() => cosStore.roomId || resolvedRoomId.value)

  async function resolveBossRoomId(force = false): Promise<string> {
    if (cosStore.roomId) return cosStore.roomId
    if (force) await cosStore.load(true)
    if (cosStore.roomId) return cosStore.roomId
    const known = Object.values(rooms.roomsById).find((item) => item.kind === 'boss')
    if (known?.id) return known.id
    try {
      const list = await listRooms()
      for (const item of list) rooms.upsertRoom(item)
      const found = list.find((item) => item.kind === 'boss')
      resolvedRoomId.value = found?.id ?? ''
      return resolvedRoomId.value
    } catch (cause) {
      error.value = errorMessage(cause)
      return ''
    }
  }

  const rawMessages = computed<ChatMessage[]>(() => (bossRoomId.value ? rooms.messagesOf(bossRoomId.value) : []))
  const messageViewsComputed = computed(() => {
    const rid = bossRoomId.value
    if (!rid) return { top: [] as LeaderMessage[], repliesByRoot: new Map<string, ThreadReply[]>() }
    const ctx: MessageViewContext = {
      leaderId: '',
      leaderName: '',
      cosName: cosStore.name || 'CoS',
      decisions: rooms.decisionsOf(rid),
      meetingStatus: (meetingId) => meetingStatusFromStore(meetings, meetingId),
      nameOf: (agentId) => agents.byId.get(agentId)?.name,
    }
    return messageViews(rawMessages.value, ctx)
  })
  const messages = computed<LeaderMessage[]>(() => messageViewsComputed.value.top)

  // Same explicit backfill affordance as the leader room.
  const hasEarlierMessages = computed(() =>
    bossRoomId.value ? rooms.hasEarlierMessages(bossRoomId.value) : false,
  )
  const loadingEarlier = computed(() =>
    Boolean(bossRoomId.value && rooms.loadingEarlier[bossRoomId.value]),
  )
  async function loadEarlierMessages(): Promise<void> {
    const roomId = bossRoomId.value
    if (roomId) await rooms.loadEarlier(roomId)
  }
  const hasLaterMessages = computed(() =>
    bossRoomId.value ? rooms.hasLaterMessages(bossRoomId.value) : false,
  )
  const loadingLaterMessages = computed(() =>
    Boolean(bossRoomId.value && rooms.loadingMessages[bossRoomId.value]),
  )
  async function loadLaterMessages(): Promise<void> {
    const roomId = bossRoomId.value
    if (roomId) await rooms.loadAfter(roomId)
  }

  let activeLoad: Promise<void> | null = null

  async function runLoad(loadOptions: { force?: boolean } = {}): Promise<void> {
    loading.value = true
    error.value = ''
    try {
      await cosStore.load(loadOptions.force === true)
      if (cosStore.notCreated) {
        initialised.value = true
        return
      }
      const rid = await resolveBossRoomId(loadOptions.force === true)
      if (!rid) {
        if (!error.value) error.value = '老板房尚未准备好，请稍后重试。'
        return
      }
      await rooms.loadRoom(rid)
      const page = await rooms.loadMessages(rid)
      let unread = page?.unreadFromSeq && page.unreadFromSeq > 0 ? page.unreadFromSeq : 0
      if (unread > 0) {
        const earliest = rooms.earliestSeqOf(rid)
        // The first unread is older than the first newest window: fetch an
        // around window at unreadFromSeq so the divider can be shown.
        if (earliest > 0 && unread < earliest) {
          await rooms.loadAround(rid, { aroundSeq: unread, limit: 51 })
        }
      }
      if (page) unreadFromSeq.value = unread
      if (rooms.roomError[rid] && !rooms.messagesError[rid]) error.value = rooms.roomError[rid]
      if (rooms.messagesError[rid]) error.value = rooms.messagesError[rid]
      // Reading the room advances the boss read cursor; refresh unread counts.
      void cosStore.load(true)
      void agents.load(true)
      initialised.value = true
    } catch (cause) {
      error.value = errorMessage(cause)
    } finally {
      loading.value = false
    }
  }

  /**
   * Coalesce concurrent load() calls (mount + cos id resolution / resync)
   * so one boss room open never fires duplicate room/message requests.
   */
  function load(loadOptions: { force?: boolean } = {}): Promise<void> {
    if (activeLoad) return activeLoad
    const pending = runLoad(loadOptions).finally(() => {
      if (activeLoad === pending) activeLoad = null
    })
    activeLoad = pending
    return pending
  }

  async function reload(): Promise<void> {
    await load({ force: true })
  }

  // Reconnect: append messages after the highest loaded seq, never force a
  // full first-page reload that would replace the window.
  watch(
    () => events.resyncEpoch,
    () => {
      const rid = bossRoomId.value
      if (!rid) {
        void load()
        return
      }
      if (rooms.latestSeqOf(rid) > 0 || rooms.messagesOf(rid).length > 0) {
        void rooms.loadAfter(rid)
      } else {
        void load()
      }
    },
  )

  watch(
    () => cosStore.id,
    (id, previous) => {
      if (id && id !== previous) void load()
    },
  )

  const thinking = computed(() => {
    const status = cosStore.status
    return status === 'busy' || status === 'starting'
  })

  const stopped = computed(() => cosStore.status === 'stopped')

  const skillOptions = computed(() =>
    skillsStore.skills.map((skill) => ({
      id: skill.id,
      name: skill.name,
      description: skill.description,
      enabled: skill.enabled,
    })),
  )

  function mentionsFor(payload: ComposerPayload): string[] {
    const ids = new Set<string>(payload.mentions ?? [])
    const text = (payload.text ?? '').toLowerCase()
    const cos = cosStore.agent
    if (cos?.id) {
      if (text.includes('@cos') || (cos.name && text.includes(`@${cos.name.toLowerCase()}`))) {
        ids.add(cos.id)
      }
    }
    return [...ids]
  }

  async function send(
    payload: ComposerPayload,
    context: { viewId?: string; viewUrl?: string } = {},
  ): Promise<string | null> {
    const rid = bossRoomId.value
    if (!rid) return '老板房尚未准备好，稍后再试。'
    if (
      !payload.text.trim() &&
      !payload.images.length &&
      !payload.imageRefs?.length &&
      !payload.reference
    ) {
      return '消息不能为空。'
    }
    const images: ChatImage[] = [...(payload.imageRefs ?? [])]
    if (payload.images.length) {
      const uploaded = await uploadImages(payload.images)
      if (uploaded.error) {
        ui.toast(uploaded.error, 'error')
        return uploaded.error
      }
      images.push(...uploaded.images)
    }
    const mentions = mentionsFor(payload)
    await rooms.sendText(rid, payload.text, {
      mentions: mentions.length ? mentions : undefined,
      images: images.length ? images : undefined,
      reference: payload.reference,
      ...(context.viewId ? { viewId: context.viewId } : {}),
      ...(context.viewUrl ? { viewUrl: context.viewUrl } : {}),
    })
    // After sendText, a failure is already an optimistic failed message in the
    // conversation (with reason + retry/delete). Return null so the composer
    // clears its input/draft instead of duplicating the failed message.
    return null
  }

  async function retrySend(localId: string): Promise<string | null> {
    const rid = bossRoomId.value
    if (!rid) return '老板房尚未准备好。'
    const result = await rooms.retry(rid, localId)
    if (result) ui.toast(`重试失败：${result}`, 'error')
    return result
  }

  /** Delete one failed/pending local message (store + outbox; Hub untouched). */
  function deleteMessage(localId: string): void {
    const rid = bossRoomId.value
    if (rid) rooms.deleteLocal(rid, localId)
  }

  /** Prototype `CoS` view-model (with the boss-room messages). */
  const cos = computed(() => buildCoSView(cosStore.info, messages.value))

  return {
    bossRoomId,
    messages,
    rawMessages,
    hasEarlierMessages,
    hasLaterMessages,
    loadingEarlier,
    loadingLaterMessages,
    loadEarlierMessages,
    loadLaterMessages,
    unreadFromSeq,
    loading,
    initialised,
    error,
    load,
    reload,
    thinking,
    stopped,
    skillOptions,
    send,
    retrySend,
    deleteMessage,
    cosSkills: computed(() => cosStore.skills),
    cos,
  }
}
