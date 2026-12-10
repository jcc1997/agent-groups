import fs from 'node:fs';
import path from 'node:path';
import { test, expect } from '@playwright/test';
import { apiFetch, createLeaderApi, hubState, mcpTool, openApp } from '../helpers.mjs';

// E5: acceptance_submit -> acceptance room -> boss accepts -> requirement closed.
test('E5 acceptance room is approved and closes the requirement', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: 'E2E 验收' });

  const project = await mcpTool(hub, leader.token, 'project_create', { name: 'E2E 项目' });
  const requirement = await mcpTool(hub, leader.token, 'requirement_create', {
    projectId: project.id,
    title: 'E2E 需求',
  });
  const acceptance = await mcpTool(hub, leader.token, 'acceptance_submit', {
    requirementId: requirement.id,
    branch: 'feat/e2e',
    summary: '做完了',
    howVerified: 'go test ./...',
    evidence: ['commit:abc123'],
    knownLimits: '无',
  });

  await openApp(page);
  await page.goto(`/rooms/acceptance/${acceptance.roomId}`);
  await expect(page.getByTestId('acceptance-card')).toBeVisible({ timeout: 20_000 });

  await page.getByTestId('acceptance-accept').click();
  await page.getByRole('dialog').getByRole('button', { name: '通过' }).click();
  await expect(page.getByTestId('acceptance-closed')).toBeVisible({ timeout: 20_000 });

  const after = await mcpTool(hub, leader.token, 'requirement_read', {
    requirementId: requirement.id,
  });
  expect(after.requirement.status).toBe('accepted');
  expect(after.requirement.closedAt).toBeTruthy();

  // D6 E5: acceptance room closed, todo done, acceptance knowledge memory written.
  const room = await apiFetch(hub, `/api/v1/rooms/${acceptance.roomId}`);
  expect(room.body.data.room.status).toBe('closed');
  const todos = await apiFetch(hub, '/api/v1/todos?status=all');
  expect((todos.body.data.todos || []).some((t) => t.kind === 'acceptance' && t.status === 'done' && [acceptance.roomId, acceptance.messageId].includes(t.refId))).toBe(true);
  const memoryPath = path.join(
    hub.dataDir,
    'projects',
    project.id,
    'knowledge',
    'acceptance',
    `${requirement.id}.md`,
  );
  expect(fs.existsSync(memoryPath), `acceptance memory missing: ${memoryPath}`).toBe(true);
  expect(fs.readFileSync(memoryPath, 'utf8').length).toBeGreaterThan(0);
});
