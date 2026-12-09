import { test, expect } from '@playwright/test';
import { apiFetch, createLeaderApi, hubState, mcpTool, openApp } from '../helpers.mjs';

// E10: meeting room happy flow (leader requests, boss chats, boss closes).
test('E10 meeting room opens, receives boss messages and closes', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: 'E2E 会议' });

  const meeting = await mcpTool(hub, leader.token, 'meeting_request', { title: 'E2E 周会' });
  expect(meeting.meetingId).toBeTruthy();
  expect(meeting.roomId).toBeTruthy();

  await openApp(page);
  await page.locator(`[data-testid="leader-row"][data-agent-id="${leader.agentId}"]`).click();
  await expect(page.getByTestId('pending-room-banner')).toBeVisible({ timeout: 20_000 });
  await page.getByTestId('pending-room-link').click();
  await expect(page.getByTestId('meeting-page')).toBeVisible({ timeout: 20_000 });

  await page.getByTestId('chat-composer').fill('会议开始，同步一下进度');
  await page.getByTestId('chat-send').click();
  await expect(page.getByTestId('message-item').filter({ hasText: '同步一下进度' })).toBeVisible({ timeout: 20_000 });

  await page.getByTestId('meeting-close').click();
  await page.getByRole('dialog').getByRole('button', { name: '结束会议' }).click();
  await expect(page.getByTestId('meeting-closed')).toBeVisible({ timeout: 20_000 });

  const room = await apiFetch(hub, `/api/v1/rooms/${meeting.roomId}`);
  expect(room.body.data.room.status).toBe('closed');
  const todos = await apiFetch(hub, '/api/v1/todos?status=all');
  const todo = (todos.body.data.todos || []).find((item) => item.kind === 'meeting' && item.refId === meeting.roomId);
  expect(todo?.status).toBe('done');
});
