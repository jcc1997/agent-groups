import { test, expect } from '@playwright/test';
import {
  createLeaderApi,
  hubState,
  listMessagesApi,
  openShell,
  postBossMessage,
  uid,
  waitUntilApi,
} from '../helpers.mjs';

// E27: chat input stays plain text but keeps line breaks; message display
// renders Markdown through the shared escaping-first renderer, safely and
// without horizontal overflow on desktop or mobile.

async function openLeaderRoom(page, leader) {
  await openShell(page);
  const row = page.locator(`[data-testid="leader-row"][data-agent-id="${leader.agentId}"]`);
  await expect(row).toBeVisible({ timeout: 25_000 });
  await row.click();
  await expect(page).toHaveURL(new RegExp(`/leaders/${leader.agentId}/direct`), { timeout: 15_000 });
  await expect(page.getByTestId('chat-composer')).toBeVisible({ timeout: 20_000 });
}

function messageByText(page, text) {
  return page.getByTestId('message-item').filter({ hasText: text }).filter({ visible: true }).first();
}

test('E27a multiline composer input is kept as raw text and rendered line by line', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('E27a Leader') });
  await openLeaderRoom(page, leader);

  const composer = page.getByTestId('chat-composer');
  await composer.fill('第一行');
  await composer.press('Shift+Enter');
  await composer.pressSequentially('第二行 **加粗**');
  await page.getByTestId('chat-send').click();

  const bubble = messageByText(page, '第一行');
  await expect(bubble).toBeVisible({ timeout: 20_000 });
  const body = bubble.getByTestId('message-text');
  await expect(body).toContainText('第二行');
  await expect(body.locator('strong')).toHaveText('加粗');
  expect(await body.innerText()).toContain('\n');

  // The hub stores the raw text: internal newlines survive, Markdown is display-only.
  await waitUntilApi(async () => {
    const messages = await listMessagesApi(hub, leader.roomId);
    return messages.some(
      (message) =>
        message.authorKind === 'boss' &&
        (message.text || '').startsWith('第一行') &&
        (message.text || '').includes('\n第二行'),
    );
  }, { timeout: 20_000, message: 'multiline boss message stored raw' });
});

test('E27b Markdown renders in messages and code blocks never widen the page', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('E27b Leader') });
  await openLeaderRoom(page, leader);

  const marker = uid('md');
  const longLine = `const veryLongIdentifierName = "${'x'.repeat(180)}"`;
  const markdown = [
    `Markdown 检查 ${marker}`,
    '',
    '**粗体** 与 *斜体* 和 `行内代码`',
    '',
    '- 甲',
    '- 乙',
    '',
    '1. 一',
    '2. 二',
    '',
    '> 引用一句',
    '',
    '```js',
    longLine,
    '```',
    '',
    '[文档](https://example.com/docs)',
  ].join('\n');
  await postBossMessage(hub, leader.roomId, markdown);

  const bubble = messageByText(page, marker);
  await expect(bubble).toBeVisible({ timeout: 20_000 });
  const body = bubble.getByTestId('message-text');
  await expect(body.locator('strong')).toHaveText('粗体');
  await expect(body.locator('em')).toHaveText('斜体');
  await expect(body.locator('ul li')).toHaveCount(2);
  await expect(body.locator('ol li')).toHaveCount(2);
  await expect(body.locator('blockquote')).toContainText('引用一句');
  await expect(body.locator('pre code')).toContainText('veryLongIdentifierName');
  await expect(body.locator('a[href="https://example.com/docs"]')).toHaveText('文档');

  async function expectNoHorizontalOverflow() {
    const pre = body.locator('pre');
    await expect(pre).toBeVisible();
    const box = await pre.evaluate((element) => {
      const rect = element.getBoundingClientRect();
      return {
        width: rect.width,
        left: rect.left,
        right: rect.right,
        scrollWidth: element.scrollWidth,
        clientWidth: element.clientWidth,
        viewport: window.innerWidth,
        documentWidth: document.documentElement.scrollWidth,
      };
    });
    expect(box.width).toBeGreaterThan(0);
    expect(box.left).toBeGreaterThanOrEqual(-1);
    expect(box.right).toBeLessThanOrEqual(box.viewport + 1);
    // The long code line scrolls inside the block instead of stretching it.
    expect(box.scrollWidth).toBeGreaterThan(box.clientWidth);
    expect(box.documentWidth).toBeLessThanOrEqual(box.viewport + 1);
  }
  await expectNoHorizontalOverflow();

  // Same guarantee on a phone-width viewport (mobile leader page).
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(page.locator('.mobile-leader-page')).toBeVisible({ timeout: 20_000 });
  await expect(page.getByTestId('chat-composer')).toBeVisible({ timeout: 20_000 });
  await expect(bubble).toBeVisible({ timeout: 20_000 });
  // Let the responsive switch and the room-enter animation settle before measuring.
  await page.waitForTimeout(400);
  await expectNoHorizontalOverflow();
});

test('E27c message HTML is escaped and dangerous links are dropped', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('E27c Leader') });
  await openLeaderRoom(page, leader);

  const marker = uid('xss');
  const payload = [
    '<script>window.__agXss = 1</script>',
    '<img src=x onerror="window.__agXss = 2">',
    `[bad](javascript:alert(1)) ${marker}`,
  ].join('\n');
  await postBossMessage(hub, leader.roomId, payload);

  const bubble = messageByText(page, marker);
  await expect(bubble).toBeVisible({ timeout: 20_000 });
  const body = bubble.getByTestId('message-text');
  await expect(body).toContainText('<script>');
  await expect(body.locator('script')).toHaveCount(0);
  await expect(body.locator('img')).toHaveCount(0);
  await expect(body.locator('a')).toHaveCount(0);
  expect(await page.evaluate(() => window.__agXss)).toBeUndefined();
});
