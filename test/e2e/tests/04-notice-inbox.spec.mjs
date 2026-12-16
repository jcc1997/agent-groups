import { test, expect } from '@playwright/test';
import {
  apiFetch,
  createLeaderApi,
  hubState,
  listMessagesApi,
  mcpTool,
  openShell,
  uid,
  waitUntilApi,
} from '../helpers.mjs';

// E3 (rewritten): platform → agent inbox. A resolved approval creates a
// notice readable through notice_list/notice_read; notices do not occupy room
// seq (only the decision message is appended); notice cards are messages.
test('E3 notice inbox: decision creates a readable notice without consuming room seq; notice cards render as messages', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('E3 通知') });

  const banner = `知会：今晚维护 ${uid('notice')}`;
  const approval = await mcpTool(hub, leader.token, 'room_say', {
    messages: [
      {
        kind: 'approval_request',
        text: '需要审批',
        data: { action: '修改工作区外文件', summary: '改部署配置', risk: '影响线上', options: ['允许', '拒绝'] },
      },
      { kind: 'notice', text: banner },
    ],
  });
  const cardId = approval.messages.find((m) => m.kind === 'approval_request').id;
  const noticeMsg = approval.messages.find((m) => m.kind === 'notice');
  expect(noticeMsg.card).toMatchObject({ kind: 'notice' });
  expect(noticeMsg.card.text || noticeMsg.text).toContain(banner);

  // Notice cards render in the leader room timeline.
  await openShell(page);
  await page.locator(`[data-testid="leader-row"][data-agent-id="${leader.agentId}"]`).click();
  await expect(page.getByTestId('notice-card').filter({ hasText: banner })).toBeVisible({ timeout: 25_000 });
  await expect(page.locator(`[data-testid="approval-card"][data-card-id="${cardId}"]`)).toBeVisible();

  // Stop the fake leader so the decision delivery cannot auto-reply; this
  // makes the "notice adds no room seq" assertion deterministic.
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
      kind: 'decision',
      data: { refMessageId: cardId, decision: 'approved', note: '可以' },
    }),
  });
  expect(decision.status).toBe(200);

  // Notice inbox: approval.resolved notice is pending until read.
  const notice = await waitUntilApi(async () => {
    const list = await mcpTool(hub, leader.token, 'notice_list', { limit: 20 });
    const found = (list.notices || []).find((n) => n.kind === 'approval.resolved');
    return found ? { list, found } : null;
  }, { timeout: 10_000, message: 'approval.resolved notice' });
  expect(notice.found.status).toBe('pending');
  expect(notice.found.payload?.cardMessageId || notice.found.payload?.refId || JSON.stringify(notice.found.payload)).toContain(cardId);

  // Notice does not occupy room seq: only the decision message was appended.
  const afterMsg = await apiFetch(hub, `/api/v1/rooms/${leader.roomId}/messages?afterSeq=0&limit=100`);
  expect(afterMsg.body.data.latestSeq).toBe(beforeSeq + 1);
  const decisionMsg = afterMsg.body.data.messages.find((m) => m.kind === 'decision');
  expect(decisionMsg.data.refMessageId).toBe(cardId);
  const cardAfter = afterMsg.body.data.messages.find((m) => m.id === cardId);
  expect(cardAfter.card.status).toBe('approved');

  // Marking the notice read (delivered) removes it from the pending inbox.
  const read = await mcpTool(hub, leader.token, 'notice_read', { noticeId: notice.found.id });
  expect(read.status).toBe('delivered');
  const listAfter = await mcpTool(hub, leader.token, 'notice_list', { limit: 20 });
  const reread = (listAfter.notices || []).find((n) => n.id === notice.found.id);
  expect(reread.status).toBe('delivered');

  // No todo surface.
  const todos = await apiFetch(hub, '/api/v1/todos?status=all');
  expect(todos.status).toBe(404);

  // Timeline still readable and the decision is rendered in the UI after reload.
  const messages = await listMessagesApi(hub, leader.roomId);
  expect(messages.some((m) => m.kind === 'decision')).toBe(true);
  await page.reload({ waitUntil: 'domcontentloaded' });
  await expect(page.locator(`[data-testid="approval-card"][data-card-id="${cardId}"]`)).toHaveAttribute('data-status', 'approved', { timeout: 25_000 });
  await expect(page.getByTestId('decision-card').filter({ hasText: '已同意' }).first()).toBeVisible({ timeout: 15_000 });
});
