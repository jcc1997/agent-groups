#!/usr/bin/env node
// Showcase scenario: an acceptance card waiting for the Boss.
//
// Seeds a leader (Smart Peter) with a project/requirement and a pending
// acceptance card directly in its leader-room conversation, plus a short
// conversation around it. The Boss opens Smart Peter's leader room, clicks
// approve/reject on the card (optionally with a note/reason) and the card
// itself updates in place: approved with the Boss note, rejected with the
// reject reason. /acceptances shows the same pending item as the inbox.
//
// Usage: node acceptance-card.mjs --base http://127.0.0.1:4517 --token agb_...
// No npm dependencies (Node 18+ fetch).

const args = new Map();
for (let i = 2; i < process.argv.length; i += 2) {
  args.set(process.argv[i].replace(/^--/, ''), process.argv[i + 1]);
}
const base = (args.get('base') || 'http://127.0.0.1:4517').replace(/\/$/, '');
const bossToken = args.get('token');
if (!bossToken) {
  console.error('missing --token');
  process.exit(2);
}

async function api(path, { method = 'GET', body, auth = bossToken } = {}) {
  const res = await fetch(base + path, {
    method,
    headers: {
      Authorization: `Bearer ${auth}`,
      ...(body === undefined ? {} : { 'Content-Type': 'application/json' }),
    },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const text = await res.text();
  let json;
  try { json = JSON.parse(text); } catch { json = text; }
  if (!res.ok) {
    throw new Error(`${method} ${path} -> HTTP ${res.status}: ${text.slice(0, 400)}`);
  }
  return json && typeof json === 'object' && 'data' in json ? json.data : json;
}

async function mcp(agentToken, name, toolArgs = {}) {
  const res = await fetch(`${base}/mcp`, {
    method: 'POST',
    headers: {
      Authorization: `Bearer ${agentToken}`,
      'Content-Type': 'application/json',
    },
    body: JSON.stringify({
      jsonrpc: '2.0',
      id: Date.now(),
      method: 'tools/call',
      params: { name, arguments: toolArgs },
    }),
  });
  const rpc = await res.json();
  const sc = rpc.result?.structuredContent;
  if (!sc || sc.ok !== true) {
    throw new Error(`tool ${name} failed: ${JSON.stringify(rpc).slice(0, 600)}`);
  }
  return sc.data;
}

async function optional(label, fn) {
  try {
    return await fn();
  } catch (err) {
    console.warn(`skip ${label}: ${err.message}`);
    return null;
  }
}

const run = async () => {
  await optional('secretary', () =>
    api('/api/v1/secretary', { method: 'POST', body: { runtime: 'fake', name: 'Mira' } }),
  );
  await optional('onboarding', () =>
    api('/api/v1/settings', { method: 'PATCH', body: { onboarding: { completed: true } } }),
  );

  const leader = await api('/api/v1/agents', {
    method: 'POST',
    body: {
      role: 'leader',
      runtime: 'fake',
      name: 'Smart Peter',
      slug: 'smart-peter',
      prompt: 'Owns the acceptance-approval showcase.',
    },
  });
  const leaderId = leader.agent.id;
  const leaderToken = leader.token;
  const leaderRoom = leader.roomId;

  const projectResp = await api('/api/v1/projects', {
    method: 'POST',
    body: { name: 'Agent Groups', description: 'Acceptance card showcase fixture' },
  });
  const project = projectResp.project || projectResp;

  const requirement = await mcp(leaderToken, 'requirement_create', {
    projectId: project.id,
    title: '对话流内验收：leader 房间直接出验收卡，Boss 在卡片上通过/打回并回写备注/原因',
    goal: 'acceptance_submit 直接在 leader 房间对话流发验收卡；Boss 在卡片上点通过/打回后，同一张卡更新为已通过+Boss 备注或已打回+打回原因；/acceptances 仅作待办 inbox。',
  });
  const requirementId = requirement.id;
  const requirement2 = await mcp(leaderToken, 'requirement_create', {
    projectId: project.id,
    title: '验收卡多需求关联（同项目）',
    goal: '一张验收卡同时关联多个需求：通过时全部 accepted/closed，打回时全部回可继续。',
  });
  const requirement2Id = requirement2.id;

  await mcp(leaderToken, 'room_say', {
    roomId: leaderRoom,
    messages: [
      { text: 'Boss，验收卡就在下面这条对话流里，直接在卡片上点「通过」或「打回」（可填备注/原因）。' },
      { text: '这张卡关联了两个需求（n:1）：通过后同一张卡显示「已通过 + Boss 备注」且两个需求都关闭，打回后显示「已打回 + 打回原因」且两个需求都回可继续；/acceptances 只是待办 inbox，也能看到同一条。' },
      { kind: 'notice', text: 'Showcase fixture: 数据均为隔离 mock，不会触碰生产。' },
    ],
  });

  const acceptance = await mcp(leaderToken, 'acceptance_submit', {
    requirementIds: [requirementId, requirement2Id],
    branch: 'feat/acceptance-conversation-flow',
    summary: '对话流内验收：leader 房间直接出验收卡，Boss 在卡片上通过/打回并回写备注/原因',
    howVerified: '进入 Smart Peter 的 leader 房间，在对话流的验收卡上点「通过」或「打回」（可填备注/原因），看到同一张卡状态更新并显示备注/原因；再打开 /acceptances，同一条待办可跳回对话流。',
    evidence: [
      'PR:https://github.com/jcc1997/agent-groups/pull/56',
      'commit:0fa0d2d',
    ],
    knownLimits: 'showcase 数据为隔离 mock；卡片为 best-effort。',
  });

  console.log(JSON.stringify({
    leaderId,
    leaderRoom,
    projectId: project.id,
    requirementId,
    requirement2Id,
    acceptanceId: acceptance.acceptanceId || acceptance.id,
  }, null, 2));
};

run().catch((err) => {
  console.error(err.stack || err.message);
  process.exit(1);
});
