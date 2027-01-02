import { test, expect } from '@playwright/test';
import { apiFetch, createIssueApi, createLeaderApi, createProjectApi, go, hubState, listMessagesApi, mcpTool, openShell, postBossDecision, uid, waitUntilApi } from '../helpers.mjs';

const issueStatus = async (hub, issueId) => {
  const res = await apiFetch(hub, `/api/v1/issues/${issueId}`);
  expect(res.status).toBe(200);
  return res.body.data.issue;
};

// Feedback 115: measured column order/widths of the issue list (header + rows).
async function issueListColumns(page) {
  return page.evaluate(() => {
    const head = document.querySelector('[data-testid="issue-list-head"]');
    const headerCells = head ? [...head.children] : [];
    const rows = [...document.querySelectorAll('[data-testid="issue-row"]')];
    const px = (el) => Math.round(el.getBoundingClientRect().left * 10) / 10;
    const width = (el) => Math.round(el.getBoundingClientRect().width * 10) / 10;
    return {
      labels: headerCells.map((el) => el.textContent.trim()),
      headerLefts: headerCells.map(px),
      rows: rows.map((row) => {
        const cells = [...row.children];
        return {
          ids: cells.map((el) => el.getAttribute('data-testid')),
          lefts: cells.map(px),
          widths: cells.map(width),
        };
      }),
    };
  });
}

const ISSUE_HEADER_LABELS = ['#', '标题', '状态', '负责 Leader', '任务', '优先级', '最近动静'];
const ISSUE_CELL_IDS = [
  'issue-row-number',
  'issue-row-title',
  'issue-row-status',
  'issue-row-leader',
  'issue-row-tasks',
  'issue-row-priority',
  'issue-row-updated',
];

function expectAlignedIssueList(layout) {
  expect(layout.labels).toEqual(ISSUE_HEADER_LABELS);
  expect(layout.rows.length).toBeGreaterThan(0);
  for (const row of layout.rows) {
    expect(row.ids).toEqual(ISSUE_CELL_IDS);
    row.lefts.forEach((left, index) => {
      expect(Math.abs(left - layout.headerLefts[index]), `cell ${index} aligns with header`).toBeLessThanOrEqual(2);
    });
    // Status has a fixed width (not stretched); title gets the remaining space.
    expect(row.widths[2]).toBeLessThanOrEqual(140);
    expect(row.widths[1]).toBeGreaterThan(row.widths[2]);
  }
}

// B8/T4-ADMIN (Stage 4): boss-side issue cancel/reopen through the current
// issue sub-route `/projects/:id/issues/:issueId` and its ⋯ more menu,
// config audit + rollback API, and incremental FTS freshness on
// kb_write/kb_delete. (The issue detail board entry was removed; boards live
// on the project docs route.)
test('T4-ADMIN issue cancel/reopen UI + config rollback + FTS incremental', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('T4 管理') });
  const project = await createProjectApi(hub, uid('T4 管理项目'));
  const reqA = await createIssueApi(hub, project.id, {
    title: uid('E2E 取消 issue'),
    goal: 'g',
    ownerAgentId: leader.agentId,
  });
  const reqB = await createIssueApi(hub, project.id, {
    title: uid('E2E 重开 issue'),
    goal: 'g',
    frame: 'a',
    ownerAgentId: leader.agentId,
  });

  await openShell(page);

  // Feedback 114/115/116/117: project home list layout, prominent back button
  // on the right, and no redundant issue-page crumb/hint.
  await go(page, `/projects/${project.id}/issues`);
  await expect(page.getByTestId('project-issue-list')).toBeVisible({ timeout: 20_000 });
  await expect(page.locator('[data-testid="issue-row"]')).toHaveCount(2, { timeout: 20_000 });
  const listSection = await page.getByTestId('project-issue-list').boundingBox();
  expect(listSection?.height ?? 0).toBeGreaterThanOrEqual(300);
  expectAlignedIssueList(await issueListColumns(page));

  // Feedback 172/208: back is a vertical column (arrow on top, destination
  // caption centred below it, one clickable button); title sits in the next
  // column top-aligned with the back button; the settings gear centres against
  // the whole header. Project pages never offer the create-project button.
  const listBack = page.getByTestId('project-back-to-list');
  await expect(listBack).toBeVisible();
  await expect(listBack).toHaveAttribute('title', '返回项目列表');
  const listCaption = page.getByTestId('project-back-caption');
  await expect(listCaption).toHaveText('项目列表');
  const listBackBox = await listBack.boundingBox();
  const listArrowBox = await listBack.locator('svg[data-icon="arrow-left"]').boundingBox();
  const listCaptionBox = await listCaption.boundingBox();
  const listTitleBox = await page.getByTestId('project-title').boundingBox();
  const listPageBox = await page.getByTestId('project-page').boundingBox();
  const listHeadBox = await page.getByTestId('project-locator-head').boundingBox();
  const listMenuBox = await page.getByTestId('project-menu').boundingBox();
  expect(listBackBox?.height ?? 0).toBeGreaterThanOrEqual(40);
  expect(listBackBox?.x ?? 0).toBeLessThan((listPageBox?.x ?? 0) + (listPageBox?.width ?? 0) / 2);
  // 186/208: arrow + caption are one clickable button; caption is below the
  // arrow, centred under it and inside the button.
  expect(listCaptionBox?.x ?? 0).toBeGreaterThanOrEqual(listBackBox?.x ?? 0);
  expect((listCaptionBox?.x ?? 0) + (listCaptionBox?.width ?? 0)).toBeLessThanOrEqual(
    (listBackBox?.x ?? 0) + (listBackBox?.width ?? 0) + 1,
  );
  expect(listCaptionBox?.y ?? 0).toBeGreaterThanOrEqual(
    (listArrowBox?.y ?? 0) + (listArrowBox?.height ?? 0) - 1,
  );
  expect((listCaptionBox?.y ?? 0) + (listCaptionBox?.height ?? 0)).toBeLessThanOrEqual(
    (listBackBox?.y ?? 0) + (listBackBox?.height ?? 0) + 1,
  );
  expect(
    Math.abs(
      (listCaptionBox?.x ?? 0) + (listCaptionBox?.width ?? 0) / 2 -
        ((listArrowBox?.x ?? 0) + (listArrowBox?.width ?? 0) / 2),
    ),
  ).toBeLessThanOrEqual(4);
  // Title column starts right of the back column and top-aligns with the button.
  expect(listTitleBox?.x ?? 0).toBeGreaterThanOrEqual((listBackBox?.x ?? 0) + (listBackBox?.width ?? 0));
  expect(Math.abs((listTitleBox?.y ?? 0) - (listBackBox?.y ?? 0))).toBeLessThanOrEqual(4);
  // 208: the settings gear is vertically centred in the header.
  expect(
    Math.abs(
      (listMenuBox?.y ?? 0) + (listMenuBox?.height ?? 0) / 2 -
        ((listHeadBox?.y ?? 0) + (listHeadBox?.height ?? 0) / 2),
    ),
  ).toBeLessThanOrEqual(3);
  await expect(page.getByTestId('projects-create')).toHaveCount(0);
  await expect(page.getByTestId('project-menu')).toBeVisible();

  await go(page, `/projects/${project.id}/issues/${reqA.id}`);
  const reqADetail = page.locator(`[data-testid="issue-detail"][data-issue-id="${reqA.id}"]`);
  await expect(reqADetail).toBeVisible({ timeout: 25_000 });
  // Feedback 172: issue detail uses the same unified project header.
  await expect(page.getByTestId('issue-title')).toContainText('E2E 取消 issue');
  await expect(page.locator('.issue-crumb')).toHaveCount(0);
  await expect(page.getByTestId('project-locator')).toContainText('E2E 取消 issue');
  await expect(page.getByTestId('issue-track-source-hint')).toHaveCount(0);
  const detailBack = page.getByTestId('project-back');
  await expect(detailBack).toBeVisible();
  await expect(detailBack).toHaveAttribute('title', '返回项目');
  const detailCaption = page.getByTestId('project-back-caption');
  // 138: caption = destination noun, aria/title = verb phrase.
  await expect(detailCaption).toHaveText('项目');
  await expect(detailBack).toHaveAttribute('aria-label', '返回项目');
  const detailBackBox = await detailBack.boundingBox();
  const detailArrowBox = await detailBack.locator('svg[data-icon="arrow-left"]').boundingBox();
  const detailCaptionBox = await detailCaption.boundingBox();
  const detailTitleBox = await page.getByTestId('project-locator').boundingBox();
  const detailPageBox = await page.getByTestId('project-page').boundingBox();
  const detailHeadBox = await page.getByTestId('project-locator-head').boundingBox();
  const detailMenuBox = await page.getByTestId('project-menu').boundingBox();
  expect(detailBackBox?.height ?? 0).toBeGreaterThanOrEqual(40);
  expect(detailBackBox?.x ?? 0).toBeLessThan((detailPageBox?.x ?? 0) + (detailPageBox?.width ?? 0) / 2);
  expect(detailCaptionBox?.x ?? 0).toBeGreaterThanOrEqual(detailBackBox?.x ?? 0);
  expect((detailCaptionBox?.x ?? 0) + (detailCaptionBox?.width ?? 0)).toBeLessThanOrEqual(
    (detailBackBox?.x ?? 0) + (detailBackBox?.width ?? 0) + 1,
  );
  expect(detailCaptionBox?.y ?? 0).toBeGreaterThanOrEqual(
    (detailArrowBox?.y ?? 0) + (detailArrowBox?.height ?? 0) - 1,
  );
  expect((detailCaptionBox?.y ?? 0) + (detailCaptionBox?.height ?? 0)).toBeLessThanOrEqual(
    (detailBackBox?.y ?? 0) + (detailBackBox?.height ?? 0) + 1,
  );
  expect(
    Math.abs(
      (detailCaptionBox?.x ?? 0) + (detailCaptionBox?.width ?? 0) / 2 -
        ((detailArrowBox?.x ?? 0) + (detailArrowBox?.width ?? 0) / 2),
    ),
  ).toBeLessThanOrEqual(4);
  expect(detailTitleBox?.x ?? 0).toBeGreaterThanOrEqual((detailBackBox?.x ?? 0) + (detailBackBox?.width ?? 0));
  expect(Math.abs((detailTitleBox?.y ?? 0) - (detailBackBox?.y ?? 0))).toBeLessThanOrEqual(4);
  expect(
    Math.abs(
      (detailMenuBox?.y ?? 0) + (detailMenuBox?.height ?? 0) / 2 -
        ((detailHeadBox?.y ?? 0) + (detailHeadBox?.height ?? 0) / 2),
    ),
  ).toBeLessThanOrEqual(3);
  await expect(page.getByTestId('projects-create')).toHaveCount(0);
  await expect(page.getByTestId('project-menu')).toBeVisible();

  // Feedback 118: goal and Frame are editable directly; the check/cancel icon
  // pair appears only after changes, and the check icon saves.
  await expect(page.getByTestId('issue-goal-edit')).toHaveCount(0);
  await expect(page.getByTestId('issue-frame-edit')).toHaveCount(0);
  await page.getByTestId('issue-goal').click();
  const goalInput = page.getByTestId('issue-goal-input');
  await expect(goalInput).toBeVisible({ timeout: 10_000 });
  await expect(page.getByTestId('issue-goal-save')).toHaveCount(0);
  await expect(page.getByTestId('issue-goal-cancel')).toHaveCount(0);
  await goalInput.fill('E2E 直接编辑的目标');
  await expect(page.getByTestId('issue-goal-save')).toBeVisible();
  await expect(page.getByTestId('issue-goal-save')).toHaveAttribute('aria-label', '保存');
  await expect(page.getByTestId('issue-goal-cancel')).toHaveAttribute('aria-label', '取消');
  await page.getByTestId('issue-goal-save').click();
  await expect(goalInput).toHaveCount(0, { timeout: 10_000 });
  await expect(page.getByTestId('issue-goal')).toContainText('E2E 直接编辑的目标');
  await expect
    .poll(async () => (await issueStatus(hub, reqA.id)).goal, { timeout: 20_000 })
    .toBe('E2E 直接编辑的目标');

  await page.getByTestId('issue-frame-empty').click();
  const frameInput = page.getByTestId('issue-frame-input');
  await expect(frameInput).toBeVisible({ timeout: 10_000 });
  await frameInput.fill('E2E 直接编辑的 Frame');
  await page.getByTestId('issue-frame-save').click();
  await expect(frameInput).toHaveCount(0, { timeout: 10_000 });
  await expect(page.getByTestId('issue-frame')).toContainText('E2E 直接编辑的 Frame');
  await expect
    .poll(async () => (await issueStatus(hub, reqA.id)).frame, { timeout: 20_000 })
    .toBe('E2E 直接编辑的 Frame');

  // N14 cancel through the issue ⋯ menu (confirm dialog with optional reason).
  await reqADetail.getByTestId('issue-more-menu').click();
  await expect(page.getByTestId('issue-more-dropdown')).toBeVisible();
  await page.getByTestId('issue-menu-cancel').click();
  await expect(page.getByTestId('confirm-dialog')).toBeVisible();
  await page.getByTestId('issue-reason-input').fill('E2E 取消原因');
  await page.getByTestId('issue-cancel-confirm').click();
  await expect
    .poll(async () => (await issueStatus(hub, reqA.id)).status, { timeout: 20_000 })
    .toBe('cancelled');

  // N14 reopen through the UI after an accepted Final Rollup.
  await mcpTool(hub, leader.token, 'room_say', {
    roomId: leader.roomId,
    messages: [
      {
        kind: 'text',
        content: [{ type: 'request', kind: 'final_rollup', body: 's', issueIds: [reqB.id] }],
      },
    ],
  });
  const pending = await waitUntilApi(async () => {
    const list = await listMessagesApi(hub, leader.roomId);
    return list.find((m) => m.requests?.some((r) => r.status === 'pending')) || null;
  }, { timeout: 15_000, message: 'final_rollup request pending' });
  await postBossDecision(hub, leader.roomId, pending.id, true);
  await expect.poll(async () => (await issueStatus(hub, reqB.id)).status, { timeout: 20_000 }).toBe('accepted');

  await go(page, `/projects/${project.id}/issues/${reqB.id}`);
  const reqBDetail = page.locator(`[data-testid="issue-detail"][data-issue-id="${reqB.id}"]`);
  await expect(reqBDetail).toBeVisible({ timeout: 25_000 });
  await reqBDetail.getByTestId('issue-more-menu').click();
  await expect(page.getByTestId('issue-menu-reopen')).toBeVisible({ timeout: 15_000 });
  await page.getByTestId('issue-menu-reopen').click();
  await expect(page.getByTestId('confirm-dialog')).toBeVisible();
  await page.getByTestId('issue-reopen-confirm').click();
  await expect
    .poll(async () => {
      const req = await issueStatus(hub, reqB.id);
      return `${req.status}:${req.acceptanceRound}`;
    }, { timeout: 20_000 })
    .toBe('ready:1');

  // N16 config audits + rollback (boss API).
  const patch = (prompt) =>
    apiFetch(hub, `/api/v1/agents/${leader.agentId}/config`, {
      method: 'PATCH',
      body: JSON.stringify({ prompt }),
    });
  expect((await patch('prompt-v1')).status).toBe(200);
  expect((await patch('prompt-v2')).status).toBe(200);
  const audits = await apiFetch(hub, `/api/v1/agents/${leader.agentId}/config/audits?limit=20`);
  expect(audits.status).toBe(200);
  const parse = (v) => (typeof v === 'string' ? JSON.parse(v) : v);
  const firstChange = audits.body.data.audits.find((a) => parse(a.after).prompt === 'prompt-v1');
  expect(firstChange, 'audit for prompt-v1').toBeTruthy();
  const rollback = await apiFetch(hub, `/api/v1/agents/${leader.agentId}/config/rollback`, {
    method: 'POST',
    body: JSON.stringify({ auditId: firstChange.id, confirm: true }),
  });
  expect(rollback.status).toBe(200);
  await expect
    .poll(async () => {
      const detail = await apiFetch(hub, `/api/v1/agents/${leader.agentId}`);
      return detail.body.data.config.prompt;
    }, { timeout: 10_000 })
    .toBe('prompt-v1');

  // X7 incremental FTS: kb_write is searchable immediately, kb_delete removes it.
  const marker = `fts-e2e-${Date.now()}`;
  await mcpTool(hub, leader.token, 'kb_write', {
    projectId: project.id,
    path: 'kb/fts-e2e.md',
    content: `# FTS\n${marker}\n`,
    mode: 'overwrite',
  });
  await expect
    .poll(async () => {
      const hit = await mcpTool(hub, leader.token, 'kb_search', { projectId: project.id, query: marker });
      return JSON.stringify(hit).includes(marker);
    }, { timeout: 10_000 })
    .toBe(true);
  await mcpTool(hub, leader.token, 'kb_delete', { projectId: project.id, path: 'kb/fts-e2e.md' });
  await expect
    .poll(async () => {
      const miss = await mcpTool(hub, leader.token, 'kb_search', { projectId: project.id, query: marker });
      return JSON.stringify(miss).includes('kb/fts-e2e.md');
    }, { timeout: 10_000 })
    .toBe(false);
});
