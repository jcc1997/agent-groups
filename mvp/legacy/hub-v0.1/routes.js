// routes.js — REST 路由表。
//
// 契约端点严格按 docs/api.md 实现；契约缺口用「扩展端点」补，清单和理由见 hub/notes.md。
// handler 返回普通对象 → server 以 200 JSON 返回；SSE 这类自己写响应的返回 RESPONSE_HANDLED。

import { RESPONSE_HANDLED } from './http.js';
import { badRequest } from './errors.js';

const REQUIREMENT_STATUS = ['open', 'closed'];
const AGENT_STATUS = ['running', 'idle', 'offline'];
const APPROVAL_KINDS = ['claim', 'boundary'];

export function registerRoutes(router, { store, sse }) {
  // ---- 基础 ----
  router.get('/', () => ({ ok: true, service: 'agent-groups-hub', api: '/api', contract: 'docs/api.md' }));
  router.get('/api/health', () => ({ ok: true, uptime: Number(process.uptime().toFixed(3)) }));

  // ---- 项目（只有人能建，agent 没这个接口）----
  router.get('/api/projects', () => store.listProjects());
  router.post('/api/projects', ({ body }) => store.createProject(requireText(body, 'name', '项目名')));

  // ---- 需求 ----
  router.get('/api/projects/:id/requirements', ({ params }) => {
    store.requireProject(params.id);
    return store.listRequirements(params.id);
  });
  router.post('/api/projects/:id/requirements', ({ params, body }) =>
    store.createRequirement(params.id, requireText(body, 'title', '需求标题')),
  );

  router.get('/api/requirements/:id', ({ params }) => {
    const requirement = store.requireRequirement(params.id);
    // 契约：需求详情含 nodes（画布节点挂在需求上，不跟会议绑定）
    return { ...requirement, nodes: store.listNodes(requirement.id) };
  });

  // 扩展：契约没有需求的更新端点，状态枚举 open|closed 和 leaderId 就永远写不进去。
  router.patch('/api/requirements/:id', ({ params, body }) => {
    const patch = {};
    if ('status' in body) {
      if (!REQUIREMENT_STATUS.includes(body.status)) throw badRequest('status 必须是 open|closed');
      patch.status = body.status;
    }
    if ('leaderId' in body) {
      if (body.leaderId !== null && typeof body.leaderId !== 'string') {
        throw badRequest('leaderId 必须是字符串或 null');
      }
      patch.leaderId = body.leaderId;
    }
    if (Object.keys(patch).length === 0) throw badRequest('没有可更新的字段（status / leaderId）');
    return store.updateRequirement(params.id, patch);
  });

  router.post('/api/requirements/:id/nodes', ({ params, body }) => {
    store.requireRequirement(params.id);
    return store.createNode(params.id, {
      title: requireText(body, 'title', '节点标题'),
      body: optionalText(body, 'body', ''),
      x: optionalNumber(body, 'x', 0),
      y: optionalNumber(body, 'y', 0),
      w: optionalNumber(body, 'w', 320),
      kind: optionalText(body, 'kind', 'text'),
    });
  });

  // ---- 房间（会议）----
  router.post('/api/rooms', ({ body }) => {
    const requirementId = requireText(body, 'requirementId', 'requirementId');
    store.requireRequirement(requirementId);
    return store.createRoom({
      requirementId,
      topic: optionalText(body, 'topic', ''),
      participants: parseParticipants(body.participants),
    });
  });

  // 扩展：契约只有房间详情，没有列表；需求详情也只含 nodes，前端没处发现“开着的会”。
  router.get('/api/rooms', ({ query }) => store.listRooms(query.get('requirementId') || undefined));

  router.get('/api/rooms/:id', ({ params }) => {
    const room = store.requireRoom(params.id);
    // 契约：房间详情含 messages
    return { ...room, messages: store.listMessages(room.id) };
  });

  router.post('/api/rooms/:id/messages', ({ params, body }) => {
    const focusNodeId = optionalText(body, 'focusNodeId', null);
    return store.createMessage(params.id, {
      from: optionalText(body, 'from', 'user'),
      role: optionalText(body, 'role', 'user'),
      text: requireText(body, 'text', '消息内容'),
      // 前端清空锚点时可能传 ""，统一成 null
      focusNodeId: focusNodeId === '' ? null : focusNodeId,
    });
  });

  // 收尾：先列“打算补进项目知识的几条”，人点头后前端调这个把会关掉。
  router.post('/api/rooms/:id/close', ({ params, body }) => {
    store.closeRoom(params.id, parseKnowledgeItems(body.knowledgeItems));
    return { ok: true };
  });

  // ---- 会话（agent）----
  router.get('/api/agents', () => store.listAgents());
  router.post('/api/agents', ({ body }) =>
    store.createAgent({
      name: requireText(body, 'name', '会话名'),
      runtime: optionalText(body, 'runtime', 'unknown'),
      cwd: optionalText(body, 'cwd', ''),
    }),
  );

  // 扩展：契约没有状态上报入口，不然 agent SSE 事件永远触发不了。
  router.patch('/api/agents/:id', ({ params, body }) => {
    const patch = {};
    for (const field of ['name', 'runtime', 'cwd']) {
      if (!(field in body)) continue;
      if (typeof body[field] !== 'string') throw badRequest(`字段 ${field} 必须是字符串`);
      patch[field] = body[field];
    }
    if ('status' in body) {
      if (!AGENT_STATUS.includes(body.status)) throw badRequest('status 必须是 running|idle|offline');
      patch.status = body.status;
    }
    if (Object.keys(patch).length === 0) return store.requireAgent(params.id);
    return store.updateAgent(params.id, patch);
  });

  router.post('/api/agents/:id/say', ({ params, body }) =>
    store.sayToAgent(params.id, requireText(body, 'text', '消息内容')),
  );

  // ---- 批准 ----
  // 扩展：契约的对象表里有 Approval，但 REST 表里只有“决定”，没有创建。
  router.post('/api/approvals', ({ body }) => {
    const kind = optionalText(body, 'kind', 'claim');
    if (!APPROVAL_KINDS.includes(kind)) throw badRequest(`kind 必须是 ${APPROVAL_KINDS.join('|')}`);
    return store.createApproval({
      roomId: optionalText(body, 'roomId', null),
      kind,
      title: requireText(body, 'title', '批准标题'),
      detail: optionalText(body, 'detail', ''),
    });
  });

  // 扩展：待办页需要“pending 的批准”。
  router.get('/api/approvals', ({ query }) =>
    store.listApprovals({
      status: query.get('status') || undefined,
      roomId: query.get('room') || undefined,
      kind: query.get('kind') || undefined,
    }),
  );
  router.get('/api/approvals/:id', ({ params }) => store.requireApproval(params.id));

  router.post('/api/approvals/:id', ({ params, body }) => {
    if (typeof body.granted !== 'boolean') throw badRequest('字段 granted 必须是布尔值');
    return store.decideApproval(params.id, body.granted);
  });

  // ---- SSE ----
  router.get('/api/events', ({ req, res, query }) => {
    const roomId = query.get('room');
    const room = roomId ? store.requireRoom(roomId) : null;
    sse.addClient(req, res, room);
    return RESPONSE_HANDLED;
  });
}

// ---------------------------------------------------------------------------
// 入参校验：未知字段一律忽略，只校验用到的字段。
// ---------------------------------------------------------------------------

function requireText(body, field, label) {
  const value = body[field];
  if (typeof value !== 'string' || value.trim() === '') {
    throw badRequest(`字段 ${label || field} 必须是非空字符串`);
  }
  return value;
}

function optionalText(body, field, fallback) {
  const value = body[field];
  if (value === undefined || value === null) return fallback;
  if (typeof value !== 'string') throw badRequest(`字段 ${field} 必须是字符串`);
  return value;
}

function optionalNumber(body, field, fallback) {
  const value = body[field];
  if (value === undefined || value === null) return fallback;
  const num = Number(value);
  if (!Number.isFinite(num)) throw badRequest(`字段 ${field} 必须是数字`);
  return num;
}

/** participants: [{name, role}]，未知字段忽略。 */
function parseParticipants(value) {
  if (value === undefined || value === null) return [];
  if (!Array.isArray(value)) throw badRequest('participants 必须是数组');
  return value
    .filter((item) => item && typeof item === 'object' && !Array.isArray(item))
    .map((item) => ({ name: String(item.name ?? ''), role: String(item.role ?? '') }));
}

/** knowledgeItems: string[]，收尾时“打算补进项目知识的几条”。 */
function parseKnowledgeItems(value) {
  if (value === undefined || value === null) return [];
  if (!Array.isArray(value)) throw badRequest('knowledgeItems 必须是字符串数组');
  return value.map((item) => {
    if (typeof item !== 'string') throw badRequest('knowledgeItems 必须是字符串数组');
    return item;
  });
}
