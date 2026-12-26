import { test, expect } from '@playwright/test';
import {
  apiFetch,
  apiOK,
  createIssueApi,
  createLeaderApi,
  createProjectApi,
  ensureOnboardingCompleted,
  go,
  hubState,
  listMessagesApi,
  mcpTool,
  openShell,
  postBossDecision,
  uid,
  waitUntilApi,
} from '../helpers.mjs';

// T34 (rewritten for the current issue list): `/projects/:id/issues`
// defaults to incomplete issues (draft + open), exposes the status select
// (incomplete / draft / open / accepted / cancelled / archived / all), keeps
// historical detail deep links reachable, and only filters the view — never
// mutates issue status/data. Accepted history comes from an approved Final
// Rollup (the legacy acceptance flow is gone).

const OPEN_TITLE = '修复项目页筛选后长中文 issue 标题仍然留在列表内不溢出遮挡右侧内容回归';
const DRAFT_TITLE = 'OwnerlessDraftIssueTitleThatStaysVisibleInDefaultFilterDespiteVeryLongEnglishTitle';
const ACCEPTED_TITLE = '已验收历史 issue RegressionAccepted';
const CANCELLED_TITLE = '已取消历史 issue RegressionCancelled';

async function issueDetail(hub, issueId) {
  const data = await apiOK(hub, `/api/v1/issues/${issueId}`);
  return data.issue;
}

async function listIssueIds(page) {
  return page
    .locator('[data-testid="issue-row"]')
    .evaluateAll((rows) => rows.map((row) => row.getAttribute('data-issue-id')).sort());
}

async function selectStatus(page, value) {
  await page.getByTestId('issue-filter-status').selectOption(value);
}

async function approveFinalRollup(hub, leader, issueId) {
  await mcpTool(hub, leader.token, 'room_say', {
    roomId: leader.roomId,
    messages: [
      {
        kind: 'text',
        content: [{ type: 'request', kind: 'final_rollup', body: '已完成，请验收', issueIds: [issueId] }],
      },
    ],
  });
  const pending = await waitUntilApi(async () => {
    const list = await listMessagesApi(hub, leader.roomId);
    return list.find((m) => m.requests?.some((r) => r.status === 'pending')) || null;
  }, { timeout: 15_000, message: 'final_rollup request pending' });
  // Boss approves the Final Rollup through the current content-part decision
  // API (Boss token on the leader room's messages endpoint).
  await postBossDecision(hub, leader.roomId, pending.id, true);
  await expect.poll(async () => (await issueDetail(hub, issueId)).status, { timeout: 20_000 }).toBe('accepted');
}

test('T34 project status filter: default incomplete, status switch, history deep links, empty state and long titles', async ({ page }) => {
  const hub = hubState();
  // A Final Rollup request needs the singleton CoS as its recipient in the leader room.
  await ensureOnboardingCompleted(hub);
  const leader = await createLeaderApi(hub, { name: uid('T34 筛选') });
  const project = await createProjectApi(hub, uid('T34 筛选项目'));
  const emptyProject = await createProjectApi(hub, uid('T34 筛选空项目'));

  // Open issue (long Chinese title)
  const openReq = await createIssueApi(hub, project.id, {
    title: OPEN_TITLE,
    goal: 'open issue stays visible by default',
    frame: 'still visible under default unfinished filter',
    status: 'open',
    ownerAgentId: leader.agentId,
  });

  // Draft issue without an owner (long English title): draft stays in the
  // default incomplete filter.
  const draftReq = await createIssueApi(hub, project.id, {
    title: DRAFT_TITLE,
    goal: 'draft issue stays visible by default',
  });

  // Accepted historical issue via approved Final Rollup.
  const acceptedReq = await createIssueApi(hub, project.id, {
    title: ACCEPTED_TITLE,
    goal: 'accepted history is hidden by default',
    frame: 'accepted view exposes it',
    ownerAgentId: leader.agentId,
  });
  await approveFinalRollup(hub, leader, acceptedReq.id);

  // Cancelled historical issue (boss cancel endpoint).
  const cancelledReq = await createIssueApi(hub, project.id, {
    title: CANCELLED_TITLE,
    goal: 'cancelled history is hidden by default',
    frame: 'cancelled view exposes it',
    ownerAgentId: leader.agentId,
  });
  const cancelled = await apiFetch(hub, `/api/v1/issues/${cancelledReq.id}/cancel`, {
    method: 'POST',
    body: JSON.stringify({ reason: 'T34 cancelled history fixture' }),
  });
  expect(cancelled.status, JSON.stringify(cancelled.body)).toBe(200);
  expect((await issueDetail(hub, cancelledReq.id)).status).toBe('cancelled');

  // Separate project with no accepted issue for the filtered empty state.
  const onlyDraftReq = await createIssueApi(hub, emptyProject.id, {
    title: '仅未完成 issue',
    goal: 'only unfinished exists',
  });

  const fixtureIds = [openReq.id, draftReq.id, acceptedReq.id, cancelledReq.id];
  const snapshot = {};
  for (const id of fixtureIds) {
    const req = await issueDetail(hub, id);
    snapshot[id] = {
      status: req.status,
      updatedAt: req.updatedAt || '',
      acceptanceRound: req.acceptanceRound,
      title: req.title,
    };
  }

  await page.setViewportSize({ width: 1440, height: 900 });
  await openShell(page, { hub });
  await go(page, `/projects/${project.id}/issues`);
  await expect(page.getByTestId('project-page')).toBeVisible({ timeout: 20_000 });
  await expect(page.getByTestId('issue-filter-status')).toHaveValue('incomplete');

  // Default incomplete: draft + open on the list.
  const defaultIds = [openReq.id, draftReq.id].sort();
  await expect(page.locator('[data-testid="issue-row"]')).toHaveCount(2, { timeout: 20_000 });
  expect(await listIssueIds(page)).toEqual(defaultIds);
  await expect(page.locator(`[data-testid="issue-row"][data-issue-id="${draftReq.id}"] [data-testid="issue-row-title"]`)).toHaveAttribute('title', DRAFT_TITLE);
  await expect(page.locator(`[data-testid="issue-row"][data-issue-id="${openReq.id}"] [data-testid="issue-row-status-label"]`)).toContainText('进行中');
  await expect(page.locator(`[data-testid="issue-row"][data-issue-id="${acceptedReq.id}"]`)).toHaveCount(0);
  await expect(page.locator(`[data-testid="issue-row"][data-issue-id="${cancelledReq.id}"]`)).toHaveCount(0);

  // Accepted filter
  await selectStatus(page, 'accepted');
  await expect(page.locator('[data-testid="issue-row"]')).toHaveCount(1);
  expect(await listIssueIds(page)).toEqual([acceptedReq.id]);
  await expect(page.locator('[data-testid="issue-row"]').first()).toContainText(ACCEPTED_TITLE);

  // Cancelled filter
  await selectStatus(page, 'cancelled');
  await expect(page.locator('[data-testid="issue-row"]')).toHaveCount(1);
  expect(await listIssueIds(page)).toEqual([cancelledReq.id]);
  await expect(page.locator('[data-testid="issue-row"]').first()).toContainText(CANCELLED_TITLE);

  // All filter
  await selectStatus(page, 'all');
  await expect(page.locator('[data-testid="issue-row"]')).toHaveCount(4);
  expect(await listIssueIds(page)).toEqual([...fixtureIds].sort());

  // Back to default incomplete
  await selectStatus(page, 'incomplete');
  await expect(page.locator('[data-testid="issue-row"]')).toHaveCount(2);
  expect(await listIssueIds(page)).toEqual(defaultIds);

  // Long CN/EN titles keep the full title attribute and stay inside the row.
  const longTitleById = new Map([
    [openReq.id, OPEN_TITLE],
    [draftReq.id, DRAFT_TITLE],
  ]);
  for (const width of [1280, 1440, 1920]) {
    await page.setViewportSize({ width, height: 900 });
    await selectStatus(page, 'incomplete');
    const measured = await page.evaluate(() => {
      const pageEl = document.querySelector('.desktop-project-page');
      const pageRight = pageEl?.getBoundingClientRect().right ?? -1;
      const rows = [...document.querySelectorAll('[data-testid="issue-row"]')].map((row) => {
        const titleEl = row.querySelector('[data-testid="issue-row-title"]');
        return {
          id: row.getAttribute('data-issue-id'),
          right: row.getBoundingClientRect().right,
          titleRight: titleEl?.getBoundingClientRect().right ?? -1,
          titleAttr: titleEl?.getAttribute('title'),
        };
      });
      return { pageRight, rows };
    });
    expect(measured.rows, `rows @${width}`).toHaveLength(2);
    for (const row of measured.rows) {
      expect(row.right, `row right @${width}`).toBeLessThanOrEqual(measured.pageRight + 1);
      expect(row.titleRight, `title right @${width}`).toBeLessThanOrEqual(measured.pageRight + 1);
      expect(row.titleAttr, `full title attr @${width}`).toBe(longTitleById.get(row.id));
    }
  }
  await page.setViewportSize({ width: 1440, height: 900 });

  // Filtered empty state + clear filter.
  await go(page, `/projects/${emptyProject.id}/issues`);
  await expect(page.getByTestId('project-page')).toBeVisible({ timeout: 20_000 });
  await expect(page.locator('[data-testid="issue-row"]')).toHaveCount(1, { timeout: 20_000 });
  await selectStatus(page, 'accepted');
  await expect(page.getByTestId('issues-filter-empty')).toBeVisible();
  await expect(page.getByTestId('issues-filter-empty')).toContainText('当前筛选下没有 issue');
  await expect(page.getByTestId('issues-empty')).toHaveCount(0);
  await page.getByTestId('issues-filter-clear').click();
  await expect(page.locator('[data-testid="issue-row"]')).toHaveCount(1);
  await expect(page.locator(`[data-testid="issue-row"][data-issue-id="${onlyDraftReq.id}"]`)).toBeVisible();

  // Historical detail deep links: accepted/cancelled still load.
  await go(page, `/projects/${project.id}/issues/${acceptedReq.id}`);
  const acceptedDetail = page.locator(`[data-testid="issue-detail"][data-issue-id="${acceptedReq.id}"]`);
  await expect(acceptedDetail).toBeVisible({ timeout: 25_000 });
  await expect(page.locator('.issue-crumb')).toContainText(ACCEPTED_TITLE);
  await expect(page.getByTestId('issue-title')).toContainText(ACCEPTED_TITLE);

  await go(page, `/projects/${project.id}/issues/${cancelledReq.id}`);
  const cancelledDetail = page.locator(`[data-testid="issue-detail"][data-issue-id="${cancelledReq.id}"]`);
  await expect(cancelledDetail).toBeVisible({ timeout: 25_000 });
  await expect(page.locator('.issue-crumb')).toContainText(CANCELLED_TITLE);

  // Narrow viewport: the list still filters without horizontal page scroll.
  await page.setViewportSize({ width: 390, height: 844 });
  await go(page, `/projects/${project.id}/issues`);
  await expect(page.getByTestId('project-page')).toBeVisible({ timeout: 20_000 });
  await expect(page.locator('[data-testid="issue-row"]')).toHaveCount(2, { timeout: 20_000 });
  await selectStatus(page, 'accepted');
  await expect(page.locator('[data-testid="issue-row"]')).toHaveCount(1);
  const narrow = await page.evaluate(() => ({
    viewport: window.innerWidth,
    docWidth: document.documentElement.scrollWidth,
  }));
  expect(narrow.docWidth).toBeLessThanOrEqual(narrow.viewport + 1);

  // View filtering only: every issue's status/data is unchanged.
  for (const id of fixtureIds) {
    const req = await issueDetail(hub, id);
    expect({
      status: req.status,
      updatedAt: req.updatedAt || '',
      acceptanceRound: req.acceptanceRound,
      title: req.title,
    }).toEqual(snapshot[id]);
  }
});
