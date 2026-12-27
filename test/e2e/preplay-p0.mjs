#!/usr/bin/env node
// preplay-p0.mjs — drive the P0 scripted fake-runtime flow to its completed
// state on an isolated, empty Hub started with `--script p0`.
//
// `deploy/preview/preview.sh up --pr <ref> --script p0 --name <name>` starts
// an empty preview Hub with `test/e2e/scripts/p0.yaml` mounted for the fake
// runtime and prints a ready-to-open URL containing the random boss token.
// This script uses only the Hub's boss HTTP API (no browser, no filesystem
// access to Hub data) so it works against a local throwaway Hub or a remote
// preview URL:
//
//   node test/e2e/preplay-p0.mjs 'https://43-153-79-19.sslip.io:9010/?token=...'
//
// What it does (the Boss steps of PRD 7.3 F1-F4):
//   1. Creates the singleton fake-runtime CoS and starts it (F1 setup),
//      finishes onboarding so the Hub's onboarding kickoff wakes CoS segment 1
//      and CoS speaks first in CoS Chat.
//   2. Sends the Boss idea, waits for CoS's question, sends the answer, waits
//      for CoS's whiteboard link + Playbook + two issues summary (F2).
//   3. Sends "开工" and waits, with no further Boss actions, for the automatic
//      cascade to finish: Leader 小周, Niuma 阿牛, Frame, task + Brief,
//      Handback approved, Final Rollup approved, first issue accepted, second
//      issue assigned, and CoS's final report (F3-F4).
//   4. Verifies the final state through the Hub API (project, Playbook,
//      prd.board.jsonl, both issues, task, agents, and the messages/decision
//      records in CoS Chat, the Leader room and the Niuma team room).
//
// Safety / idempotency:
//   - Only calls the Hub API; never touches data directories or production
//     paths, and performs no destructive operation.
//   - If the completed P0 state is already present it prints a summary and
//     exits 0 without making any change.
//   - If Boss messages from a different conversation are found it refuses to
//     continue before writing anything.
//   - Boss messages use stable clientRequestId values, so a retried POST
//     cannot duplicate a message.
//
// Usage:
//   node test/e2e/preplay-p0.mjs [options] <preview-url>
//   node test/e2e/preplay-p0.mjs --url <preview-url> [--token <boss-token>]
//
// Options:
//   --url <url>         Preview URL printed by preview.sh (may contain ?token=)
//   --token <token>     Boss token when the URL has no ?token= parameter
//   --timeout <sec>     Overall wait timeout in seconds (default: 90)
//   -h, --help          Show this help
//
// Exits 0 when the completed state is verified, non-zero with a clear error
// explaining what was missing or failed otherwise.

const EXPECTED_BOSS_TEXTS = [
  '我想做一个记账本，断网的时候也能记账，联网后自动同步。',
  '断网时也要能新增和修改，回来再同步就行。',
  '开工',
];

const COS_GREETING = '你好，我是 CoS';
const COS_QUESTION = '断网时只能查看';
const COS_BOARD_LINK = '我先写了一版白板';
const COS_F2_SUMMARY = '白板你看过了';
const COS_FINAL = '第一个 issue「断网也能记账」已经验收通过';
const COS_FINAL_SECOND = '同步不重复';
const COS_LEADER_ASSIGN = '小周，先做这个 issue';
const COS_LEADER_GO = '动手吧';
const COS_FINAL_APPROVAL = '通过。「断网也能记账」';
const COS_SECOND_ASSIGN = '接着做第二个 issue「同步不重复」';
const LEADER_FRAME = '收到。我理解要做的是';
const LEADER_SECOND_ACK = '收到，第二个 issue';
const LEADER_TASK_ASSIGN = '@阿牛 做这个 task';
const NIUMA_QUESTION = '确认一下：本地存储用 JSONL';
const LEADER_ANSWER = '可以，就用 JSONL';
const LEADER_HANDBACK_APPROVAL = '通过。断网记账和重启恢复我都看过了';
const HAND_BACK_BODY = 'Handback：实现断网记账和本地存储';
const FINAL_ROLLUP_BODY = 'Final Rollup：断网也能记账';

const EXPECTED_TASK_TITLE = '实现断网记账和本地存储';
const EXPECTED_PROJECT_NAME = '记账本';
const EXPECTED_ISSUE_1 = '断网也能记账';
const EXPECTED_ISSUE_2 = '同步不重复';
const EXPECTED_LEADER_NAME = '小周';
const EXPECTED_NIUMA_NAME = '阿牛';

const enc = encodeURIComponent;
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

class ApiError extends Error {
  constructor(method, path, status, payload) {
    const err = payload && typeof payload === 'object' ? payload.error : null;
    const detail = err
      ? `${err.code || 'ERROR'}: ${err.message || ''}${err.hint ? ` (${err.hint})` : ''}`
      : JSON.stringify(payload);
    super(`${method} ${path} -> HTTP ${status} ${detail}`);
    this.name = 'ApiError';
    this.status = status;
    this.code = err?.code || '';
  }
}

class HubClient {
  constructor(baseURL, token) {
    this.baseURL = baseURL;
    this.token = token;
  }

  async request(method, path, { body, allow404 = false, timeoutMs = 15000 } = {}) {
    let res;
    try {
      res = await fetch(`${this.baseURL}${path}`, {
        method,
        headers: {
          Authorization: `Bearer ${this.token}`,
          ...(body !== undefined ? { 'Content-Type': 'application/json' } : {}),
        },
        body: body !== undefined ? JSON.stringify(body) : undefined,
        signal: AbortSignal.timeout(timeoutMs),
      });
    } catch (err) {
      const reason = err?.name === 'TimeoutError'
        ? `request timed out after ${timeoutMs}ms`
        : err?.cause?.message || err?.message || String(err);
      throw new Error(`${method} ${path} failed: ${reason}`);
    }
    const text = await res.text();
    let payload = null;
    try {
      payload = text ? JSON.parse(text) : null;
    } catch {
      payload = { raw: text };
    }
    if (res.status === 404 && allow404) return null;
    if (!res.ok) throw new ApiError(method, path, res.status, payload);
    if (payload && typeof payload === 'object' && 'data' in payload) return payload.data;
    return payload;
  }

  get(path, options) { return this.request('GET', path, options); }
  post(path, body, options) { return this.request('POST', path, { ...options, body }); }
  patch(path, body, options) { return this.request('PATCH', path, { ...options, body }); }
}

function usageText() {
  return `Usage: node test/e2e/preplay-p0.mjs [options] <preview-url>
       node test/e2e/preplay-p0.mjs --url <preview-url> [--token <boss-token>]

Drives an empty Hub started with --script p0 to the completed P0 state and
verifies it through the boss HTTP API.

Options:
  --url <url>       Preview URL printed by preview.sh (may contain ?token=)
  --token <token>   Boss token when the URL has no ?token= parameter
  --timeout <sec>   Overall wait timeout in seconds (default: 90)
  -h, --help        Show this help
`;
}

function parseArgs(argv) {
  const opts = { url: '', token: '', timeout: 90, help: false };
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i];
    if (arg === '-h' || arg === '--help') {
      opts.help = true;
      continue;
    }
    if (arg === '--url' || arg === '--token' || arg === '--timeout') {
      const value = argv[i + 1];
      if (value === undefined || value.startsWith('--')) {
        throw new Error(`${arg} requires a value`);
      }
      i += 1;
      if (arg === '--url') opts.url = value;
      else if (arg === '--token') opts.token = value;
      else {
        if (!/^\d+$/.test(value) || Number(value) <= 0) {
          throw new Error(`--timeout must be a positive integer number of seconds (got ${JSON.stringify(value)})`);
        }
        opts.timeout = Number(value);
      }
      continue;
    }
    if (arg.startsWith('--')) throw new Error(`unknown option ${arg}`);
    if (opts.url) throw new Error(`unexpected argument ${arg}`);
    opts.url = arg;
  }
  return opts;
}

function resolveTarget(opts) {
  if (!opts.url) throw new Error('preview URL is required (or --url <url>)');
  let parsed;
  try {
    parsed = new URL(opts.url);
  } catch {
    throw new Error(`invalid preview URL ${JSON.stringify(opts.url)}`);
  }
  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
    throw new Error(`preview URL must be http(s) (got ${parsed.protocol})`);
  }
  if (parsed.username || parsed.password) {
    throw new Error('preview URL must not contain credentials');
  }
  const token = opts.token || parsed.searchParams.get('token') || '';
  if (!token) {
    throw new Error('no boss token: pass a URL printed by preview.sh (?token=...) or --token <token>');
  }
  const tokenPattern = /^[A-Za-z0-9][A-Za-z0-9._-]*$/;
  if (!tokenPattern.test(token)) {
    throw new Error('boss token has an invalid shape (want [A-Za-z0-9][A-Za-z0-9._-]*)');
  }
  const pathPrefix = parsed.pathname.replace(/\/+$/, '');
  return { baseURL: `${parsed.origin}${pathPrefix}`, token };
}

/* -------------------------------------------------------------------------- */
/* Message helpers                                                             */
/* -------------------------------------------------------------------------- */

function messageText(msg) {
  const parts = Array.isArray(msg?.content) ? msg.content : [];
  return parts
    .map((part) => {
      if (typeof part === 'string') return part;
      if (part && typeof part === 'object' && typeof part.text === 'string') return part.text;
      return '';
    })
    .filter(Boolean)
    .join('\n');
}

function partsOfType(msg, type) {
  const parts = Array.isArray(msg?.content) ? msg.content : [];
  return parts.filter((part) => part && typeof part === 'object' && part.type === type);
}

// A message's `requests` array is aligned with its request content parts in
// content order (see shared.MessageRequestState).
function requestPartsWithState(msg) {
  const parts = partsOfType(msg, 'request');
  const states = Array.isArray(msg?.requests) ? msg.requests : [];
  return parts.map((part, index) => ({ part, state: states[index] || null }));
}

function isBossAuthored(msg) {
  return msg?.authorId === 'boss' || msg?.authorKind === 'boss';
}

function sortMessages(messages) {
  return (Array.isArray(messages) ? messages : [])
    .slice()
    .sort((a, b) => Number(a?.seq || 0) - Number(b?.seq || 0));
}

/* -------------------------------------------------------------------------- */
/* State inspection                                                            */
/* -------------------------------------------------------------------------- */

function agentUsable(agent) {
  if (!agent) return false;
  if (['error', 'stopped', 'archived', 'created', 'starting'].includes(agent.status)) return false;
  return !agent.lastError;
}

function agentProblem(label, agent) {
  if (!agent) return `${label} is missing`;
  if (agent.status === 'error' || agent.lastError) {
    return `${label} is in error (${agent.lastError || agent.status})`;
  }
  return `${label} is not usable (status=${agent.status || 'unknown'})`;
}

async function readRoomMessages(hub, roomId) {
  const page = await hub.get(`/api/v1/rooms/${enc(roomId)}/messages?afterSeq=0&limit=200`);
  return sortMessages(page?.messages);
}

async function inspectState(hub) {
  const missing = [];
  const facts = {};

  const [cos, projectsRes, agentsRes] = await Promise.all([
    hub.get('/api/v1/cos', { allow404: true }),
    hub.get('/api/v1/projects'),
    hub.get('/api/v1/agents'),
  ]);
  facts.cos = cos;
  if (!cos || !cos.agent) {
    missing.push('CoS is not created');
    return { missing, facts };
  }
  const cosAgent = cos.agent;
  const cosId = cosAgent.id;
  if (cosAgent.runtime !== 'fake') {
    missing.push(`CoS runtime is ${cosAgent.runtime || '(empty)'}, want fake`);
  }
  if (!agentUsable(cosAgent)) missing.push(agentProblem('CoS', cosAgent));

  const agents = Array.isArray(agentsRes?.agents) ? agentsRes.agents : [];
  facts.agents = agents;
  const leader = agents.find((a) => a.role === 'leader' && a.name === EXPECTED_LEADER_NAME);
  const niuma = agents.find((a) => a.role === 'niuma' && a.name === EXPECTED_NIUMA_NAME);
  facts.leader = leader;
  facts.niuma = niuma;
  if (!leader) {
    missing.push(`Leader ${EXPECTED_LEADER_NAME} not found`);
  } else {
    if (leader.runtime !== 'fake') missing.push(`Leader ${EXPECTED_LEADER_NAME} runtime is ${leader.runtime || '(empty)'}, want fake`);
    if (!agentUsable(leader)) missing.push(agentProblem(`Leader ${EXPECTED_LEADER_NAME}`, leader));
  }
  if (!niuma) {
    missing.push(`Niuma ${EXPECTED_NIUMA_NAME} not found`);
  } else {
    if (niuma.runtime !== 'fake') missing.push(`Niuma ${EXPECTED_NIUMA_NAME} runtime is ${niuma.runtime || '(empty)'}, want fake`);
    if (leader && niuma.leaderId !== leader.id) {
      missing.push(`Niuma ${EXPECTED_NIUMA_NAME} is not under Leader ${EXPECTED_LEADER_NAME}`);
    }
    if (!agentUsable(niuma)) missing.push(agentProblem(`Niuma ${EXPECTED_NIUMA_NAME}`, niuma));
  }

  const projects = Array.isArray(projectsRes?.projects) ? projectsRes.projects : [];
  const project = projects.find((p) => p.name === EXPECTED_PROJECT_NAME);
  facts.project = project;

  let issue1 = null;
  let issue2 = null;
  let task = null;

  if (!project) {
    missing.push(`project "${EXPECTED_PROJECT_NAME}" not found`);
  } else {
    const [playbook, board, issuesRes] = await Promise.all([
      hub.get(`/api/v1/projects/${enc(project.id)}/playbook`),
      hub.get(`/api/v1/projects/${enc(project.id)}/board?path=${enc('prd.board.jsonl')}`),
      hub.get(`/api/v1/issues?projectId=${enc(project.id)}`),
    ]);
    const playbookContent = String(playbook?.content || '');
    facts.playbook = playbookContent;
    for (const marker of [
      '# 记账本 Playbook',
      '## Track',
      '同步与存储',
      '产品与体验',
      '## Frame',
      '## Brief',
      '## Handback',
      '## Rollup',
      '## Proposal',
    ]) {
      if (!playbookContent.includes(marker)) {
        missing.push(`Playbook is missing ${JSON.stringify(marker)}`);
      }
    }
    facts.board = board;
    const boardNodes = Array.isArray(board?.nodes) ? board.nodes : [];
    const markdownTexts = boardNodes
      .filter((n) => n?.type === 'markdown')
      .map((n) => String(n.text || ''));
    const hasMarkdown = markdownTexts.some((text) => text.trim() === '# 记账本 issue 白板')
      && markdownTexts.some((text) => text.includes('待定'))
      && markdownTexts.some((text) => text.includes('同步冲突时以哪边为准'));
    if (!hasMarkdown) missing.push('whiteboard prd.board.jsonl is missing the expected single-line markdown blocks');
    if (markdownTexts.some((text) => /[\r\n]/.test(text))) {
      missing.push('whiteboard prd.board.jsonl must store one block per line (found multi-line markdown node)');
    }
    if (markdownTexts.length < 10) {
      missing.push(`whiteboard prd.board.jsonl needs enough blocks to scroll (found ${markdownTexts.length})`);
    }
    const hasMermaid = boardNodes.some(
      (n) => n?.type === 'mermaid' && String(n.text || '').includes('flowchart LR'),
    );
    if (!hasMermaid) missing.push('whiteboard prd.board.jsonl is missing the mermaid flowchart node');
    if (Array.isArray(board?.badLines) && board.badLines.length > 0) {
      missing.push(`whiteboard prd.board.jsonl has ${board.badLines.length} bad line(s)`);
    }

    const issues = Array.isArray(issuesRes?.issues) ? issuesRes.issues : [];
    facts.issues = issues;
    issue1 = issues.find((i) => i.title === EXPECTED_ISSUE_1) || null;
    issue2 = issues.find((i) => i.title === EXPECTED_ISSUE_2) || null;
    facts.issue1 = issue1;
    facts.issue2 = issue2;

    if (!issue1) {
      missing.push(`issue "${EXPECTED_ISSUE_1}" not found`);
    } else {
      if (issue1.status !== 'accepted') {
        missing.push(`issue "${EXPECTED_ISSUE_1}" status is ${issue1.status || '(empty)'}, want accepted`);
      }
      const tasksRes = await hub.get(`/api/v1/tasks?issueId=${enc(issue1.id)}`);
      const tasks = Array.isArray(tasksRes?.tasks) ? tasksRes.tasks : [];
      facts.tasks = tasks;
      task = tasks.find((t) => t.title === EXPECTED_TASK_TITLE) || null;
      facts.task = task;
      if (!task) {
        missing.push(`task "${EXPECTED_TASK_TITLE}" not found`);
      } else {
        if (task.status !== 'done') missing.push(`task status is ${task.status || '(empty)'}, want done`);
        if (niuma && task.ownerAgentId !== niuma.id) {
          missing.push(`task owner is ${task.ownerAgentId || '(empty)'}, want Niuma ${EXPECTED_NIUMA_NAME}`);
        }
      }
    }

    if (!issue2) {
      missing.push(`issue "${EXPECTED_ISSUE_2}" not found`);
    } else {
      if (!['open', 'in_progress'].includes(issue2.status)) {
        missing.push(`issue "${EXPECTED_ISSUE_2}" status is ${issue2.status || '(empty)'}, want open`);
      }
      if (leader && issue2.ownerAgentId !== leader.id) {
        missing.push(`issue "${EXPECTED_ISSUE_2}" owner is ${issue2.ownerAgentId || '(empty)'}, want Leader ${EXPECTED_LEADER_NAME}`);
      }
    }
  }

  // Resolve room ids: agent.roomId for leader, niuma; fall back to /rooms.
  const bossRoomId = cos.roomId || cos.currentRoomId || '';
  let leaderRoomId = leader?.roomId || '';
  let niumaRoomId = niuma?.roomId || '';
  if ((leader && !leaderRoomId) || (niuma && !niumaRoomId)) {
    const roomsRes = await hub.get('/api/v1/rooms');
    const rooms = Array.isArray(roomsRes?.rooms) ? roomsRes.rooms : [];
    for (const summary of rooms) {
      const roomId = summary?.room?.id;
      if (!roomId) continue;
      const memberIds = (summary.members || []).map((m) => m.agentId).filter(Boolean);
      if (leader && !leaderRoomId && memberIds.includes(leader.id)) leaderRoomId = roomId;
      if (niuma && !niumaRoomId && memberIds.includes(niuma.id)) niumaRoomId = roomId;
    }
  }
  facts.bossRoomId = bossRoomId;
  facts.leaderRoomId = leaderRoomId;
  facts.niumaRoomId = niumaRoomId;

  if (!bossRoomId) {
    missing.push('CoS Chat (boss room) id is missing');
  }
  if (leader && !leaderRoomId) missing.push(`Leader ${EXPECTED_LEADER_NAME} room is missing`);
  if (niuma && !niumaRoomId) missing.push(`Niuma ${EXPECTED_NIUMA_NAME} room is missing`);

  const [bossMsgs, leaderMsgs, niumaMsgs] = await Promise.all([
    bossRoomId ? readRoomMessages(hub, bossRoomId) : Promise.resolve([]),
    leaderRoomId ? readRoomMessages(hub, leaderRoomId) : Promise.resolve([]),
    niumaRoomId ? readRoomMessages(hub, niumaRoomId) : Promise.resolve([]),
  ]);
  facts.bossMsgs = bossMsgs;
  facts.leaderMsgs = leaderMsgs;
  facts.niumaMsgs = niumaMsgs;

  // CoS Chat checks.
  if (bossRoomId) {
    const cosText = (needle) => bossMsgs.some((m) => m.authorId === cosId && messageText(m).includes(needle));
    if (!cosText(COS_GREETING)) missing.push('CoS greeting (F1) is missing in CoS Chat');
    if (!cosText(COS_QUESTION)) missing.push('CoS question (F2) is missing in CoS Chat');
    if (project) {
      const expectedLink = `/projects/${project.id}/docs/prd.board.jsonl`;
      const hasBoardLink = bossMsgs.some(
        (m) => m.authorId === cosId
          && messageText(m).includes(COS_BOARD_LINK)
          && partsOfType(m, 'link').some((p) => p.url === expectedLink),
      );
      if (!hasBoardLink) missing.push(`CoS whiteboard link message is missing in CoS Chat (${expectedLink})`);
    }
    if (!cosText(COS_F2_SUMMARY)) missing.push('CoS F2 summary is missing in CoS Chat');
    const finalMsg = bossMsgs.find((m) => m.authorId === cosId && messageText(m).includes(COS_FINAL));
    if (!finalMsg) {
      missing.push('CoS final handoff message is missing in CoS Chat');
    } else if (!messageText(finalMsg).includes(COS_FINAL_SECOND)) {
      missing.push('CoS final handoff message does not mention the second issue');
    }
    const bossAuthored = bossMsgs.filter(isBossAuthored);
    facts.bossAuthored = bossAuthored;
    if (bossAuthored.length < EXPECTED_BOSS_TEXTS.length) {
      missing.push(`Boss sent ${bossAuthored.length}/${EXPECTED_BOSS_TEXTS.length} P0 messages in CoS Chat`);
    }
  }

  // Leader room checks.
  if (leaderRoomId && leader) {
    const says = (authorId, needle) => leaderMsgs.some(
      (m) => m.authorId === authorId && messageText(m).includes(needle),
    );
    if (!says(cosId, COS_LEADER_ASSIGN)) missing.push('CoS first-issue assignment is missing in Leader room');
    if (!says(leader.id, LEADER_FRAME)) missing.push('Leader Frame message is missing in Leader room');
    if (!says(cosId, COS_LEADER_GO)) missing.push('CoS "动手吧" message is missing in Leader room');

    let finalRollupMsg = null;
    if (issue1) {
      finalRollupMsg = leaderMsgs.find((m) => requestPartsWithState(m).some((rs) => (
        rs.part.kind === 'final_rollup'
        && Array.isArray(rs.part.issueIds)
        && rs.part.issueIds.includes(issue1.id)
        && String(rs.part.body || '').includes(FINAL_ROLLUP_BODY)
        && rs.state?.status === 'approved'
      ))) || null;
      if (!finalRollupMsg) missing.push('approved Final Rollup request is missing in Leader room');
    }
    if (finalRollupMsg) {
      const approvedByCos = leaderMsgs.some(
        (m) => m.authorId === cosId
          && messageText(m).includes(COS_FINAL_APPROVAL)
          && partsOfType(m, 'decision').some((d) => d.request === finalRollupMsg.id && d.approve === true),
      );
      if (!approvedByCos) missing.push('CoS approval decision for Final Rollup is missing in Leader room');
    }
    if (!says(cosId, COS_SECOND_ASSIGN)) missing.push('CoS second-issue assignment is missing in Leader room');
    if (!says(leader.id, LEADER_SECOND_ACK)) missing.push('Leader ack for the second issue is missing in Leader room');
  }

  // Niuma (team) room checks.
  if (niumaRoomId && leader && niuma) {
    const assignment = niumaMsgs.find(
      (m) => m.authorId === leader.id && messageText(m).includes(LEADER_TASK_ASSIGN),
    );
    if (!assignment) missing.push('Leader task assignment is missing in Niuma room');
    const question = niumaMsgs.find(
      (m) => m.authorId === niuma.id && messageText(m).includes(NIUMA_QUESTION),
    );
    if (!question) missing.push('Niuma thread question is missing in Niuma room');
    const answer = niumaMsgs.find(
      (m) => m.authorId === leader.id && messageText(m).includes(LEADER_ANSWER),
    );
    if (!answer) missing.push('Leader thread answer is missing in Niuma room');
    if (assignment && question && question.threadRootId !== assignment.id) {
      missing.push('Niuma thread question is not threaded under the task assignment');
    }
    if (assignment && answer && answer.threadRootId !== assignment.id) {
      missing.push('Leader thread answer is not threaded under the task assignment');
    }
    let handbackMsg = null;
    if (task) {
      handbackMsg = niumaMsgs.find((m) => requestPartsWithState(m).some((rs) => (
        rs.part.kind === 'handback'
        && rs.part.taskId === task.id
        && String(rs.part.body || '').includes(HAND_BACK_BODY)
        && rs.state?.status === 'approved'
      ))) || null;
      if (!handbackMsg) missing.push('approved Handback request is missing in Niuma room');
    }
    if (handbackMsg) {
      if (assignment && handbackMsg.threadRootId !== assignment.id) {
        missing.push('Niuma Handback request is not threaded under the task assignment');
      }
      const approvedByLeader = niumaMsgs.some(
        (m) => m.authorId === leader.id
          && messageText(m).includes(LEADER_HANDBACK_APPROVAL)
          && partsOfType(m, 'decision').some((d) => d.request === handbackMsg.id && d.approve === true),
      );
      if (!approvedByLeader) missing.push('Leader approval decision for Handback is missing in Niuma room');
    }
  }

  return { missing, facts };
}

async function safeInspect(hub) {
  try {
    return await inspectState(hub);
  } catch (err) {
    return { missing: [], facts: {}, error: err?.message || String(err) };
  }
}

function fatalAgentError(facts) {
  const checks = [
    ['CoS', facts?.cos?.agent],
    [`Leader ${EXPECTED_LEADER_NAME}`, facts?.leader],
    [`Niuma ${EXPECTED_NIUMA_NAME}`, facts?.niuma],
  ];
  for (const [label, agent] of checks) {
    if (!agent) continue;
    if (agent.status === 'error' || agent.lastError) {
      return `${label} is in error: ${agent.lastError || agent.status}`;
    }
  }
  return '';
}

/* -------------------------------------------------------------------------- */
/* Driving steps                                                               */
/* -------------------------------------------------------------------------- */

function makeLog(startedAt) {
  return (...args) => {
    const elapsed = ((Date.now() - startedAt) / 1000).toFixed(1);
    console.log(`[preplay-p0 ${elapsed}s]`, ...args);
  };
}

async function pollUntil(deadline, label, fn, intervalMs = 300) {
  let lastError = '';
  for (;;) {
    try {
      const value = await fn();
      if (value) return value;
      lastError = '';
    } catch (err) {
      lastError = err?.message || String(err);
    }
    if (Date.now() >= deadline) {
      throw new Error(`timed out waiting for ${label}${lastError ? ` (last error: ${lastError})` : ''}`);
    }
    await sleep(intervalMs);
  }
}

async function waitForNodeOnline(hub, deadline) {
  const nodesRes = await pollUntil(deadline, 'an online execution node', async () => {
    const data = await hub.get('/api/v1/nodes');
    const nodes = Array.isArray(data?.nodes) ? data.nodes : [];
    return nodes.some((n) => n.status === 'online') ? data : null;
  });
  return nodesRes;
}

async function waitForCosReady(hub, deadline) {
  return pollUntil(deadline, 'CoS to be idle/running', async () => {
    const cos = await hub.get('/api/v1/cos', { allow404: true });
    const agent = cos?.agent;
    if (!agent) return null;
    if (agent.status === 'error' || agent.lastError) {
      throw new Error(`CoS is in error: ${agent.lastError || agent.status}`);
    }
    if (['idle', 'running'].includes(agent.status)) return cos;
    return null;
  });
}

async function ensureCosAndOnboarding(hub, meta, deadline, log) {
  let cos = await hub.get('/api/v1/cos', { allow404: true });
  if (meta.onboardingCompleted) {
    if (!cos || !cos.agent) {
      throw new Error('Hub reports onboardingCompleted but the CoS is missing');
    }
    if (['created', 'stopped'].includes(cos.agent.status)) {
      log(`starting existing CoS ${cos.agent.id}`);
      await waitForNodeOnline(hub, deadline);
      await hub.post(`/api/v1/agents/${enc(cos.agent.id)}/start`, {});
      cos = await waitForCosReady(hub, deadline);
    } else if (cos.agent.status === 'error') {
      throw new Error(`CoS is in error: ${cos.agent.lastError || 'unknown'}`);
    }
    return cos;
  }

  if (meta.needsCoS) {
    throw new Error('Hub config says onboarding completed before a CoS existed (needsCoS); refusing to preplay safely');
  }

  await waitForNodeOnline(hub, deadline);
  if (!cos || !cos.agent) {
    log('creating CoS (runtime=fake)');
    const created = await hub.post('/api/v1/cos', { runtime: 'fake', name: '小智' });
    if (!created?.agent?.id) {
      throw new Error(`POST /api/v1/cos returned no agent: ${JSON.stringify(created)}`);
    }
    cos = await hub.get('/api/v1/cos');
  } else {
    log(`reusing existing CoS ${cos.agent.id}`);
  }

  if (['created', 'stopped'].includes(cos.agent.status)) {
    log('starting CoS');
    await hub.post(`/api/v1/agents/${enc(cos.agent.id)}/start`, {});
  } else if (cos.agent.status === 'error') {
    throw new Error(`CoS is in error: ${cos.agent.lastError || 'unknown'}`);
  }
  cos = await waitForCosReady(hub, deadline);

  log('completing onboarding (triggers the onboarding kickoff to CoS)');
  await hub.patch('/api/v1/settings', { onboarding: { completed: true } });
  await pollUntil(deadline, 'onboardingCompleted=true', async () => {
    const next = await hub.get('/api/v1/meta');
    return next?.onboardingCompleted === true;
  });
  return cos;
}

async function assertBossMessagesCompatible(hub) {
  const cos = await hub.get('/api/v1/cos', { allow404: true });
  if (!cos?.roomId) return;
  const messages = await readRoomMessages(hub, cos.roomId);
  const bossMsgs = messages.filter(isBossAuthored);
  if (bossMsgs.length > EXPECTED_BOSS_TEXTS.length) {
    throw new Error(
      `CoS Chat already has ${bossMsgs.length} Boss messages; this does not look like a fresh --script p0 preview, refusing to modify it`,
    );
  }
  for (let i = 0; i < bossMsgs.length; i += 1) {
    const got = messageText(bossMsgs[i]).trim();
    if (got !== EXPECTED_BOSS_TEXTS[i]) {
      throw new Error(
        `CoS Chat Boss message #${i + 1} is ${JSON.stringify(got)}, expected preplay message ${JSON.stringify(EXPECTED_BOSS_TEXTS[i])}; refusing to modify this Hub`,
      );
    }
  }
}

async function waitForCosMessage(hub, cosId, bossRoomId, needle, label, deadline) {
  let lastCosText = '';
  for (;;) {
    try {
      const messages = await readRoomMessages(hub, bossRoomId);
      const match = messages.find((m) => m.authorId === cosId && messageText(m).includes(needle));
      if (match) return match;
      const cosMsgs = messages.filter((m) => m.authorId === cosId);
      if (cosMsgs.length > 0) lastCosText = messageText(cosMsgs[cosMsgs.length - 1]);
    } catch {
      // Transient network errors keep polling until the deadline.
    }
    if (Date.now() >= deadline) {
      throw new Error(
        `timed out waiting for ${label} ("${needle}") in CoS Chat`
          + (lastCosText ? `; last CoS message: ${JSON.stringify(lastCosText.slice(0, 200))}` : '; CoS has not spoken yet'),
      );
    }
    await sleep(300);
  }
}

async function postBossMessage(hub, bossRoomId, index, text, log) {
  const res = await hub.post(`/api/v1/rooms/${enc(bossRoomId)}/messages`, {
    kind: 'text',
    content: [text],
    clientRequestId: `preplay-p0-${index + 1}`,
  });
  const msg = res?.message;
  if (!msg?.id) {
    throw new Error(`posting Boss message ${index + 1} returned no message: ${JSON.stringify(res)}`);
  }
  log(`Boss message ${index + 1}/${EXPECTED_BOSS_TEXTS.length} posted (${msg.id}, seq=${msg.seq})`);
  return msg;
}

async function waitForFinalState(hub, deadline, log) {
  let last = { missing: ['not inspected yet'], facts: {} };
  let loggedMissing = '';
  while (Date.now() < deadline) {
    const state = await safeInspect(hub);
    if (!state.error && state.missing.length === 0) return state;
    const fatal = fatalAgentError(state.facts);
    if (fatal) throw new Error(`P0 flow failed: ${fatal}`);
    last = state;
    const summary = state.error
      ? `inspect error: ${state.error}`
      : `${state.missing.length} condition(s) still missing`;
    if (summary !== loggedMissing) {
      log(`waiting for final state: ${summary}`);
      loggedMissing = summary;
    }
    await sleep(500);
  }
  const details = [];
  if (last.error) details.push(`request error: ${last.error}`);
  if (Array.isArray(last.missing)) details.push(...last.missing);
  throw new Error(
    `timed out waiting for the P0 completed state; remaining:\n${details.map((d) => `  - ${d}`).join('\n') || '  - (unknown)'}`,
  );
}

function printSummary(state, elapsedSeconds) {
  const { facts } = state;
  const issue1 = facts.issue1;
  const issue2 = facts.issue2;
  const task = facts.task;
  console.log('P0 completed state verified through the Hub API:');
  console.log(`  CoS: ${facts.cos?.agent?.name || ''} (${facts.cos?.agent?.id || '?'}, runtime=${facts.cos?.agent?.runtime || '?'})`);
  console.log(`  Project: ${facts.project?.name || ''} (${facts.project?.id || '?'}) — Playbook + prd.board.jsonl (markdown + mermaid)`);
  console.log(`  Leader: ${facts.leader?.name || ''} (${facts.leader?.id || '?'}, runtime=${facts.leader?.runtime || '?'})`);
  console.log(`  Niuma: ${facts.niuma?.name || ''} (${facts.niuma?.id || '?'}, runtime=${facts.niuma?.runtime || '?'})`);
  console.log(`  Issues: ${issue1?.title || ''}=${issue1?.status || '?'}; ${issue2?.title || ''}=${issue2?.status || '?'} (owner ${facts.leader?.name || '?'})`);
  console.log(`  Task: ${task?.title || ''}=${task?.status || '?'}`);
  console.log('  Rooms: CoS Chat (F1–F4), Leader room (Frame, Final Rollup approved), Niuma room (Handback approved)');
  if (typeof elapsedSeconds === 'number') {
    console.log(`Completed in ${elapsedSeconds.toFixed(1)}s.`);
  }
}

/* -------------------------------------------------------------------------- */
/* Entry point                                                                 */
/* -------------------------------------------------------------------------- */

async function main() {
  let opts;
  try {
    opts = parseArgs(process.argv.slice(2));
  } catch (err) {
    console.error(`error: ${err.message}\n\n${usageText()}`);
    return 2;
  }
  if (opts.help) {
    process.stdout.write(usageText());
    return 0;
  }

  let target;
  try {
    target = resolveTarget(opts);
  } catch (err) {
    console.error(`error: ${err.message}\n\n${usageText()}`);
    return 2;
  }

  const startedAt = Date.now();
  const deadline = startedAt + opts.timeout * 1000;
  const elapsed = () => (Date.now() - startedAt) / 1000;
  const log = makeLog(startedAt);
  const hub = new HubClient(target.baseURL, target.token);

  log(`target ${target.baseURL} (timeout ${opts.timeout}s)`);
  let meta;
  try {
    meta = await hub.get('/api/v1/meta');
  } catch (err) {
    console.error(`error: cannot reach Hub /api/v1/meta: ${err.message}`);
    return 1;
  }
  log(`Hub ${meta?.version || '(unknown version)'}; onboardingCompleted=${Boolean(meta?.onboardingCompleted)}`);
  if (!meta?.runtimes?.fake?.available) {
    console.error('error: this Hub does not enable the fake runtime; start the preview with --script p0');
    return 1;
  }

  try {
    // 1. Completed-state check comes before any write: re-running on an
    //    already-completed Hub is a safe no-op.
    const initial = await safeInspect(hub);
    if (!initial.error && initial.missing.length === 0) {
      log('P0 completed state is already present; nothing to do (no changes made)');
      printSummary(initial, elapsed());
      return 0;
    }

    // 2. Refuse to continue if this Hub already has a different Boss
    //    conversation; never overwrite or append to someone else's flow.
    await assertBossMessagesCompatible(hub);

    // 3. F1: CoS creation/start + onboarding kickoff.
    const cos = await ensureCosAndOnboarding(hub, meta, deadline, log);
    const cosId = cos.agent.id;
    const bossRoomId = cos.roomId || cos.currentRoomId || '';
    if (!bossRoomId) throw new Error('CoS has no CoS Chat (boss room)');

    log('waiting for CoS to open the conversation (F1)');
    await waitForCosMessage(hub, cosId, bossRoomId, COS_GREETING, 'CoS greeting', deadline);

    // 4. Drive the Boss side of F2/F3 in order, waiting for each CoS reply
    //    so the conversation order matches the P0 script.
    const steps = [
      { index: 0, waitNeedle: COS_QUESTION, waitLabel: 'CoS question (F2)' },
      { index: 1, waitNeedle: COS_F2_SUMMARY, waitLabel: 'CoS F2 summary (whiteboard + Playbook + issues)' },
      { index: 2, waitNeedle: '', waitLabel: '' },
    ];
    let bossMsgs = (await readRoomMessages(hub, bossRoomId)).filter(isBossAuthored);
    for (const step of steps) {
      if (bossMsgs.length > step.index) {
        log(`Boss message ${step.index + 1}/${EXPECTED_BOSS_TEXTS.length} already present; skipping`);
      } else {
        if (bossMsgs.length < step.index) {
          throw new Error(`Boss message state is inconsistent (have ${bossMsgs.length}, expected ${step.index})`);
        }
        await postBossMessage(hub, bossRoomId, step.index, EXPECTED_BOSS_TEXTS[step.index], log);
        bossMsgs = (await readRoomMessages(hub, bossRoomId)).filter(isBossAuthored);
      }
      if (step.waitNeedle) {
        log(`waiting for ${step.waitLabel}`);
        await waitForCosMessage(hub, cosId, bossRoomId, step.waitNeedle, step.waitLabel, deadline);
      }
    }

    // 5. F3-F4: after "开工" there are no more Boss actions; wait for the
    //    automatic cascade and verify the complete final state.
    log('Boss said "开工"; waiting for the automatic P0 cascade to finish');
    const final = await waitForFinalState(hub, deadline, log);
    log('P0 completed state reached');
    printSummary(final, elapsed());
    return 0;
  } catch (err) {
    console.error(`error: ${err?.message || err}`);
    console.error(`failed after ${elapsed().toFixed(1)}s (no production data was touched; target ${target.baseURL})`);
    return 1;
  }
}

main().then((code) => {
  process.exitCode = code;
});
