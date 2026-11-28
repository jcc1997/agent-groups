/**
 * hub/room-domain.js — Agent Groups slice-1 房间域。
 *
 * 纯逻辑：不碰 socket、不碰进程、不碰文件。时间可注入，方便单测。
 * 规则见 docs/slice-1.md（slice-1 摘要）与 docs/td-runtime.md §2–§3。
 *
 * 对象
 *   Room    {id, requirementId, kind:'meeting'|'work', title, status:'open'|'closing'|'closed'}
 *   Member  {id, roomId, role:'boss'|'leader'|'niuma', displayName, agentId, joinedAt}
 *   Message {id, roomId, seq, threadRootId:null|string, threadId:null|string, authorId, text,
 *            mentions:[memberId], ts}
 *   Thread  {id, roomId, rootMessageId, followers:[memberId], createdAt, lastActivityAt}
 *   Cursor  按 (scopeKey, memberId) 存 lastSeq；scopeKey = 'room:<roomId>' | 'thread:<threadId>'
 *
 * 两条时间线：房间层与每条线程各自从 1 连续编号。
 * 未读现算：过滤内、非自己、seq > 游标的消息条数。
 * 闸门：agent（leader/niuma）发言时，所在时间线的游标必须追平该时间线最新；boss 不受约束。
 * 通知（谁被唤醒）由 connector 依据同一套规则计算：
 *   房间层 → 全房间成员（除作者）；线程 → thread.followers（除作者）。
 *
 * 线程只存在于工作房间（meeting 房间禁止建线程，slice-1.1 修正）：
 *   - followers 初始集合 = 根消息作者 + 根消息 mentions（@ 某人 = 把 TA 拉进这条线），
 *     线内 mentions 追加 followers；通知 = followers（除作者）。
 *   - meeting 房间的 threadRootId 非空直接返回 THREADS_NOT_ALLOWED（design §13：会议房间没有 thread）。
 */

export const ROOM_KINDS = Object.freeze(['meeting', 'work'])
export const MEMBER_ROLES = Object.freeze(['boss', 'leader', 'niuma'])
export const ROOM_STATUSES = Object.freeze(['open', 'closing', 'closed'])
export const MAX_READ_LIMIT = 10

const AGENT_ROLES = new Set(['leader', 'niuma'])

/** agent 角色（会被 connector 投递、受闸门约束）——boss 不是。 */
export function isAgentRole(role) {
  return AGENT_ROLES.has(role)
}

/** 房间类型的中文标签（信封/日志共用）。 */
export function kindLabel(kind) {
  return kind === 'meeting' ? '会议' : '工作'
}

export function roomScope(roomId) {
  return `room:${roomId}`
}

export function threadScope(threadId) {
  return `thread:${threadId}`
}

/** 结构化失败：{ok:false, code, message, hint, retryable}。 */
export function fail(code, message, hint = null, extra = {}) {
  return { ok: false, code, message, hint, retryable: false, ...extra }
}

function isNonEmptyString(value) {
  return typeof value === 'string' && value.trim().length > 0
}

function dedupe(list) {
  const seen = new Set()
  const out = []
  for (const item of list) {
    if (item == null || seen.has(item)) continue
    seen.add(item)
    out.push(item)
  }
  return out
}

export class RoomDomain {
  constructor({ now = () => Date.now() } = {}) {
    this.now = now
    this.rooms = new Map() // roomId -> Room
    this.members = new Map() // memberId -> Member
    this.membersByRoom = new Map() // roomId -> Map(memberId -> Member)
    this.messages = new Map() // messageId -> Message
    this.roomTimeline = new Map() // roomId -> Message[]（房间层）
    this.threads = new Map() // threadId -> Thread
    this.threadsByRoot = new Map() // rootMessageId -> Thread
    this.threadTimeline = new Map() // threadId -> Message[]
    this.cursors = new Map() // `${scopeKey}|${memberId}` -> lastSeq
    this.counters = { room: 0, member: 0, message: 0, thread: 0 }
    this.listeners = new Map()
  }

  // -------------------------------------------------------------------------
  // 事件（房间域向装配层广播；connector 靠这个收索引）
  // -------------------------------------------------------------------------

  on(event, fn) {
    if (!this.listeners.has(event)) this.listeners.set(event, new Set())
    this.listeners.get(event).add(fn)
    return () => this.off(event, fn)
  }

  off(event, fn) {
    this.listeners.get(event)?.delete(fn)
  }

  emit(event, payload) {
    const set = this.listeners.get(event)
    if (!set) return
    for (const fn of [...set]) {
      try {
        fn(payload)
      } catch (error) {
        // 房间域不因为某个监听器抛错而回滚已经落库的消息。
        // 装配层（server）负责记录错误，这里只保证不影响后续监听器。
        this._lastListenerError = error
      }
    }
  }

  // -------------------------------------------------------------------------
  // 房间 / 成员
  // -------------------------------------------------------------------------

  createRoom({ kind = 'meeting', title, requirementId = null, bossName = null } = {}) {
    if (!ROOM_KINDS.includes(kind)) {
      return fail('BAD_KIND', `房间类型只能是 ${ROOM_KINDS.join(' / ')}，收到 ${String(kind)}`)
    }
    if (!isNonEmptyString(title)) return fail('BAD_TITLE', '房间标题不能为空')
    const room = {
      id: `r${++this.counters.room}`,
      requirementId: requirementId ?? null,
      kind,
      title: title.trim(),
      status: 'open',
      createdAt: this.now(),
      closedAt: null,
    }
    this.rooms.set(room.id, room)
    this.roomTimeline.set(room.id, [])
    this.membersByRoom.set(room.id, new Map())
    const members = []
    if (bossName) {
      const added = this.addMember(room.id, { role: 'boss', displayName: bossName })
      if (!added.ok) return added
      members.push(added.member)
    }
    this.emit('room.created', { room })
    return { ok: true, room, members }
  }

  getRoom(roomId) {
    return this.rooms.get(roomId) ?? null
  }

  listRooms() {
    return [...this.rooms.values()].sort((a, b) => a.createdAt - b.createdAt || a.id.localeCompare(b.id))
  }

  addMember(roomId, { role, displayName, agentId = null } = {}) {
    const room = this.rooms.get(roomId)
    if (!room) return fail('UNKNOWN_ROOM', `房间不存在：${String(roomId)}`)
    if (room.status === 'closed') return fail('ROOM_CLOSED', `房间 ${roomId} 已关闭，不能再加成员`)
    if (!MEMBER_ROLES.includes(role)) {
      return fail('BAD_ROLE', `成员角色只能是 ${MEMBER_ROLES.join(' / ')}，收到 ${String(role)}`)
    }
    if (!isNonEmptyString(displayName)) return fail('BAD_ARG', '成员显示名不能为空')
    const name = displayName.trim()
    const roomMembers = this.membersByRoom.get(roomId)
    for (const member of roomMembers.values()) {
      if (member.displayName === name) {
        return fail('DUPLICATE_MEMBER', `房间 ${roomId} 里已经有叫「${name}」的成员`)
      }
    }
    if (agentId != null) {
      if (role === 'boss') return fail('BAD_ARG', 'boss 成员不能绑定 agentId')
      for (const member of roomMembers.values()) {
        if (member.agentId === agentId) {
          return fail('DUPLICATE_MEMBER', `agent ${agentId} 已经是房间 ${roomId} 的成员`)
        }
      }
    }
    const member = {
      id: `m${++this.counters.member}`,
      roomId,
      role,
      displayName: name,
      agentId: agentId ?? null,
      joinedAt: this.now(),
    }
    this.members.set(member.id, member)
    roomMembers.set(member.id, member)
    this.emit('member.added', { room, member })
    return { ok: true, member }
  }

  getMembers(roomId) {
    const roomMembers = this.membersByRoom.get(roomId)
    if (!roomMembers) return []
    return [...roomMembers.values()].sort(
      (a, b) => a.joinedAt - b.joinedAt || Number(a.id.slice(1)) - Number(b.id.slice(1)),
    )
  }

  getMember(memberId) {
    return this.members.get(memberId) ?? null
  }

  getMemberInRoom(roomId, memberId) {
    const member = this.members.get(memberId)
    if (!member || member.roomId !== roomId) return null
    return member
  }

  findMemberByName(roomId, displayName) {
    for (const member of this.membersByRoom.get(roomId)?.values() ?? []) {
      if (member.displayName === displayName) return member
    }
    return null
  }

  findMemberByAgent(roomId, agentId) {
    for (const member of this.membersByRoom.get(roomId)?.values() ?? []) {
      if (member.agentId === agentId) return member
    }
    return null
  }

  /** 找某个 agent 当前所在的房间（slice-1 里一个 agent 只在一个房间）。 */
  findAgentMembership(agentId) {
    for (const room of this.listRooms()) {
      if (this.isRoomClosed(room.id)) continue
      const member = this.findMemberByAgent(room.id, agentId)
      if (member) return { room, member }
    }
    return null
  }

  isRoomClosed(roomId) {
    return (this.rooms.get(roomId)?.status ?? 'closed') === 'closed'
  }

  // -------------------------------------------------------------------------
  // 线程 / 时间线
  // -------------------------------------------------------------------------

  getThread(threadId) {
    return this.threads.get(threadId) ?? null
  }

  getThreadByRoot(rootMessageId) {
    return this.threadsByRoot.get(rootMessageId) ?? null
  }

  getMessage(messageId) {
    return this.messages.get(messageId) ?? null
  }

  getRoomMessages(roomId) {
    return [...(this.roomTimeline.get(roomId) ?? [])]
  }

  getThreadMessages(threadId) {
    return [...(this.threadTimeline.get(threadId) ?? [])]
  }

  getRootMessageOfThread(thread) {
    if (!thread) return null
    return this.messages.get(thread.rootMessageId) ?? null
  }

  /**
   * 线程初始 followers：根消息作者 + 根消息 mentions（@ = 拉进这条线）。
   * 只有工作房间会有线程（会议房间在 say 里已被拒绝），所以这里不再按房间类型分支。
   */
  computeInitialFollowers(room, rootMessage) {
    return dedupe([rootMessage.authorId, ...rootMessage.mentions])
  }

  addFollower(thread, memberId) {
    if (!thread || memberId == null) return false
    if (!this.members.has(memberId)) return false
    if (thread.followers.includes(memberId)) return false
    thread.followers.push(memberId)
    return true
  }

  /** 第一条带 threadRootId 的消息创建线程；followers 见 computeInitialFollowers。 */
  createThread(room, rootMessage) {
    const ts = this.now()
    const thread = {
      id: `th${++this.counters.thread}`,
      roomId: room.id,
      rootMessageId: rootMessage.id,
      followers: this.computeInitialFollowers(room, rootMessage),
      createdAt: ts,
      lastActivityAt: ts,
    }
    this.threads.set(thread.id, thread)
    this.threadsByRoot.set(rootMessage.id, thread)
    this.threadTimeline.set(thread.id, [])
    return thread
  }

  latestForScope(scopeKey) {
    if (scopeKey.startsWith('room:')) {
      return (this.roomTimeline.get(scopeKey.slice('room:'.length)) ?? []).length
    }
    if (scopeKey.startsWith('thread:')) {
      return (this.threadTimeline.get(scopeKey.slice('thread:'.length)) ?? []).length
    }
    return 0
  }

  latestRoomSeq(roomId) {
    return this.latestForScope(roomScope(roomId))
  }

  latestThreadSeq(threadId) {
    return this.latestForScope(threadScope(threadId))
  }

  // -------------------------------------------------------------------------
  // 游标（水位）/ 未读
  // -------------------------------------------------------------------------

  cursor(scopeKey, memberId) {
    return this.cursors.get(`${scopeKey}|${memberId}`) ?? 0
  }

  /** 单调前进；不会超过该时间线最新 seq，也不会回退。返回推进后的游标。 */
  setCursor(scopeKey, memberId, throughSeq) {
    const latest = this.latestForScope(scopeKey)
    const target = Math.max(0, Math.min(Number(throughSeq) || 0, latest))
    const key = `${scopeKey}|${memberId}`
    const current = this.cursors.get(key) ?? 0
    if (target > current) {
      this.cursors.set(key, target)
      return target
    }
    return current
  }

  /** 某成员在某个房间里的未读数（现算：过滤内、非自己、seq > 游标）。 */
  unread({ roomId, memberId }) {
    const room = this.rooms.get(roomId)
    if (!room) return 0
    let count = 0
    const roomCursor = this.cursor(roomScope(roomId), memberId)
    for (const message of this.roomTimeline.get(roomId) ?? []) {
      if (message.seq <= roomCursor) continue
      if (message.authorId === memberId) continue
      count += 1
    }
    for (const thread of this.threads.values()) {
      if (thread.roomId !== roomId) continue
      if (!thread.followers.includes(memberId)) continue
      const threadCursor = this.cursor(threadScope(thread.id), memberId)
      for (const message of this.threadTimeline.get(thread.id) ?? []) {
        if (message.seq <= threadCursor) continue
        if (message.authorId === memberId) continue
        count += 1
      }
    }
    return count
  }

  isCaughtUp(memberId, scopeKey) {
    return this.cursor(scopeKey, memberId) >= this.latestForScope(scopeKey)
  }

  // -------------------------------------------------------------------------
  // 发言
  // -------------------------------------------------------------------------

  /**
   * 在房间层或线程里发一条消息。
   * 返回 {ok:true, message: Message, thread?: Thread} 或结构化失败。
   * 闸门只约束 agent；boss 直接放行。作者自己的游标自动推进（D2）。
   */
  say({ roomId, authorId, text, mentions = [], threadRootId = null } = {}) {
    const room = this.rooms.get(roomId)
    if (!room) return fail('UNKNOWN_ROOM', `房间不存在：${String(roomId)}`)
    if (room.status === 'closed') return fail('ROOM_CLOSED', `房间 ${roomId} 已关闭，不能再发言`)
    if (room.status === 'closing') return fail('ROOM_CLOSED', `房间 ${roomId} 正在收尾，不能再发言`)

    const author = this.getMemberInRoom(roomId, authorId)
    if (!author) return fail('NOT_MEMBER', `作者 ${String(authorId)} 不是房间 ${roomId} 的成员`)
    if (!isNonEmptyString(text)) return fail('BAD_ARG', '消息正文不能为空')

    if (!Array.isArray(mentions)) return fail('BAD_ARG', 'mentions 必须是成员 id 数组')
    const mentionIds = []
    for (const raw of mentions) {
      const id = typeof raw === 'string' ? raw.trim() : raw
      if (!id) return fail('BAD_ARG', 'mentions 里不能有空值')
      const member = this.members.get(id)
      if (!member || member.roomId !== roomId) {
        return fail('BAD_MENTION', `@ 的成员 ${String(id)} 不在房间 ${roomId} 里`)
      }
      if (!mentionIds.includes(id)) mentionIds.push(id)
    }

    if (threadRootId != null && room.kind === 'meeting') {
      return fail(
        'THREADS_NOT_ALLOWED',
        `会议房间 ${roomId} 禁止建线程：会议房间是全员在场、房间层对话的形态，线程只用于工作房间。`,
        '要用线程请建 kind=work 的房间；在会议房间直接 room_say 回到房间层。',
        { roomId, roomKind: room.kind },
      )
    }

    let thread = null
    let rootMessage = null
    if (threadRootId != null) {
      rootMessage = this.messages.get(String(threadRootId))
      if (!rootMessage || rootMessage.roomId !== roomId) {
        return fail('BAD_THREAD_ROOT', `根消息 ${String(threadRootId)} 不是房间 ${roomId} 的消息`)
      }
      if (rootMessage.threadRootId) {
        return fail('BAD_THREAD_ROOT', '线程不能嵌套：rootMessageId 必须指向房间层消息')
      }
      thread = this.threadsByRoot.get(rootMessage.id) ?? null
      // 第一条带 threadRootId 的消息创建线程（同一时间线的独立编号从这里开始）。
      if (!thread) thread = this.createThread(room, rootMessage)
    }

    // 闸门：只在 agent 发言时检查（boss 不受约束）。
    if (isAgentRole(author.role)) {
      const scopeKey = thread ? threadScope(thread.id) : roomScope(roomId)
      const latest = this.latestForScope(scopeKey)
      const cursor = this.cursor(scopeKey, author.id)
      if (cursor < latest) {
        const scopeLabel = thread ? '线程' : '房间层'
        const missing = latest - cursor
        return fail(
          'GATE_NOT_CAUGHT_UP',
          `你还有 ${missing} 条${scopeLabel}消息没读（你的水位 #${cursor}，最新 #${latest}），先 room_read 追平再发言。`,
          thread
            ? `先 room_read 读完本线程（rootMessageId=${rootMessage.id}），再 thread_say。`
            : `先 room_read 读完房间层（afterSeq=${cursor}），再 room_say。`,
          {
            scope: scopeKey,
            scopeType: thread ? 'thread' : 'room',
            latestSeq: latest,
            yourSeq: cursor,
            missing,
            retryable: false,
          },
        )
      }
    }

    const ts = this.now()
    let seq
    if (thread) {
      const timeline = this.threadTimeline.get(thread.id)
      seq = timeline.length + 1
      const message = {
        id: `msg${++this.counters.message}`,
        roomId,
        seq,
        threadRootId: rootMessage.id,
        threadId: thread.id,
        authorId: author.id,
        text,
        mentions: mentionIds,
        ts,
      }
      timeline.push(message)
      this.messages.set(message.id, message)
      thread.lastActivityAt = ts
      for (const memberId of mentionIds) this.addFollower(thread, memberId)
      this.setCursor(threadScope(thread.id), author.id, seq)
      this.emit('message', { room, message, thread, rootMessage })
      return {
        ok: true,
        message: this.messageView(message, author.id),
        thread: this.threadView(thread),
      }
    }

    const timeline = this.roomTimeline.get(roomId)
    seq = timeline.length + 1
    const message = {
      id: `msg${++this.counters.message}`,
      roomId,
      seq,
      threadRootId: null,
      threadId: null,
      authorId: author.id,
      text,
      mentions: mentionIds,
      ts,
    }
    timeline.push(message)
    this.messages.set(message.id, message)
    this.setCursor(roomScope(roomId), author.id, seq)
    this.emit('message', { room, message, thread: null, rootMessage: null })
    return { ok: true, message: this.messageView(message, author.id) }
  }

  /**
   * 读一条时间线（房间层默认；threadId / rootMessageId 读线程）。
   * limit 默认 10、上限 10（TD D12）；afterSeq 不允许回退到游标之前。
   * 读成功推进游标，并触发 'read' 事件（connector 用它做 catchingUp → pushing）。
   */
  read({ roomId, memberId, threadId = null, rootMessageId = null, afterSeq = null, limit = MAX_READ_LIMIT } = {}) {
    const room = this.rooms.get(roomId)
    if (!room) return fail('UNKNOWN_ROOM', `房间不存在：${String(roomId)}`)
    const member = this.getMemberInRoom(roomId, memberId)
    if (!member) return fail('NOT_MEMBER', `成员 ${String(memberId)} 不在房间 ${roomId} 里`)

    let scopeKey = roomScope(roomId)
    let thread = null
    let timeline = this.roomTimeline.get(roomId) ?? []
    let scopeType = 'room'
    if (threadId != null || rootMessageId != null) {
      thread = threadId != null ? this.getThread(String(threadId)) : this.getThreadByRoot(String(rootMessageId))
      if (!thread || thread.roomId !== roomId) {
        return fail('UNKNOWN_THREAD', `线程不存在或不属于房间 ${roomId}`)
      }
      scopeKey = threadScope(thread.id)
      timeline = this.threadTimeline.get(thread.id) ?? []
      scopeType = 'thread'
    }

    const latest = timeline.length
    const rawAfter = Number.isFinite(Number(afterSeq)) ? Math.max(0, Math.floor(Number(afterSeq))) : null
    const cursor = this.cursor(scopeKey, memberId)
    // 不允许回退读：从「游标」和「afterSeq」里更大的那个之后开始。
    const from = Math.max(cursor, rawAfter ?? 0)
    const cap = Math.max(1, Math.min(Number(limit) || MAX_READ_LIMIT, MAX_READ_LIMIT))
    const picked = timeline.filter((message) => message.seq > from).slice(0, cap)
    const nextAfterSeq = picked.length > 0 ? picked[picked.length - 1].seq : from
    if (picked.length > 0) {
      this.setCursor(scopeKey, memberId, nextAfterSeq)
      this.emit('read', { room, member, scopeKey, scopeType, thread, throughSeq: nextAfterSeq })
    }
    const yourSeq = this.cursor(scopeKey, memberId)
    return {
      ok: true,
      scope: scopeType,
      roomId,
      threadId: thread?.id ?? null,
      rootMessageId: thread?.rootMessageId ?? null,
      messages: picked.map((message) => this.messageView(message, memberId)),
      nextAfterSeq,
      hasMore: latest > nextAfterSeq,
      latestSeq: latest,
      yourSeq,
      hint:
        latest > nextAfterSeq
          ? `还有 ${latest - nextAfterSeq} 条没读，继续 room_read(afterSeq=${nextAfterSeq})。`
          : null,
    }
  }

  // -------------------------------------------------------------------------
  // 视图
  // -------------------------------------------------------------------------

  displayNameOf(memberId) {
    const member = this.members.get(memberId)
    if (member) return member.displayName
    return memberId === 'system' ? 'system' : String(memberId)
  }

  messageView(message, viewerId = null) {
    if (!message) return null
    return {
      id: message.id,
      roomId: message.roomId,
      seq: message.seq,
      threadRootId: message.threadRootId ?? null,
      threadId: message.threadId ?? null,
      authorId: message.authorId,
      author: this.displayNameOf(message.authorId),
      text: message.text,
      ts: message.ts,
      mentions: message.mentions.map((id) => this.displayNameOf(id)),
      mentionsIds: [...message.mentions],
      mentionedMe: viewerId == null ? false : message.mentions.includes(viewerId),
    }
  }

  threadView(thread) {
    if (!thread) return null
    return {
      id: thread.id,
      roomId: thread.roomId,
      rootMessageId: thread.rootMessageId,
      followers: [...thread.followers],
      followerNames: thread.followers.map((id) => this.displayNameOf(id)),
      createdAt: thread.createdAt,
      lastActivityAt: thread.lastActivityAt,
    }
  }

  // -------------------------------------------------------------------------
  // 关闭
  // -------------------------------------------------------------------------

  /** 关闭房间：status='closed'，广播 'room.closed'（装配层据此停掉投递）。 */
  // -------------------------------------------------------------------------
  // 恢复（从 SQLite 快照灌回内存态；不触发事件，也不做任何 IO）
  // -------------------------------------------------------------------------

  /**
   * 灌入持久化快照。房间/成员/消息/线程都按 id 顺序传入；游标由调用方随后 setCursor。
   * @param {{rooms?:Array, members?:Array, messages?:Array, threads?:Array}} snapshot
   */
  hydrate({ rooms = [], members = [], messages = [], threads = [] } = {}) {
    const maxSuffix = (ids, prefix) => {
      let max = 0
      for (const id of ids) {
        if (typeof id !== 'string') continue
        const match = id.match(new RegExp(`^${prefix}(\\d+)$`))
        if (match) max = Math.max(max, Number(match[1]))
      }
      return max
    }

    for (const room of rooms) {
      this.rooms.set(room.id, {
        id: room.id,
        requirementId: room.requirementId ?? null,
        kind: room.kind,
        title: room.title,
        status: room.status ?? 'open',
        createdAt: room.createdAt,
        closedAt: room.closedAt ?? null,
      })
      this.roomTimeline.set(room.id, [])
      this.membersByRoom.set(room.id, new Map())
    }
    for (const member of members) {
      this.members.set(member.id, { ...member })
      if (!this.membersByRoom.has(member.roomId)) this.membersByRoom.set(member.roomId, new Map())
      this.membersByRoom.get(member.roomId).set(member.id, { ...member })
    }
    for (const thread of threads) {
      const hydratedThread = {
        id: thread.id,
        roomId: thread.roomId,
        rootMessageId: thread.rootMessageId,
        followers: dedupe([...(thread.followers ?? [])]),
        createdAt: thread.createdAt,
        lastActivityAt: thread.lastActivityAt ?? thread.createdAt,
      }
      this.threads.set(hydratedThread.id, hydratedThread)
      this.threadsByRoot.set(hydratedThread.rootMessageId, hydratedThread)
      this.threadTimeline.set(hydratedThread.id, [])
    }
    for (const message of messages) {
      const hydratedMessage = {
        id: message.id,
        roomId: message.roomId,
        seq: message.seq,
        threadRootId: message.threadRootId ?? null,
        threadId: message.threadId ?? null,
        authorId: message.authorId,
        text: message.text,
        mentions: dedupe([...(message.mentions ?? [])]),
        ts: message.ts,
      }
      this.messages.set(hydratedMessage.id, hydratedMessage)
      if (hydratedMessage.threadId) {
        const timeline = this.threadTimeline.get(hydratedMessage.threadId)
        if (timeline) timeline.push(hydratedMessage)
        const thread = this.threads.get(hydratedMessage.threadId)
        if (thread) thread.lastActivityAt = Math.max(thread.lastActivityAt, hydratedMessage.ts)
      } else {
        const timeline = this.roomTimeline.get(hydratedMessage.roomId)
        if (timeline) timeline.push(hydratedMessage)
      }
    }

    this.counters.room = Math.max(this.counters.room, maxSuffix([...this.rooms.keys()], 'r'))
    this.counters.member = Math.max(this.counters.member, maxSuffix([...this.members.keys()], 'm'))
    this.counters.message = Math.max(this.counters.message, maxSuffix([...this.messages.keys()], 'msg'))
    this.counters.thread = Math.max(this.counters.thread, maxSuffix([...this.threads.keys()], 'th'))
    return this
  }

  closeRoom(roomId) {
    const room = this.rooms.get(roomId)
    if (!room) return fail('UNKNOWN_ROOM', `房间不存在：${String(roomId)}`)
    if (room.status === 'closed') return { ok: true, room, alreadyClosed: true }
    room.status = 'closed'
    room.closedAt = this.now()
    this.emit('room.closed', { room })
    return { ok: true, room, alreadyClosed: false }
  }

  setRoomStatus(roomId, status) {
    const room = this.rooms.get(roomId)
    if (!room) return fail('UNKNOWN_ROOM', `房间不存在：${String(roomId)}`)
    if (!ROOM_STATUSES.includes(status)) return fail('BAD_ARG', `未知房间状态：${String(status)}`)
    const previous = room.status
    room.status = status
    if (status === 'closed' && previous !== 'closed') {
      room.closedAt = this.now()
      this.emit('room.closed', { room })
    }
    return { ok: true, room }
  }
}

export function createDomain(options = {}) {
  return new RoomDomain(options)
}
