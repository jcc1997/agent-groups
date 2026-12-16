import { test, expect } from '@playwright/test';
import { apiFetch, createLeaderApi, go, hubState, mcpTool, openShell, uid } from '../helpers.mjs';

const requirementStatus = async (hub, requirementId) => {
  const res = await apiFetch(hub, `/api/v1/requirements/${requirementId}`);
  expect(res.status).toBe(200);
  return res.body.data.requirement;
};

// B8/T4-ADMIN (Stage 4): boss-side requirement cancel/reopen through the new
// requirement sub-route `/projects/:id/requirement/:requirementId`, the read-
// only board view backed by the new board path, config audit + rollback API,
// and incremental FTS freshness on kb_write/kb_delete.
test('T4-ADMIN requirement cancel/reopen UI + board view + config rollback + FTS incremental', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('T4 管理') });
  const project = await mcpTool(hub, leader.token, 'project_create', { name: uid('T4 管理项目') });
  const reqA = await mcpTool(hub, leader.token, 'requirement_create', {
    projectId: project.id,
    title: uid('E2E 取消需求'),
    goal: 'g',
  });
  const reqB = await mcpTool(hub, leader.token, 'requirement_create', {
    projectId: project.id,
    title: uid('E2E 重开需求'),
    goal: 'g',
    acceptance: 'a',
  });

  // A board block lives in the new path and is visible in the read-only board
  // view linked from the requirement detail.
  const blockMarker = `board-block-${Date.now()}`;
  await mcpTool(hub, leader.token, 'block_insert', {
    requirementId: reqA.id,
    text: blockMarker,
  });

  await openShell(page);
  await go(page, `/projects/${project.id}/requirement/${reqA.id}`);
  const reqADetail = page.locator(`[data-testid="requirement-detail"][data-requirement-id="${reqA.id}"]`);
  await expect(reqADetail).toBeVisible({ timeout: 25_000 });
  // Desktop requirement detail shows the title in the page crumb (no duplicate
  // in-article heading on this shell).
  await expect(page.locator('.requirement-crumb')).toContainText('E2E 取消需求');

  // Board view via the new sub-route (local view toggle; no old ?req= / board URL).
  await reqADetail.getByTestId('requirement-open-board').click();
  await expect(page.getByTestId('board-page')).toBeVisible({ timeout: 20_000 });
  await expect(page.getByTestId('board-page')).toContainText(blockMarker);
  await page.getByTestId('board-back').click();
  await expect(reqADetail).toBeVisible({ timeout: 20_000 });

  // N14 cancel through the UI (confirm dialog with optional reason).
  await reqADetail.getByTestId('requirement-cancel').click();
  await expect(page.getByTestId('confirm-dialog')).toBeVisible();
  await page.getByTestId('requirement-reason-input').fill('E2E 取消原因');
  await page.getByTestId('requirement-cancel-confirm').click();
  await expect
    .poll(async () => (await requirementStatus(hub, reqA.id)).status, { timeout: 20_000 })
    .toBe('cancelled');

  // N14 reopen through the UI after an accepted acceptance round.
  const submitted = await mcpTool(hub, leader.token, 'acceptance_submit', {
    requirementId: reqB.id,
    summary: 's',
    howVerified: 'v',
    evidence: ['commit:1'],
  });
  const decision = await apiFetch(hub, `/api/v1/rooms/${submitted.roomId}/messages`, {
    method: 'POST',
    body: JSON.stringify({
      kind: 'decision',
      data: { refMessageId: submitted.messageId, decision: 'approved' },
    }),
  });
  expect(decision.status).toBe(200);
  await expect.poll(async () => (await requirementStatus(hub, reqB.id)).status, { timeout: 20_000 }).toBe('accepted');

  await go(page, `/projects/${project.id}/requirement/${reqB.id}`);
  const reqBDetail = page.locator(`[data-testid="requirement-detail"][data-requirement-id="${reqB.id}"]`);
  await expect(reqBDetail).toBeVisible({ timeout: 25_000 });
  await expect(reqBDetail.getByTestId('requirement-reopen')).toBeVisible({ timeout: 15_000 });
  await reqBDetail.getByTestId('requirement-reopen').click();
  await expect(page.getByTestId('confirm-dialog')).toBeVisible();
  await page.getByTestId('requirement-reopen-confirm').click();
  await expect
    .poll(async () => {
      const req = await requirementStatus(hub, reqB.id);
      return `${req.status}:${req.acceptanceRound}`;
    }, { timeout: 20_000 })
    .toBe('open:2');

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
