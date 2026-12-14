import { test, expect } from '@playwright/test';
import { apiFetch, createLeaderApi, hubState, mcpTool } from '../helpers.mjs';

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

// B8/T2 (D6 §5.2 + D1 team): leader spawns a niuma team, team-room delivery works
// both ways, boss cannot read work rooms, and acceptance approval stops the team.
test('T2 niuma team lifecycle + work-room isolation + acceptance stops team', async () => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: 'E2E 团队' });

  // leader creates a niuma worker through the MCP team tool
  const spawned = await mcpTool(hub, leader.token, 'worker_spawn', {
    name: 'E2E niuma',
    prompt: '负责执行测试并汇报证据。',
  });
  expect(spawned.agent).toBeTruthy();
  expect(spawned.token).toBeTruthy();
  expect(spawned.roomId).toBeTruthy();
  const niuma = { agentId: spawned.agent.id, token: spawned.token, roomId: spawned.roomId };
  expect(spawned.agent.role).toBe('niuma');

  const workers = await mcpTool(hub, leader.token, 'worker_list', {});
  expect(workers.workers.some((w) => w.agent.id === niuma.agentId)).toBe(true);

  // boss HTTP read surface: agents filter by role/leader, but work rooms are invisible.
  const filtered = await apiFetch(hub, `/api/v1/agents?leaderId=${leader.agentId}&role=niuma`);
  expect(filtered.status).toBe(200);
  expect((filtered.body.data.agents || []).some((a) => a.id === niuma.agentId)).toBe(true);
  const rooms = await apiFetch(hub, `/api/v1/rooms?agentId=${leader.agentId}`);
  expect((rooms.body.data.rooms || []).some((r) => r.room?.kind === 'work')).toBe(false);
  const workRoomRead = await apiFetch(hub, `/api/v1/rooms/${niuma.roomId}/messages?afterSeq=0&limit=10`);
  expect(workRoomRead.status).toBe(403);

  // leader -> niuma delivery: leader speaks in the team room, fake niuma replies there.
  await mcpTool(hub, leader.token, 'room_enter', { roomId: niuma.roomId });
  await mcpTool(hub, leader.token, 'room_say', {
    roomId: niuma.roomId,
    text: '请开始做任务 T2',
  });
  let replies = 0;
  await expect
    .poll(async () => {
      const read = await mcpTool(hub, niuma.token, 'room_read', { roomId: niuma.roomId, limit: 50 });
      replies = (read.messages || []).filter((m) => m.authorKind === 'niuma').length;
      return replies;
    }, { timeout: 25_000, intervals: [500, 1000, 2000] })
    .toBeGreaterThan(0);

  // acceptance flow: project/requirement -> acceptance_submit -> boss approves -> team stopped
  const project = await mcpTool(hub, leader.token, 'project_create', { name: 'E2E 团队项目' });
  const requirement = await mcpTool(hub, leader.token, 'requirement_create', {
    projectId: project.id,
    title: 'E2E 团队需求',
    goal: 'g',
    acceptance: 'a',
  });
  const submitted = await mcpTool(hub, leader.token, 'acceptance_submit', {
    requirementId: requirement.id,
    summary: '团队完成',
    howVerified: 'go test 绿',
    evidence: ['commit:abc'],
    knownLimits: '无',
  });
  const decision = await apiFetch(hub, `/api/v1/rooms/${submitted.roomId}/messages`, {
    method: 'POST',
    body: JSON.stringify({
      kind: 'decision',
      data: { refMessageId: submitted.messageId, decision: 'approved', note: '通过' },
    }),
  });
  expect(decision.status).toBe(200);

  // niuma stopped (D1/D3 acceptance-approved stops the team), requirement accepted.
  await expect
    .poll(async () => {
      const list = await apiFetch(hub, '/api/v1/agents?role=niuma');
      const worker = (list.body.data.agents || []).find((a) => a.id === niuma.agentId);
      return worker?.status;
    }, { timeout: 20_000 })
    .toBe('stopped');
  const req = await apiFetch(hub, `/api/v1/requirements/${requirement.id}`);
  expect(req.body.data.requirement.status).toBe('accepted');
  await sleep(50);
});
