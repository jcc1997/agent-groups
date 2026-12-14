import { test, expect } from '@playwright/test';
import { apiFetch, hubState, openApp } from '../helpers.mjs';

// N1: settings exposes execution-node management backed by the real node API.
test('N1 settings execution nodes: empty state, join dialog, node list', async ({ page }) => {
  const hub = hubState();
  await openApp(page);
  await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 20_000 });
  await page.getByRole('link', { name: '设置', exact: true }).click();
  await expect(page.getByTestId('settings-panel')).toBeVisible({ timeout: 20_000 });

  const section = page.locator('#set-nodes');
  await section.scrollIntoViewIfNeeded();
  await expect(section.getByText('执行节点', { exact: true })).toBeVisible();
  await expect(section.getByRole('button', { name: /添加节点/ })).toBeVisible();

  // Real join token + join (node stays offline until a daemon heartbeats).
  const issued = await apiFetch(hub, '/api/v1/nodes/join-token', { method: 'POST', body: '{}' });
  expect(issued.status).toBe(200);
  const token = issued.body.data.token;
  expect(token).toMatch(/^agn_/);
  const joined = await apiFetch(hub, '/api/v1/nodes/join', {
    method: 'POST',
    body: JSON.stringify({
      token,
      name: 'e2e-node',
      version: 'e2e',
      platform: 'linux',
      arch: 'amd64',
      capabilities: { runtimes: [{ id: 'dsh', version: '0.2.2' }] },
    }),
  });
  expect(joined.status).toBe(200);

  await section.getByRole('button', { name: '刷新' }).click();
  await expect(section.getByText('e2e-node', { exact: true })).toBeVisible({ timeout: 10_000 });
  await expect(section.getByText('离线', { exact: true })).toBeVisible();

  // Join dialog shows the real command and token.
  await section.getByRole('button', { name: /添加节点/ }).click();
  const dialog = page.getByRole('dialog', { name: '添加执行节点' });
  await expect(dialog).toBeVisible();
  await expect(dialog.getByText('ag node join --hub', { exact: false })).toBeVisible();
  await expect(dialog.locator('.node-join-code').first()).toContainText('agn_');
  await dialog.getByRole('button', { name: '关闭' }).last().click();
  await expect(dialog).toBeHidden();
});
