import { test, expect } from '@playwright/test';
import {
  apiFetch,
  createIssueApi,
  createLeaderApi,
  createProjectApi,
  ensureOnboardingCompleted,
  hubState,
  listMessagesApi,
  mcpTool,
  openShell,
  uid,
  waitUntilApi,
} from '../helpers.mjs';

// RequestCard body renders safe Markdown (bold, inline code, whitelisted links
// only), keeps card actions working, and stays inside the card on desktop and a
// 390px viewport. Historical (persisted) cards render the same way after
// reload; malicious HTML/script/dangerous links are escaped or dropped. The
// old NoticeCard title rendering was removed with the notice card.
test('E31 RequestCard body renders safe Markdown and keeps actions on desktop and 390px', async ({ page }) => {
  const hub = hubState();
  // A Final Rollup request needs the singleton CoS as its recipient in the leader room.
  await ensureOnboardingCompleted(hub);
  const leaderName = uid('E31 卡片标题');
  const leader = await createLeaderApi(hub, { name: leaderName });
  const marker = uid('cardtitle');

  const requestBody = [
    `请求 **验收** \`npm test\` ${marker}-request`,
    '<img src=x onerror="window.__agCardXss=1">',
    '[坏链](javascript:alert(1))',
    '[文档](https://example.com/request-doc)',
  ].join('\n');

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

  // Read persisted rows through the stable HTTP API to get ids and raw payloads.
  const messages = await listMessagesApi(hub, leader.roomId);
  const requestMsg = messages.find((m) => m.requests?.some((r) => r.status === 'pending'));
  expect(requestMsg, 'pending request message').toBeTruthy();
  const requestId = requestMsg.id;

  // Data model unchanged: persisted payload still carries the raw Markdown source.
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
  const room = page.locator('.room');
  await expect(room.getByTestId('chat-composer')).toBeVisible({ timeout: 20_000 });
  // The floating CoS chat overlaps the room content; collapse it like a user.
  const collapseCosChat = async () => {
    const collapse = page.locator('[data-testid="cos-chat"] [data-testid="cos-chat-collapse"]');
    if (await collapse.isVisible().catch(() => false)) await collapse.click();
  };
  await collapseCosChat();

  const requestCard = page.locator(`[data-testid="request-card"][data-request-message-id="${requestId}"]`);
  await expect(requestCard).toBeVisible({ timeout: 25_000 });
  await expect(requestCard).toHaveAttribute('data-request-kind', 'final_rollup');
  await expect(requestCard).toHaveAttribute('data-request-status', 'pending');

  const requestBodyEl = requestCard.getByTestId('request-body-markdown');
  const requestTitleEl = requestCard.getByTestId('request-title');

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

  // Card action still works: approving the request updates the card and shows
  // the new decision card.
  await requestCard.getByTestId('request-approve').click();
  await expect(requestCard).toHaveAttribute('data-request-status', 'approved', { timeout: 20_000 });
  await expect(page.getByTestId('decision-card').filter({ hasText: '通过' }).first()).toBeVisible({ timeout: 15_000 });

  // Historical/persisted cards: a full reload still renders Markdown safely.
  await page.reload({ waitUntil: 'domcontentloaded' });
  await expect(requestCard).toBeVisible({ timeout: 25_000 });
  await collapseCosChat();
  await expect(requestCard).toHaveAttribute('data-request-status', 'approved');
  expect(await page.evaluate(() => window.__agCardXss)).toBeUndefined();

  // Expand the approved request to verify its Markdown body after reload.
  await requestCard.getByTestId('request-summary').click();
  const detail = requestCard.getByTestId('request-detail');
  await expect(detail).toBeVisible({ timeout: 10_000 });
  await expect(detail.locator('strong')).toHaveText('验收');
  await expect(detail.locator('code')).toHaveText('npm test');
  await expect(detail.locator('a[href="https://example.com/request-doc"]')).toHaveText('文档');
  await expect(detail.locator('a')).toHaveCount(1);
  await expect(detail.locator('img')).toHaveCount(0);

  // Phone width (390px): the current phone layout shows the Leader list (the
  // room pane is hidden at <=720px), so the phone check covers the rendered
  // page overflow plus the persisted card staying intact and escaped.
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(page.locator('.leader-page')).toBeVisible({ timeout: 20_000 });
  await expect(page.getByTestId('leader-row').filter({ hasText: leaderName }).first()).toBeVisible({ timeout: 20_000 });
  await expect(requestCard).toHaveCount(1);
  await expect(requestCard).toHaveAttribute('data-request-status', 'approved');
  await expect(requestCard.locator('img')).toHaveCount(0);
  await expect(requestCard.locator('script')).toHaveCount(0);
  expect(await page.evaluate(() => window.__agCardXss)).toBeUndefined();
  await page.waitForTimeout(400);

  const viewportMetrics = await page.evaluate(() => ({
    viewport: window.innerWidth,
    documentWidth: document.documentElement.scrollWidth,
  }));
  expect(viewportMetrics.documentWidth).toBeLessThanOrEqual(viewportMetrics.viewport + 1);
});
