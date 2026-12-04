#!/usr/bin/env node
/* Agent Groups — 本地 mock hub（只在 hub 没起来时自测用；页面正式代码路径不依赖它）
 *
 * 只用 Node 标准库，实现 docs/api.md 的全部端点 + hub 开发者声明的扩展端点，
 * 外加把 web/ 目录静态托管在 /（方便直接 http://127.0.0.1:7701/ 打开）。
 *
 *   node web/mock-api.js              # 127.0.0.1:7701
 *   node web/mock-api.js --port 7702  # 换端口
 *
 * 数据在内存里，重启即重置。会模拟 leader 收到消息后 ~650ms 回一句并带 focusNodeId，
 * 用来验证「1 秒内出现在页面上」和「画布飘过去」。
 */
'use strict';

const http = require('http');
const fs = require('fs');
const path = require('path');
const { URL } = require('url');

const WEB_ROOT = __dirname;
const argv = process.argv.slice(2);
function arg(name, dflt) {
  const i = argv.indexOf('--' + name);
  return i >= 0 && argv[i + 1] ? argv[i + 1] : dflt;
}
const PORT = Number(arg('port', process.env.PORT || 7701));
const HOST = arg('host', '127.0.0.1');
const REPLY_DELAY = Number(arg('reply-delay', 650));

const NOW = Date.now();
const H = 3600 * 1000;
const D = 24 * H;

/* ------------------------------------------------------------------ *
 * 种子数据：和 prototype/index.html 的假数据一一对应
 * ------------------------------------------------------------------ */
const state = {
  projects: [
    { id: 'p_1', name: '游戏素材生成', createdAt: NOW - 30 * D },
    { id: 'p_2', name: '官网改版', createdAt: NOW - 22 * D },
    { id: 'p_3', name: '支付对账', createdAt: NOW - 12 * D }
  ],
  agents: [
    { id: 'ag_1', name: 'A · leader', runtime: 'dsh', cwd: '~/work/game', status: 'running' },
    { id: 'ag_2', name: 'B · leader', runtime: 'codex', cwd: '~/work/site', status: 'offline' },
    { id: 'ag_3', name: 'C · leader', runtime: 'dsh', cwd: '~/work/pay', status: 'idle' },
    { id: 'ag_4', name: '阿岚', runtime: 'dsh', cwd: '~/work/game', status: 'idle' },
    { id: 'ag_5', name: '阿禾', runtime: 'dsh', cwd: '~/work/game', status: 'idle' }
  ],
  requirements: [
    { id: 'req_1', projectId: 'p_1', title: '素材批量出图', status: 'open', leaderId: 'ag_1', createdAt: NOW - 20 * D },
    { id: 'req_2', projectId: 'p_1', title: '风格一致性合格线', status: 'open', leaderId: 'ag_1', createdAt: NOW - 9 * D },
    { id: 'req_3', projectId: 'p_2', title: '首页只动首屏', status: 'open', leaderId: 'ag_2', createdAt: NOW - 16 * D },
    { id: 'req_4', projectId: 'p_3', title: '对账批次化', status: 'open', leaderId: 'ag_3', createdAt: NOW - 10 * D }
  ],
  nodes: [
    { id: 'n_1', requirementId: 'req_1', title: '底稿这一档怎么走', body: '美术那边常规素材要快，风格不能跑。现在两条路，成本和稳定度是反着的。', x: 0, y: 0, w: 280, kind: '问题' },
    { id: 'n_2', requirementId: 'req_1', title: '图生图', body: '吃现有风格库，出图稳、返工少。\n每张多一次底稿生成，贵四成。', x: 300, y: 0, w: 280, kind: '立场' },
    { id: 'n_3', requirementId: 'req_1', title: '两档的差别', body: '```\nconst draft = strategy === "img2img"\n  ? await refine(styleRef, seed)\n  : await generate(prompt, seed);\n```', x: 0, y: 175, w: 280, kind: '证据' },
    { id: 'n_4', requirementId: 'req_1', title: '拆成两段', body: '底稿走文生图，定稿那一步再回风格库。\n\n一万张多花约 300 块，换来返工少一半。', x: 300, y: 180, w: 280, kind: '收敛' },
    { id: 'n_5', requirementId: 'req_2', title: '合格线怎么定', body: '风格一致性到哪一档算合格，现在没有可量化的口径。', x: 0, y: 0, w: 300, kind: '问题' },
    { id: 'n_6', requirementId: 'req_3', title: '首屏以外不动', body: '这次只动首屏的栅格和加载顺序，内容区一行不改。', x: 0, y: 0, w: 300, kind: '问题' },
    { id: 'n_7', requirementId: 'req_3', title: '索引方案', body: '```\nCREATE INDEX CONCURRENTLY idx_list_created\n  ON listings (created_at DESC);\n```', x: 320, y: 0, w: 280, kind: '证据' },
    { id: 'n_8', requirementId: 'req_4', title: '批次怎么切', body: '一批最多两千条，按入账时间切，异常单独落表。', x: 0, y: 0, w: 300, kind: '问题' },
    { id: 'n_9', requirementId: 'req_4', title: '异常表结构', body: '保留原始报文，方便重放和人工核。', x: 320, y: 0, w: 280, kind: '证据' },
    { id: 'n_10', requirementId: 'req_4', title: '跨零点那一批', body: '跨零点时批次边界落在两天之间，还没测到。', x: 0, y: 200, w: 300, kind: '问题' }
  ],
  rooms: [
    {
      id: 'r_1', requirementId: 'req_1', topic: '底稿那一档怎么走', status: 'open',
      createdAt: NOW - 3 * H, lastMessageAt: NOW - 55 * 60 * 1000,
      participants: [
        { name: '你', role: 'you' },
        { name: 'A · leader', role: 'leader' },
        { name: '阿岚', role: 'member' },
        { name: '阿禾', role: 'member' }
      ]
    },
    {
      id: 'r_2', requirementId: 'req_3', topic: '要在生产库上动一次索引', status: 'open',
      createdAt: NOW - 2 * H, lastMessageAt: NOW - 90 * 60 * 1000,
      participants: [
        { name: '你', role: 'you' },
        { name: 'B · leader', role: 'leader' }
      ]
    }
  ],
  messages: [
    { id: 'm_1', roomId: 'r_1', from: 'A · leader', role: 'leader', text: '这会要定一件事：底稿用图生图还是文生图。我倾向混合，但成本那块我没有把握。', focusNodeId: 'n_1', ts: NOW - 3 * H },
    { id: 'm_2', roomId: 'r_1', from: '阿岚', role: 'member', text: '图生图稳、返工少。代价是每张多一次底稿生成，成本高四成。', focusNodeId: 'n_2', ts: NOW - 3 * H + 60 * 1000 },
    { id: 'm_3', roomId: 'r_1', from: '阿禾', role: 'member', text: '文生图便宜、快，但风格得靠提示词反复磨，不稳的那批要人工挑。我把两档的差别摆到板上了。', focusNodeId: 'n_3', ts: NOW - 3 * H + 2 * 60 * 1000 },
    { id: 'm_4', roomId: 'r_1', from: '你', role: 'you', text: '@阿禾 四成是按现在的价算的？', focusNodeId: null, ts: NOW - 3 * H + 4 * 60 * 1000 },
    { id: 'm_5', roomId: 'r_1', from: '阿禾', role: 'member', text: '是。按当前单价，一万张差 1200 块左右。', focusNodeId: null, ts: NOW - 3 * H + 5 * 60 * 1000 },
    { id: 'm_6', roomId: 'r_1', from: 'A · leader', role: 'leader', text: '那不用二选一。底稿走文生图，定稿再走图生图回风格库。代价我算到板上那张表里了。', focusNodeId: 'n_4', ts: NOW - 3 * H + 6 * 60 * 1000 },
    { id: 'm_7', roomId: 'r_2', from: 'B · leader', role: 'leader', text: '这个项目定的规矩是「动线上必须先问」。我现在要做的这件事正好在这条线上，所以来问你。', focusNodeId: null, ts: NOW - 2 * H },
    { id: 'm_8', roomId: 'r_2', from: 'B · leader', role: 'leader', text: '要加的索引只读不写，重建大概 40 秒，那 40 秒里列表页会慢。我想今晚做，明天就不用手忙脚乱。', focusNodeId: null, ts: NOW - 2 * H + 20 * 1000 },
    { id: 'm_9', roomId: 'r_2', from: '你', role: 'you', text: '40 秒有人在线吗？', focusNodeId: null, ts: NOW - 2 * H + 3 * 60 * 1000 },
    { id: 'm_10', roomId: 'r_2', from: 'B · leader', role: 'leader', text: '夜里两点，最近一周这个点并发不超过三个。我可以在你批之前先跑一遍影子表验证。', focusNodeId: null, ts: NOW - 2 * H + 4 * 60 * 1000 }
  ],
  approvals: [
    {
      id: 'a_1', roomId: 'r_2', kind: 'boundary', title: '要在生产库上动一次索引',
      detail: '这个项目定的规矩是「动线上必须先问」。要加的索引只读不写，重建 40 秒，那 40 秒里列表页会慢。它想今晚做，先跑影子表验证。',
      status: 'pending', createdAt: NOW - 100 * 60 * 1000
    },
    {
      id: 'a_2', roomId: null, kind: 'claim', title: 'B · leader',
      detail: '原来那个会话三分钟前断了，手上还有一件事卡着。新会话申请接回来，会拿到 B 名下全部笔记和项目知识。',
      from: '本机 · ~/work/site · codex', cwd: '~/work/site',
      status: 'pending', createdAt: NOW - 3 * 60 * 1000
    }
  ]
};

const counters = { p: 3, req: 4, n: 10, r: 2, m: 10, a: 2, ag: 5 };
function nextId(prefix) {
  counters[prefix] = (counters[prefix] || 0) + 1;
  return prefix + '_' + counters[prefix];
}

/* ------------------------------------------------------------------ *
 * 小工具
 * ------------------------------------------------------------------ */
function json(res, code, data) {
  const body = JSON.stringify(data === undefined ? null : data);
  res.writeHead(code, {
    'Content-Type': 'application/json; charset=utf-8',
    'Content-Length': Buffer.byteLength(body),
    'Cache-Control': 'no-store',
    'Access-Control-Allow-Origin': '*'
  });
  res.end(body);
}
function cors(res) {
  res.setHeader('Access-Control-Allow-Origin', '*');
  res.setHeader('Access-Control-Allow-Methods', 'GET,POST,PATCH,OPTIONS');
  res.setHeader('Access-Control-Allow-Headers', 'Content-Type');
  res.setHeader('Access-Control-Max-Age', '600');
}
function readBody(req) {
  return new Promise((resolve, reject) => {
    let raw = '';
    req.on('data', (c) => { raw += c; if (raw.length > 2e6) { reject(new Error('payload too large')); req.destroy(); } });
    req.on('end', () => {
      if (!raw) return resolve({});
      try { resolve(JSON.parse(raw)); } catch (e) { reject(new Error('invalid json')); }
    });
    req.on('error', reject);
  });
}
function text(v) { return String(v == null ? '' : v).trim(); }
const messagesOf = (roomId) => state.messages.filter((m) => m.roomId === roomId).sort((a, b) => (a.ts || 0) - (b.ts || 0));
const nodesOf = (reqId) => state.nodes.filter((n) => n.requirementId === reqId);
const roomOf = (id) => state.rooms.find((r) => r.id === id);
const requirementOf = (id) => state.requirements.find((r) => r.id === id);
const projectOf = (id) => state.projects.find((p) => p.id === id);
const agentOf = (id) => state.agents.find((a) => a.id === id);
const approvalOf = (id) => state.approvals.find((a) => a.id === id);

/* ------------------------------------------------------------------ *
 * SSE
 * ------------------------------------------------------------------ */
const clients = new Set();
function sseSend(client, type, data) {
  try {
    client.res.write('event: ' + type + '\ndata: ' + JSON.stringify(data) + '\n\n');
  } catch (e) { /* 客户端关了 */ }
}
function broadcast(type, data, roomId) {
  clients.forEach((c) => {
    if (type === 'room' && c.room && roomId && c.room !== roomId) return;
    if (type === 'message' && c.room && roomId && c.room !== roomId) return;
    sseSend(c, type, data);
  });
}
function handleSse(req, res, roomId) {
  res.writeHead(200, {
    'Content-Type': 'text/event-stream; charset=utf-8',
    'Cache-Control': 'no-cache, no-transform',
    'Connection': 'keep-alive',
    'X-Accel-Buffering': 'no',
    'Access-Control-Allow-Origin': '*'
  });
  res.write(': connected\n\n');
  const client = { res, room: roomId || null };
  clients.add(client);

  if (roomId) {
    const room = roomOf(roomId);
    if (room) sseSend(client, 'hello', { room, messages: messagesOf(roomId) });
    else sseSend(client, 'hello', {});
  } else {
    sseSend(client, 'hello', {
      rooms: state.rooms,
      approvals: state.approvals,
      agents: state.agents
    });
  }

  const ping = setInterval(() => {
    try { res.write(': ping\n\n'); } catch (e) {}
  }, 20000);
  req.on('close', () => { clearInterval(ping); clients.delete(client); });
}

/* ------------------------------------------------------------------ *
 * 模拟：leader 收到消息后回一句，带 focusNodeId
 * ------------------------------------------------------------------ */
const replyTemplates = [
  (node) => '我把「' + node.title + '」那块更新了，你看一眼。',
  (node) => '这块我补了一版，重点在「' + node.title + '」。',
  (node) => '收到。按你说的改了一轮，板上的「' + node.title + '」跟着动了。'
];
const replyCursor = {};
function scheduleReply(roomId) {
  const room = roomOf(roomId);
  if (!room || room.status !== 'open') return;
  const req = requirementOf(room.requirementId);
  const leader = req ? agentOf(req.leaderId) : null;
  const nodes = req ? nodesOf(req.id) : [];
  const leaderName = leader ? leader.name : 'leader';
  setTimeout(() => {
    const r = roomOf(roomId);
    if (!r || r.status !== 'open') return;
    let focusNodeId = null;
    if (nodes.length) {
      const i = (replyCursor[roomId] || 0) % nodes.length;
      replyCursor[roomId] = i + 1;
      focusNodeId = nodes[i].id;
    }
    const node = nodes.find((n) => n.id === focusNodeId);
    const tpl = replyTemplates[Math.floor(Math.random() * replyTemplates.length)];
    const msg = {
      id: nextId('m'),
      roomId: roomId,
      from: leaderName,
      role: 'leader',
      text: node ? tpl(node) : '收到，我接着往下做。',
      focusNodeId: focusNodeId,
      ts: Date.now()
    };
    state.messages.push(msg);
    r.lastMessageAt = msg.ts;
    broadcast('message', msg, roomId);
  }, REPLY_DELAY);
}

/* ------------------------------------------------------------------ *
 * REST
 * ------------------------------------------------------------------ */
async function handleApi(req, res, url) {
  const p = url.pathname;
  const q = url.searchParams;
  const method = req.method;

  // health
  if (p === '/api/health' && method === 'GET') return json(res, 200, { ok: true, uptime: Math.round(process.uptime()) });

  // 项目
  if (p === '/api/projects' && method === 'GET') return json(res, 200, state.projects);
  if (p === '/api/projects' && method === 'POST') {
    const body = await readBody(req);
    const name = text(body.name);
    if (!name) return json(res, 400, { error: 'name 不能为空' });
    const project = { id: nextId('p'), name, createdAt: Date.now() };
    state.projects.push(project);
    return json(res, 200, project);
  }

  let m = p.match(/^\/api\/projects\/([^/]+)\/requirements$/);
  if (m) {
    const project = projectOf(m[1]);
    if (!project) return json(res, 404, { error: '项目不存在' });
    if (method === 'GET') return json(res, 200, state.requirements.filter((r) => r.projectId === project.id));
    if (method === 'POST') {
      const body = await readBody(req);
      const title = text(body.title);
      if (!title) return json(res, 400, { error: 'title 不能为空' });
      const requirement = {
        id: nextId('req'), projectId: project.id, title, status: 'open',
        leaderId: body.leaderId || null, createdAt: Date.now()
      };
      state.requirements.push(requirement);
      return json(res, 200, requirement);
    }
  }

  // 需求
  m = p.match(/^\/api\/requirements\/([^/]+)$/);
  if (m) {
    const requirement = requirementOf(m[1]);
    if (!requirement) return json(res, 404, { error: '需求不存在' });
    if (method === 'GET') return json(res, 200, Object.assign({}, requirement, { nodes: nodesOf(requirement.id) }));
    if (method === 'PATCH') {
      const body = await readBody(req);
      if (body.status) requirement.status = body.status;
      if (body.leaderId !== undefined) requirement.leaderId = body.leaderId;
      return json(res, 200, requirement);
    }
  }
  m = p.match(/^\/api\/requirements\/([^/]+)\/nodes$/);
  if (m && method === 'POST') {
    const requirement = requirementOf(m[1]);
    if (!requirement) return json(res, 404, { error: '需求不存在' });
    const body = await readBody(req);
    if (!text(body.title)) return json(res, 400, { error: 'title 不能为空' });
    const node = {
      id: nextId('n'), requirementId: requirement.id, title: text(body.title),
      body: body.body || '', x: Number(body.x) || 0, y: Number(body.y) || 0,
      w: Number(body.w) || 280, kind: body.kind || '问题'
    };
    state.nodes.push(node);
    return json(res, 200, node);
  }

  // 房间
  if (p === '/api/rooms' && method === 'GET') {
    let list = state.rooms;
    if (q.get('requirementId')) list = list.filter((r) => r.requirementId === q.get('requirementId'));
    if (q.get('status')) list = list.filter((r) => r.status === q.get('status'));
    return json(res, 200, list);
  }
  if (p === '/api/rooms' && method === 'POST') {
    const body = await readBody(req);
    const requirement = requirementOf(body.requirementId);
    if (!requirement) return json(res, 400, { error: 'requirementId 无效' });
    const topic = text(body.topic);
    if (!topic) return json(res, 400, { error: 'topic 不能为空' });
    const room = {
      id: nextId('r'), requirementId: requirement.id, topic, status: 'open',
      participants: Array.isArray(body.participants) ? body.participants : [],
      createdAt: Date.now(), lastMessageAt: null
    };
    state.rooms.push(room);
    broadcast('room', room, room.id);
    return json(res, 200, room);
  }
  m = p.match(/^\/api\/rooms\/([^/]+)$/);
  if (m && method === 'GET') {
    const room = roomOf(m[1]);
    if (!room) return json(res, 404, { error: '房间不存在' });
    return json(res, 200, Object.assign({}, room, { messages: messagesOf(room.id) }));
  }
  m = p.match(/^\/api\/rooms\/([^/]+)\/messages$/);
  if (m && method === 'POST') {
    const room = roomOf(m[1]);
    if (!room) return json(res, 404, { error: '房间不存在' });
    const body = await readBody(req);
    const content = text(body.text);
    if (!content) return json(res, 400, { error: 'text 不能为空' });
    const msg = {
      id: nextId('m'), roomId: room.id,
      from: body.from || '你', role: body.role || 'you', text: content,
      focusNodeId: body.focusNodeId || null, ts: Date.now()
    };
    state.messages.push(msg);
    room.lastMessageAt = msg.ts;
    broadcast('message', msg, room.id);
    if (msg.role !== 'leader') scheduleReply(room.id);
    return json(res, 200, msg);
  }
  m = p.match(/^\/api\/rooms\/([^/]+)\/close$/);
  if (m && method === 'POST') {
    const room = roomOf(m[1]);
    if (!room) return json(res, 404, { error: '房间不存在' });
    const body = await readBody(req);
    room.status = 'closed';
    room.closedAt = Date.now();
    room.knowledgeItems = Array.isArray(body.knowledgeItems) ? body.knowledgeItems.map(text).filter(Boolean) : [];
    broadcast('room', room, room.id);
    return json(res, 200, { ok: true });
  }

  // 会话
  if (p === '/api/agents' && method === 'GET') return json(res, 200, state.agents);
  if (p === '/api/agents' && method === 'POST') {
    const body = await readBody(req);
    const name = text(body.name);
    if (!name) return json(res, 400, { error: 'name 不能为空' });
    const agent = {
      id: nextId('ag'), name, runtime: body.runtime || 'dsh',
      cwd: text(body.cwd) || '~', status: 'idle'
    };
    state.agents.push(agent);
    broadcast('agent', agent);
    return json(res, 200, agent);
  }
  m = p.match(/^\/api\/agents\/([^/]+)$/);
  if (m && method === 'PATCH') {
    const agent = agentOf(m[1]);
    if (!agent) return json(res, 404, { error: '会话不存在' });
    const body = await readBody(req);
    if (body.status) agent.status = body.status;
    broadcast('agent', agent);
    return json(res, 200, agent);
  }
  m = p.match(/^\/api\/agents\/([^/]+)\/say$/);
  if (m && method === 'POST') {
    const agent = agentOf(m[1]);
    if (!agent) return json(res, 404, { error: '会话不存在' });
    const body = await readBody(req);
    // mock 里只留痕，不真的去唤起外部会话
    return json(res, 200, { ok: true, agentId: agent.id, text: text(body.text) });
  }

  // 批准
  if (p === '/api/approvals' && method === 'GET') {
    let list = state.approvals;
    if (q.get('status')) list = list.filter((a) => a.status === q.get('status'));
    if (q.get('room')) list = list.filter((a) => a.roomId === q.get('room'));
    if (q.get('kind')) list = list.filter((a) => a.kind === q.get('kind'));
    return json(res, 200, list);
  }
  if (p === '/api/approvals' && method === 'POST') {
    const body = await readBody(req);
    const approval = {
      id: nextId('a'), roomId: body.roomId || null, kind: body.kind || 'boundary',
      title: text(body.title), detail: text(body.detail), status: 'pending', createdAt: Date.now()
    };
    if (!approval.title) return json(res, 400, { error: 'title 不能为空' });
    state.approvals.push(approval);
    broadcast('approval', approval);
    return json(res, 200, approval);
  }
  m = p.match(/^\/api\/approvals\/([^/]+)$/);
  if (m) {
    const approval = approvalOf(m[1]);
    if (!approval) return json(res, 404, { error: '批准不存在' });
    if (method === 'GET') return json(res, 200, approval);
    if (method === 'POST') {
      const body = await readBody(req);
      approval.status = body.granted ? 'granted' : 'denied';
      approval.decidedAt = Date.now();
      broadcast('approval', approval);
      return json(res, 200, { ok: true, approval });
    }
  }

  return json(res, 404, { error: 'not_found', path: p });
}

/* ------------------------------------------------------------------ *
 * 静态托管 web/
 * ------------------------------------------------------------------ */
const MIME = {
  '.html': 'text/html; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.json': 'application/json; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.jpg': 'image/jpeg',
  '.ico': 'image/x-icon',
  '.map': 'application/json; charset=utf-8'
};
function serveStatic(req, res, pathname) {
  let rel = decodeURIComponent(pathname);
  if (rel === '/' || rel === '') rel = '/index.html';
  const file = path.resolve(WEB_ROOT, '.' + rel);
  if (!file.startsWith(WEB_ROOT + path.sep) && file !== path.join(WEB_ROOT, 'index.html')) {
    res.writeHead(403, { 'Content-Type': 'text/plain; charset=utf-8' });
    return res.end('forbidden');
  }
  fs.readFile(file, (err, buf) => {
    if (err) {
      res.writeHead(404, { 'Content-Type': 'text/plain; charset=utf-8' });
      return res.end('not found');
    }
    res.writeHead(200, {
      'Content-Type': MIME[path.extname(file).toLowerCase()] || 'application/octet-stream',
      'Cache-Control': 'no-store'
    });
    res.end(buf);
  });
}

/* ------------------------------------------------------------------ *
 * 启动
 * ------------------------------------------------------------------ */
const server = http.createServer((req, res) => {
  cors(res);
  if (req.method === 'OPTIONS') { res.writeHead(204); return res.end(); }
  let url;
  try { url = new URL(req.url, 'http://' + (req.headers.host || HOST + ':' + PORT)); }
  catch (e) { res.writeHead(400); return res.end(); }

  if (url.pathname === '/api/events' && req.method === 'GET') {
    return handleSse(req, res, url.searchParams.get('room'));
  }
  if (url.pathname.startsWith('/api/')) {
    handleApi(req, res, url).catch((e) => {
      console.error('[api]', req.method, url.pathname, e.message);
      if (!res.headersSent) json(res, 400, { error: e.message || 'bad request' });
      else res.end();
    });
    return;
  }
  if (req.method !== 'GET' && req.method !== 'HEAD') { res.writeHead(405); return res.end(); }
  serveStatic(req, res, url.pathname);
});

server.listen(PORT, HOST, () => {
  console.log('mock hub listening on http://' + HOST + ':' + PORT);
  console.log('  API  : http://' + HOST + ':' + PORT + '/api/health');
  console.log('  页面 : http://' + HOST + ':' + PORT + '/  （也可以直接打开 web/index.html）');
  console.log('  数据在内存里，重启即重置。');
});

function shutdown() {
  // SSE 连接是长连接，server.close() 会一直等；先全部强制断掉再退
  try { clients.forEach((c) => { try { c.res.end(); } catch (e) {} }); clients.clear(); } catch (e) {}
  try { if (typeof server.closeAllConnections === 'function') server.closeAllConnections(); } catch (e) {}
  server.close(() => process.exit(0));
  setTimeout(() => process.exit(0), 400).unref();
}
process.on('SIGINT', shutdown);
process.on('SIGTERM', shutdown);
