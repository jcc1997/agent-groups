import { test, expect } from '@playwright/test';
import {
  createLeaderApi,
  hubState,
  openShell,
  postBossMessage,
  uid,
  waitForStableSeq,
} from '../helpers.mjs';

// Mobile leader room: the composer is fixed to the bottom edge, so the message
// list must reserve its ACTUAL height (multi-line drafts, attachments, safe
// area) instead of one static inset. Otherwise the last message is covered and
// cannot be scrolled clear. Desktop keeps the in-flow composer.
test('mobile leader room: the fixed composer never covers the last message; desktop unchanged', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('E2E 输入遮挡') });
  for (let index = 0; index < 6; index += 1) {
    await postBossMessage(
      hub,
      leader.roomId,
      `第 ${index + 1} 条消息 ${'用于撑开消息列表的内容。'.repeat(4)}`,
    );
  }
  await waitForStableSeq(hub, leader.roomId, { quietMs: 1500, timeout: 30_000 });

  await page.setViewportSize({ width: 390, height: 844 });
  await openShell(page, { hub });
  await page.locator(`[data-testid="leader-row"][data-agent-id="${leader.agentId}"]`).click();
  await expect(page).toHaveURL(new RegExp(`/leaders/${leader.agentId}/direct`), { timeout: 15_000 });

  const editor = page.getByTestId('chat-composer');
  await expect(editor).toBeVisible({ timeout: 20_000 });
  const composer = page.locator('.room > .composer');
  expect(await composer.evaluate((el) => getComputedStyle(el).position)).toBe('fixed');

  // A multi-line draft makes the composer taller than the old static inset.
  await editor.evaluate((el) => {
    el.innerHTML = Array.from({ length: 6 }, (_, index) => `第 ${index + 1} 行草稿`).join('<br>');
    el.dispatchEvent(new Event('input', { bubbles: true }));
  });
  await expect
    .poll(async () => Math.round((await page.locator('.composer-box').boundingBox())?.height ?? 0), {
      timeout: 10_000,
    })
    .toBeGreaterThan(100);
  // The list inset follows the measured composer height (8px breathing room).
  await expect
    .poll(
      async () =>
        Math.round(
          Number.parseFloat(
            await page.locator('.room-body').evaluate((el) => getComputedStyle(el).paddingBottom),
          ),
        ),
      { timeout: 10_000 },
    )
    .toBeGreaterThan(100);

  // Scroll the message list to its maximum and compare the last message with
  // the top edge of the fixed composer (2px tolerance for sub-pixel rounding).
  await page.locator('.room-body').evaluate((el) => {
    el.scrollTop = el.scrollHeight;
  });
  await page.waitForTimeout(150);
  const last = page.locator('.timeline [data-testid="message-item"]').last();
  await expect(last).toBeVisible();
  const lastBox = await last.boundingBox();
  const composerBox = await composer.boundingBox();
  expect(lastBox).toBeTruthy();
  expect(composerBox).toBeTruthy();
  expect(lastBox.y + lastBox.height).toBeLessThanOrEqual(composerBox.y + 2);

  // Desktop: the composer is back in flow and the last message is still fully
  // visible above it (no mobile-only rule leaks into the desktop layout).
  await page.setViewportSize({ width: 1440, height: 900 });
  await expect
    .poll(() => composer.evaluate((el) => getComputedStyle(el).position), { timeout: 10_000 })
    .not.toBe('fixed');
  await page.locator('.room-body').evaluate((el) => {
    el.scrollTop = el.scrollHeight;
  });
  await page.waitForTimeout(150);
  const desktopLast = await page.locator('.timeline [data-testid="message-item"]').last().boundingBox();
  const desktopComposer = await composer.boundingBox();
  expect(desktopLast).toBeTruthy();
  expect(desktopComposer).toBeTruthy();
  expect(desktopLast.y + desktopLast.height).toBeLessThanOrEqual(desktopComposer.y + 2);
});
