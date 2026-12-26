import fs from 'node:fs';
import path from 'node:path';
import { test, expect } from '@playwright/test';
import { apiFetch, createIssueApi, createLeaderApi, createProjectApi, ensureOnboardingCompleted, hubState, listMessagesApi, mcpTool, uid, waitUntilApi } from '../helpers.mjs';

// MCP tool results over the D3 §2.2 inline cap (1KB / 100 lines) are
// materialized into the agent tmp dir as {truncated,tmpDir,file,...}. Read the
// full JSON back for assertions on larger payloads like worker_list/room_read.
function unwrapToolResult(result) {
  if (result && result.truncated && result.tmpDir && result.file) {
    return JSON.parse(fs.readFileSync(path.join(result.tmpDir, result.file), 'utf8'));
  }
  return result;
}

function messageText(message) {
  return (message.content || [])
    .map((part) => (typeof part === 'string' ? part : ''))
    .join('');
}

// B8/T2 (Stage 4): leader spawns a niuma team over MCP; one shared office
// room per leader (all niuma co-located, boss/cos never members); office
// delivery works both ways; the boss can read the office (T6); Final Rollup
// approval accepts the issue.
test('T2 niuma shared-office lifecycle, office isolation and Final Rollup accepts the issue', async () => {
  const hub = hubState();
  // Final Rollup requests are addressed to the CoS (member of the Leader
  // room); make sure the base instance (with its CoS) exists when run alone.
  await ensureOnboardingCompleted(hub);
  const leader = await createLeaderApi(hub, { name: uid('T2 团队') });

  // Leader creates niuma through the MCP team tool.
  const spawned = await mcpTool(hub, leader.token, 'worker_spawn', {
    name: uid('T2 niuma'),
    prompt: '负责执行测试并汇报证据。',
  });
  expect(spawned.agent).toBeTruthy();
  expect(spawned.token).toBeTruthy();
  expect(spawned.roomId).toBeTruthy();
  const niuma = { agentId: spawned.agent.id, token: spawned.token, roomId: spawned.roomId };
  expect(spawned.agent.role).toBe('niuma');

  // M7: a second niuma shares the same office room; boss/cos never join.
  const spawned2 = await mcpTool(hub, leader.token, 'worker_spawn', {
    name: uid('T2 niuma2'),
    prompt: '负责协同执行与证据整理。',
  });
  expect(spawned2.roomId).toBe(niuma.roomId);
  const niuma2 = { agentId: spawned2.agent.id, token: spawned2.token };

  const workers = unwrapToolResult(await mcpTool(hub, leader.token, 'worker_list', {}));
  expect(workers.workers.some((w) => w.agent.id === niuma.agentId)).toBe(true);
  expect(workers.workers.some((w) => w.agent.id === niuma2.agentId)).toBe(true);

  // Boss read surface: agents filter works and the team office room is listed
  // and readable by the boss (T6 opened office rooms to the boss).
  const filtered = await apiFetch(hub, `/api/v1/agents?leaderId=${leader.agentId}&role=niuma`);
  expect(filtered.status).toBe(200);
  const workerIds = (filtered.body.data.agents || []).map((a) => a.id);
  expect(workerIds).toContain(niuma.agentId);
  expect(workerIds).toContain(niuma2.agentId);
  const rooms = await apiFetch(hub, `/api/v1/rooms?agentId=${leader.agentId}`);
  expect(rooms.status).toBe(200);
  const officeSummary = (rooms.body.data.rooms || []).find((r) => r.room?.id === niuma.roomId);
  expect(officeSummary?.room?.kind).toBe('office');
  expect(officeSummary?.members?.some((m) => m.agentId === leader.agentId)).toBe(true);

  // Boss can open the office room and read its messages (T6).
  const officeRoom = await apiFetch(hub, `/api/v1/rooms/${niuma.roomId}`);
  expect(officeRoom.status).toBe(200);
  expect(officeRoom.body.data.room?.id).toBe(niuma.roomId);
  const officeRead = await apiFetch(hub, `/api/v1/rooms/${niuma.roomId}/messages?afterSeq=0&limit=10`);
  expect(officeRead.status).toBe(200);
  expect(Array.isArray(officeRead.body.data?.messages)).toBe(true);

  // leader -> office delivery: leader enters the office, speaks; fake niuma
  // replies in the same shared room.
  await mcpTool(hub, leader.token, 'room_enter', { roomId: niuma.roomId });
  const said = await mcpTool(hub, leader.token, 'room_say', {
    roomId: niuma.roomId,
    messages: [{ kind: 'text', content: ['请开始做任务 T2'] }],
  });
  expect(said).toBeTruthy();

  await waitUntilApi(async () => {
    const read = unwrapToolResult(
      await mcpTool(hub, niuma.token, 'room_read', { roomId: niuma.roomId, afterSeq: 0, limit: 50 }),
    );
    const list = read.messages || [];
    return (
      list.some((m) => messageText(m).includes('请开始做任务 T2')) &&
      list.some((m) => m.authorKind === 'niuma')
    );
  }, { timeout: 25_000, message: 'leader task + niuma reply in the shared office' });

  // Final Rollup flow: project/issue -> leader final_rollup request -> Boss approves.
  const project = await createProjectApi(hub, uid('T2 团队项目'));
  const issue = await createIssueApi(hub, project.id, {
    title: uid('T2 团队 issue'),
    goal: 'g',
    frame: 'f',
    ownerAgentId: leader.agentId,
  });
  await mcpTool(hub, leader.token, 'room_enter', { roomId: leader.roomId });
  await mcpTool(hub, leader.token, 'room_say', {
    roomId: leader.roomId,
    messages: [
      {
        kind: 'text',
        content: [{ type: 'request', kind: 'final_rollup', body: '团队完成', issueIds: [issue.id] }],
      },
    ],
  });
  const pending = await waitUntilApi(async () => {
    const list = await listMessagesApi(hub, leader.roomId);
    return list.find((m) => m.requests?.some((r) => r.status === 'pending')) || null;
  }, { timeout: 15_000, message: 'leader final_rollup request pending' });
  const decision = await apiFetch(hub, `/api/v1/rooms/${leader.roomId}/messages`, {
    method: 'POST',
    body: JSON.stringify({
      kind: 'text',
      content: [{ type: 'decision', request: pending.id, approve: true }, '通过'],
    }),
  });
  expect(decision.status).toBe(200);

  const req = await apiFetch(hub, `/api/v1/issues/${issue.id}`);
  expect(req.status).toBe(200);
  expect(req.body.data.issue.status).toBe('accepted');
});
