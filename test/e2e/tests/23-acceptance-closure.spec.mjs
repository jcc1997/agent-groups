import { test, expect } from '@playwright/test';
import fs from 'node:fs';
import path from 'node:path';
import {
  apiFetch,
  apiOK,
  createLeaderApi,
  getRoomApi,
  go,
  hubState,
  listMessagesApi,
  mcpTool,
  openShell,
  sleep,
  uid,
  waitUntilApi,
} from '../helpers.mjs';

async function auditsFor(hub, acceptanceId) {
  const data = await apiOK(hub, `/api/v1/acceptances/${encodeURIComponent(acceptanceId)}/audits`);
  return data.audits || [];
}

function detailOf(audit) {
  return typeof audit.detail === 'string' ? JSON.parse(audit.detail) : audit.detail || {};
}

async function listAcceptances(hub, query) {
  return apiOK(hub, `/api/v1/acceptances?${query}`);
}

function queueRow(page, acceptanceId) {
  return page.locator(`[data-testid="acceptance-queue-item"][data-acceptance-id="${acceptanceId}"]`);
}

// MCP tool results over the 1KB inline budget spill to a node-local tmp file
// (`{truncated:true,tmpDir,file,...}`). The withdraw outcome (acceptance +
// requirement + room) sits right at that boundary, so unwrap the spill when
// present instead of assuming the inline shape.
function unwrapToolOutcome(value) {
  if (value?.truncated === true && value.tmpDir && value.file) {
    return JSON.parse(fs.readFileSync(path.join(value.tmpDir, value.file), 'utf8'));
  }
  return value;
}

// H4: approve is now a first-class action on the 待验收 queue (confirm dialog,
// optional note) and works without an acceptance room or a live leader row.
async function approveFromQueue(page, acceptanceId, note = '') {
  const row = queueRow(page, acceptanceId);
  await expect(row).toBeVisible({ timeout: 20_000 });
  await row.getByTestId('acceptance-queue-approve').click();
  await expect(page.getByTestId('confirm-dialog')).toBeVisible();
  await page.getByTestId('acceptance-queue-approve-note').fill(note);
  await page.getByTestId('acceptance-queue-confirm-approve').click();
  await expect(row).toHaveCount(0, { timeout: 20_000 });
}

// Conversation-first: the acceptance card lives in the open leader room. A
// queue outcome resolves the card in place and never closes the room (legacy
// acceptance rooms were closed; the leader room must stay open).
async function expectLeaderRoomOpen(hub, roomId, label) {
  const room = await getRoomApi(hub, roomId);
  expect(room.room.kind, `${label}: room kind`).toBe('leader');
  expect(room.room.status, `${label}: room status`).toBe('open');
}

test('E23 acceptance closure: 待验收 queue resolves approve/reject/supersede/withdraw + orphan/mobile', async ({ page }) => {
  const hub = hubState();
  const stamp = uid('E23');
  const leader = await createLeaderApi(hub, { name: `${stamp}-leader` });
  const project = await mcpTool(hub, leader.token, 'project_create', { name: `${stamp}-项目` });

  const mkReq = async (token, title) => {
    const req = await mcpTool(hub, token, 'requirement_create', {
      projectId: project.id, title, goal: 'g', acceptance: 'a',
    });
    return req.id;
  };
  const submit = async (token, requirementId, summary, evidence = [], links = null) => mcpTool(hub, token, 'acceptance_submit', {
    ...(links ? { requirementIds: links } : { requirementId }),
    summary,
    howVerified: 'go test ./...\nmake check passed',
    branch: 'feat/e23-closure',
    evidence,
  });

  // 1) Normal approve from the queue (rich parsed evidence).
  const reqApprove = await mkReq(leader.token, `${stamp}-登录页改造`);
  const accApprove = await submit(leader.token, reqApprove, '完成登录页改造', [
    'PR #31 https://github.com/jcc1997/agent-groups/pull/31',
    'commit:0123456789abcdef0123456789abcdef01234567',
    'preview: https://preview.example.com/e23',
    'shot: https://cdn.example.com/e23.png',
    'make check passed: 12 passed, 0 failed',
  ]);
  // 1b) Leftover duplicate card on the same requirement: a second submission
  // for the exact same requirement set updates the pending card in place, so
  // the duplicate is created with a different (n:1) requirement set that still
  // links the same requirement. After card 1 is approved (requirement terminal
  // accepted), rejecting this card must NOT resurrect it.
  const reqApprovePeer = await mkReq(leader.token, `${stamp}-登录页改造同伴`);
  const accApproveDup = await submit(
    leader.token, reqApprove, '登录页重复残留卡', ['preview: https://preview.example.com/e23-dup'], [reqApprove, reqApprovePeer],
  );
  // 2) Regular reject from the list.
  const reqReject = await mkReq(leader.token, `${stamp}-需返工`);
  const accReject = await submit(leader.token, reqReject, '第一版需要返工', ['preview: https://preview.example.com/reject']);
  // 3) Superseded candidate: old requirement then a newer similar replacement.
  const reqOld = await mkReq(leader.token, `${stamp}-图片池改造`);
  await sleep(1200);
  const reqNew = await mkReq(leader.token, `${stamp}-图片池改造 v2`);
  const accSuper = await submit(leader.token, reqOld, '旧图片池提交', ['PR #32 https://github.com/jcc1997/agent-groups/pull/32']);
  // 4) Leader withdraw via MCP.
  const reqWithdraw = await mkReq(leader.token, `${stamp}-撤回需求`);
  const accWithdraw = await submit(leader.token, reqWithdraw, '先撤回', ['preview: https://preview.example.com/withdraw']);
  // 5) Orphan card from a leader that is archived before Boss resolves it:
  // the archived-leader card can be approved directly from the queue.
  const orphanLeader = await createLeaderApi(hub, { name: `${stamp}-orphan` });
  const orphanProject = await mcpTool(hub, orphanLeader.token, 'project_create', { name: `${stamp}-归档项目` });
  const orphanReq = await mcpTool(hub, orphanLeader.token, 'requirement_create', {
    projectId: orphanProject.id, title: `${stamp}-归档 leader 需求`, goal: 'g', acceptance: 'a',
  });
  const accOrphan = await mcpTool(hub, orphanLeader.token, 'acceptance_submit', {
    requirementId: orphanReq.id, summary: '归档前提交', howVerified: 'go test ./...', evidence: ['preview: https://preview.example.com/orphan'],
  });
  const archived = await apiFetch(hub, `/api/v1/agents/${encodeURIComponent(orphanLeader.agentId)}`, { method: 'DELETE' });
  expect(archived.status, JSON.stringify(archived.body)).toBe(200);
  // 6) Mobile queue item with no evidence.
  const reqMobile = await mkReq(leader.token, `${stamp}-移动端待验收`);
  const accMobile = await mcpTool(hub, leader.token, 'acceptance_submit', {
    requirementId: reqMobile, summary: '移动端待验收',
  });

  // Listing does not auto-decide any old/pending card.
  const initial = await listAcceptances(hub, 'status=submitted');
  const initialIds = (initial.acceptances || []).map((item) => item.id);
  for (const acc of [accApprove, accApproveDup, accReject, accSuper, accWithdraw, accOrphan, accMobile]) {
    expect(initialIds).toContain(acc.acceptanceId);
  }
  expect(initial.total).toBeGreaterThanOrEqual(7);

  // ---- Desktop Boss UI: 待验收 queue ----
  // Open directly on /acceptances: `/leaders` auto-opens the first leader room
  // and would mark its acceptance card read before the queue actions run.
  await openShell(page, { path: '/acceptances' });
  await page.getByTestId('nav-acceptances').click();
  await expect(page).toHaveURL(/\/acceptances$/);
  await expect(page.getByTestId('acceptance-queue')).toBeVisible({ timeout: 20_000 });
  // No acceptance-room deep link remains: the queue is the acceptance UX.
  await expect(page.getByTestId('acceptance-queue-open')).toHaveCount(0);
  const row = (acceptanceId) => queueRow(page, acceptanceId);

  const approveRow = row(accApprove.acceptanceId);
  await expect(approveRow).toBeVisible();
  await expect(approveRow).toContainText('登录页改造');
  await expect(approveRow.getByTestId('acceptance-queue-leader')).toContainText('leader');
  await expect(approveRow.locator('[data-testid="acceptance-queue-pr"]').filter({ hasText: 'PR #31' })).toBeVisible();
  await expect(approveRow.locator('[data-testid="acceptance-queue-pr"]').filter({ hasText: 'pull/31' })).toBeVisible();
  await expect(approveRow.locator('[data-testid="acceptance-queue-sha"]')).toContainText('0123456789abcdef0123456789abcdef01234567');
  await expect(approveRow.locator('[data-testid="acceptance-queue-check"]').first()).toContainText('make check passed');
  await expect(approveRow.locator('[data-testid="acceptance-queue-image"]')).toHaveAttribute('src', 'https://cdn.example.com/e23.png');
  await expect(approveRow.locator('[data-testid="acceptance-queue-link"]').first()).toHaveClass(/queue-link/);
  await expect(approveRow.getByTestId('acceptance-queue-flag-duplicate')).toBeVisible();

  // Derived flags from real rows.
  await expect(row(accOrphan.acceptanceId).getByTestId('acceptance-queue-flag-leader_archived')).toBeVisible();
  await expect(row(accSuper.acceptanceId).getByTestId('acceptance-queue-flag-superseded_candidate')).toBeVisible();
  await expect(row(accMobile.acceptanceId).getByTestId('acceptance-queue-flag-evidence_missing')).toBeVisible();

  // ---- Approve normal card directly from the queue (confirm + optional note) ----
  expect((await getRoomApi(hub, accApprove.roomId)).unreadCount).toBeGreaterThan(0);
  await approveFromQueue(page, accApprove.acceptanceId, '验收通过，辛苦');
  await expectLeaderRoomOpen(hub, accApprove.roomId, 'queue approve');
  const approvedReq = await waitUntilApi(async () => {
    const res = await apiFetch(hub, `/api/v1/requirements/${reqApprove}`);
    return res.body?.data?.requirement?.status === 'accepted' ? res.body.data.requirement : null;
  }, { timeout: 15_000, message: 'approved requirement accepted' });
  expect(approvedReq.closedAt).toBeTruthy();

  // The card is updated in place in the open leader room; its derived status
  // is approved.
  const approveRoom = await getRoomApi(hub, accApprove.roomId);
  expect(approveRoom.room.kind).toBe('leader');
  expect(approveRoom.room.status).toBe('open');
  const approveRoomMsgs = await listMessagesApi(hub, accApprove.roomId);
  expect(approveRoomMsgs.find((m) => m.id === accApprove.acceptanceId)?.card?.status).toBe('approved');

  const approveAudits = await auditsFor(hub, accApprove.acceptanceId);
  const approveDecision = approveAudits.find((a) => a.action === 'decision');
  expect(approveDecision?.actorId).toBe('boss');
  expect(detailOf(approveDecision)).toMatchObject({
    decision: 'approved',
    outcome: 'accepted',
    reason: '验收通过，辛苦',
    requirementId: reqApprove,
    round: 1,
    acceptanceId: accApprove.acceptanceId,
  });
  const acceptedList = await listAcceptances(hub, 'status=accepted');
  expect((acceptedList.acceptances || []).some((item) => item.id === accApprove.acceptanceId)).toBe(true);

  // Back on the queue, the approved row is gone.
  await expect(row(accApprove.acceptanceId)).toHaveCount(0);
  // B1 terminal guard in the UI: reject the leftover duplicate card on the
  // now-accepted requirement; requirement stays accepted with closedAt intact.
  await expect(row(accApproveDup.acceptanceId)).toBeVisible({ timeout: 20_000 });
  await row(accApproveDup.acceptanceId).getByTestId('acceptance-queue-reject').click();
  await expect(page.getByTestId('confirm-dialog')).toBeVisible();
  await page.getByTestId('acceptance-queue-reason').fill('需求已通过，残留重复卡打回');
  await page.getByTestId('acceptance-queue-confirm-reject').click();
  await expect(row(accApproveDup.acceptanceId)).toHaveCount(0, { timeout: 20_000 });
  const reqAfterLeftover = await apiOK(hub, `/api/v1/requirements/${reqApprove}`);
  expect(reqAfterLeftover.requirement.status).toBe('accepted');
  expect(reqAfterLeftover.requirement.closedAt).toBe(approvedReq.closedAt);
  const leftoverAudit = (await auditsFor(hub, accApproveDup.acceptanceId)).find((a) => a.action === 'decision');
  expect(leftoverAudit?.actorId).toBe('boss');
  expect(detailOf(leftoverAudit)).toMatchObject({ decision: 'rejected', reason: '需求已通过，残留重复卡打回', round: 2 });

  // ---- Reject from the list: reason required; old acceptance rejected, requirement open ----
  await row(accReject.acceptanceId).getByTestId('acceptance-queue-reject').click();
  await expect(page.getByTestId('confirm-dialog')).toBeVisible();
  await page.getByTestId('acceptance-queue-reason').fill('移动端仍然溢出');
  await page.getByTestId('acceptance-queue-confirm-reject').click();
  await expect(row(accReject.acceptanceId)).toHaveCount(0, { timeout: 20_000 });
  await expectLeaderRoomOpen(hub, accReject.roomId, 'queue reject');
  const rejectedReq = await apiOK(hub, `/api/v1/requirements/${reqReject}`);
  expect(rejectedReq.requirement.status).toBe('open');
  expect(rejectedReq.requirement.closedAt || '').toBe('');
  const rejectAudit = (await auditsFor(hub, accReject.acceptanceId)).find((a) => a.action === 'decision');
  expect(rejectAudit?.actorId).toBe('boss');
  expect(detailOf(rejectAudit)).toMatchObject({
    decision: 'rejected', reason: '移动端仍然溢出', requirementId: reqReject, round: 1, acceptanceId: accReject.acceptanceId,
  });

  // ---- Orphan card from an archived leader: approved directly from the queue ----
  await approveFromQueue(page, accOrphan.acceptanceId, '归档 leader 的旧提交验收通过');
  await expectLeaderRoomOpen(hub, accOrphan.roomId, 'orphan queue approve');
  const orphanReqAfter = await waitUntilApi(async () => {
    const res = await apiFetch(hub, `/api/v1/requirements/${orphanReq.id}`);
    return res.body?.data?.requirement?.status === 'accepted' ? res.body.data.requirement : null;
  }, { timeout: 15_000, message: 'archived leader requirement accepted' });
  expect(orphanReqAfter.closedAt).toBeTruthy();
  const orphanDecision = (await auditsFor(hub, accOrphan.acceptanceId)).find((a) => a.action === 'decision');
  expect(orphanDecision?.actorId).toBe('boss');
  expect(detailOf(orphanDecision)).toMatchObject({
    decision: 'approved', outcome: 'accepted', requirementId: orphanReq.id, round: 1, acceptanceId: accOrphan.acceptanceId,
  });
  const acceptedAfterOrphan = await listAcceptances(hub, 'status=accepted');
  expect((acceptedAfterOrphan.acceptances || []).map((item) => item.id)).toEqual(
    expect.arrayContaining([accApprove.acceptanceId, accOrphan.acceptanceId]),
  );

  // ---- Supersede from the list: replacement prefilled; old req cancelled; new req untouched ----
  await row(accSuper.acceptanceId).getByTestId('acceptance-queue-supersede').click();
  await expect(page.getByTestId('acceptance-supersede-dialog')).toBeVisible();
  await expect(page.getByTestId('acceptance-supersede-by')).toHaveValue(reqNew);
  await page.getByTestId('acceptance-supersede-reason').fill('由新图片池需求替代');
  await page.getByTestId('acceptance-supersede-submit').click();
  await expect(row(accSuper.acceptanceId)).toHaveCount(0, { timeout: 20_000 });
  await expectLeaderRoomOpen(hub, accSuper.roomId, 'queue supersede');
  const oldReqAfter = await apiOK(hub, `/api/v1/requirements/${reqOld}`);
  expect(oldReqAfter.requirement.status).toBe('cancelled');
  expect(oldReqAfter.requirement.closedAt).toBeTruthy();
  const newReqAfter = await apiOK(hub, `/api/v1/requirements/${reqNew}`);
  expect(newReqAfter.requirement.status).not.toBe('cancelled');
  const supersedeAudit = (await auditsFor(hub, accSuper.acceptanceId)).find((a) => a.action === 'acceptance.supersede');
  expect(supersedeAudit?.actorId).toBe('boss');
  expect(detailOf(supersedeAudit)).toMatchObject({
    outcome: 'superseded', reason: '由新图片池需求替代', supersededBy: reqNew, requirementId: reqOld, round: 1,
  });
  const supersededList = await listAcceptances(hub, 'status=superseded');
  expect((supersededList.acceptances || []).some((item) => item.id === accSuper.acceptanceId)).toBe(true);

  // ---- Leader withdraw via MCP (no Boss SQL): card/room/requirement settled ----
  const withdrawRaw = await mcpTool(hub, leader.token, 'acceptance_withdraw', { acceptanceId: accWithdraw.acceptanceId });
  const withdrawOut = unwrapToolOutcome(withdrawRaw);
  expect(withdrawOut.acceptance.status).toBe('withdrawn');
  const withdrawReq = await apiOK(hub, `/api/v1/requirements/${reqWithdraw}`);
  expect(withdrawReq.requirement.status).toBe('open');
  const withdrawAudit = (await auditsFor(hub, accWithdraw.acceptanceId)).find((a) => a.action === 'acceptance.withdraw');
  expect(withdrawAudit?.actorId).toBe(leader.agentId);
  expect(detailOf(withdrawAudit)).toMatchObject({ outcome: 'withdrawn', requirementId: reqWithdraw, round: 1 });
  const withdrawnList = await listAcceptances(hub, 'status=withdrawn');
  expect((withdrawnList.acceptances || []).map((item) => item.id)).toContain(accWithdraw.acceptanceId);
  await page.getByTestId('acceptance-queue-refresh').click();
  await expect(row(accWithdraw.acceptanceId)).toHaveCount(0, { timeout: 15_000 });
  await expectLeaderRoomOpen(hub, accWithdraw.roomId, 'leader withdraw');
  // Mobile queue item stayed pending (no auto-decision of other cards).
  await expect(row(accMobile.acceptanceId)).toBeVisible();

  // ---- Mobile: shared 待验收 nav + direct approve from the queue ----
  await page.setViewportSize({ width: 390, height: 844 });
  await go(page, '/acceptances');
  await expect(page.getByTestId('app-shell')).toHaveAttribute('data-page', 'acceptances', { timeout: 25_000 });
  await expect(page.getByTestId('nav-acceptances')).toBeVisible();
  const mobileRow = row(accMobile.acceptanceId);
  await expect(mobileRow).toBeVisible({ timeout: 20_000 });
  await expect(mobileRow.getByTestId('acceptance-queue-flag-evidence_missing')).toBeVisible();
  const mobileReqBefore = await apiOK(hub, `/api/v1/requirements/${reqMobile}`);
  expect(mobileReqBefore.requirement.status).toBe('accepting');
  await approveFromQueue(page, accMobile.acceptanceId, '移动端直接通过');
  await expectLeaderRoomOpen(hub, accMobile.roomId, 'mobile queue approve');
  const mobileReqAfter = await apiOK(hub, `/api/v1/requirements/${reqMobile}`);
  expect(mobileReqAfter.requirement.status).toBe('accepted');
  expect(mobileReqAfter.requirement.closedAt).toBeTruthy();

  // Old cards never auto-decide: approve/reject were explicit UI actions above.
  expect((await listAcceptances(hub, 'status=submitted')).acceptances || []).toHaveLength(0);
  // Every resolved card left its open leader room in place (kind/status
  // assertions above). Unread projection specifics are covered in
  // 05-acceptance and the isolated 24-acceptance-unread spec.
});
