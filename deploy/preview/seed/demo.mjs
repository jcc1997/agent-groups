#!/usr/bin/env node
// Demo-scenario seeder for acceptance previews.
//
// Runs against a live Hub and creates a small, realistic mock workspace:
// a secretary, a leader with a project/requirement/task, and a short
// boss-facing conversation. Everything is created through the public
// HTTP/MCP APIs, so the fixture follows the product instead of poking the
// SQLite schema directly.
//
// Usage: node demo.mjs --base http://127.0.0.1:4517 --token agb_...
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
  const secretary = await optional('secretary', () =>
    api('/api/v1/secretary', { method: 'POST', body: { runtime: 'fake', name: 'Mira' } }),
  );

  // The preview should land in the app shell, not the first-run wizard
  // (onboarding can only complete once the secretary exists).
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
      prompt: 'Owns delivery for the Agent Groups preview.',
    },
  });
  const leaderId = leader.agent.id;
  const leaderToken = leader.token;
  const leaderRoom = leader.roomId;

  const projectResp = await api('/api/v1/projects', {
    method: 'POST',
    body: {
      name: 'Agent Groups',
      description: 'Self-hosted multi-agent workspace - preview fixture',
    },
  });
  const project = projectResp.project || projectResp;

  const requirement = await mcp(leaderToken, 'requirement_create', {
    projectId: project.id,
    title: 'Preview acceptance environment',
    goal: 'Give the boss a one-click, isolated preview of an unmerged PR with mock data.',
  });
  const requirementId = requirement.id;

  await mcp(leaderToken, 'task_create', {
    requirementId,
    title: 'Docker + Caddy + mock data preview toolchain',
  });
  await mcp(leaderToken, 'task_create', {
    requirementId,
    title: 'End-to-end trial on an unmerged PR branch',
  });

  // A niuma under the leader, so the team and its work room exist too.
  const worker = await optional('worker', () =>
    api(`/api/v1/leaders/${leaderId}/workers`, {
      method: 'POST',
      body: { runtime: 'fake', name: 'Fast Diana', projectId: project.id },
    }),
  );

  await mcp(leaderToken, 'room_say', {
    roomId: leaderRoom,
    messages: [
      { text: '验收预览环境已经就绪：容器里跑的是待验收 PR 的代码，数据都是 mock 的。' },
      { text: '打开链接会自动用 boss token 登录，右上角能看到当前实例的版本号。' },
      {
        kind: 'notice',
        text: 'Preview fixture: this instance is throwaway - nothing here touches production data.',
      },
    ],
  });

  if (worker?.roomId) {
    await mcp(leaderToken, 'room_say', {
      roomId: worker.roomId,
      messages: [
        { text: 'Fast Diana，预览工具链的 Brief 在白板 main 页，按 Frame 的范围做。' },
        { text: '收到。先做只读调研，再小步提交；端到端试跑完把 URL 交回来。' },
      ],
    });
  }

  if (secretary?.token && secretary?.roomId) {
    await optional('secretary message', () =>
      mcp(secretary.token, 'room_say', {
        roomId: secretary.roomId,
        messages: [{ text: '预览实例的验收房间和入口卡片我已经登记好了，boss 直接点链接验收即可。' }],
      }),
    );
  }

  console.log(JSON.stringify({
    leaderId,
    leaderRoom,
    projectId: project.id,
    requirementId,
    workerId: worker?.agent?.id || null,
    secretaryId: secretary?.agent?.id || null,
  }, null, 2));
};

run().catch((err) => {
  console.error(err.stack || err.message);
  process.exit(1);
});
