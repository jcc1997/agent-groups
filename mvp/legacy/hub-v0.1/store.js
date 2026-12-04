// store.js — 领域数据与落盘。
//
// 契约（docs/api.md）：写操作先追加事件到 data/events.jsonl，再写 data/state.json 快照。
// 顺序在 _commit() 里固定死：追加事件 → 内存更新 → 原子写快照 → 广播事件。
// 读路径直接读内存快照；本地单人使用，整份 JSON 写盘足够。

import fs from 'node:fs';
import path from 'node:path';
import { EventEmitter } from 'node:events';
import { HttpError, notFound } from './errors.js';

/** 每类对象的 id 前缀，id 形如 p_1 / req_2 / n_3 / r_1 / m_9 / a_1 / ag_1。 */
export const ID_PREFIX = {
  project: 'p',
  requirement: 'req',
  node: 'n',
  room: 'r',
  message: 'm',
  approval: 'a',
  agent: 'ag',
};

const STATE_VERSION = 1;

function emptyState() {
  return {
    version: STATE_VERSION,
    seq: 0, // 事件序号，从 1 开始
    counters: {}, // 每类对象的自增计数
    projects: {},
    requirements: {},
    nodes: {},
    rooms: {},
    messages: {},
    approvals: {},
    agents: {},
  };
}

export class Store extends EventEmitter {
  constructor(dataDir) {
    super();
    this.dataDir = dataDir;
    this.statePath = path.join(dataDir, 'state.json');
    this.eventsPath = path.join(dataDir, 'events.jsonl');
    this.state = emptyState();
  }

  /** 启动时加载快照；目录不存在则创建，快照不存在则从空状态开始。 */
  load() {
    fs.mkdirSync(this.dataDir, { recursive: true });
    if (!fs.existsSync(this.statePath)) return this.state;
    const raw = fs.readFileSync(this.statePath, 'utf8');
    let saved;
    try {
      saved = JSON.parse(raw);
    } catch {
      throw new Error(`state.json 不是合法 JSON，拒绝启动以便人工检查: ${this.statePath}`);
    }
    this.state = { ...emptyState(), ...saved };
    return this.state;
  }

  // ---------------------------------------------------------------------------
  // 落盘与事件
  // ---------------------------------------------------------------------------

  _nextId(kind) {
    const prefix = ID_PREFIX[kind];
    const next = (this.state.counters[prefix] || 0) + 1;
    this.state.counters[prefix] = next;
    return `${prefix}_${next}`;
  }

  /**
   * 所有写操作的唯一入口。
   * @param {string} type 事件类型，如 project.created / message.created
   * @param {object} payload 事件内容（含完整对象，便于以后重放）
   * @param {Function|null} apply 在事件落盘之后、快照落盘之前修改内存状态
   */
  _commit(type, payload, apply) {
    const event = { seq: this.state.seq + 1, type, payload, ts: Date.now() };
    this._appendEvent(event);
    this.state.seq = event.seq;
    if (apply) apply(this.state);
    this._writeSnapshot();
    this.emit('event', event);
    return event;
  }

  _appendEvent(event) {
    try {
      fs.appendFileSync(this.eventsPath, `${JSON.stringify(event)}\n`);
    } catch (err) {
      console.error('[store] 追加事件失败:', err);
      throw new HttpError(500, '事件日志写入失败');
    }
  }

  /** 先写临时文件再 rename，避免进程中断留下半个快照。 */
  _writeSnapshot() {
    const tmpPath = `${this.statePath}.tmp`;
    try {
      fs.writeFileSync(tmpPath, JSON.stringify(this.state, null, 2));
      fs.renameSync(tmpPath, this.statePath);
    } catch (err) {
      // 事件已经落盘，内存状态也一致；快照写失败只告警，不把请求打成 500。
      console.error('[store] 写快照失败:', err);
    }
  }

  // ---------------------------------------------------------------------------
  // 项目
  // ---------------------------------------------------------------------------

  listProjects() {
    return Object.values(this.state.projects);
  }

  getProject(id) {
    return this.state.projects[id] || null;
  }

  requireProject(id) {
    const project = this.getProject(id);
    if (!project) throw notFound(`项目不存在: ${id}`);
    return project;
  }

  createProject(name) {
    const project = { id: this._nextId('project'), name, createdAt: Date.now() };
    this._commit('project.created', { project }, (state) => {
      state.projects[project.id] = project;
    });
    return project;
  }

  // ---------------------------------------------------------------------------
  // 需求
  // ---------------------------------------------------------------------------

  listRequirements(projectId) {
    return Object.values(this.state.requirements).filter((r) => r.projectId === projectId);
  }

  getRequirement(id) {
    return this.state.requirements[id] || null;
  }

  requireRequirement(id) {
    const requirement = this.getRequirement(id);
    if (!requirement) throw notFound(`需求不存在: ${id}`);
    return requirement;
  }

  createRequirement(projectId, title) {
    this.requireProject(projectId);
    const requirement = {
      id: this._nextId('requirement'),
      projectId,
      title,
      status: 'open',
      leaderId: null,
      createdAt: Date.now(),
    };
    this._commit('requirement.created', { requirement }, (state) => {
      state.requirements[requirement.id] = requirement;
    });
    return requirement;
  }

  /** 扩展端点用：目前只允许改 status / leaderId。 */
  updateRequirement(id, patch) {
    const current = this.requireRequirement(id);
    const requirement = { ...current, ...patch };
    this._commit('requirement.updated', { requirement, changes: patch }, (state) => {
      state.requirements[id] = requirement;
    });
    return requirement;
  }

  // ---------------------------------------------------------------------------
  // 白板节点（挂在需求上，跟具体会议无关，见 docs/design.md §5）
  // ---------------------------------------------------------------------------

  listNodes(requirementId) {
    return Object.values(this.state.nodes).filter((n) => n.requirementId === requirementId);
  }

  createNode(requirementId, fields) {
    this.requireRequirement(requirementId);
    const node = {
      id: this._nextId('node'),
      requirementId,
      title: fields.title,
      body: fields.body,
      x: fields.x,
      y: fields.y,
      w: fields.w,
      kind: fields.kind,
      createdAt: Date.now(), // 契约外的补充字段，前端可忽略
    };
    this._commit('node.created', { node }, (state) => {
      state.nodes[node.id] = node;
    });
    return node;
  }

  // ---------------------------------------------------------------------------
  // 房间（会议）
  // ---------------------------------------------------------------------------

  listRooms(requirementId) {
    const rooms = Object.values(this.state.rooms);
    return requirementId ? rooms.filter((r) => r.requirementId === requirementId) : rooms;
  }

  getRoom(id) {
    return this.state.rooms[id] || null;
  }

  requireRoom(id) {
    const room = this.getRoom(id);
    if (!room) throw notFound(`房间不存在: ${id}`);
    return room;
  }

  createRoom({ requirementId, topic, participants }) {
    this.requireRequirement(requirementId);
    const room = {
      id: this._nextId('room'),
      requirementId,
      topic,
      status: 'open',
      participants,
      createdAt: Date.now(), // 契约外的补充字段，前端可忽略
    };
    this._commit('room.created', { room }, (state) => {
      state.rooms[room.id] = room;
    });
    return room;
  }

  /**
   * 关房间。幂等：已关的房间再关一次直接返回，不重复写事件。
   * knowledgeItems 是收尾时“打算补进项目知识的几条”（v0.1 只记录，不写知识库）。
   */
  closeRoom(id, knowledgeItems) {
    const current = this.requireRoom(id);
    if (current.status === 'closed') return current;
    const room = { ...current, status: 'closed', knowledgeItems };
    this._commit('room.closed', { room, knowledgeItems }, (state) => {
      state.rooms[id] = room;
    });
    return room;
  }

  // ---------------------------------------------------------------------------
  // 消息
  // ---------------------------------------------------------------------------

  listMessages(roomId) {
    return Object.values(this.state.messages).filter((m) => m.roomId === roomId);
  }

  createMessage(roomId, fields) {
    this.requireRoom(roomId);
    const message = {
      id: this._nextId('message'),
      roomId,
      from: fields.from,
      role: fields.role,
      text: fields.text,
      focusNodeId: fields.focusNodeId,
      ts: Date.now(),
    };
    this._commit('message.created', { message }, (state) => {
      state.messages[message.id] = message;
    });
    return message;
  }

  // ---------------------------------------------------------------------------
  // 批准
  // ---------------------------------------------------------------------------

  listApprovals({ status, roomId, kind } = {}) {
    return Object.values(this.state.approvals).filter((a) => {
      if (status && a.status !== status) return false;
      if (kind && a.kind !== kind) return false;
      if (roomId && a.roomId !== roomId) return false;
      return true;
    });
  }

  getApproval(id) {
    return this.state.approvals[id] || null;
  }

  requireApproval(id) {
    const approval = this.getApproval(id);
    if (!approval) throw notFound(`批准不存在: ${id}`);
    return approval;
  }

  createApproval({ roomId, kind, title, detail }) {
    if (roomId) this.requireRoom(roomId);
    const approval = {
      id: this._nextId('approval'),
      roomId: roomId || null,
      kind,
      title,
      detail,
      status: 'pending',
      createdAt: Date.now(), // 契约外的补充字段，前端可忽略
    };
    this._commit('approval.created', { approval }, (state) => {
      state.approvals[approval.id] = approval;
    });
    return approval;
  }

  /** 决定批准；重复同样的决定是幂等的（不重复写事件）。 */
  decideApproval(id, granted) {
    const current = this.requireApproval(id);
    const status = granted ? 'granted' : 'denied';
    if (current.status === status) return current;
    const approval = { ...current, status, decidedAt: Date.now() };
    this._commit('approval.decided', { approval }, (state) => {
      state.approvals[id] = approval;
    });
    return approval;
  }

  // ---------------------------------------------------------------------------
  // 会话（agent）
  // ---------------------------------------------------------------------------

  listAgents() {
    return Object.values(this.state.agents);
  }

  getAgent(id) {
    return this.state.agents[id] || null;
  }

  requireAgent(id) {
    const agent = this.getAgent(id);
    if (!agent) throw notFound(`会话不存在: ${id}`);
    return agent;
  }

  createAgent({ name, runtime, cwd }) {
    // hub 不直接拉会话，创建时不知道真实运行状态，先记 idle；运行时通过 PATCH 上报。
    const agent = {
      id: this._nextId('agent'),
      name,
      runtime,
      cwd,
      status: 'idle',
      createdAt: Date.now(), // 契约外的补充字段，前端可忽略
    };
    this._commit('agent.created', { agent }, (state) => {
      state.agents[agent.id] = agent;
    });
    return agent;
  }

  updateAgent(id, patch) {
    const current = this.requireAgent(id);
    const agent = { ...current, ...patch };
    this._commit('agent.updated', { agent, changes: patch }, (state) => {
      state.agents[id] = agent;
    });
    return agent;
  }

  /**
   * 往会话投一条消息。v0.1 hub 没有运行时通道，这里只做「记录 + 广播」：
   * 事件落盘、SSE 推给前端；真正把话送进会话由 runtime 适配层负责（见 hub/notes.md）。
   */
  sayToAgent(id, text) {
    const agent = this.requireAgent(id);
    const at = Date.now();
    const delivery = { agentId: agent.id, agentName: agent.name, text, at };
    this._commit('agent.say', delivery, null);
    return { ok: true, ...delivery };
  }
}
