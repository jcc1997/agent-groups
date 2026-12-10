import { test, expect } from '@playwright/test';
import { apiFetch, createLeaderApi, hubState, mcpTool, openApp } from '../helpers.mjs';

// E4: agent asks for approval via MCP -> boss approves in the UI -> todo done.
test('E4 approval card is decided in the UI and closes the todo', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: 'E2E 审批' });

  const data = await mcpTool(hub, leader.token, 'room_say', {
    messages: [
      {
        kind: 'approval_request',
        text: '想修改工作区外的部署配置',
        data: {
          action: '修改工作区外文件',
          summary: '改部署配置',
          risk: '影响线上',
          options: ['允许', '拒绝'],
        },
      },
    ],
  });
  const cardId = data.messages[0].id;

  await openApp(page);
  await page.locator(`[data-testid="leader-row"][data-agent-id="${leader.agentId}"]`).click();
  await expect(page.getByTestId('approval-card')).toBeVisible({ timeout: 20_000 });

  await page.getByTestId('decide-approve').click();
  await page.getByRole('dialog').getByRole('button', { name: '同意' }).click();
  await expect(page.getByTestId('decision-card')).toBeVisible({ timeout: 20_000 });

  const todos = await apiFetch(hub, '/api/v1/todos?status=all');
  const todo = (todos.body.data.todos || []).find((item) => item.refId === cardId);
  expect(todo, 'approval todo should exist').toBeTruthy();
  expect(todo.status).toBe('done');

  // D6 E4: decision is unique (second decision on the same card is rejected).
  const dup = await apiFetch(hub, `/api/v1/rooms/${leader.roomId}/messages`, {
    method: 'POST',
    body: JSON.stringify({ kind: 'decision', data: { refMessageId: cardId, decision: 'rejected' } }),
  });
  expect([400, 409]).toContain(dup.status);

  // D6 E4: decision is delivered to the agent (fake runtime auto-replies after delivery).
  const msgs = await apiFetch(hub, `/api/v1/rooms/${leader.roomId}/messages?afterSeq=0&limit=100`);
  expect(msgs.body.data.messages.some((m) => m.kind === 'decision')).toBe(true);
  await expect
    .poll(async () => {
      const page2 = await apiFetch(hub, `/api/v1/rooms/${leader.roomId}/messages?afterSeq=0&limit=100`);
      return page2.body.data.messages.filter((m) => m.authorKind === 'leader').length;
    }, { timeout: 20_000 })
    .toBeGreaterThan(0);
});
