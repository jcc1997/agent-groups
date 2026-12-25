import fs from 'node:fs';
import path from 'node:path';
import { test, expect } from '@playwright/test';
import {
  apiFetch,
  createLeaderApi,
  getRoomApi,
  go,
  hubState,
  listMessagesApi,
  listSitesApi,
  mcpTool,
  openShell,
  uid,
  waitUntilApi,
} from '../helpers.mjs';

async function siteMap(hub) {
  const rows = await listSitesApi(hub);
  return Object.fromEntries(rows.map((row) => [row.agentId, row]));
}

async function submitAcceptance(hub, leader, summary) {
  const project = await mcpTool(hub, leader.token, 'project_create', { name: uid('E5 项目') });
  const requirement = await mcpTool(hub, leader.token, 'requirement_create', {
    projectId: project.id,
    title: uid('E5 需求'),
    goal: '完成验收流程',
    acceptance: '验收口径：测试通过',
  });
  const submitted = await mcpTool(hub, leader.token, 'acceptance_submit', {
    requirementId: requirement.id,
    branch: 'feat/e2e',
    summary,
    howVerified: 'go test ./...',
    evidence: ['commit:abc123'],
    knownLimits: '无',
  });
  expect(submitted.roomId).toBeTruthy();
  expect(submitted.messageId).toBeTruthy();
  expect(submitted.acceptanceId).toBeTruthy();
  return { project, requirement, submitted };
}

async function openQueue(page) {
  await page.getByTestId('nav-acceptances').click();
  await expect(page).toHaveURL(/\/acceptances$/);
  await expect(page.getByTestId('acceptances-page')).toBeVisible({ timeout: 20_000 });
}

function queueRow(page, acceptanceId) {
  return page.locator(`[data-testid="acceptance-queue-item"][data-acceptance-id="${acceptanceId}"]`);
}

// E5: leader submits an acceptance card into its own room → Boss resolves it
// from the `/acceptances` queue (conversation-first: no separate acceptance
// room/tab) → requirement accepted + card updated in place + knowledge memory
// written; no todos involved.
test('E5 acceptance is approved from the 待验收 queue and closes the requirement', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('E5 验收') });
  // acceptance_submit never moves a site: snapshot before the submit and
  // compare after. (A fresh hub can already have the Boss sited in this
  // Leader's room: the Boss gets an initial site row on the first room.)
  const sitesBeforeSubmit = await siteMap(hub);
  const { project, requirement, submitted } = await submitAcceptance(hub, leader, '完成登录页');

  const sitesAfterSubmit = await siteMap(hub);
  expect(sitesAfterSubmit[leader.agentId].currentRoomId).toBe(leader.roomId);
  expect(sitesAfterSubmit.boss.currentRoomId).toBe(sitesBeforeSubmit.boss.currentRoomId);
  // The submitted card is unread for the Boss (per-room unread projection; the
  // legacy acceptance room is never opened from the UI any more). The global
  // Leader-nav-dot visibility/absence is asserted in the isolated-hub spec
  // 24-acceptance-unread-isolated.spec.mjs: this shared suite hub also carries
  // unrelated unread direct leader rooms from earlier specs.
  const beforeRoom = await getRoomApi(hub, submitted.roomId);
  expect(beforeRoom.unreadCount).toBeGreaterThan(0);

  // Open directly on /acceptances: `/leaders` auto-opens the leader room and
  // would mark the acceptance card read before the queue outcome is checked.
  await openShell(page, { path: '/acceptances' });
  await openQueue(page);
  const row = queueRow(page, submitted.acceptanceId);
  await expect(row).toBeVisible({ timeout: 20_000 });
  await expect(row).toContainText('完成登录页');
  await expect(row).toContainText('go test ./...');
  // The old "查看验收卡" acceptance-room deep link is gone.
  await expect(row.getByTestId('acceptance-queue-open')).toHaveCount(0);

  // 通过 asks for confirmation (optional note), then approves directly.
  const sitesBeforeApprove = await siteMap(hub);
  await row.getByTestId('acceptance-queue-approve').click();
  await expect(page.getByTestId('confirm-dialog')).toBeVisible();
  await page.getByTestId('acceptance-queue-approve-note').fill('验收通过，辛苦');
  await page.getByTestId('acceptance-queue-confirm-approve').click();
  await expect(row).toHaveCount(0, { timeout: 20_000 });
  // The card lives in the open leader room: a queue outcome updates it in
  // place and never closes the room or marks the whole conversation read.
  const openRoom = await getRoomApi(hub, submitted.roomId);
  expect(openRoom.room.kind).toBe('leader');
  expect(openRoom.room.status).toBe('open');
  expect(openRoom.unreadCount).toBeGreaterThan(0);

  const req = await waitUntilApi(async () => {
    const res = await apiFetch(hub, `/api/v1/requirements/${requirement.id}`);
    return res.body?.data?.requirement?.status === 'accepted' ? res.body.data.requirement : null;
  }, { timeout: 15_000, message: 'requirement accepted' });
  expect(req.closedAt).toBeTruthy();

  const room = await getRoomApi(hub, submitted.roomId);
  expect(room.room.kind).toBe('leader');
  expect(room.room.status).toBe('open');
  const roomMsgs = await listMessagesApi(hub, submitted.roomId);
  const decidedCard = roomMsgs.find((m) => m.id === submitted.messageId);
  expect(decidedCard.card.kind).toBe('acceptance');
  expect(decidedCard.card.status).toBe('approved');
  expect(decidedCard.data.decision).toBe('approved');
  expect(decidedCard.data.note).toBe('验收通过，辛苦');

  // Decision audit records the direct approval with outcome=accepted.
  const audits = await apiFetch(hub, `/api/v1/acceptances/${submitted.acceptanceId}/audits`);
  expect(audits.status).toBe(200);
  const decision = (audits.body.data.audits || []).find((a) => a.action === 'decision');
  expect(decision?.actorId).toBe('boss');
  const decisionDetail = typeof decision?.detail === 'string' ? JSON.parse(decision.detail) : decision?.detail;
  expect(decisionDetail).toMatchObject({
    decision: 'approved',
    outcome: 'accepted',
    reason: '验收通过，辛苦',
    requirementId: requirement.id,
    round: 1,
    acceptanceId: submitted.acceptanceId,
  });

  // Real acceptance memory file under the project knowledge dir.
  const memoryPath = path.join(hub.dataDir, 'projects', project.id, 'knowledge', 'acceptance', `${requirement.id}.md`);
  expect(fs.existsSync(memoryPath), `acceptance memory missing: ${memoryPath}`).toBe(true);
  expect(fs.readFileSync(memoryPath, 'utf8')).toContain('验收知识');

  // Sites: queue approve never moves a site; the leader stays home.
  await waitUntilApi(async () => {
    const sites = await siteMap(hub);
    return Object.entries(sitesBeforeApprove).every(([id, prev]) => sites[id]?.currentRoomId === prev.currentRoomId);
  }, { timeout: 15_000, message: 'sites unchanged after queue approve' });

  // CR-004: no /todos endpoint; acceptance outcome is derived from message card.
  const todos = await apiFetch(hub, '/api/v1/todos?status=all');
  expect(todos.status).toBe(404);
});

// E5 (reject branch): rejecting from the queue keeps the leader room open and
// the requirement open; the requirement is not "accepted" and cannot be
// reopened until it has been accepted at least once.
test('E5 acceptance reject from the queue keeps the room open, keeps requirement open and records the rejected card', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('E5 打回') });
  const { requirement, submitted } = await submitAcceptance(hub, leader, '第一版登录页');
  expect((await getRoomApi(hub, submitted.roomId)).unreadCount).toBeGreaterThan(0);

  // Open directly on /acceptances so the leader room (which holds the card)
  // is not auto-opened and marked read before the reject is checked.
  await openShell(page, { path: '/acceptances' });
  await openQueue(page);
  const row = queueRow(page, submitted.acceptanceId);
  await expect(row).toBeVisible({ timeout: 20_000 });
  const sitesBeforeReject = await siteMap(hub);
  await row.getByTestId('acceptance-queue-reject').click();
  await expect(page.getByTestId('confirm-dialog')).toBeVisible();
  await page.getByTestId('acceptance-queue-reason').fill('登录页在移动端仍然溢出');
  await page.getByTestId('acceptance-queue-confirm-reject').click();
  await expect(row).toHaveCount(0, { timeout: 20_000 });
  // The card is updated in place in the open leader room; queue reject does
  // not close the room or mark the whole conversation read.
  const openRoom = await getRoomApi(hub, submitted.roomId);
  expect(openRoom.room.kind).toBe('leader');
  expect(openRoom.room.status).toBe('open');
  expect(openRoom.unreadCount).toBeGreaterThan(0);

  const req = await waitUntilApi(async () => {
    const res = await apiFetch(hub, `/api/v1/requirements/${requirement.id}`);
    const r = res.body?.data?.requirement;
    return r && !r.closedAt ? r : null;
  }, { timeout: 10_000, message: 'requirement remains open' });
  expect(req.status).toBe('open');
  expect(req.acceptanceRound).toBe(1);

  const room = await getRoomApi(hub, submitted.roomId);
  expect(room.room.kind).toBe('leader');
  expect(room.room.status).toBe('open');
  const roomMsgs = await listMessagesApi(hub, submitted.roomId);
  const decided = roomMsgs.find((m) => m.id === submitted.messageId);
  expect(decided.card.status).toBe('rejected');
  expect(decided.card.note).toContain('移动端');
  expect(decided.data.decision).toBe('rejected');
  expect(decided.data.note).toContain('移动端');
  // In-place card outcome: no separate decision line in the conversation.
  expect(roomMsgs.filter((m) => m.kind === 'decision')).toEqual([]);

  // Reopen is only for accepted requirements: still-open returns a conflict.
  const reopen = await apiFetch(hub, `/api/v1/requirements/${requirement.id}/reopen`, { method: 'POST', body: '{}' });
  expect(reopen.status).toBe(409);

  // No site moved: the leader stays home and the boss stays where it was.
  await waitUntilApi(async () => {
    const sites = await siteMap(hub);
    return Object.entries(sitesBeforeReject).every(([id, prev]) => sites[id]?.currentRoomId === prev.currentRoomId);
  }, { timeout: 15_000, message: 'sites unchanged after queue reject' });
});

// H4: the Leader workspace is a single direct-room view — no `Leader 房间` /
// `验收` tab row, and old acceptance-room links (incl. `?room=`) redirect to
// `/leaders/:leaderId/direct` instead of 404.
test('E5 Leader workspace has no acceptance tabs and legacy acceptance links redirect to the direct room', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('E5 单房间') });
  const { submitted } = await submitAcceptance(hub, leader, '单房间检查');

  await openShell(page);
  await page.locator(`[data-testid="leader-row"][data-agent-id="${leader.agentId}"]`).click();
  await expect(page).toHaveURL(new RegExp(`/leaders/${leader.agentId}/direct`), { timeout: 15_000 });
  await expect(page.getByTestId('chat-composer')).toBeVisible({ timeout: 20_000 });
  // No top tab row at all: neither `Leader 房间` nor `验收`.
  await expect(page.getByRole('tab')).toHaveCount(0);
  await expect(page.locator('.room-tabs-row')).toHaveCount(0);
  await expect(page.getByRole('tab', { name: 'Leader 房间' })).toHaveCount(0);
  await expect(page.getByRole('tab', { name: '验收' })).toHaveCount(0);

  // Old acceptance-room deep link with ?room= redirects to the direct room.
  await go(page, `/leaders/${leader.agentId}/acceptance?room=${submitted.roomId}`);
  await expect(page).toHaveURL(new RegExp(`/leaders/${leader.agentId}/direct$`), { timeout: 15_000 });
  await expect(page.getByTestId('chat-composer')).toBeVisible({ timeout: 20_000 });
  // The submitted card is a normal chat message in the direct room; only the
  // legacy acceptance panel/tab surface must be gone.
  await expect(page.locator('[data-testid="message-item"] [data-testid="acceptance-card"]').first()).toBeVisible();
  await expect(page.getByRole('tab')).toHaveCount(0);

  // Bare legacy acceptance URL also lands on the same single Leader view.
  await go(page, `/leaders/${leader.agentId}/acceptance`);
  await expect(page).toHaveURL(new RegExp(`/leaders/${leader.agentId}/direct$`), { timeout: 15_000 });
  await expect(page.getByTestId('chat-composer')).toBeVisible({ timeout: 20_000 });

  // Leave the shared suite hub clean: this submission only backed the link check.
  const cleanup = await apiFetch(hub, `/api/v1/acceptances/${submitted.acceptanceId}/reject`, {
    method: 'POST',
    body: JSON.stringify({ reason: 'E5 单房间链接检查清理' }),
  });
  expect(cleanup.status).toBe(200);
});
