import fs from 'node:fs';
import path from 'node:path';
import { test, expect } from '@playwright/test';
import {
  apiFetch,
  createLeaderApi,
  getRoomApi,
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
  return { project, requirement, submitted };
}

async function openAcceptanceRoomFromUi(page, leader) {
  await page.locator(`[data-testid="leader-row"][data-agent-id="${leader.agentId}"]`).click();
  await expect(page).toHaveURL(new RegExp(`/leaders/${leader.agentId}/direct`), { timeout: 15_000 });
  const tab = page.getByRole('tab', { name: '验收' });
  await expect(tab).toBeVisible({ timeout: 25_000 });
  await tab.click();
  await expect(page).toHaveURL(new RegExp(`/leaders/${leader.agentId}/acceptance`), { timeout: 15_000 });
  await expect(page.getByTestId('acceptance-card')).toBeVisible({ timeout: 25_000 });
}

// E5 (rewritten): leader submits acceptance → acceptance room at
// `/leaders/:id/acceptance` with the real card → boss approves in the UI →
// requirement accepted + room closed + back to the leader room + knowledge
// memory written; no todos involved.
test('E5 acceptance room is approved in the UI and closes the requirement', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('E5 验收') });
  const { project, requirement, submitted } = await submitAcceptance(hub, leader, '完成登录页');

  // acceptance_submit creates the room without moving the leader's site.
  const sitesAfterSubmit = await siteMap(hub);
  expect(sitesAfterSubmit[leader.agentId].currentRoomId).toBe(leader.roomId);
  expect(sitesAfterSubmit.boss.currentRoomId).not.toBe(submitted.roomId);

  await openShell(page);
  await openAcceptanceRoomFromUi(page, leader);
  const card = page.locator(`[data-testid="acceptance-card"][data-message-id="${submitted.messageId}"]`);
  await expect(card).toBeVisible({ timeout: 20_000 });
  await expect(card).toHaveAttribute('data-status', 'pending');
  await expect(card).toContainText('完成登录页');
  await expect(card).toContainText('go test ./...');

  await card.getByTestId('acceptance-accept').click();
  await expect(page.getByTestId('confirm-dialog')).toBeVisible();
  await page.getByTestId('decision-note').fill('验收通过，辛苦');
  await page.getByTestId('acceptance-confirm-accept').click();

  // After the real decision the acceptance room closes; the leader page falls
  // back to the leader room and shows the closed notice.
  await expect(page).toHaveURL(new RegExp(`/leaders/${leader.agentId}/direct`), { timeout: 25_000 });
  await expect(page.getByTestId('acceptance-closed')).toBeVisible({ timeout: 20_000 });
  await expect(page.getByTestId('acceptance-card')).toHaveCount(0);

  const req = await waitUntilApi(async () => {
    const res = await apiFetch(hub, `/api/v1/requirements/${requirement.id}`);
    return res.body?.data?.requirement?.status === 'accepted' ? res.body.data.requirement : null;
  }, { timeout: 15_000, message: 'requirement accepted' });
  expect(req.closedAt).toBeTruthy();

  const room = await getRoomApi(hub, submitted.roomId);
  expect(room.room.kind).toBe('acceptance');
  expect(room.room.status).toBe('closed');
  const roomMsgs = await listMessagesApi(hub, submitted.roomId);
  const decidedCard = roomMsgs.find((m) => m.id === submitted.messageId);
  expect(decidedCard.card.kind).toBe('acceptance');
  expect(decidedCard.card.status).toBe('approved');
  expect(roomMsgs.some((m) => m.kind === 'decision' && m.data?.decision === 'approved')).toBe(true);

  // Real acceptance memory file under the project knowledge dir.
  const memoryPath = path.join(hub.dataDir, 'projects', project.id, 'knowledge', 'acceptance', `${requirement.id}.md`);
  expect(fs.existsSync(memoryPath), `acceptance memory missing: ${memoryPath}`).toBe(true);
  expect(fs.readFileSync(memoryPath, 'utf8')).toContain('验收知识');

  // Sites: nobody remains in the closed acceptance room; the leader is home.
  await waitUntilApi(async () => {
    const sites = await siteMap(hub);
    return (
      Object.values(sites).every((row) => row.currentRoomId !== submitted.roomId) &&
      sites[leader.agentId].currentRoomId === leader.roomId
    );
  }, { timeout: 15_000, message: 'sites left acceptance room' });

  // CR-004: no /todos endpoint; acceptance outcome is derived from message card.
  const todos = await apiFetch(hub, '/api/v1/todos?status=all');
  expect(todos.status).toBe(404);
});

// E5 (reject branch): rejecting an acceptance closes the room but keeps the
// requirement open; the requirement is not "accepted" and cannot be reopened
// until it has been accepted at least once.
test('E5 acceptance reject closes the room, keeps requirement open and records the rejected card', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('E5 打回') });
  const { requirement, submitted } = await submitAcceptance(hub, leader, '第一版登录页');

  await openShell(page);
  await openAcceptanceRoomFromUi(page, leader);
  const card = page.locator(`[data-testid="acceptance-card"][data-message-id="${submitted.messageId}"]`);
  await expect(card).toHaveAttribute('data-status', 'pending');
  await card.getByTestId('acceptance-reject').click();
  await expect(page.getByTestId('confirm-dialog')).toBeVisible();
  await page.getByTestId('decision-note').fill('登录页在移动端仍然溢出');
  await page.getByTestId('acceptance-confirm-reject').click();

  await expect(page).toHaveURL(new RegExp(`/leaders/${leader.agentId}/direct`), { timeout: 25_000 });
  await expect(page.getByTestId('acceptance-closed')).toBeVisible({ timeout: 20_000 });

  const req = await waitUntilApi(async () => {
    const res = await apiFetch(hub, `/api/v1/requirements/${requirement.id}`);
    const r = res.body?.data?.requirement;
    return r && !r.closedAt ? r : null;
  }, { timeout: 10_000, message: 'requirement remains open' });
  expect(req.status).toBe('open');
  expect(req.acceptanceRound).toBe(1);

  const room = await getRoomApi(hub, submitted.roomId);
  expect(room.room.status).toBe('closed');
  const roomMsgs = await listMessagesApi(hub, submitted.roomId);
  const decided = roomMsgs.find((m) => m.id === submitted.messageId);
  expect(decided.card.status).toBe('rejected');
  const decision = roomMsgs.find((m) => m.kind === 'decision');
  expect(decision.data.decision).toBe('rejected');
  expect(decision.data.note).toContain('移动端');

  // Reopen is only for accepted requirements: still-open returns a conflict.
  const reopen = await apiFetch(hub, `/api/v1/requirements/${requirement.id}/reopen`, { method: 'POST', body: '{}' });
  expect(reopen.status).toBe(409);

  // Leader is back home; nobody sits in the closed acceptance room.
  await waitUntilApi(async () => {
    const sites = await siteMap(hub);
    return (
      Object.values(sites).every((row) => row.currentRoomId !== submitted.roomId) &&
      sites[leader.agentId].currentRoomId === leader.roomId
    );
  }, { timeout: 15_000, message: 'sites left acceptance room after reject' });
});
