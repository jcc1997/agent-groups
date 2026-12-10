import { test, expect } from '@playwright/test';
import { apiFetch, createLeaderApi, hubState, mcpTool, openApp } from '../helpers.mjs';

// B8/T4-ADMIN: boss-side requirement cancel/reopen UI (N14), config audit +
// rollback API (N16), and incremental FTS freshness on kb_write/kb_delete (X7).
test('T4-ADMIN requirement cancel/reopen UI + config rollback + FTS incremental', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: 'E2E 管理' });
  const project = await mcpTool(hub, leader.token, 'project_create', { name: 'E2E 管理项目' });
  const reqA = await mcpTool(hub, leader.token, 'requirement_create', {
    projectId: project.id,
    title: 'E2E 取消需求',
    goal: 'g',
  });
  const reqB = await mcpTool(hub, leader.token, 'requirement_create', {
    projectId: project.id,
    title: 'E2E 重开需求',
    goal: 'g',
    acceptance: 'a',
  });

  // N14 cancel through the UI
  await openApp(page);
  await page.goto(`/projects/${project.id}?req=${reqA.id}`);
  await expect(page.getByTestId('requirement-row').filter({ hasText: 'E2E 取消需求' })).toBeVisible({ timeout: 20_000 });
  await page.getByTestId('requirement-cancel').click();
  await page.getByTestId('requirement-reason-input').fill('E2E 取消原因');
  await page.getByTestId('requirement-cancel-confirm').click();
  await expect
    .poll(async () => {
      const read = await mcpTool(hub, leader.token, 'requirement_read', { requirementId: reqA.id });
      return read.requirement.status;
    }, { timeout: 20_000 })
    .toBe('cancelled');

  // N14 reopen through the UI after an accepted acceptance round
  const submitted = await mcpTool(hub, leader.token, 'acceptance_submit', {
    requirementId: reqB.id,
    summary: 's',
    howVerified: 'v',
    evidence: ['commit:1'],
  });
  const decision = await apiFetch(hub, `/api/v1/rooms/${submitted.roomId}/messages`, {
    method: 'POST',
    body: JSON.stringify({ kind: 'decision', data: { refMessageId: submitted.messageId, decision: 'approved' } }),
  });
  expect(decision.status).toBe(200);
  await page.goto(`/projects/${project.id}?req=${reqB.id}`);
  await expect(page.getByTestId('requirement-row').filter({ hasText: 'E2E 重开需求' })).toBeVisible({ timeout: 20_000 });
  await page.getByTestId('requirement-reopen').click();
  await page.getByTestId('requirement-reopen-confirm').click();
  await expect
    .poll(async () => {
      const read = await mcpTool(hub, leader.token, 'requirement_read', { requirementId: reqB.id });
      return `${read.requirement.status}:${read.requirement.acceptanceRound}`;
    }, { timeout: 20_000 })
    .toBe('open:2');

  // N16 config audits + rollback (boss API)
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

  // X7 incremental FTS: kb_write is searchable immediately, kb_delete removes it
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
