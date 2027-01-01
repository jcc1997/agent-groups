import { test, expect } from '@playwright/test';
import {
  ensureOnboardingCompleted,
  getCoSApi,
  listMessagesApi,
  openShell,
  showCosChat,
  startIsolatedHub,
  waitForStableSeq,
} from '../helpers.mjs';

// Issue 12 T8 — PRD 7.3 P1 F18: Boss sends while offline → refresh → back
// online → click retry.
//
// No fake-runtime script is needed: this flow only exercises the browser
// outbox against the real Hub API and the default fake CoS echo is not part of
// the assertions. The brief allows simulating offline at the page layer
// (page.route): only the message POST is aborted, so the page itself can still
// reload while the send stays undelivered (the same way a reload offline
// leaves the persisted outbox entry).

const FAIL_TEXT = '发送失败';

function messageText(message) {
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

function bossMessages(list, marker) {
  return list.filter((m) => m.authorKind === 'boss' && messageText(m).includes(marker));
}

async function composerIsEmpty(cosChat) {
  const composer = cosChat.locator('[data-testid="chat-composer"]');
  const text = (await composer.innerText()).trim();
  const html = (await composer.evaluate((el) => el.innerHTML)).replace(/<br\s*\/?>/gi, '').trim();
  return text === '' && (html === '' || html === '<p></p>');
}

test('P1 F18 offline send: failure stays visible across refresh with empty composer, retry sends exactly one', async ({ page }) => {
  test.setTimeout(90_000);
  const iso = await startIsolatedHub();
  const hub = iso.hub;
  const pageErrors = [];
  page.on('pageerror', (err) => pageErrors.push(err.message));

  try {
    await ensureOnboardingCompleted(hub);
    const cos = await getCoSApi(hub);
    const roomId = cos.roomId || cos.agent.roomId;
    expect(roomId).toBeTruthy();

    await openShell(page, { hub, path: '/rooms' });
    await showCosChat(page);
    const cosChat = page.locator('[data-testid="cos-chat"]');
    await expect(cosChat).toBeVisible({ timeout: 20_000 });
    const composer = cosChat.locator('[data-testid="chat-composer"]');
    const sendButton = cosChat.locator('[data-testid="chat-send"]');
    await expect(composer).toBeVisible({ timeout: 20_000 });
    // Let the onboarding kickoff echo settle before we start counting messages.
    await waitForStableSeq(hub, roomId, { quietMs: 1200, timeout: 12_000 });

    // Offline simulation: abort only POST /rooms/{id}/messages while offline.
    let offline = true;
    const sendBodies = [];
    await page.route(/\/api\/v1\/rooms\/[^/]+\/messages(\?.*)?$/, async (route) => {
      const request = route.request();
      if (request.method() !== 'POST') {
        await route.continue();
        return;
      }
      let body = null;
      try {
        body = request.postDataJSON();
      } catch {
        body = null;
      }
      sendBodies.push(body || {});
      if (offline) {
        await route.abort('internetdisconnected');
        return;
      }
      await route.continue();
    });

    const text = `F18 断网时发的消息 ${Date.now()}`;

    /* ---------------- 1) send while offline: failed, empty input --------------- */
    await composer.fill(text);
    await expect(sendButton).toBeEnabled();
    await sendButton.click();

    const messageItem = cosChat.locator('[data-testid="message-item"]').filter({ hasText: text }).first();
    await expect(messageItem).toBeVisible({ timeout: 10_000 });
    const failedBox = cosChat.locator('.cos-chat-msg-fail');
    await expect(failedBox).toBeVisible({ timeout: 10_000 });
    await expect(failedBox).toContainText(FAIL_TEXT);
    const failureReasonBeforeRefresh = await failedBox.locator('span').first().innerText();
    await expect(cosChat.locator('[data-testid="message-retry"]')).toHaveCount(1);
    await expect(cosChat.locator('[data-testid="message-retry"]')).toBeVisible();
    expect(await composerIsEmpty(cosChat)).toBe(true);

    // It stays "not sent": the failure is still shown and the Hub has no copy.
    await page.waitForTimeout(600);
    await expect(failedBox).toBeVisible();
    await expect(cosChat.locator('[data-testid="message-retry"]')).toBeVisible();
    expect(await composerIsEmpty(cosChat)).toBe(true);
    expect(bossMessages(await listMessagesApi(hub, roomId), text)).toHaveLength(0);

    /* ---------------- 2) refresh: outbox restores the failed message ---------- */
    await page.reload({ waitUntil: 'domcontentloaded' });
    await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
    // Refresh keeps CoS Chat at the persistent input bar (#003); Boss expands
    // it from the topbar toggle.
    await expect(cosChat).toHaveAttribute('data-cos-chat-state', 'collapsed', { timeout: 20_000 });
    await page.getByTestId('cos-status-toggle').click();
    await expect(cosChat).toBeVisible({ timeout: 20_000 });
    await expect(cosChat.locator('[data-testid="message-item"]').filter({ hasText: text }).first()).toBeVisible({ timeout: 15_000 });
    await expect(cosChat.locator('.cos-chat-msg-fail')).toBeVisible({ timeout: 10_000 });
    await expect(cosChat.locator('.cos-chat-msg-fail')).toContainText(FAIL_TEXT);
    await expect(cosChat.locator('.cos-chat-msg-fail span').first()).toHaveText(failureReasonBeforeRefresh);
    await expect(cosChat.locator('[data-testid="message-retry"]')).toBeVisible();
    expect(await composerIsEmpty(cosChat)).toBe(true);
    expect(bossMessages(await listMessagesApi(hub, roomId), text)).toHaveLength(0);

    /* -------- 3) network back + retry: failed marker clears, one message ------ */
    offline = false;
    await cosChat.locator('[data-testid="message-retry"]').click();
    await expect(cosChat.locator('.cos-chat-msg-fail')).toHaveCount(0, { timeout: 15_000 });
    await expect(cosChat.locator('[data-testid="message-retry"]')).toHaveCount(0);

    await expect
      .poll(async () => bossMessages(await listMessagesApi(hub, roomId), text).length, { timeout: 15_000 })
      .toBe(1);
    // Let any CoS echo settle, then confirm the single persisted copy.
    await waitForStableSeq(hub, roomId, { quietMs: 1200, timeout: 12_000 });
    const afterSend = await listMessagesApi(hub, roomId);
    const confirmed = bossMessages(afterSend, text);
    expect(confirmed).toHaveLength(1);
    expect(sendBodies).toHaveLength(2);
    expect(sendBodies[1].clientRequestId).toBe(sendBodies[0].clientRequestId);
    await expect(cosChat.locator('[data-testid="message-item"]').filter({ hasText: text }).first()).toBeVisible();
    await expect(cosChat.locator('.cos-chat-msg-fail')).toHaveCount(0);

    // Refresh again: the outbox entry is gone, still exactly one Boss message.
    await page.reload({ waitUntil: 'domcontentloaded' });
    await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
    await expect(cosChat).toHaveAttribute('data-cos-chat-state', 'collapsed', { timeout: 20_000 });
    await page.getByTestId('cos-status-toggle').click();
    await expect(cosChat).toBeVisible({ timeout: 20_000 });
    await expect(cosChat.locator('[data-testid="message-item"]').filter({ hasText: text }).first()).toBeVisible({ timeout: 15_000 });
    await expect(cosChat.locator('.cos-chat-msg-fail')).toHaveCount(0);
    expect(bossMessages(await listMessagesApi(hub, roomId), text)).toHaveLength(1);
    expect(pageErrors).toEqual([]);
  } finally {
    await iso.stop();
  }
});
