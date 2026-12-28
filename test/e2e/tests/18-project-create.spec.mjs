import { test, expect } from '@playwright/test';
import { apiFetch, hubState, openShell, uid } from '../helpers.mjs';

// T7 (Stage 4): boss creates a project from the new `/projects` page using the
// real CreateProjectDialog fields + testids; on success the SPA navigates to
// the project route and shows it in the project rail.
test('T7 boss creates a project from the projects page', async ({ page }) => {
  const hub = hubState();
  const projectName = uid('E2E 手动项目');

  await openShell(page);
  await page.getByTestId('nav-projects').click();
  await expect(page).toHaveURL(/\/projects$/, { timeout: 10_000 });
  await expect(page.getByTestId('projects-page')).toBeVisible({ timeout: 15_000 });

  await page.getByTestId('projects-create').click();
  await expect(page.getByTestId('projects-create-dialog')).toBeVisible();
  await page.getByTestId('project-name-input').fill(projectName);
  await page.getByTestId('project-description-input').fill('boss 手动创建');
  await page.getByTestId('project-create-submit').click();

  // Success navigates to the project page (full width, no middle project rail).
  await expect(page).toHaveURL(/\/projects\/[^/]+\/issues$/, { timeout: 20_000 });
  await expect(page.getByTestId('project-page')).toBeVisible({ timeout: 20_000 });
  await expect(page.locator('[data-testid="project-rail"]')).toHaveCount(0);
  await expect(page.getByTestId('project-title')).toContainText(projectName);
  const projectId = new URL(page.url()).pathname.split('/').filter(Boolean)[1];

  // The project list (项目 nav entry) shows the new project row.
  await page.getByTestId('project-back-to-list').click();
  await expect(page).toHaveURL(/\/projects$/);
  const row = page.locator('[data-testid="project-row"]').filter({ hasText: projectName });
  await expect(row).toBeVisible({ timeout: 20_000 });
  expect(await row.getAttribute('data-project-id')).toBe(projectId);

  const detail = await apiFetch(hub, `/api/v1/projects/${projectId}`);
  expect(detail.status).toBe(200);
  expect(detail.body.data.project.name).toBe(projectName);
  expect(detail.body.data.project.description).toBe('boss 手动创建');
});
