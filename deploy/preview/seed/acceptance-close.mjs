#!/usr/bin/env node
// Showcase scenario: closing an acceptance (withdraw = close) and reopening it.
//
// Seeds a leader (Smart Peter) with a project, two requirements and two
// acceptance cards in its leader-room conversation:
//   - a closed card: acceptance_withdraw was already called, so the card shows
//     已关闭 and its requirement is back to open;
//   - a pending card linked to a second requirement, left open for the Boss to
//     close live, then re-submit and see a NEW card (new id, round+1).
// See the fixture README for the exact showcase steps.
//
// Usage: node acceptance-close.mjs --base http://127.0.0.1:4517 --token agb_...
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
      prompt: 'Owns the acceptance-close showcase.',
    },
  });
  const leaderId = leader.agent.id;
  const leaderToken = leader.token;
  const leaderRoom = leader.roomId;

  const projectResp = await api('/api/v1/projects', {
    method: 'POST',
    body: { name: 'Agent Groups', description: 'Acceptance close showcase fixture' },
  });
  const project = projectResp.project || projectResp;

  const closedRequirement = await mcp(leaderToken, 'requirement_create', {
    projectId: project.id,
    title: '已关闭的验收：撤回 = 关闭，需求回到可继续',
    goal: '演示 acceptance_withdraw 关闭验收后，卡片显示「已关闭」、需求回到 open、/acceptances 待办移除。',
  });
  const pendingRequirement = await mcp(leaderToken, 'requirement_create', {
    projectId: project.id,
    title: '待关闭的验收：现场关闭后再重开新卡',
    goal: '演示关闭 pending 卡后再次 acceptance_submit：新 message/acceptance id、round+1，不复用已关闭旧卡。',
  });

  await mcp(leaderToken, 'room_say', {
    roomId: leaderRoom,
    messages: [
      { text: 'Boss，这个场景演示「撤回 = 关闭」：下面第一张验收卡已经关闭（需求回到可继续），第二张仍在等待验收。' },
      { text: '对第二张卡执行 acceptance_withdraw（=关闭）→ 卡原地变「已关闭」、/acceptances 待办移除；再对同一需求集 acceptance_submit → 会新开一张验收卡（新 ID、round+1），不沿用已关闭的旧卡。' },
      { kind: 'notice', text: 'Showcase fixture: 数据均为隔离 mock，不会触碰生产。' },
    ],
  });

  // Card 1: already closed, stays in the room as closed history.
  const closedCard = await mcp(leaderToken, 'acceptance_submit', {
    requirementId: closedRequirement.id,
    branch: 'feat/acceptance-close',
    summary: '第一轮验收：先演示关闭（撤回=关闭）',
    howVerified: 'acceptance_withdraw 后卡片显示已关闭，需求回到 open，/acceptances 待办移除。',
    evidence: ['cmd:go test ./internal/app'],
    knownLimits: 'showcase 数据为隔离 mock。',
  });
  await mcp(leaderToken, 'acceptance_withdraw', { acceptanceId: closedCard.acceptanceId });

  // Card 2: pending, for the live close + reopen demo.
  const pendingCard = await mcp(leaderToken, 'acceptance_submit', {
    requirementId: pendingRequirement.id,
    branch: 'feat/acceptance-close',
    summary: '待关闭的验收卡：现场关闭后重开会生成新卡',
    howVerified: '用 leader token 关闭这张卡，再对同一需求集重新提交，观察新卡 ID 与 round+1。',
    evidence: ['cmd:go test ./internal/app'],
    knownLimits: 'showcase 数据为隔离 mock。',
  });

  await mcp(leaderToken, 'room_say', {
    roomId: leaderRoom,
    messages: [
      { text: '第一张已经关闭了；第二张还在等验收。可以拿 leader token 在第二张上现场演示关闭 + 重开。' },
    ],
  });

  console.log(JSON.stringify({
    leaderId,
    leaderRoom,
    projectId: project.id,
    closedRequirementId: closedRequirement.id,
    closedAcceptanceId: closedCard.acceptanceId,
    pendingRequirementId: pendingRequirement.id,
    pendingAcceptanceId: pendingCard.acceptanceId,
    pendingRound: pendingCard.round,
  }, null, 2));
};

run().catch((err) => {
  console.error(err.stack || err.message);
  process.exit(1);
});
