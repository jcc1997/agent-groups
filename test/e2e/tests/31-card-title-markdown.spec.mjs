import { test, expect } from '@playwright/test';
import {
  createLeaderApi,
  hubState,
  listMessagesApi,
  mcpTool,
  openShell,
  uid,
} from '../helpers.mjs';

// Gap B: message card titles render safe inline Markdown (bold, italic, inline
// code, whitelisted links only), keep card clicks/buttons/actions working, and
// stay inside the card on desktop and a 390px phone. Historical (persisted)
// cards render the same way after reload; malicious HTML/script/dangerous
// links are escaped or dropped.
test('E31 card titles render safe inline Markdown and keep clicks/actions on desktop and 390px', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('E31 卡片标题') });
  const marker = uid('cardtitle');

  const approvalTitle = [
    '批准 **紧急修复** `npm test`',
    '<img src=x onerror="window.__agCardXss=1">',
    '[坏链](javascript:alert(1))',
    '[锚点](#approval-docs)',
    `${marker}-approval`,
  ].join(' ');
  const noticeText = `知会 **加粗** \`${'x'.repeat(120)}\` <script>window.__agCardXss=2</script> [规范](https://example.com/card-doc) ${marker}-notice`;
  const meetingTitle = `周会 **重要** \`v1\` ${marker}-meeting`;
  const requirementTitle = `需求 **卡片** \`标题\` ${marker}-acc`;
  const acceptanceSummary = `完成 **验收** \`ok\` ${marker}-acc`;

  await mcpTool(hub, leader.token, 'room_say', {
    messages: [
      {
        kind: 'approval_request',
        text: '需要审批',
        data: { action: approvalTitle, summary: '改卡片标题渲染', risk: '低', options: ['允许', '拒绝'] },
      },
      { kind: 'notice', text: noticeText },
    ],
  });
  // Long texts make the MCP response spill to a tmp file; read the room rows
  // through the stable HTTP API to get the persisted card ids.
  const firstBatch = await listMessagesApi(hub, leader.roomId);
  const approvalCardId = firstBatch.find((m) => m.kind === 'approval_request').id;
  const noticeMessageId = firstBatch.find((m) => m.kind === 'notice').id;

  // One thread reply on the approval card so the wrapping message is clickable.
  await mcpTool(hub, leader.token, 'room_say', {
    messages: [{ text: `Thread 回复 ${marker}-thread`, threadRootId: approvalCardId }],
  });

  const requested = await mcpTool(hub, leader.token, 'meeting_request', {
    title: meetingTitle,
    agenda: '同步进度',
  });
  const meetingId = requested.meetingId;

  const project = await mcpTool(hub, leader.token, 'project_create', { name: uid('E31 项目') });
  const requirement = await mcpTool(hub, leader.token, 'requirement_create', {
    projectId: project.id,
    title: requirementTitle,
    goal: '验证卡片标题行内 Markdown',
    acceptance: '卡片标题安全渲染',
  });
  const submitted = await mcpTool(hub, leader.token, 'acceptance_submit', {
    requirementId: requirement.id,
    branch: 'feat/e2e-card-title',
    summary: acceptanceSummary,
    howVerified: 'vitest + playwright',
    evidence: ['commit:e2e'],
    knownLimits: '无',
  });

  const messages = await listMessagesApi(hub, leader.roomId);
  const meetingMsg = messages.find(
    (m) => m.kind === 'meeting_request' && (m.card?.meetingId === meetingId || m.data?.meetingId === meetingId),
  );
  expect(meetingMsg, 'meeting_request card message').toBeTruthy();
  const meetingCardId = meetingMsg.id;

  // Data model unchanged: the stored/projected payload still carries the raw
  // Markdown source; rendering is display-only.
  const approvalMsg = messages.find((m) => m.id === approvalCardId);
  const noticeMsg = messages.find((m) => m.id === noticeMessageId);
  expect(approvalMsg.data.action).toBe(approvalTitle);
  expect(approvalMsg.card.title).toBe(approvalTitle);
  expect(noticeMsg.text).toBe(noticeText);
  expect(meetingMsg.data.title).toBe(meetingTitle);
  expect(meetingMsg.card.title).toBe(meetingTitle);
  const acceptanceMsg = messages.find((m) => m.id === submitted.messageId);
  expect(acceptanceMsg.data.summary).toBe(acceptanceSummary);
  expect(acceptanceMsg.card.title).toContain('**卡片**');
  expect(acceptanceMsg.card.title).toContain('`标题`');

  await openShell(page);
  await page.locator(`[data-testid="leader-row"][data-agent-id="${leader.agentId}"]`).click();
  await expect(page).toHaveURL(new RegExp(`/leaders/${leader.agentId}/direct`));
  await expect(page.getByTestId('chat-composer')).toBeVisible({ timeout: 20_000 });

  const approvalCard = page.locator(`[data-testid="approval-card"][data-card-id="${approvalCardId}"]`);
  const noticeCard = page.locator('[data-testid="notice-card"]').filter({ hasText: `${marker}-notice` }).first();
  const meetingCard = page.locator(`[data-testid="meeting-request-card"][data-card-id="${meetingCardId}"]`);
  const acceptanceCard = page
    .locator('[data-testid="acceptance-card"]')
    .filter({ hasText: `${marker}-acc` })
    .first();

  await expect(approvalCard).toBeVisible({ timeout: 25_000 });
  await expect(noticeCard).toBeVisible({ timeout: 25_000 });
  await expect(meetingCard).toBeVisible({ timeout: 25_000 });
  await expect(acceptanceCard).toBeVisible({ timeout: 25_000 });

  const approvalTitleEl = approvalCard.locator('.msg-card-title');
  const noticeTitleEl = noticeCard.locator('.msg-card-title');
  const meetingTitleEl = meetingCard.locator('.msg-card-title');
  const acceptanceTitleEl = acceptanceCard.locator('.acceptance-title');

  // Desktop: safe inline Markdown renders; dangerous HTML/link payloads do not.
  await expect(approvalTitleEl.locator('strong')).toHaveText('紧急修复');
  await expect(approvalTitleEl.locator('code')).toHaveText('npm test');
  await expect(approvalTitleEl.locator('a[href="#approval-docs"]')).toHaveText('锚点');
  await expect(approvalTitleEl.locator('a')).toHaveCount(1);
  await expect(approvalTitleEl).toContainText('<img src=x onerror="window.__agCardXss=1">');
  await expect(approvalTitleEl.locator('img')).toHaveCount(0);
  await expect(approvalCard.locator('[onerror]')).toHaveCount(0);

  await expect(noticeTitleEl.locator('strong')).toHaveText('加粗');
  await expect(noticeTitleEl.locator('code')).toContainText('xxxxxxxxxx');
  await expect(noticeTitleEl.locator('a[href="https://example.com/card-doc"]')).toHaveText('规范');
  await expect(noticeTitleEl.locator('a[href="https://example.com/card-doc"]')).toHaveAttribute('target', '_blank');
  await expect(noticeTitleEl.locator('a[href="https://example.com/card-doc"]')).toHaveAttribute(
    'rel',
    'noopener noreferrer',
  );
  await expect(noticeTitleEl).toContainText('<script>window.__agCardXss=2</script>');
  await expect(noticeTitleEl.locator('script')).toHaveCount(0);

  await expect(meetingTitleEl.locator('strong')).toHaveText('重要');
  await expect(meetingTitleEl.locator('code')).toHaveText('v1');
  await expect(acceptanceTitleEl.locator('strong')).toHaveText('卡片');
  await expect(acceptanceTitleEl.locator('code')).toHaveText('标题');

  expect(await page.evaluate(() => window.__agCardXss)).toBeUndefined();
  expect(await page.locator('script').evaluateAll((nodes) => nodes.some((n) => n.textContent?.includes('__agCardXss')))).toBe(false);

  // Card click/thread behavior: clicking normal title content still toggles the
  // thread; clicking a title link does not toggle it.
  const approvalArticle = page.locator('article.msg').filter({ has: approvalCard });
  await expect(approvalArticle).toHaveClass(/has-thread/);
  await expect(approvalArticle).not.toHaveClass(/thread-open/);
  await approvalTitleEl.locator('strong').click();
  await expect(approvalArticle).toHaveClass(/thread-open/);
  await expect(approvalArticle.locator('.msg-thread')).toContainText(`${marker}-thread`);
  await approvalTitleEl.locator('a[href="#approval-docs"]').click();
  await expect(approvalArticle).toHaveClass(/thread-open/);
  await expect(approvalArticle.locator('.msg-thread')).toBeVisible();

  // Card buttons/actions still work on a Markdown title card.
  await expect(meetingCard.getByTestId('meeting-request-confirm')).toBeVisible();
  await expect(meetingCard.getByTestId('meeting-request-confirm')).toBeEnabled();
  await expect(meetingCard.getByTestId('meeting-request-defer')).toBeEnabled();
  await expect(acceptanceCard.getByTestId('acceptance-accept')).toBeVisible();
  await expect(acceptanceCard.getByTestId('acceptance-accept')).toBeEnabled();
  await expect(acceptanceCard.getByTestId('acceptance-reject')).toBeEnabled();
  await approvalCard.getByTestId('decide-approve').click();
  await expect(page.getByTestId('confirm-dialog')).toBeVisible({ timeout: 10_000 });
  await page.getByTestId('decision-confirm-approve').click();
  await expect(approvalCard).toHaveAttribute('data-status', 'approved', { timeout: 20_000 });

  // Historical/persisted cards: a full reload still renders the Markdown safely.
  await page.reload({ waitUntil: 'domcontentloaded' });
  await expect(approvalCard).toBeVisible({ timeout: 25_000 });
  await expect(approvalTitleEl.locator('strong')).toHaveText('紧急修复');
  await expect(approvalTitleEl.locator('code')).toHaveText('npm test');
  await expect(noticeTitleEl.locator('strong')).toHaveText('加粗');
  await expect(meetingTitleEl.locator('strong')).toHaveText('重要');
  await expect(acceptanceTitleEl.locator('strong')).toHaveText('卡片');
  expect(await page.evaluate(() => window.__agCardXss)).toBeUndefined();
  await expect(approvalTitleEl.locator('img')).toHaveCount(0);
  await expect(noticeTitleEl.locator('script')).toHaveCount(0);

  // Phone width (390px): same inline Markdown, no horizontal overflow.
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(page.locator('.mobile-leader-page')).toBeVisible({ timeout: 20_000 });
  await expect(page.getByTestId('chat-composer')).toBeVisible({ timeout: 20_000 });
  await expect(approvalCard).toBeVisible({ timeout: 20_000 });
  await expect(approvalTitleEl.locator('strong')).toHaveText('紧急修复');
  await expect(approvalTitleEl.locator('code')).toHaveText('npm test');
  await expect(noticeTitleEl.locator('strong')).toHaveText('加粗');
  await expect(meetingTitleEl.locator('strong')).toHaveText('重要');
  await expect(acceptanceTitleEl.locator('strong')).toHaveText('卡片');
  await expect(meetingCard.getByTestId('meeting-request-confirm')).toBeVisible();
  await expect(acceptanceCard.getByTestId('acceptance-accept')).toBeVisible();
  await page.waitForTimeout(400);

  const desktopMetrics = await page.evaluate(() => ({
    viewport: window.innerWidth,
    documentWidth: document.documentElement.scrollWidth,
  }));
  expect(desktopMetrics.documentWidth).toBeLessThanOrEqual(desktopMetrics.viewport + 1);

  const titleMetrics = [];
  for (const [label, locator] of [
    ['approval', approvalTitleEl],
    ['notice', noticeTitleEl],
    ['meeting', meetingTitleEl],
    ['acceptance', acceptanceTitleEl],
  ]) {
    const box = await locator.evaluate((element) => {
      const rect = element.getBoundingClientRect();
      return {
        width: rect.width,
        left: rect.left,
        right: rect.right,
        scrollWidth: element.scrollWidth,
        clientWidth: element.clientWidth,
        viewport: window.innerWidth,
      };
    });
    expect(box.width, label).toBeGreaterThan(0);
    expect(box.left, label).toBeGreaterThanOrEqual(-1);
    expect(box.right, label).toBeLessThanOrEqual(box.viewport + 1);
    expect(box.scrollWidth, label).toBeLessThanOrEqual(box.clientWidth + 1);
    titleMetrics.push({ label, ...box });
  }
  console.log('E31 mobile metrics', JSON.stringify({ viewport: desktopMetrics, titles: titleMetrics }));
});
