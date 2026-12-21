#!/usr/bin/env node
// Showcase scenario: an acceptance card waiting for the Boss.
//
// Seeds a leader (Smart Peter) with a project/requirement and a pending
// acceptance card, plus a short leader-room conversation. The Boss opens
// /acceptances and approves OR rejects the pending item; either way the hub
// posts a Boss-authored acceptance result card into Smart Peter's leader room
// (approved with the Boss note, rejected with the reject reason).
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
    title: '验收结果（通过/打回）以 Boss 身份在对应 leader 房间发验收结果卡片',
    goal: 'Boss 在 /acceptances 点击通过或打回后，系统以 Boss 身份在 leader 房间发一张可见的验收结果卡片：通过带 Boss 备注，打回带打回原因。',
  });
  const requirementId = requirement.id;

  await mcp(leaderToken, 'room_say', {
    roomId: leaderRoom,
    messages: [
      { text: 'Boss，这个需求的验收卡已经提交，请到待验收队列点「通过」或「打回」。' },
      { text: '无论通过还是打回，这个对话流里都会出现一张 Boss 身份的验收结果卡片：通过时附 Boss 备注，打回时附打回原因——这就是本次 showcase 的最终效果。' },
      { kind: 'notice', text: 'Showcase fixture: 数据均为隔离 mock，不会触碰生产。' },
    ],
  });

  const acceptance = await mcp(leaderToken, 'acceptance_submit', {
    requirementId,
    branch: 'fix/acceptance-room-card',
    summary: '验收结果（通过/打回）以 Boss 身份在对应 leader 房间发验收结果卡片',
    howVerified: '点开 /acceptances，对 pending 验收卡点「通过」或「打回」（可填备注/原因），然后打开 Smart Peter 的 leader 房间，看到 Boss 身份的验收结果卡片出现在对话流，并显示备注或打回原因。',
    evidence: [
      'PR:https://github.com/jcc1997/agent-groups/pull/56',
      'commit:0770d46',
    ],
    knownLimits: 'showcase 数据为隔离 mock；卡片为 best-effort。',
  });

  console.log(JSON.stringify({
    leaderId,
    leaderRoom,
    projectId: project.id,
    requirementId,
    acceptanceId: acceptance.acceptanceId || acceptance.id,
  }, null, 2));
};

run().catch((err) => {
  console.error(err.stack || err.message);
  process.exit(1);
});
