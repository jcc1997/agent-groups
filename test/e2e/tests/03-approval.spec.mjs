import { test, expect } from '@playwright/test';
import {
  apiFetch,
  createLeaderApi,
  hubState,
  listMessagesApi,
  mcpTool,
  openShell,
  sleep,
  uid,
  waitUntilApi,
} from '../helpers.mjs';

const approvalCard = (action, summary, risk) => ({
  kind: 'approval_request',
  text: summary,
  data: { action, summary, risk, options: ['允许', '拒绝'] },
});

// E4 (rewritten, CR-004 cards-as-messages): two pending approval cards can
// coexist in one leader room; each is decided in the UI; card status is a
// derived projection on the message; decisions are unique; no /todos exists.
test('E4 multiple approval cards are decided in the UI, status projected on messages, no todos', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('E4 审批') });

  const one = await mcpTool(hub, leader.token, 'room_say', {
    messages: [approvalCard('修改工作区外文件', '改部署配置', '影响线上')],
  });
  const card1 = one.messages[0].id;
  await sleep(250);
  const two = await mcpTool(hub, leader.token, 'room_say', {
    messages: [approvalCard('升级依赖版本', '升级构建工具', '可能破坏构建')],
  });
  const card2 = two.messages[0].id;
  expect(card1).not.toBe(card2);
  // Multi-pending is allowed again (the old one-pending TODO_EXISTS rule is gone).
  expect(one.messages[0].card).toMatchObject({ kind: 'approval', id: card1, status: 'pending' });
  expect(two.messages[0].card).toMatchObject({ kind: 'approval', id: card2, status: 'pending' });

  await openShell(page);
  await page.locator(`[data-testid="leader-row"][data-agent-id="${leader.agentId}"]`).click();
  await expect(page).toHaveURL(new RegExp(`/leaders/${leader.agentId}/direct`));

  const card1Loc = page.locator(`[data-testid="approval-card"][data-card-id="${card1}"]`);
  const card2Loc = page.locator(`[data-testid="approval-card"][data-card-id="${card2}"]`);
  await expect(card1Loc).toBeVisible({ timeout: 25_000 });
  await expect(card2Loc).toBeVisible({ timeout: 25_000 });
  await expect(card1Loc).toHaveAttribute('data-status', 'pending');
  await expect(card2Loc).toHaveAttribute('data-status', 'pending');
  await expect(card1Loc).toContainText('修改工作区外文件');
  await expect(card1Loc).toContainText('影响线上');
  await expect(card2Loc).toContainText('升级依赖版本');
  await expect(card2Loc).toContainText('可能破坏构建');

  // Approve card 1 through the confirmation dialog.
  await card1Loc.getByTestId('decide-approve').click();
  await expect(page.getByTestId('confirm-dialog')).toBeVisible();
  await page.getByTestId('decision-confirm-approve').click();
  await expect(card1Loc).toHaveAttribute('data-status', 'approved', { timeout: 20_000 });
  await expect(card2Loc).toHaveAttribute('data-status', 'pending');
  await expect(page.getByTestId('decision-card').filter({ hasText: '已同意' }).first()).toBeVisible({ timeout: 20_000 });

  // Reject card 2 with a required reason.
  await card2Loc.getByTestId('decide-reject').click();
  await expect(page.getByTestId('confirm-dialog')).toBeVisible();
  await page.getByTestId('decision-note').fill('先不要升级，等回归');
  await page.getByTestId('decision-confirm-reject').click();
  await expect(card2Loc).toHaveAttribute('data-status', 'rejected', { timeout: 20_000 });
  await expect(page.getByTestId('decision-card').filter({ hasText: '已拒绝' }).first()).toBeVisible({ timeout: 20_000 });

  // Persisted projection on GET messages.
  const after = await waitUntilApi(async () => {
    const messages = await listMessagesApi(hub, leader.roomId);
    const a = messages.find((m) => m.id === card1);
    const b = messages.find((m) => m.id === card2);
    if (a?.card?.status === 'approved' && b?.card?.status === 'rejected') return { messages, a, b };
    return null;
  }, { timeout: 15_000, message: 'card projections approved/rejected' });
  expect(after.a.card.kind).toBe('approval');
  expect(after.b.card.kind).toBe('approval');
  const decisions = after.messages.filter((m) => m.kind === 'decision');
  expect(decisions.length).toBe(2);
  expect(decisions.find((m) => m.data?.refMessageId === card1)?.data?.decision).toBe('approved');
  expect(decisions.find((m) => m.data?.refMessageId === card2)?.data?.decision).toBe('rejected');
  expect(decisions.find((m) => m.data?.refMessageId === card2)?.data?.note).toBe('先不要升级，等回归');

  // D6 E4: a second decision on the same card is rejected (uniqueness).
  const dup = await apiFetch(hub, `/api/v1/rooms/${leader.roomId}/messages`, {
    method: 'POST',
    body: JSON.stringify({ kind: 'decision', data: { refMessageId: card1, decision: 'rejected' } }),
  });
  expect([400, 409]).toContain(dup.status);

  // notice_list now returns the unified {rooms, system} Notice shape (system
  // lines are one-line strings; delivered system notices are not repeated and
  // the legacy notices array is gone).
  const notices = await mcpTool(hub, leader.token, 'notice_list', { limit: 20 });
  expect(Array.isArray(notices.rooms)).toBe(true);
  expect(Array.isArray(notices.system)).toBe(true);
  for (const line of notices.system) expect(typeof line).toBe('string');
  expect(notices.notices).toBeUndefined();

  // CR-004: no /todos endpoint, no todo.* event; cards live in the timeline.
  const todos = await apiFetch(hub, '/api/v1/todos?status=all');
  expect(todos.status).toBe(404);

  // Reload: state is derived from the real messages, not local state.
  await page.reload({ waitUntil: 'domcontentloaded' });
  await expect(page.locator(`[data-testid="approval-card"][data-card-id="${card1}"]`)).toHaveAttribute('data-status', 'approved', { timeout: 25_000 });
  await expect(page.locator(`[data-testid="approval-card"][data-card-id="${card2}"]`)).toHaveAttribute('data-status', 'rejected', { timeout: 25_000 });
});
