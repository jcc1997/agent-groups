import { test, expect } from '@playwright/test';
import {
  createLeaderApi,
  hubState,
  openShell,
  postBossMessage,
  uid,
} from '../helpers.mjs';

// E32: thread replies (楼中楼) render through the same escaping-first chat
// Markdown renderer as top-level messages, on desktop and 390px phones, without
// breaking expand/collapse/reply-target behaviour or letting HTML/links execute.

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

async function ensureThreadOpen(bubble) {
  const thread = bubble.locator('.msg-thread');
  if ((await thread.count()) === 0) {
    await bubble.locator('.msg-thread-toggle').click();
  }
  await expect(thread).toBeVisible();
}

async function expectNoHorizontalOverflow(page, bubble) {
  const metrics = await page.evaluate(() => ({
    viewport: window.innerWidth,
    documentWidth: document.documentElement.scrollWidth,
  }));
  expect(metrics.documentWidth).toBeLessThanOrEqual(metrics.viewport + 1);

  const thread = await bubble.locator('.msg-thread').evaluate((element) => {
    const rect = element.getBoundingClientRect();
    return {
      left: rect.left,
      right: rect.right,
      width: rect.width,
      viewport: window.innerWidth,
    };
  });
  expect(thread.width).toBeGreaterThan(0);
  expect(thread.left).toBeGreaterThanOrEqual(-1);
  expect(thread.right).toBeLessThanOrEqual(thread.viewport + 1);

  const pre = bubble.locator('.thread-reply-text pre');
  await expect(pre).toBeVisible();
  const codeBox = await pre.evaluate((element) => {
    const rect = element.getBoundingClientRect();
    return {
      left: rect.left,
      right: rect.right,
      scrollWidth: element.scrollWidth,
      clientWidth: element.clientWidth,
      viewport: window.innerWidth,
    };
  });
  expect(codeBox.left).toBeGreaterThanOrEqual(-1);
  expect(codeBox.right).toBeLessThanOrEqual(codeBox.viewport + 1);
  // Long code scrolls inside the reply instead of widening the thread/page.
  expect(codeBox.scrollWidth).toBeGreaterThan(codeBox.clientWidth);
}

test('E32a thread replies render Markdown and stay inside desktop and 390px layouts', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('E32a Leader') });
  await openLeaderRoom(page, leader);

  const rootMarker = uid('thread-root');
  const root = await postBossMessage(hub, leader.roomId, `根消息 ${rootMarker}`);
  const bubble = messageByText(page, rootMarker);
  await expect(bubble).toBeVisible({ timeout: 20_000 });

  const replyMarker = uid('thread-reply');
  const longCode = `const veryLongThreadName = "${'x'.repeat(180)}"`;
  const replyText = [
    `**加粗** 与 *斜体* 和 \`行内代码\` ${replyMarker}`,
    '',
    '- 甲',
    '- 乙',
    '',
    '1. 一',
    '2. 二',
    '',
    '```js',
    longCode,
    '```',
    '',
    '[线程链接](https://example.com/thread-doc)',
  ].join('\n');
  await postBossMessage(hub, leader.roomId, { text: replyText, threadRootId: root.id });

  // A new reply auto-opens the thread; collapse then re-expand to prove both
  // thread controls still work alongside rendered Markdown.
  const toggle = bubble.locator('.msg-thread-toggle');
  await expect(toggle).toBeVisible({ timeout: 20_000 });
  await expect(bubble.locator('.msg-thread')).toBeVisible({ timeout: 20_000 });
  await expect(toggle).toContainText('收起回复');
  await toggle.click();
  await expect(bubble.locator('.msg-thread')).toHaveCount(0);
  await expect(toggle).toContainText('1 条回复');
  await toggle.click();
  await expect(bubble.locator('.msg-thread')).toBeVisible();
  await expect(toggle).toContainText('收起回复');
  await expect(page.getByText('回复 Thread')).toBeVisible();

  const body = bubble.locator('.thread-reply-text').first();
  await expect(body).toContainText(replyMarker);
  await expect(body.locator('strong')).toHaveText('加粗');
  await expect(body.locator('em')).toHaveText('斜体');
  await expect(body.locator('ul li')).toHaveCount(2);
  await expect(body.locator('ol li')).toHaveCount(2);
  await expect(body.locator(':not(pre) > code')).toHaveText('行内代码');
  await expect(body.locator('pre code')).toContainText('veryLongThreadName');
  const link = body.locator('a[href="https://example.com/thread-doc"]');
  await expect(link).toHaveText('线程链接');
  await expect(link).toHaveAttribute('rel', 'noopener noreferrer');

  // Clicking reply text must not bubble to the bubble toggle and collapse it.
  await body.click();
  await expect(bubble.locator('.msg-thread')).toBeVisible();

  await expectNoHorizontalOverflow(page, bubble);

  // Phone width (mobile leader page): layout switches and the thread still
  // renders without widening the page.
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(page.locator('.mobile-leader-page')).toBeVisible({ timeout: 20_000 });
  await expect(page.getByTestId('chat-composer')).toBeVisible({ timeout: 20_000 });
  await expect(bubble).toBeVisible({ timeout: 20_000 });
  await page.waitForTimeout(400);
  await ensureThreadOpen(bubble);
  await expect(bubble.locator('.thread-reply-text').first().locator('strong')).toHaveText('加粗');
  await expectNoHorizontalOverflow(page, bubble);

  const mobileToggle = bubble.locator('.msg-thread-toggle');
  await mobileToggle.click();
  await expect(bubble.locator('.msg-thread')).toHaveCount(0);
  await mobileToggle.click();
  await expect(bubble.locator('.msg-thread')).toBeVisible();
});

test('E32b thread replies escape malicious HTML and drop dangerous links', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('E32b Leader') });
  await openLeaderRoom(page, leader);

  const rootMarker = uid('thread-xss-root');
  const root = await postBossMessage(hub, leader.roomId, `根消息 ${rootMarker}`);
  const bubble = messageByText(page, rootMarker);
  await expect(bubble).toBeVisible({ timeout: 20_000 });

  const replyMarker = uid('thread-xss-reply');
  const payload = [
    '<script>window.__agThreadXss = 1</script>',
    '<img src=x onerror="window.__agThreadXss = 2">',
    `[bad](javascript:alert(1)) [bad2](data:text/html;base64,PHNjcmlwdD4=) [safe](https://example.com/ok) ${replyMarker}`,
  ].join('\n');
  await postBossMessage(hub, leader.roomId, { text: payload, threadRootId: root.id });

  await ensureThreadOpen(bubble);
  const body = bubble.locator('.thread-reply-text').first();
  await expect(body).toContainText(replyMarker, { timeout: 20_000 });
  await expect(body).toContainText('<script>window.__agThreadXss = 1</script>');
  await expect(body.locator('script')).toHaveCount(0);
  await expect(body.locator('img')).toHaveCount(0);
  await expect(body.locator('a')).toHaveCount(1);
  await expect(body.locator('a')).toHaveAttribute('href', 'https://example.com/ok');
  await expect(body.locator('[onerror]')).toHaveCount(0);
  expect(await page.evaluate(() => window.__agThreadXss)).toBeUndefined();
});

test('E32c thread replies from an already-loaded history window still render after remount', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('E32c Leader') });
  await openLeaderRoom(page, leader);

  const rootMarker = uid('thread-history-root');
  const root = await postBossMessage(hub, leader.roomId, `历史根消息 ${rootMarker}`);
  const bubble = messageByText(page, rootMarker);
  await expect(bubble).toBeVisible({ timeout: 20_000 });

  const replyMarker = uid('thread-history-reply');
  await postBossMessage(hub, leader.roomId, {
    text: `**历史回复** ${replyMarker}\n\n- 旧列表\n\n\`历史代码\``,
    threadRootId: root.id,
  });
  await ensureThreadOpen(bubble);
  await expect(bubble.locator('.thread-reply-text').first().locator('strong')).toHaveText('历史回复');

  // Leave the room and return: the thread reply is now part of the room's
  // loaded history and must still render through the safe Markdown path.
  await page.goto(`${hub.baseURL}/leaders/${leader.agentId}/direct`, { waitUntil: 'domcontentloaded' });
  await expect(page.getByTestId('chat-composer')).toBeVisible({ timeout: 20_000 });
  const reloaded = messageByText(page, rootMarker);
  await expect(reloaded).toBeVisible({ timeout: 20_000 });
  await ensureThreadOpen(reloaded);
  const body = reloaded.locator('.thread-reply-text').first();
  await expect(body).toContainText(replyMarker);
  await expect(body.locator('strong')).toHaveText('历史回复');
  await expect(body.locator('ul li')).toHaveText('旧列表');
  await expect(body.locator(':not(pre) > code')).toHaveText('历史代码');
});
