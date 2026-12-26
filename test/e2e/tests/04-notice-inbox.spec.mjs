import { test, expect } from '@playwright/test';
import {
  apiFetch,
  createIssueApi,
  createLeaderApi,
  createProjectApi,
  hubState,
  listMessagesApi,
  mcpTool,
  mcpToolError,
  openShell,
  uid,
  waitUntilApi,
} from '../helpers.mjs';

function plainText(message) {
  if (!message) return '';
  if (typeof message.text === 'string' && message.text.trim()) return message.text;
  const parts = Array.isArray(message.content) ? message.content : [];
  return parts
    .map((part) => {
      if (typeof part === 'string') return part;
      if (part && typeof part === 'object' && typeof part.text === 'string') return part.text;
      return '';
    })
    .join(' ')
    .trim();
}

// E3 (rewritten for request/decision): notice messages render as regular
// timeline messages (NoticeCard is gone); a Boss decision on a Final Rollup
// request appends only the decision message; notice_list keeps the unified
// {rooms, system} shape (notice_read is deleted, no todo surface).
test('E3 notice inbox: request decision appends only the decision message; notice cards render as messages', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('E3 通知') });

  const banner = `知会：今晚维护 ${uid('notice')}`;
  const sent = await mcpTool(hub, leader.token, 'room_say', {
    roomId: leader.roomId,
    messages: [{ kind: 'notice', content: [banner] }],
  });
  expect(sent).toBeTruthy();
  const sentMessages = await listMessagesApi(hub, leader.roomId);
  const noticeMsg = sentMessages.find((m) => m.kind === 'notice');
  expect(noticeMsg).toBeTruthy();
  expect(noticeMsg.card).toMatchObject({ kind: 'notice' });
  expect(noticeMsg.card.text || plainText(noticeMsg)).toContain(banner);

  // Notice messages render as regular message items in the leader room timeline.
  await openShell(page, { path: `/rooms/${leader.roomId}` });
  await expect(
    page.locator('.room-body [data-testid="message-item"]').filter({ hasText: banner }).first(),
  ).toBeVisible({ timeout: 25_000 });

  // A Final Rollup request from the leader (new request content part).
  const project = await createProjectApi(hub, uid('E3 通知项目'));
  const issue = await createIssueApi(hub, project.id, {
    title: uid('E3 通知 issue'),
    goal: 'g',
    frame: 'f',
    ownerAgentId: leader.agentId,
  });
  await mcpTool(hub, leader.token, 'room_say', {
    roomId: leader.roomId,
    messages: [
      {
        kind: 'text',
        content: [
          { type: 'request', kind: 'final_rollup', body: '需要验收', issueIds: [issue.id] },
        ],
      },
    ],
  });
  const requestMsg = await waitUntilApi(async () => {
    const list = await listMessagesApi(hub, leader.roomId);
    return list.find((m) => m.requests?.some((r) => r.status === 'pending')) || null;
  }, { timeout: 10_000, message: 'pending final_rollup request message' });
  const requestId = requestMsg.id;
  expect(requestMsg.requests[0].status).toBe('pending');

  // Stop the fake leader so the decision delivery cannot auto-reply; this
  // makes the "no extra room seq" assertion deterministic.
  const stop = await apiFetch(hub, `/api/v1/agents/${leader.agentId}/stop`, { method: 'POST', body: '{}' });
  expect(stop.status).toBe(200);
  await waitUntilApi(async () => {
    const res = await apiFetch(hub, `/api/v1/agents/${leader.agentId}`);
    return res.body?.data?.agent?.status === 'stopped';
  }, { timeout: 10_000, message: 'leader stopped' });

  const beforeMsg = await apiFetch(hub, `/api/v1/rooms/${leader.roomId}/messages?afterSeq=0&limit=100`);
  const beforeSeq = beforeMsg.body.data.latestSeq;

  const decision = await apiFetch(hub, `/api/v1/rooms/${leader.roomId}/messages`, {
    method: 'POST',
    body: JSON.stringify({
      kind: 'text',
      content: [{ type: 'decision', request: requestId, approve: true }, '可以'],
    }),
  });
  expect(decision.status).toBe(200);

  // Unified notice shape remains {rooms, system}; the legacy notices array is gone.
  const list = await mcpTool(hub, leader.token, 'notice_list', { limit: 20 });
  expect(Array.isArray(list.rooms)).toBe(true);
  expect(Array.isArray(list.system)).toBe(true);
  for (const line of list.system) expect(typeof line).toBe('string');
  expect(list.notices).toBeUndefined();
  const listAfter = await mcpTool(hub, leader.token, 'notice_list', { limit: 20 });
  expect(listAfter.notices).toBeUndefined();

  // Only the decision message was appended (no card update message, no notice row).
  const afterMsg = await apiFetch(hub, `/api/v1/rooms/${leader.roomId}/messages?afterSeq=0&limit=100`);
  expect(afterMsg.body.data.latestSeq).toBe(beforeSeq + 1);
  const decisionMsg = afterMsg.body.data.messages.find((m) => m.kind === 'text' && m.content?.some((p) => p?.type === 'decision'));
  expect(decisionMsg).toBeTruthy();
  expect(decisionMsg.decisions[0]).toMatchObject({ request: requestId, approve: true, kind: 'final_rollup' });
  const requestAfter = afterMsg.body.data.messages.find((m) => m.id === requestId);
  expect(requestAfter.requests[0].status).toBe('approved');

  // notice_read is deleted: calls fail as unknown tool.
  const deleted = await mcpToolError(hub, leader.token, 'notice_read', { noticeId: 'notice_gone' });
  expect(deleted.ok).toBe(false);

  // No todo surface.
  const todos = await apiFetch(hub, '/api/v1/todos?status=all');
  expect(todos.status).toBe(404);

  // Timeline still readable and the new request/decision cards render after reload.
  const messages = await listMessagesApi(hub, leader.roomId);
  expect(messages.some((m) => m.decisions?.some((d) => d.request === requestId && d.approve === true))).toBe(true);
  await page.reload({ waitUntil: 'domcontentloaded' });
  await expect(page.locator(`[data-testid="request-card"][data-request-message-id="${requestId}"]`)).toHaveAttribute('data-request-status', 'approved', { timeout: 25_000 });
  await expect(page.getByTestId('decision-card').filter({ hasText: '通过' }).first()).toBeVisible({ timeout: 15_000 });
});
