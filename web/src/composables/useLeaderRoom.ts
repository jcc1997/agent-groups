import { computed, ref, watch } from 'vue'
import { retryAgent } from '../api/agents'
import { errorMessage } from '../api/client'
import { listRooms } from '../api/rooms'
import type { ChatMessage } from '../api/types'
import { getDraft, setDraft } from '../lib/drafts'
import { roomLabel } from '../lib/leader'
import type { LeaderMessage, LeaderView, MessageViewContext } from '../lib/leaderView'
import { buildSecretaryView, messageViews } from '../lib/leaderView'
import { routePath } from '../router'
import { useAgentsStore } from '../stores/agents'
import { useEventsStore } from '../stores/events'
import { useMeetingsStore } from '../stores/meetings'
import { useRoomsStore } from '../stores/rooms'
import { useSecretaryStore } from '../stores/secretary'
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
/* Leader workspace (direct room + acceptance room)                            */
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
  const secretaryStore = useSecretaryStore()
  const meetings = useMeetingsStore()
  const skillsStore = useSkillsStore()
  const ui = useUiStore()
  const events = useEventsStore()

  /* ------------------------------ route/room ----------------------------- */

  const isConfig = computed(() => route().name === 'leader-config')
  const room = computed<RoomKind>(() => {
    const current = route()
    return current.name === 'leader' ? current.room : 'direct'
  })
  const leaderId = computed(() => leader.value?.id ?? '')

  const leaderRooms = computed(() => (leaderId.value ? rooms.roomsOf(leaderId.value) : []))
  const openAcceptanceRooms = computed(() =>
    leaderRooms.value
      .filter((item) => item.kind === 'acceptance' && item.status !== 'closed')
      .sort((a, b) => (b.latestSeq ?? 0) - (a.latestSeq ?? 0)),
  )
  // Deep links from the 待验收 queue carry ?room=<acceptanceRoomId> so the
  // exact card/room opens even when a leader has several open acceptances.
  const acceptanceRoomHint = computed(() => {
    const current = route()
    return current.name === 'leader' && current.room === 'acceptance' ? current.acceptanceRoomId ?? '' : ''
  })
  const acceptanceRoomId = computed(() => {
    const hint = acceptanceRoomHint.value
    if (hint) {
      // Only an OPEN hinted room overrides the usual open-room selection: once
      // a decision closes it, acceptanceRoomId drops to '' (never falls back to
      // a different open acceptance room) so settleAcceptance returns the Boss
      // to the leader room, as it does when the leader has no other open card.
      const selected = leaderRooms.value.find(
        (item) => item.id === hint && item.kind === 'acceptance' && item.status !== 'closed',
      )
      return selected ? selected.id : ''
    }
    return openAcceptanceRooms.value[0]?.id ?? ''
  })
  const acceptanceRoomsLoaded = ref(false)

  const directRoomId = computed(() => {
    const current = leader.value
    if (!current) return ''
    const direct = leaderRooms.value.find((item) => item.kind === 'leader' || item.kind === 'direct')
    return direct?.id ?? current.directRoomId ?? ''
  })

  const roomsTabs = computed<RoomKind[]>(() => {
    const list: RoomKind[] = ['direct']
    if (acceptanceRoomId.value || room.value === 'acceptance') list.push('acceptance')
    return list
  })

  // Room switcher entries carry the unread projection of their room (same boss
  // cursor as the leader list rows), so a tab shows a red count until read.
  const roomTabItems = computed(() =>
    roomsTabs.value.map((kind) => {
      const roomId = kind === 'acceptance' ? acceptanceRoomId.value : directRoomId.value
      const unread = rooms.unreadOf(roomId)
      const label = roomLabel(kind)
      return {
        id: kind,
        label,
        ...(unread > 0
          ? { badge: unread > 99 ? '99+' : String(unread), alert: true, ariaLabel: `${label}，${unread} 条未读消息` }
          : {}),
      }
    }),
  )

  const currentRoomId = computed(() => (room.value === 'acceptance' ? acceptanceRoomId.value : directRoomId.value))
  const currentRoom = computed(() => (currentRoomId.value ? rooms.roomsById[currentRoomId.value] : undefined))

  /* --------------------------- messages / decisions ---------------------- */

  const nameOf = (agentId: string): string | undefined => agents.byId.get(agentId)?.name

  function contextFor(roomId: string): MessageViewContext {
    return {
      leaderId: leaderId.value,
      leaderName: leader.value?.name ?? 'leader',
      secretaryName: secretaryStore.name || 'Secretary',
      decisions: roomId ? rooms.decisionsOf(roomId) : new Map(),
      meetingStatus: (meetingId) => meetingStatusFromStore(meetings, meetingId),
      nameOf,
    }
  }

  const directMessageViews = computed(() => {
    const rid = directRoomId.value
    if (!rid) return { top: [] as LeaderMessage[], repliesByRoot: new Map<string, ThreadReply[]>() }
    return messageViews(rooms.messagesOf(rid), contextFor(rid))
  })

  const acceptanceMessageViews = computed(() => {
    const rid = acceptanceRoomId.value
    if (!rid) return { top: [] as LeaderMessage[], repliesByRoot: new Map<string, ThreadReply[]>() }
    return messageViews(rooms.messagesOf(rid), contextFor(rid))
  })

  const messages = computed<LeaderMessage[]>(() => directMessageViews.value.top)
  const acceptanceMessages = computed<LeaderMessage[]>(() => acceptanceMessageViews.value.top)
  const currentMessages = computed<LeaderMessage[]>(() =>
    room.value === 'acceptance' ? acceptanceMessages.value : messages.value,
  )

  /* ------------------------------- drafts -------------------------------- */

  const directKey = computed(() => (leaderId.value ? `${leaderId.value}:direct` : ''))
  const acceptanceKey = computed(() => (leaderId.value ? `${leaderId.value}:acceptance` : ''))
  // `lib/drafts` is a localStorage cache (NOT reactive): a writable computed
  // over getDraft would stay cached and never reflect typing. Hold refs and
  // sync them to the per-room key explicitly instead.
  const draft = ref(getDraft(directKey.value))
  const acceptanceDraft = ref(getDraft(acceptanceKey.value))
  watch(directKey, (key) => {
    draft.value = getDraft(key)
  })
  watch(acceptanceKey, (key) => {
    acceptanceDraft.value = getDraft(key)
  })
  watch(draft, (value) => setDraft(directKey.value, value))
  watch(acceptanceDraft, (value) => setDraft(acceptanceKey.value, value))
  function updateDraft(value: string): void {
    draft.value = value
  }
  function updateAcceptanceDraft(value: string): void {
    acceptanceDraft.value = value
  }

  /* ------------------------------- threads -------------------------------- */

  const threadTarget = ref<Message | null>(null)
  function startThread(message: Message): void {
    threadTarget.value = message
  }
  function cancelThread(): void {
    threadTarget.value = null
  }
  function repliesFor(message: Message): ThreadReply[] {
    return message.replies ?? []
  }

  /* ------------------------------ mention/@ ------------------------------- */

  const mentionCandidates = computed<ComposerToken[]>(() => {
    const current = leader.value
    if (!current) return []
    const out: ComposerToken[] = []
    const seen = new Set<string>()
    const secretaryId = secretaryStore.id
    // A leader room / acceptance room always contains the secretary (M7).
    if (secretaryId) {
      out.push({ type: 'mention', id: secretaryId, label: 'Secretary', description: '助理 / 文书' })
      seen.add(secretaryId)
    }
    const ids = new Set<string>()
    for (const id of currentRoom.value?.members ?? []) ids.add(id)
    ids.add(current.id)
    for (const id of ids) {
      if (!id || id === 'boss' || id === 'secretary' || seen.has(id)) continue
      const agent = agents.byId.get(id)
      const isLeader = agent?.role === 'leader' || id === current.id
      if (!agent && !isLeader) continue
      const label = agent?.name ?? current.name
      const description = isLeader
        ? 'Leader'
        : agent?.role === 'niuma'
          ? `niuma · ${agent.roleTemplate || '通用'}`
          : agent?.role || ''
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
    const secretaryId = secretaryStore.id
    let token: ComposerToken | undefined
    if (secretaryId && (name === secretaryStore.name || name === 'Secretary' || name === '幕僚长' || name === '助理')) {
      token = { type: 'mention', id: secretaryId, label: 'Secretary', description: '助理 / 文书' }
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

  const acceptanceClosedNotice = ref('')

  function settleAcceptance(): void {
    if (room.value !== 'acceptance') return
    if (rooms.agentRoomsError[leaderId.value]) return
    // The selected room (hinted deep link or first open room) is still open:
    // stay in the acceptance tab. Once it closes, settle even when the same
    // leader has other unrelated open acceptance rooms.
    if (acceptanceRoomId.value) {
      acceptanceClosedNotice.value = ''
      return
    }
    const list = leaderRooms.value.filter((item) => item.kind === 'acceptance')
    if (!acceptanceRoomsLoaded.value) return
    const notice = list.length ? '验收已裁决' : '这个 leader 现在没有待裁决的验收。'
    acceptanceClosedNotice.value = notice
    ui.toast(notice, 'info')
    navigate(routePath({ name: 'leader', leaderId: leaderId.value, room: 'direct' }))
  }

  async function load(loadOptions: { force?: boolean } = {}): Promise<void> {
    const current = leader.value
    if (!current) return
    const seq = ++loadSeq
    loading.value = true
    try {
      await rooms.loadAgentRooms(current.id, loadOptions.force === true)
      if (seq !== loadSeq) return
      acceptanceRoomsLoaded.value = true
      const directId = directRoomId.value
      if (directId) {
        if (!rooms.roomsById[directId] || loadOptions.force) await rooms.loadRoom(directId)
        if (seq !== loadSeq) return
        await rooms.loadMessages(directId, { limit: 100 })
        if (seq !== loadSeq) return
      }
      if (room.value === 'acceptance') {
        const accId = acceptanceRoomId.value
        if (accId) {
          await rooms.loadRoom(accId)
          if (seq !== loadSeq) return
          await rooms.loadMessages(accId, { limit: 100 })
          if (seq !== loadSeq) return
        }
      }
      // GET messages marks the room read for the boss cursor; refresh the
      // derived unread counts so the list row / secretary pin clear.
      void agents.load(true)
      void secretaryStore.load(true)
      initialised.value = true
      settleAcceptance()
    } finally {
      if (seq === loadSeq) loading.value = false
    }
  }

  async function reload(): Promise<void> {
    await load({ force: true })
  }

  // A primitive key (not an array literal): a getter returning a fresh array
  // would look "changed" on every re-evaluation and reload in a loop.
  watch(
    () => `${leader.value?.id ?? ''}|${room.value}|${acceptanceRoomId.value}`,
    () => {
      threadTarget.value = null
      void load()
    },
    { immediate: true },
  )

  watch(
    () => leader.value?.id ?? '',
    () => {
      acceptanceClosedNotice.value = ''
      decisionError.value = ''
      actionError.value = ''
      threadTarget.value = null
    },
  )

  watch(
    () => events.resyncEpoch,
    () => {
      if (!leaderId.value) return
      void load({ force: true })
    },
  )

  /* -------------------------------- sending ------------------------------- */

  function mentionsFor(payload: ComposerPayload): string[] {
    return mentionIdsFromPayload(payload, mentionCandidates.value)
  }

  async function sendTo(targetRoomId: string, payload: ComposerPayload): Promise<string | null> {
    if (!payload.text.trim()) return '消息不能为空。'
    if (!targetRoomId) return '房间还没有准备好，稍后再试。'
    const mentions = mentionsFor(payload)
    return rooms.sendText(targetRoomId, payload.text, {
      mentions: mentions.length ? mentions : undefined,
      threadRootId: threadTarget.value?.id,
    })
  }

  async function send(payload: ComposerPayload): Promise<string | null> {
    const result = await sendTo(directRoomId.value, payload)
    if (result) {
      // Composer cleared the editor; put the html back so the draft survives a failure.
      draft.value = payload.html || payload.text
      ui.toast(`发送失败：${result}`, 'error')
      return result
    }
    if (threadTarget.value) threadTarget.value = null
    return null
  }

  async function sendAcceptance(payload: ComposerPayload): Promise<string | null> {
    const result = await sendTo(acceptanceRoomId.value, payload)
    if (result) {
      acceptanceDraft.value = payload.html || payload.text
      ui.toast(`发送失败：${result}`, 'error')
      return result
    }
    if (threadTarget.value) threadTarget.value = null
    return null
  }

  async function retrySend(localId: string): Promise<string | null> {
    const rid = currentRoomId.value
    if (!rid) return '房间还没有准备好。'
    const result = await rooms.retry(rid, localId)
    if (result) ui.toast(`重试失败：${result}`, 'error')
    return result
  }

  /* ------------------------------- decision ------------------------------- */

  const decidingId = ref('')
  const decisionError = ref('')
  const actionError = ref('')
  const confirmingMeetingId = ref('')

  function messageForCard(cardId: string): LeaderMessage | undefined {
    return [...messages.value, ...acceptanceMessages.value].find(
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
              ? '验收通过后需求将关闭，leader 的团队会停止。'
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
    const rid = currentRoomId.value
    if (!rid) return
    decidingId.value = message.id
    decisionError.value = ''
    const error = await rooms.sendDecision(rid, {
      refMessageId: card.id || message.id,
      decision,
      note: result.note,
    })
    if (error) {
      decisionError.value = '裁决失败，请重试。'
      ui.toast(`裁决失败：${error}`, 'error')
      decidingId.value = ''
      return
    }
    ui.toast(
      isAcceptance
        ? approved
          ? '验收已通过，房间将关闭'
          : '已打回，leader 会收到说明'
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
    if (rid) await rooms.loadMessages(rid, { limit: 100 })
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

  function navigateRoom(value: RoomKind): void {
    if (!leaderId.value) return
    navigate(routePath({ name: 'leader', leaderId: leaderId.value, room: value }))
  }
  function openConfig(): void {
    if (!leaderId.value) return
    navigate(routePath({ name: 'leader-config', leaderId: leaderId.value }))
  }
  function backToDirect(): void {
    if (!leaderId.value) return
    navigate(routePath({ name: 'leader', leaderId: leaderId.value, room: 'direct' }))
  }

  return {
    isConfig,
    room,
    rooms: roomsTabs,
    roomTabItems,
    leaderId,
    directRoomId,
    acceptanceRoomId,
    directRoom: computed(() => (directRoomId.value ? rooms.roomsById[directRoomId.value] : undefined)),
    acceptanceRoom: computed(() => (acceptanceRoomId.value ? rooms.roomsById[acceptanceRoomId.value] : undefined)),
    currentRoomId,
    currentRoom,
    messages,
    acceptanceMessages,
    currentMessages,
    threadTarget,
    startThread,
    cancelThread,
    repliesFor,
    draft,
    acceptanceDraft,
    updateDraft,
    updateAcceptanceDraft,
    send,
    sendAcceptance,
    retrySend,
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
    acceptanceClosedNotice,
    unreplied,
    retryingUnreplied,
    retryUnreplied,
    navigateRoom,
    openConfig,
    backToDirect,
  }
}

/* -------------------------------------------------------------------------- */
/* Boss room (secretary ↔ boss, persistent singleton)                          */
/* -------------------------------------------------------------------------- */

export function useBossRoom() {
  const agents = useAgentsStore()
  const rooms = useRoomsStore()
  const secretaryStore = useSecretaryStore()
  const meetings = useMeetingsStore()
  const skillsStore = useSkillsStore()
  const ui = useUiStore()
  const events = useEventsStore()

  const loading = ref(false)
  const initialised = ref(false)
  const error = ref('')
  const resolvedRoomId = ref('')
  const bossRoomId = computed(() => secretaryStore.roomId || resolvedRoomId.value)

  async function resolveBossRoomId(force = false): Promise<string> {
    if (secretaryStore.roomId) return secretaryStore.roomId
    if (force) await secretaryStore.load(true)
    if (secretaryStore.roomId) return secretaryStore.roomId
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
      secretaryName: secretaryStore.name || 'Secretary',
      decisions: rooms.decisionsOf(rid),
      meetingStatus: (meetingId) => meetingStatusFromStore(meetings, meetingId),
      nameOf: (agentId) => agents.byId.get(agentId)?.name,
    }
    return messageViews(rawMessages.value, ctx)
  })
  const messages = computed<LeaderMessage[]>(() => messageViewsComputed.value.top)

  async function load(loadOptions: { force?: boolean } = {}): Promise<void> {
    loading.value = true
    error.value = ''
    try {
      await secretaryStore.load(loadOptions.force === true)
      if (secretaryStore.notCreated) {
        initialised.value = true
        return
      }
      const rid = await resolveBossRoomId(loadOptions.force === true)
      if (!rid) {
        if (!error.value) error.value = '老板房尚未准备好，请稍后重试。'
        return
      }
      await rooms.loadRoom(rid)
      await rooms.loadMessages(rid, { limit: 100 })
      if (rooms.roomError[rid] && !rooms.messagesError[rid]) error.value = rooms.roomError[rid]
      if (rooms.messagesError[rid]) error.value = rooms.messagesError[rid]
      // Reading the room advances the boss read cursor; refresh unread counts.
      void secretaryStore.load(true)
      void agents.load(true)
      initialised.value = true
    } catch (cause) {
      error.value = errorMessage(cause)
    } finally {
      loading.value = false
    }
  }

  async function reload(): Promise<void> {
    await load({ force: true })
  }

  watch(
    () => events.resyncEpoch,
    () => {
      void load({ force: true })
    },
  )

  watch(
    () => secretaryStore.id,
    (id, previous) => {
      if (id && id !== previous) void load()
    },
  )

  const thinking = computed(() => {
    const status = secretaryStore.status
    return status === 'busy' || status === 'starting'
  })

  const stopped = computed(() => secretaryStore.status === 'stopped')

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
    const secretary = secretaryStore.agent
    if (secretary?.id) {
      if (text.includes('@secretary') || (secretary.name && text.includes(`@${secretary.name.toLowerCase()}`))) {
        ids.add(secretary.id)
      }
    }
    return [...ids]
  }

  async function send(payload: ComposerPayload): Promise<string | null> {
    const rid = bossRoomId.value
    if (!rid) return '老板房尚未准备好，稍后再试。'
    const mentions = mentionsFor(payload)
    const result = await rooms.sendText(rid, payload.text, {
      mentions: mentions.length ? mentions : undefined,
    })
    if (result) ui.toast(`发送失败：${result}`, 'error')
    return result
  }

  async function retrySend(localId: string): Promise<string | null> {
    const rid = bossRoomId.value
    if (!rid) return '老板房尚未准备好。'
    const result = await rooms.retry(rid, localId)
    if (result) ui.toast(`重试失败：${result}`, 'error')
    return result
  }

  /** Prototype `Secretary` view-model (with the boss-room messages). */
  const secretary = computed(() => buildSecretaryView(secretaryStore.info, messages.value))

  return {
    bossRoomId,
    messages,
    rawMessages,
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
    secretarySkills: computed(() => secretaryStore.skills),
    secretary,
  }
}
