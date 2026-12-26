import { test, expect } from '@playwright/test';
import {
  apiFetch,
  apiOK,
  createLeaderApi,
  hubState,
  openShell,
  postBossMessage,
  uid,
  waitUntilApi,
} from '../helpers.mjs';

// E32: thread replies (楼中楼) render through the same escaping-first chat
// Markdown renderer as top-level messages. Threads live in team rooms and open
// in the right-side ThreadPanel (Leader rooms use reply-as-reference instead).
// Legacy mobile pages were removed in the first batch (PRD 6.3/7.1), so the
// old 390px assertions are gone.

async function collapseCosChat(page) {
  const collapse = page.locator('[data-testid="cos-chat"] [data-testid="cos-chat-collapse"]');
  if (await collapse.isVisible().catch(() => false)) await collapse.click();
}

/** Create a Leader + one Niuma to get a team (office) room, then stop the leader. */
async function createTeamRoom(hub) {
  const leader = await createLeaderApi(hub, { name: uid('E32 Leader') });
  const worker = await apiOK(hub, `/api/v1/leaders/${encodeURIComponent(leader.agentId)}/workers`, {
    method: 'POST',
    body: JSON.stringify({ name: uid('E32 Niuma'), runtime: 'fake', prompt: '听 Leader 安排。' }),
  });
  expect(worker.roomId).toBeTruthy();
  const stop = await apiFetch(hub, `/api/v1/agents/${encodeURIComponent(leader.agentId)}/stop`, {
    method: 'POST',
    body: '{}',
  });
  expect(stop.status).toBe(200);
  await waitUntilApi(async () => {
    const res = await apiFetch(hub, `/api/v1/agents/${encodeURIComponent(leader.agentId)}`);
    return res.body?.data?.agent?.status === 'stopped';
  }, { timeout: 10_000, message: 'leader stopped for deterministic team-room thread' });
  return { leader, roomId: worker.roomId };
}

async function openTeamRoom(page, roomId) {
  await openShell(page, { path: `/rooms/${roomId}` });
  await collapseCosChat(page);
  await expect(page.locator('section.room [data-testid="chat-composer"]')).toBeVisible({ timeout: 20_000 });
}

function messageByText(page, text) {
  return page
    .locator('.room-body')
    .getByTestId('message-item')
    .filter({ hasText: text })
    .filter({ visible: true })
    .first();
}

async function openThread(page, bubble) {
  const summary = bubble.getByTestId('thread-summary');
  await expect(summary).toBeVisible({ timeout: 20_000 });
  await summary.click();
  const panel = page.getByTestId('thread-panel');
  await expect(panel).toBeVisible({ timeout: 10_000 });
  return panel;
}

function replyBodyFor(panel, marker) {
  return panel.locator('.thread-reply-text').filter({ hasText: marker }).first();
}

async function expectNoHorizontalOverflow(page, panel, replyBody) {
  const metrics = await page.evaluate(() => ({
    viewport: window.innerWidth,
    documentWidth: document.documentElement.scrollWidth,
  }));
  expect(metrics.documentWidth).toBeLessThanOrEqual(metrics.viewport + 1);

  const thread = await panel.evaluate((element) => {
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

  const pre = replyBody.locator('pre');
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

test('E32a thread replies render Markdown in the side panel without widening the desktop page', async ({ page }) => {
  const hub = hubState();
  const { roomId } = await createTeamRoom(hub);
  await openTeamRoom(page, roomId);

  const rootMarker = uid('thread-root');
  const root = await postBossMessage(hub, roomId, `根消息 ${rootMarker}`);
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
  await postBossMessage(hub, roomId, { text: replyText, threadRootId: root.id });

  // The thread summary appears on the root bubble and opens the side panel.
  const panel = await openThread(page, bubble);
  await expect(panel.getByTestId('thread-root')).toContainText(rootMarker);

  // Close then re-open from the summary to prove both controls work.
  await page.getByTestId('thread-panel-close').click();
  await expect(page.getByTestId('thread-panel')).toHaveCount(0, { timeout: 10_000 });
  await openThread(page, bubble);

  const body = replyBodyFor(panel, replyMarker);
  await expect(body).toBeVisible({ timeout: 15_000 });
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

  // Clicking reply text must not close the panel.
  await body.click();
  await expect(panel).toBeVisible();

  await expectNoHorizontalOverflow(page, panel, body);
});

test('E32b thread replies escape malicious HTML and drop dangerous links', async ({ page }) => {
  const hub = hubState();
  const { roomId } = await createTeamRoom(hub);
  await openTeamRoom(page, roomId);

  const rootMarker = uid('thread-xss-root');
  const root = await postBossMessage(hub, roomId, `根消息 ${rootMarker}`);
  const bubble = messageByText(page, rootMarker);
  await expect(bubble).toBeVisible({ timeout: 20_000 });

  const replyMarker = uid('thread-xss-reply');
  const payload = [
    '<script>window.__agThreadXss = 1</script>',
    '<img src=x onerror="window.__agThreadXss = 2">',
    `[bad](javascript:alert(1)) [bad2](data:text/html;base64,PHNjcmlwdD4=) [safe](https://example.com/ok) ${replyMarker}`,
  ].join('\n');
  await postBossMessage(hub, roomId, { text: payload, threadRootId: root.id });

  const panel = await openThread(page, bubble);
  const body = replyBodyFor(panel, replyMarker);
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
  const { roomId } = await createTeamRoom(hub);
  await openTeamRoom(page, roomId);

  const rootMarker = uid('thread-history-root');
  const root = await postBossMessage(hub, roomId, `历史根消息 ${rootMarker}`);
  const bubble = messageByText(page, rootMarker);
  await expect(bubble).toBeVisible({ timeout: 20_000 });

  const replyMarker = uid('thread-history-reply');
  await postBossMessage(hub, roomId, {
    text: `**历史回复** ${replyMarker}\n\n- 旧列表\n\n\`历史代码\``,
    threadRootId: root.id,
  });
  const panel = await openThread(page, bubble);
  await expect(replyBodyFor(panel, replyMarker).locator('strong')).toHaveText('历史回复', { timeout: 20_000 });

  // Leave the room and return: the thread reply is now part of the room's
  // loaded history and must still render through the safe Markdown path.
  await page.goto(`${hub.baseURL}/rooms/${roomId}`, { waitUntil: 'domcontentloaded' });
  await expect(page.locator('section.room [data-testid="chat-composer"]')).toBeVisible({ timeout: 20_000 });
  await collapseCosChat(page);
  const reloaded = messageByText(page, rootMarker);
  await expect(reloaded).toBeVisible({ timeout: 20_000 });
  const reopened = await openThread(page, reloaded);
  const body = replyBodyFor(reopened, replyMarker);
  await expect(body).toContainText(replyMarker, { timeout: 15_000 });
  await expect(body.locator('strong')).toHaveText('历史回复');
  await expect(body.locator('ul li')).toHaveText('旧列表');
  await expect(body.locator(':not(pre) > code')).toHaveText('历史代码');
});
