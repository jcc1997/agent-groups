import { expect, test } from '@playwright/test';
import {
  createLeaderApi,
  getCoSApi,
  go,
  hubState,
  openShell,
  postBossMessage,
  showCosChat,
  uid,
} from '../helpers.mjs';

// A fake runtime echoes the original body inside its own reply, so match the
// bubble whose own text element is exactly the original message.
function roomMessage(page, text) {
  return page
    .locator('.room-body')
    .getByTestId('message-item')
    .filter({ has: page.getByText(text, { exact: true }) });
}

function cosMessage(page, text) {
  return page
    .locator('[data-testid="cos-chat"]')
    .getByTestId('message-item')
    .filter({ has: page.getByText(text, { exact: true }) });
}

// E25: the browser event stream is the path Boss complained about ("好像发了新消息
// 必须刷新页面才能收到"). These specs keep a page open, mutate the hub through the
// real Boss HTTP API, and assert the UI updates without a reload. The topbar
// exposes `data-testid="sse-status"` / `data-state` so connection loss is
// assertable too.

test('E25a SSE: Boss message appears live in the leader room and in the floating CoS Chat without reload', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('E25 Leader') });
  await openShell(page);
  await go(page, `/rooms/${leader.roomId}`);
  await expect(page.locator('section.room [data-testid="chat-composer"]')).toBeVisible({ timeout: 20_000 });
  await expect(page.getByTestId('sse-status')).toHaveAttribute('data-state', 'connected');

  // A marker that a full page reload would wipe: proves the update came from SSE.
  await page.evaluate(() => {
    window.__e25Marker = 'kept';
  });
  const text = `E25 实时 ${uid('msg')}`;
  await postBossMessage(hub, leader.roomId, { text });
  await expect(roomMessage(page, text)).toBeVisible({ timeout: 20_000 });
  expect(await page.evaluate(() => window.__e25Marker)).toBe('kept');
  await expect(roomMessage(page, text)).toHaveCount(1);

  // The same global stream feeds the floating CoS Chat that stays over every page.
  const cos = await getCoSApi(hub);
  const cosRoomId = cos.roomId || cos.agent.roomId;
  const cosChat = page.locator('[data-testid="cos-chat"]');
  await showCosChat(page);
  await expect(cosChat).toHaveAttribute('data-cos-chat-state', 'open');
  await expect(page.getByTestId('sse-status')).toHaveAttribute('data-state', 'connected');
  const secText = `E25 CoS 实时 ${uid('msg')}`;
  await postBossMessage(hub, cosRoomId, { text: secText });
  await expect(cosMessage(page, secText)).toBeVisible({ timeout: 20_000 });
  expect(await page.evaluate(() => window.__e25Marker)).toBe('kept');
  await expect(cosMessage(page, secText)).toHaveCount(1);
});

test('E25b SSE: disconnect is visible; reconnect replays the missed message once', async ({ page, context }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('E25 Reconnect') });
  await openShell(page);
  await go(page, `/rooms/${leader.roomId}`);
  await expect(page.locator('section.room [data-testid="chat-composer"]')).toBeVisible({ timeout: 20_000 });
  await expect(page.getByTestId('sse-status')).toHaveAttribute('data-state', 'connected');

  // Advance the client's Last-Event-ID past this message before dropping.
  const before = `E25 before ${uid('msg')}`;
  await postBossMessage(hub, leader.roomId, { text: before });
  await expect(roomMessage(page, before)).toBeVisible({ timeout: 20_000 });

  await context.setOffline(true);
  await expect(page.getByTestId('sse-status')).toHaveAttribute('data-state', 'disconnected', { timeout: 20_000 });

  // Sent while the browser stream is down: it must not appear yet.
  const during = `E25 during ${uid('msg')}`;
  await postBossMessage(hub, leader.roomId, { text: during });
  await expect(roomMessage(page, during)).toHaveCount(0);

  await context.setOffline(false);
  await expect(page.getByTestId('sse-status')).toHaveAttribute('data-state', 'connected', { timeout: 30_000 });
  // Reconnect catch-up (Last-Event-ID replay + resync REST reload) shows it, once.
  await expect(roomMessage(page, during)).toBeVisible({ timeout: 30_000 });
  await expect(roomMessage(page, during)).toHaveCount(1);
});
