import { test, expect } from '@playwright/test';
import { createLeaderApi, go, hubState, mcpTool, openShell, uid } from '../helpers.mjs';

// fix19 regression: on the desktop projects page, expanding a project shows
// its requirements in the left rail. Long Chinese/English requirement titles
// must stay inside the rail (ellipsis + full text via title), never crossing
// the divider into the right pane — at 1280/1440/1920, expanded or collapsed.
// Mobile rendering is untouched (this page is desktop-only).
const LONG_CN_TITLE = '修复桌面项目页展开后左侧长中文需求标题溢出栏宽穿过竖线遮挡右侧详情标题的问题复现长标题';
const LONG_EN_TITLE = 'FixDesktopProjectPageExpandedSidebarLongEnglishRequirementTitlesOverflowRegression';
const SHORT_TITLE = '短标题';

async function measureRail(page) {
  return page.evaluate(() => {
    const rail = document.querySelector('[data-testid="project-rail"]');
    const aside = rail?.closest('aside') || rail;
    const asideRect = aside?.getBoundingClientRect();
    const rows = [...document.querySelectorAll('[data-testid="requirement-row"]')].map((row) => {
      const rect = row.getBoundingClientRect();
      const titleEl = row.querySelector('.project-req-title');
      const titleRect = titleEl?.getBoundingClientRect();
      return {
        requirementId: row.getAttribute('data-requirement-id'),
        titleAttr: row.getAttribute('title'),
        left: rect.left,
        right: rect.right,
        titleRight: titleRect?.right ?? -1,
        titleClientWidth: titleEl?.clientWidth ?? -1,
        titleScrollWidth: titleEl?.scrollWidth ?? -1,
      };
    });
    const projectRow = document.querySelector('[data-testid="project-row"]');
    const projectRowRect = projectRow?.getBoundingClientRect();
    return {
      asideRight: asideRect?.right ?? -1,
      asideLeft: asideRect?.left ?? -1,
      rows,
      projectRowRight: projectRowRect?.right ?? -1,
    };
  });
}

test('fix19: long requirement titles stay inside the left rail at desktop widths', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('T32 长标题') });
  const project = await mcpTool(hub, leader.token, 'project_create', {
    name: `Agent Groups ${uid('长标题项目')}`,
  });
  const requirements = [];
  for (const title of [LONG_CN_TITLE, LONG_EN_TITLE, SHORT_TITLE]) {
    requirements.push(await mcpTool(hub, leader.token, 'requirement_create', {
      projectId: project.id,
      title,
      goal: 'fix19 regression fixture',
    }));
  }
  const titleById = new Map(requirements.map((req, index) => {
    const titles = [LONG_CN_TITLE, LONG_EN_TITLE, SHORT_TITLE];
    return [req.id, titles[index]];
  }));

  for (const width of [1280, 1440, 1920]) {
    await page.setViewportSize({ width, height: 900 });
    await openShell(page);
    await go(page, `/projects/${project.id}`);
    await expect(page.getByTestId('project-page')).toBeVisible({ timeout: 20_000 });

    // The active project expands automatically; if a prior width iteration
    // collapsed it, expand again through the real toggle.
    const expand = page.getByTestId(`project-expand-${project.id}`);
    if ((await expand.getAttribute('aria-expanded')) !== 'true') await expand.click();
    await expect(page.getByTestId('requirement-row')).toHaveCount(3, { timeout: 15_000 });

    const measured = await measureRail(page);
    expect(measured.asideRight, `aside right @${width}`).toBeGreaterThan(measured.asideLeft);
    // The whole rail content (project row + requirement rows) stays left of
    // the divider: nothing crosses into the right pane.
    expect(measured.projectRowRight, `project row right @${width}`).toBeLessThanOrEqual(measured.asideRight + 1);
    expect(measured.rows, `requirement rows @${width}`).toHaveLength(3);
    for (const row of measured.rows) {
      const fullTitle = titleById.get(row.requirementId);
      expect(row.right, `row right @${width} for ${fullTitle}`).toBeLessThanOrEqual(measured.asideRight + 1);
      expect(row.titleRight, `title right @${width}`).toBeLessThanOrEqual(measured.asideRight + 1);
      // Full text stays available accessibly even when ellipsized.
      expect(row.titleAttr, `title attr @${width}`).toBe(fullTitle);
    }
    // Long titles are actually ellipsized (content wider than the box),
    // while the short one fits without truncation.
    const byTitle = new Map(measured.rows.map((row) => [titleById.get(row.requirementId), row]));
    for (const longTitle of [LONG_CN_TITLE, LONG_EN_TITLE]) {
      const row = byTitle.get(longTitle);
      expect(row.titleScrollWidth, `ellipsized scrollWidth @${width}`).toBeGreaterThan(row.titleClientWidth);
    }
    expect(byTitle.get(SHORT_TITLE).titleScrollWidth).toBeLessThanOrEqual(byTitle.get(SHORT_TITLE).titleClientWidth + 1);

    // Collapsed state hides the rows; expanding again restores them inside
    // the rail at this width.
    await expand.click();
    await expect(page.getByTestId('requirement-row')).toHaveCount(0);
    await expand.click();
    await expect(page.getByTestId('requirement-row')).toHaveCount(3, { timeout: 15_000 });
    const remeasured = await measureRail(page);
    for (const row of remeasured.rows) {
      expect(row.right, `re-expanded row right @${width}`).toBeLessThanOrEqual(remeasured.asideRight + 1);
    }
  }
});
