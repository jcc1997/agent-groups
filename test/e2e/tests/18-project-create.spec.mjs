import { test, expect } from '@playwright/test';
import { apiFetch, hubState, openApp } from '../helpers.mjs';

// T7: boss can create a project manually after setup skipped it.
test('T7 boss creates a project from the projects page', async ({ page }) => {
  const hub = hubState();
  await openApp(page);
  await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 20_000 });
  await page.getByRole('link', { name: '项目' }).click();
  await expect(page).toHaveURL(/\/projects/, { timeout: 10_000 });
  await expect(page.getByTestId('projects-page')).toBeVisible({ timeout: 15_000 });

  await page.getByTestId('projects-create').click();
  await expect(page.getByTestId('projects-create-dialog')).toBeVisible();
  await page.getByTestId('project-name-input').fill('E2E 手动项目');
  await page.getByTestId('project-description-input').fill('boss 手动创建');
  await page.getByTestId('project-create-submit').click();

  const row = page.locator('[data-testid="project-row"]').filter({ hasText: 'E2E 手动项目' });
  await expect(row).toBeVisible({ timeout: 20_000 });
  const projectId = await row.getAttribute('data-project-id');
  expect(projectId).toBeTruthy();

  const detail = await apiFetch(hub, `/api/v1/projects/${projectId}`);
  expect(detail.status).toBe(200);
  expect(detail.body.data.project.name).toBe('E2E 手动项目');
  expect(detail.body.data.project.description).toBe('boss 手动创建');
});
