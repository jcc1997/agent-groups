import { test, expect } from '@playwright/test';
import {
  apiFetch,
  apiOK,
  createLeaderApi,
  go,
  hubState,
  mcpTool,
  openShell,
  uid,
} from '../helpers.mjs';

// T34 (Boss seq219): project pages default to unfinished requirements
// (open + accepting, including ownerless accepting), expose a compact status
// switch (unfinished / accepted / cancelled / all) shared by the left rail and
// the right/mobile list, keep historical detail deep links reachable, and only
// filter the view — never mutate requirement status/data.

const OPEN_TITLE = '修复项目页筛选后长中文需求标题仍然留在左栏内不溢出遮挡右侧内容回归';
const ACCEPTING_TITLE = 'OwnerlessAcceptingRequirementTitleThatStaysVisibleInDefaultFilterDespiteVeryLongEnglishTitle';
const ACCEPTED_TITLE = '已验收历史需求 RegressionAccepted';
const CANCELLED_TITLE = '已取消历史需求 RegressionCancelled';

async function requirementDetail(hub, requirementId) {
  const data = await apiOK(hub, `/api/v1/requirements/${requirementId}`);
  return data.requirement;
}

async function uiRequirementIds(page, scope) {
  return page
    .locator(`${scope} [data-testid="requirement-row"]`)
    .evaluateAll((rows) => rows.map((row) => row.getAttribute('data-requirement-id')).sort());
}

async function treeRequirementIds(page) {
  return page
    .locator('[data-testid="requirement-tree-row"]')
    .evaluateAll((rows) => rows.map((row) => row.getAttribute('data-requirement-id')).sort());
}

async function submitAcceptance(hub, leaderToken, requirementId, summary) {
  return mcpTool(hub, leaderToken, 'acceptance_submit', {
    requirementId,
    summary,
    howVerified: 'E2E project status filter fixture',
    evidence: ['commit:0123456789abcdef0123456789abcdef01234567'],
  });
}

test('T34 project status filter: default unfinished, synced filters, history links, empty + mobile + long titles', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('T34 筛选') });
  const project = await mcpTool(hub, leader.token, 'project_create', { name: uid('T34 筛选项目') });
  const emptyProject = await mcpTool(hub, leader.token, 'project_create', { name: uid('T34 筛选空项目') });

  // open requirement (long Chinese title)
  const openReq = await mcpTool(hub, leader.token, 'requirement_create', {
    projectId: project.id,
    title: OPEN_TITLE,
    goal: 'open requirement stays visible by default',
    acceptance: 'still visible under default unfinished filter',
  });

  // accepting requirement with NO owner (long English title): release the
  // leader owner first, then submit acceptance; the requirement stays
  // accepting + ownerless and must remain visible in the default filter.
  const acceptingReq = await mcpTool(hub, leader.token, 'requirement_create', {
    projectId: project.id,
    title: ACCEPTING_TITLE,
    goal: 'ownerless accepting requirement stays visible',
    acceptance: 'accepting is part of the default unfinished filter',
  });
  await mcpTool(hub, leader.token, 'requirement_owner', {
    requirementId: acceptingReq.id,
    action: 'release',
    reason: 'T34 ownerless accepting fixture',
  });
  await submitAcceptance(hub, leader.token, acceptingReq.id, '无负责人待验收');
  const acceptingAfter = await requirementDetail(hub, acceptingReq.id);
  expect(acceptingAfter.status).toBe('accepting');
  expect(acceptingAfter.ownerAgentId || '').toBe('');

  // accepted historical requirement (approved real acceptance card)
  const acceptedReq = await mcpTool(hub, leader.token, 'requirement_create', {
    projectId: project.id,
    title: ACCEPTED_TITLE,
    goal: 'accepted history is hidden by default',
    acceptance: 'accepted view exposes it',
  });
  const submitted = await submitAcceptance(hub, leader.token, acceptedReq.id, '已验收历史需求');
  const decision = await apiFetch(hub, `/api/v1/rooms/${submitted.roomId}/messages`, {
    method: 'POST',
    body: JSON.stringify({
      kind: 'decision',
      data: { refMessageId: submitted.messageId, decision: 'approved' },
    }),
  });
  expect(decision.status, JSON.stringify(decision.body)).toBe(200);
  await expect
    .poll(async () => (await requirementDetail(hub, acceptedReq.id)).status, { timeout: 20_000 })
    .toBe('accepted');

  // cancelled historical requirement (boss cancel endpoint)
  const cancelledReq = await mcpTool(hub, leader.token, 'requirement_create', {
    projectId: project.id,
    title: CANCELLED_TITLE,
    goal: 'cancelled history is hidden by default',
    acceptance: 'cancelled view exposes it',
  });
  const cancelled = await apiFetch(hub, `/api/v1/requirements/${cancelledReq.id}/cancel`, {
    method: 'POST',
    body: JSON.stringify({ reason: 'T34 cancelled history fixture' }),
  });
  expect(cancelled.status, JSON.stringify(cancelled.body)).toBe(200);
  expect((await requirementDetail(hub, cancelledReq.id)).status).toBe('cancelled');

  // separate project with no accepted requirement for filtered empty state
  const onlyOpenReq = await mcpTool(hub, leader.token, 'requirement_create', {
    projectId: emptyProject.id,
    title: '仅未完成需求',
    goal: 'only unfinished exists',
  });

  const fixtureIds = [openReq.id, acceptingReq.id, acceptedReq.id, cancelledReq.id];
  const snapshot = {};
  for (const id of fixtureIds) {
    const req = await requirementDetail(hub, id);
    snapshot[id] = {
      status: req.status,
      updatedAt: req.updatedAt || '',
      acceptanceRound: req.acceptanceRound,
      title: req.title,
    };
  }

  /* ------------------------------- DESKTOP -------------------------------- */
  await page.setViewportSize({ width: 1440, height: 900 });
  await openShell(page, { hub });
  await go(page, `/projects/${project.id}`);
  await expect(page.getByTestId('project-page')).toBeVisible({ timeout: 20_000 });
  await expect(page.getByTestId('project-filter-row')).toBeVisible({ timeout: 20_000 });
  await expect(page.getByTestId('requirement-filter-active')).toHaveAttribute('aria-pressed', 'true');

  // Default: only open + accepting (ownerless accepting included) on BOTH the
  // left rail and the right requirement list.
  const defaultIds = [openReq.id, acceptingReq.id].sort();
  await expect(page.locator('[data-testid="project-rail"] [data-testid="requirement-row"]')).toHaveCount(2, { timeout: 20_000 });
  await expect(page.locator('[data-testid="requirement-tree-row"]')).toHaveCount(2, { timeout: 20_000 });
  expect(await uiRequirementIds(page, '[data-testid="project-rail"]')).toEqual(defaultIds);
  expect(await treeRequirementIds(page)).toEqual(defaultIds);
  await expect(
    page.locator(`[data-testid="project-rail"] [data-testid="requirement-row"][data-requirement-id="${acceptingReq.id}"]`),
  ).toHaveAttribute('title', ACCEPTING_TITLE);
  await expect(
    page.locator(`[data-testid="requirement-tree-row"][data-requirement-id="${acceptingReq.id}"]`),
  ).toContainText('待验收');
  await expect(page.locator(`[data-testid="requirement-row"][data-requirement-id="${acceptedReq.id}"]`)).toHaveCount(0);
  await expect(page.locator(`[data-testid="requirement-row"][data-requirement-id="${cancelledReq.id}"]`)).toHaveCount(0);

  // Accepted filter: both sides switch together.
  await page.getByTestId('requirement-filter-accepted').click();
  await expect(page.getByTestId('requirement-filter-accepted')).toHaveAttribute('aria-pressed', 'true');
  await expect(page.locator('[data-testid="project-rail"] [data-testid="requirement-row"]')).toHaveCount(1);
  await expect(page.locator('[data-testid="requirement-tree-row"]')).toHaveCount(1);
  expect(await uiRequirementIds(page, '[data-testid="project-rail"]')).toEqual([acceptedReq.id]);
  expect(await treeRequirementIds(page)).toEqual([acceptedReq.id]);
  await expect(page.getByTestId('requirement-tree-row').first()).toContainText(ACCEPTED_TITLE);

  // Cancelled filter: both sides switch together.
  await page.getByTestId('requirement-filter-cancelled').click();
  await expect(page.locator('[data-testid="project-rail"] [data-testid="requirement-row"]')).toHaveCount(1);
  await expect(page.locator('[data-testid="requirement-tree-row"]')).toHaveCount(1);
  expect(await uiRequirementIds(page, '[data-testid="project-rail"]')).toEqual([cancelledReq.id]);
  expect(await treeRequirementIds(page)).toEqual([cancelledReq.id]);
  await expect(page.getByTestId('requirement-tree-row').first()).toContainText(CANCELLED_TITLE);

  // All filter: every status, still synchronized.
  await page.getByTestId('requirement-filter-all').click();
  await expect(page.locator('[data-testid="project-rail"] [data-testid="requirement-row"]')).toHaveCount(4);
  await expect(page.locator('[data-testid="requirement-tree-row"]')).toHaveCount(4);
  expect(await uiRequirementIds(page, '[data-testid="project-rail"]')).toEqual([...fixtureIds].sort());
  expect(await treeRequirementIds(page)).toEqual([...fixtureIds].sort());

  // Back to default unfinished.
  await page.getByTestId('requirement-filter-active').click();
  await expect(page.locator('[data-testid="project-rail"] [data-testid="requirement-row"]')).toHaveCount(2);
  await expect(page.locator('[data-testid="requirement-tree-row"]')).toHaveCount(2);
  expect(await uiRequirementIds(page, '[data-testid="project-rail"]')).toEqual(defaultIds);
  expect(await treeRequirementIds(page)).toEqual(defaultIds);

  // Long CN/EN titles stay inside the rail and keep full titles at desktop widths.
  const longTitleById = new Map([
    [openReq.id, OPEN_TITLE],
    [acceptingReq.id, ACCEPTING_TITLE],
  ]);
  for (const width of [1280, 1440, 1920]) {
    await page.setViewportSize({ width, height: 900 });
    await page.getByTestId('requirement-filter-active').click();
    const measured = await page.evaluate(() => {
      const rail = document.querySelector('[data-testid="project-rail"]');
      const aside = rail?.closest('aside') || rail;
      const asideRight = aside?.getBoundingClientRect().right ?? -1;
      const filterRight = document.querySelector('[data-testid="project-filter-row"]')?.getBoundingClientRect().right ?? -1;
      const rows = [...document.querySelectorAll('[data-testid="project-rail"] [data-testid="requirement-row"]')].map((row) => {
        const titleEl = row.querySelector('.project-req-title');
        return {
          id: row.getAttribute('data-requirement-id'),
          right: row.getBoundingClientRect().right,
          titleRight: titleEl?.getBoundingClientRect().right ?? -1,
          clientWidth: titleEl?.clientWidth ?? -1,
          scrollWidth: titleEl?.scrollWidth ?? -1,
          titleAttr: row.getAttribute('title'),
        };
      });
      return { asideRight, filterRight, rows };
    });
    expect(measured.filterRight, `filter bar right @${width}`).toBeLessThanOrEqual(measured.asideRight + 1);
    expect(measured.rows, `rail rows @${width}`).toHaveLength(2);
    for (const row of measured.rows) {
      expect(row.right, `row right @${width}`).toBeLessThanOrEqual(measured.asideRight + 1);
      expect(row.titleRight, `title right @${width}`).toBeLessThanOrEqual(measured.asideRight + 1);
      expect(row.titleAttr, `full title attr @${width}`).toBe(longTitleById.get(row.id));
      expect(row.scrollWidth, `long title ellipsized @${width}`).toBeGreaterThan(row.clientWidth);
    }
  }
  await page.setViewportSize({ width: 1440, height: 900 });

  // Clear filtered empty state (not loading/blank/error) + show-all action.
  await go(page, `/projects/${emptyProject.id}`);
  await expect(page.getByTestId('project-page')).toBeVisible({ timeout: 20_000 });
  await expect(page.locator('[data-testid="requirement-tree-row"]')).toHaveCount(1, { timeout: 20_000 });
  await page.getByTestId('requirement-filter-accepted').click();
  await expect(page.getByTestId('requirements-filter-empty')).toBeVisible();
  await expect(page.getByTestId('requirements-filter-empty')).toContainText('当前筛选下没有已验收需求');
  await expect(page.getByTestId('requirements-empty')).toHaveCount(0);
  await expect(page.getByTestId('rail-filter-empty')).toBeVisible();
  await expect(page.getByTestId('rail-filter-empty')).toHaveCount(1);
  await page.getByTestId('requirements-filter-show-all').click();
  await expect(page.getByTestId('requirement-filter-all')).toHaveAttribute('aria-pressed', 'true');
  await expect(page.locator('[data-testid="requirement-tree-row"]')).toHaveCount(1);
  await expect(page.locator(`[data-testid="requirement-tree-row"][data-requirement-id="${onlyOpenReq.id}"]`)).toBeVisible();

  // Historical detail deep links: accepted/cancelled load even though the
  // default rail hides them; switching the rail filter still works on detail.
  await go(page, `/projects/${project.id}/requirement/${acceptedReq.id}`);
  const acceptedDetail = page.locator(`[data-testid="requirement-detail"][data-requirement-id="${acceptedReq.id}"]`);
  await expect(acceptedDetail).toBeVisible({ timeout: 25_000 });
  await expect(page.locator('.requirement-crumb')).toContainText(ACCEPTED_TITLE);
  await expect(page.getByTestId('requirement-filter-active')).toHaveAttribute('aria-pressed', 'true');
  await expect(page.locator(`[data-testid="project-rail"] [data-testid="requirement-row"][data-requirement-id="${acceptedReq.id}"]`)).toHaveCount(0);
  await page.getByTestId('requirement-filter-accepted').click();
  await expect(page.locator(`[data-testid="project-rail"] [data-testid="requirement-row"][data-requirement-id="${acceptedReq.id}"]`)).toBeVisible();
  await expect(acceptedDetail).toBeVisible();

  await go(page, `/projects/${project.id}/requirement/${cancelledReq.id}`);
  const cancelledDetail = page.locator(`[data-testid="requirement-detail"][data-requirement-id="${cancelledReq.id}"]`);
  await expect(cancelledDetail).toBeVisible({ timeout: 25_000 });
  await expect(page.locator('.requirement-crumb')).toContainText(CANCELLED_TITLE);

  /* -------------------------------- MOBILE -------------------------------- */
  await page.setViewportSize({ width: 390, height: 844 });
  await go(page, `/projects/${project.id}`);
  await expect(page.getByTestId('project-page')).toBeVisible({ timeout: 20_000 });
  await expect(page.getByTestId('mobile-requirement-toolbar')).toBeVisible({ timeout: 20_000 });
  await expect(page.getByTestId('requirement-filter-active')).toHaveAttribute('aria-pressed', 'true');

  await expect(page.locator('[data-testid="requirement-row"]')).toHaveCount(2, { timeout: 20_000 });
  expect(
    await page
      .locator('[data-testid="requirement-row"]')
      .evaluateAll((rows) => rows.map((row) => row.getAttribute('data-requirement-id')).sort()),
  ).toEqual(defaultIds);
  await expect(
    page.locator(`[data-testid="requirement-row"][data-requirement-id="${acceptingReq.id}"]`),
  ).toContainText(ACCEPTING_TITLE);
  await expect(page.locator(`[data-testid="requirement-row"][data-requirement-id="${acceptedReq.id}"]`)).toHaveCount(0);
  await expect(page.locator(`[data-testid="requirement-row"][data-requirement-id="${cancelledReq.id}"]`)).toHaveCount(0);

  await page.getByTestId('requirement-filter-accepted').click();
  await expect(page.locator('[data-testid="requirement-row"]')).toHaveCount(1);
  expect(
    await page.locator('[data-testid="requirement-row"]').evaluateAll((rows) => rows.map((row) => row.getAttribute('data-requirement-id'))),
  ).toEqual([acceptedReq.id]);
  await page.getByTestId('requirement-filter-cancelled').click();
  await expect(page.locator('[data-testid="requirement-row"]')).toHaveCount(1);
  expect(
    await page.locator('[data-testid="requirement-row"]').evaluateAll((rows) => rows.map((row) => row.getAttribute('data-requirement-id'))),
  ).toEqual([cancelledReq.id]);
  await page.getByTestId('requirement-filter-all').click();
  await expect(page.locator('[data-testid="requirement-row"]')).toHaveCount(4);
  await page.getByTestId('requirement-filter-active').click();
  await expect(page.locator('[data-testid="requirement-row"]')).toHaveCount(2);

  // 390px layout: toolbar/cards/titles stay inside the viewport.
  const mobileLayout = await page.evaluate(() => {
    const root = document.querySelector('.mobile-project-page');
    const toolbar = document.querySelector('[data-testid="mobile-requirement-toolbar"]');
    const filter = document.querySelector('[data-testid="requirement-filter"]');
    const cards = [...document.querySelectorAll('[data-testid="requirement-row"]')];
    return {
      viewportWidth: window.innerWidth,
      docScrollWidth: document.documentElement.scrollWidth,
      rootRight: root?.getBoundingClientRect().right ?? -1,
      toolbarRight: toolbar?.getBoundingClientRect().right ?? -1,
      filterRight: filter?.getBoundingClientRect().right ?? -1,
      cardOverflow: cards.some((card) => card.scrollWidth > card.clientWidth + 1),
      cardRights: cards.map((card) => card.getBoundingClientRect().right),
      titleOverflow: cards.some((card) => {
        const title = card.querySelector('.requirement-title');
        return Boolean(title) && title.scrollWidth > title.clientWidth + 1;
      }),
    };
  });
  expect(mobileLayout.viewportWidth).toBe(390);
  expect(mobileLayout.docScrollWidth).toBeLessThanOrEqual(mobileLayout.viewportWidth + 1);
  expect(mobileLayout.rootRight).toBeLessThanOrEqual(mobileLayout.viewportWidth + 1);
  expect(mobileLayout.toolbarRight).toBeLessThanOrEqual(mobileLayout.viewportWidth + 1);
  expect(mobileLayout.filterRight).toBeLessThanOrEqual(mobileLayout.viewportWidth + 1);
  expect(mobileLayout.cardOverflow).toBe(false);
  expect(mobileLayout.titleOverflow).toBe(false);
  for (const right of mobileLayout.cardRights) expect(right).toBeLessThanOrEqual(mobileLayout.viewportWidth + 1);

  // Mobile filtered empty state + show-all.
  await go(page, `/projects/${emptyProject.id}`);
  await expect(page.getByTestId('project-page')).toBeVisible({ timeout: 20_000 });
  await expect(page.locator('[data-testid="requirement-row"]')).toHaveCount(1, { timeout: 20_000 });
  await page.getByTestId('requirement-filter-accepted').click();
  await expect(page.getByTestId('requirements-filter-empty')).toBeVisible();
  await expect(page.getByTestId('requirements-filter-empty')).toContainText('当前筛选下没有已验收需求');
  await expect(page.getByTestId('requirements-empty')).toHaveCount(0);
  await page.getByTestId('requirements-filter-show-all').click();
  await expect(page.locator('[data-testid="requirement-row"]')).toHaveCount(1);
  await expect(page.locator('[data-testid="requirement-row"]')).toContainText('仅未完成需求');

  // Mobile historical detail deep links (accepted + cancelled).
  await go(page, `/projects/${project.id}/requirement/${acceptedReq.id}`);
  await expect(page.locator(`[data-testid="requirement-detail"][data-requirement-id="${acceptedReq.id}"]`)).toBeVisible({ timeout: 25_000 });
  await expect(page.getByTestId('requirement-title')).toHaveText(ACCEPTED_TITLE);
  await go(page, `/projects/${project.id}/requirement/${cancelledReq.id}`);
  await expect(page.locator(`[data-testid="requirement-detail"][data-requirement-id="${cancelledReq.id}"]`)).toBeVisible({ timeout: 25_000 });
  await expect(page.getByTestId('requirement-title')).toHaveText(CANCELLED_TITLE);

  // View filtering only: every requirement's status/data is unchanged.
  for (const id of fixtureIds) {
    const req = await requirementDetail(hub, id);
    expect({
      status: req.status,
      updatedAt: req.updatedAt || '',
      acceptanceRound: req.acceptanceRound,
      title: req.title,
    }).toEqual(snapshot[id]);
  }
});
