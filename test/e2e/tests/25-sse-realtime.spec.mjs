import { expect, test } from '@playwright/test';
import {
  createLeaderApi,
  getSecretaryApi,
  go,
  hubState,
  openShell,
  postBossMessage,
  uid,
} from '../helpers.mjs';

// E25: the browser event stream is the path Boss complained about ("好像发了新消息
// 必须刷新页面才能收到"). These specs keep a page open, mutate the hub through the
// real Boss HTTP API, and assert the UI updates without a reload. The topbar
// exposes `data-testid="sse-status"` / `data-state` so connection loss is
// assertable too.

test('E25a SSE: Boss message appears live in the leader room and in the secretary room without reload', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('E25 Leader') });
  await openShell(page);
  await go(page, `/leaders/${leader.agentId}/direct`);
  await expect(page.getByTestId('chat-composer')).toBeVisible({ timeout: 20_000 });
  await expect(page.getByTestId('sse-status')).toHaveAttribute('data-state', 'connected');

  // A marker that a full page reload would wipe: proves the update came from SSE.
  await page.evaluate(() => {
    window.__e25Marker = 'kept';
  });
  const text = `E25 实时 ${uid('msg')}`;
  await postBossMessage(hub, leader.roomId, { text });
  await expect(page.getByTestId('message-item').filter({ hasText: text })).toBeVisible({ timeout: 20_000 });
  expect(await page.evaluate(() => window.__e25Marker)).toBe('kept');
  await expect(page.getByTestId('message-item').filter({ hasText: text })).toHaveCount(1);

  // The same global stream feeds the Secretary room page.
  const secretary = await getSecretaryApi(hub);
  await go(page, '/secretary');
  await expect(page.getByTestId('sse-status')).toHaveAttribute('data-state', 'connected');
  const secText = `E25 Secretary 实时 ${uid('msg')}`;
  await postBossMessage(hub, secretary.roomId, { text: secText });
  await expect(page.getByTestId('message-item').filter({ hasText: secText })).toBeVisible({ timeout: 20_000 });
});

test('E25b SSE: disconnect is visible; reconnect replays the missed message once', async ({ page, context }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('E25 Reconnect') });
  await openShell(page);
  await go(page, `/leaders/${leader.agentId}/direct`);
  await expect(page.getByTestId('chat-composer')).toBeVisible({ timeout: 20_000 });
  await expect(page.getByTestId('sse-status')).toHaveAttribute('data-state', 'connected');

  // Advance the client's Last-Event-ID past this message before dropping.
  const before = `E25 before ${uid('msg')}`;
  await postBossMessage(hub, leader.roomId, { text: before });
  await expect(page.getByTestId('message-item').filter({ hasText: before })).toBeVisible({ timeout: 20_000 });

  await context.setOffline(true);
  await expect(page.getByTestId('sse-status')).toHaveAttribute('data-state', 'disconnected', { timeout: 20_000 });

  // Sent while the browser stream is down: it must not appear yet.
  const during = `E25 during ${uid('msg')}`;
  await postBossMessage(hub, leader.roomId, { text: during });
  await expect(page.getByTestId('message-item').filter({ hasText: during })).toHaveCount(0);

  await context.setOffline(false);
  await expect(page.getByTestId('sse-status')).toHaveAttribute('data-state', 'connected', { timeout: 30_000 });
  // Reconnect catch-up (Last-Event-ID replay + resync REST reload) shows it, once.
  await expect(page.getByTestId('message-item').filter({ hasText: during })).toBeVisible({ timeout: 30_000 });
  await expect(page.getByTestId('message-item').filter({ hasText: during })).toHaveCount(1);
});
