import { test, expect } from '@playwright/test';
import {
  apiFetch,
  createIssueApi,
  createLeaderApi,
  createProjectApi,
  hubState,
  listMessagesApi,
  mcpTool,
  openShell,
  uid,
  waitUntilApi,
} from '../helpers.mjs';

// Gap B (rewritten for request/decision): notice card titles and RequestCard
// bodies render safe Markdown (bold, italic, inline code, whitelisted links
// only), keep card actions working, and stay inside the card on desktop and a
// 390px viewport. Historical (persisted) cards render the same way after
// reload; malicious HTML/script/dangerous links are escaped or dropped.
test('E31 notice title and RequestCard body render safe Markdown and keep actions on desktop and 390px', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('E31 卡片标题') });
  const marker = uid('cardtitle');

  const noticeText = [
    '知会 **加粗** *斜体* `' + 'x'.repeat(120) + '`',
    '<script>window.__agCardXss=2</script>',
    '[规范](https://example.com/card-doc)',
    '[坏链](javascript:alert(1))',
    `${marker}-notice`,
  ].join(' ');
  const requestBody = [
    `请求 **验收** \`npm test\` ${marker}-request`,
    '<img src=x onerror="window.__agCardXss=1">',
    '[坏链](javascript:alert(1))',
    '[文档](https://example.com/request-doc)',
  ].join('\n');

  const sent = await mcpTool(hub, leader.token, 'room_say', {
    roomId: leader.roomId,
    messages: [{ kind: 'notice', text: noticeText }],
  });
  expect(sent).toBeTruthy();

  const project = await createProjectApi(hub, uid('E31 项目'));
  const issue = await createIssueApi(hub, project.id, {
    title: uid('E31 issue'),
    goal: '验证卡片 Markdown',
    frame: '卡片内容安全渲染',
    ownerAgentId: leader.agentId,
  });
  await mcpTool(hub, leader.token, 'room_say', {
    roomId: leader.roomId,
    messages: [
      {
        kind: 'text',
        content: [{ type: 'request', kind: 'final_rollup', body: requestBody, issueIds: [issue.id] }],
      },
    ],
  });

  // Long texts make the MCP response spill; read persisted rows through the
  // stable HTTP API to get ids and raw payloads.
  const messages = await listMessagesApi(hub, leader.roomId);
  const noticeMsg = messages.find((m) => m.kind === 'notice');
  expect(noticeMsg, 'notice message').toBeTruthy();
  const requestMsg = messages.find((m) => m.requests?.some((r) => r.status === 'pending'));
  expect(requestMsg, 'pending request message').toBeTruthy();
  const requestId = requestMsg.id;

  // One thread reply on the request message so the wrapping message is clickable.
  await mcpTool(hub, leader.token, 'room_say', {
    messages: [{ text: `Thread 回复 ${marker}-thread`, threadRootId: requestId }],
  });

  // Data model unchanged: persisted payload still carries the raw Markdown source.
  expect(noticeMsg.card.text).toBe(noticeText);
  expect(requestMsg.content.find((part) => part?.type === 'request').body).toBe(requestBody);
  expect(requestMsg.requests[0].status).toBe('pending');

  // Stop the fake leader so the Boss card decision cannot trigger an auto reply.
  const stop = await apiFetch(hub, `/api/v1/agents/${leader.agentId}/stop`, { method: 'POST', body: '{}' });
  expect(stop.status).toBe(200);
  await waitUntilApi(async () => {
    const res = await apiFetch(hub, `/api/v1/agents/${leader.agentId}`);
    return res.body?.data?.agent?.status === 'stopped';
  }, { timeout: 10_000, message: 'leader stopped' });

  await openShell(page, { path: `/rooms/${leader.roomId}` });
  await expect(page.getByTestId('chat-composer')).toBeVisible({ timeout: 20_000 });

  const noticeCard = page.locator('[data-testid="notice-card"]').filter({ hasText: `${marker}-notice` }).first();
  const requestCard = page.locator(`[data-testid="request-card"][data-request-message-id="${requestId}"]`);
  await expect(noticeCard).toBeVisible({ timeout: 25_000 });
  await expect(requestCard).toBeVisible({ timeout: 25_000 });
  await expect(requestCard).toHaveAttribute('data-request-kind', 'final_rollup');
  await expect(requestCard).toHaveAttribute('data-request-status', 'pending');

  const noticeTitleEl = noticeCard.locator('.msg-card-title');
  const requestBodyEl = requestCard.getByTestId('request-body-markdown');
  const requestTitleEl = requestCard.getByTestId('request-title');

  // Notice title: safe inline Markdown renders; dangerous payloads do not.
  await expect(noticeTitleEl.locator('strong')).toHaveText('加粗');
  await expect(noticeTitleEl.locator('em')).toHaveText('斜体');
  await expect(noticeTitleEl.locator('code')).toContainText('xxxxxxxxxx');
  await expect(noticeTitleEl.locator('a[href="https://example.com/card-doc"]')).toHaveText('规范');
  await expect(noticeTitleEl.locator('a[href="https://example.com/card-doc"]')).toHaveAttribute('target', '_blank');
  await expect(noticeTitleEl.locator('a[href="https://example.com/card-doc"]')).toHaveAttribute(
    'rel',
    'noopener noreferrer',
  );
  await expect(noticeTitleEl.locator('a')).toHaveCount(1);
  await expect(noticeTitleEl).toContainText('<script>window.__agCardXss=2</script>');
  await expect(noticeTitleEl.locator('script')).toHaveCount(0);

  // RequestCard title is plain text (first body line); the body renders safe Markdown.
  await expect(requestTitleEl).toHaveText(`请求 **验收** \`npm test\` ${marker}-request`);
  await expect(requestBodyEl.locator('strong')).toHaveText('验收');
  await expect(requestBodyEl.locator('code')).toHaveText('npm test');
  await expect(requestBodyEl.locator('a[href="https://example.com/request-doc"]')).toHaveText('文档');
  await expect(requestBodyEl.locator('a')).toHaveCount(1);
  await expect(requestBodyEl).toContainText('<img src=x onerror="window.__agCardXss=1">');
  await expect(requestBodyEl.locator('img')).toHaveCount(0);

  expect(await page.evaluate(() => window.__agCardXss)).toBeUndefined();
  expect(await page.locator('script').evaluateAll((nodes) => nodes.some((n) => n.textContent?.includes('__agCardXss')))).toBe(false);

  // Thread behavior: the wrapped message shows a thread summary; opening it
  // reveals the reply.
  const requestArticle = page.locator(`article[data-testid="message-item"][data-message-id="${requestId}"]`);
  await expect(requestArticle).toHaveClass(/has-thread/);
  await requestArticle.getByTestId('thread-summary').click();
  await expect(page.getByTestId('thread-panel')).toBeVisible({ timeout: 10_000 });
  await expect(page.getByTestId('thread-panel')).toContainText(`${marker}-thread`);
  await page.getByTestId('thread-panel-close').click();

  // Card action still works: approving the request updates the card and shows
  // the new decision card.
  await requestCard.getByTestId('request-approve').click();
  await expect(requestCard).toHaveAttribute('data-request-status', 'approved', { timeout: 20_000 });
  await expect(page.getByTestId('decision-card').filter({ hasText: '通过' }).first()).toBeVisible({ timeout: 15_000 });

  // Historical/persisted cards: a full reload still renders Markdown safely.
  await page.reload({ waitUntil: 'domcontentloaded' });
  await expect(noticeCard).toBeVisible({ timeout: 25_000 });
  await expect(requestCard).toBeVisible({ timeout: 25_000 });
  await expect(requestCard).toHaveAttribute('data-request-status', 'approved');
  await expect(noticeTitleEl.locator('strong')).toHaveText('加粗');
  await expect(noticeTitleEl.locator('em')).toHaveText('斜体');
  await expect(noticeTitleEl.locator('a')).toHaveCount(1);
  await expect(noticeTitleEl.locator('script')).toHaveCount(0);
  expect(await page.evaluate(() => window.__agCardXss)).toBeUndefined();

  // Expand the approved request to verify its Markdown body after reload.
  await requestCard.getByTestId('request-summary').click();
  await expect(requestCard.getByTestId('request-detail').locator('strong')).toHaveText('验收');
  await expect(requestCard.getByTestId('request-detail').locator('code')).toHaveText('npm test');
  await expect(requestCard.getByTestId('request-detail').locator('img')).toHaveCount(0);

  // Phone width (390px): same Markdown, no horizontal overflow in the cards.
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(page.getByTestId('chat-composer')).toBeVisible({ timeout: 20_000 });
  await expect(noticeCard).toBeVisible({ timeout: 20_000 });
  await expect(requestCard).toBeVisible({ timeout: 20_000 });
  await expect(noticeTitleEl.locator('strong')).toHaveText('加粗');
  await expect(noticeTitleEl.locator('em')).toHaveText('斜体');
  await page.waitForTimeout(400);

  const viewportMetrics = await page.evaluate(() => ({
    viewport: window.innerWidth,
    documentWidth: document.documentElement.scrollWidth,
  }));
  expect(viewportMetrics.documentWidth).toBeLessThanOrEqual(viewportMetrics.viewport + 1);

  const boxMetrics = await page.evaluate(() => {
    const boxOf = (el) => {
      const rect = el.getBoundingClientRect();
      return { width: rect.width, left: rect.left, right: rect.right, viewport: window.innerWidth };
    };
    return {
      notice: boxOf(document.querySelector('.msg-card-title.notice-card-title')),
      request: boxOf(document.querySelector('[data-testid="request-card"]')),
    };
  });
  for (const [label, box] of Object.entries(boxMetrics)) {
    expect(box.width, label).toBeGreaterThan(0);
    expect(box.left, label).toBeGreaterThanOrEqual(-1);
    expect(box.right, label).toBeLessThanOrEqual(box.viewport + 1);
  }
});
