import { test, expect } from '@playwright/test';
import { apiFetch, createIssueApi, createLeaderApi, createProjectApi, go, hubState, listMessagesApi, mcpTool, openShell, uid, waitUntilApi } from '../helpers.mjs';

const issueStatus = async (hub, issueId) => {
  const res = await apiFetch(hub, `/api/v1/issues/${issueId}`);
  expect(res.status).toBe(200);
  return res.body.data.issue;
};

// B8/T4-ADMIN (Stage 4): boss-side issue cancel/reopen through the new
// issue sub-route `/projects/:id/issues/:issueId`, the read-
// only board view backed by the new board path, config audit + rollback API,
// and incremental FTS freshness on kb_write/kb_delete.
test('T4-ADMIN issue cancel/reopen UI + board view + config rollback + FTS incremental', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('T4 管理') });
  const project = await createProjectApi(hub, uid('T4 管理项目'));
  const reqA = await createIssueApi(hub, project.id, {
    title: uid('E2E 取消 issue'),
    goal: 'g',
    ownerAgentId: leader.agentId,
  });
  const reqB = await createIssueApi(hub, project.id, {
    title: uid('E2E 重开 issue'),
    goal: 'g',
    frame: 'a',
    ownerAgentId: leader.agentId,
  });

  // A board block lives in the new path and is visible in the read-only board
  // view linked from the issue detail.
  const blockMarker = `board-block-${Date.now()}`;
  await mcpTool(hub, leader.token, 'block_insert', {
    issueId: reqA.id,
    text: blockMarker,
  });

  await openShell(page);
  await go(page, `/projects/${project.id}/issues/${reqA.id}`);
  const reqADetail = page.locator(`[data-testid="issue-detail"][data-issue-id="${reqA.id}"]`);
  await expect(reqADetail).toBeVisible({ timeout: 25_000 });
  // Desktop issue detail shows the title in the page crumb (no duplicate
  // in-article heading on this shell).
  await expect(page.locator('.issue-crumb')).toContainText('E2E 取消 issue');

  // Board view via the new sub-route (local view toggle; no old ?req= / board URL).
  await reqADetail.getByTestId('issue-open-board').click();
  await expect(page.getByTestId('board-page')).toBeVisible({ timeout: 20_000 });
  await expect(page.getByTestId('board-page')).toContainText(blockMarker);
  await page.getByTestId('board-back').click();
  await expect(reqADetail).toBeVisible({ timeout: 20_000 });

  // N14 cancel through the UI (confirm dialog with optional reason).
  await reqADetail.getByTestId('issue-cancel').click();
  await expect(page.getByTestId('confirm-dialog')).toBeVisible();
  await page.getByTestId('issue-reason-input').fill('E2E 取消原因');
  await page.getByTestId('issue-cancel-confirm').click();
  await expect
    .poll(async () => (await issueStatus(hub, reqA.id)).status, { timeout: 20_000 })
    .toBe('cancelled');

  // N14 reopen through the UI after an accepted Final Rollup.
  await mcpTool(hub, leader.token, 'room_say', {
    roomId: leader.roomId,
    messages: [
      {
        kind: 'text',
        content: [{ type: 'request', kind: 'final_rollup', body: 's', issueIds: [reqB.id] }],
      },
    ],
  });
  const pending = await waitUntilApi(async () => {
    const list = await listMessagesApi(hub, leader.roomId);
    return list.find((m) => m.requests?.some((r) => r.status === 'pending')) || null;
  }, { timeout: 15_000, message: 'final_rollup request pending' });
  const decision = await apiFetch(hub, `/api/v1/rooms/${leader.roomId}/messages`, {
    method: 'POST',
    body: JSON.stringify({
      kind: 'text',
      content: [{ type: 'decision', request: pending.id, approve: true }],
    }),
  });
  expect(decision.status).toBe(200);
  await expect.poll(async () => (await issueStatus(hub, reqB.id)).status, { timeout: 20_000 }).toBe('accepted');

  await go(page, `/projects/${project.id}/issues/${reqB.id}`);
  const reqBDetail = page.locator(`[data-testid="issue-detail"][data-issue-id="${reqB.id}"]`);
  await expect(reqBDetail).toBeVisible({ timeout: 25_000 });
  await expect(reqBDetail.getByTestId('issue-reopen')).toBeVisible({ timeout: 15_000 });
  await reqBDetail.getByTestId('issue-reopen').click();
  await expect(page.getByTestId('confirm-dialog')).toBeVisible();
  await page.getByTestId('issue-reopen-confirm').click();
  await expect
    .poll(async () => {
      const req = await issueStatus(hub, reqB.id);
      return `${req.status}:${req.acceptanceRound}`;
    }, { timeout: 20_000 })
    .toBe('open:1');

  // N16 config audits + rollback (boss API).
  const patch = (prompt) =>
    apiFetch(hub, `/api/v1/agents/${leader.agentId}/config`, {
      method: 'PATCH',
      body: JSON.stringify({ prompt }),
    });
  expect((await patch('prompt-v1')).status).toBe(200);
  expect((await patch('prompt-v2')).status).toBe(200);
  const audits = await apiFetch(hub, `/api/v1/agents/${leader.agentId}/config/audits?limit=20`);
  expect(audits.status).toBe(200);
  const parse = (v) => (typeof v === 'string' ? JSON.parse(v) : v);
  const firstChange = audits.body.data.audits.find((a) => parse(a.after).prompt === 'prompt-v1');
  expect(firstChange, 'audit for prompt-v1').toBeTruthy();
  const rollback = await apiFetch(hub, `/api/v1/agents/${leader.agentId}/config/rollback`, {
    method: 'POST',
    body: JSON.stringify({ auditId: firstChange.id, confirm: true }),
  });
  expect(rollback.status).toBe(200);
  await expect
    .poll(async () => {
      const detail = await apiFetch(hub, `/api/v1/agents/${leader.agentId}`);
      return detail.body.data.config.prompt;
    }, { timeout: 10_000 })
    .toBe('prompt-v1');

  // X7 incremental FTS: kb_write is searchable immediately, kb_delete removes it.
  const marker = `fts-e2e-${Date.now()}`;
  await mcpTool(hub, leader.token, 'kb_write', {
    projectId: project.id,
    path: 'kb/fts-e2e.md',
    content: `# FTS\n${marker}\n`,
    mode: 'overwrite',
  });
  await expect
    .poll(async () => {
      const hit = await mcpTool(hub, leader.token, 'kb_search', { projectId: project.id, query: marker });
      return JSON.stringify(hit).includes(marker);
    }, { timeout: 10_000 })
    .toBe(true);
  await mcpTool(hub, leader.token, 'kb_delete', { projectId: project.id, path: 'kb/fts-e2e.md' });
  await expect
    .poll(async () => {
      const miss = await mcpTool(hub, leader.token, 'kb_search', { projectId: project.id, query: marker });
      return JSON.stringify(miss).includes('kb/fts-e2e.md');
    }, { timeout: 10_000 })
    .toBe(false);
});
