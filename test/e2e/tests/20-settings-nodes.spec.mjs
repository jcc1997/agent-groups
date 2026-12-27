import { test, expect } from '@playwright/test';
import { apiFetch, hubState, openShell, uid } from '../helpers.mjs';

const nodesOf = async (hub) => {
  const res = await apiFetch(hub, '/api/v1/nodes');
  expect(res.status).toBe(200);
  return res.body.data.nodes || [];
};

// N1 (Stage 4): `/settings/nodes` via the new Settings directory navigation —
// real node list, one-time join dialog (token + `ag node join` command),
// inline rename and revoke (confirm) against the real node API.
test('N1 settings execution nodes: navigation, join dialog, node list, rename and revoke', async ({ page }) => {
  const hub = hubState();
  const nodeName = uid('e2e-node');
  const renamed = `${nodeName}-renamed`;

  // Enter through the new Settings nav + directory link (not old anchors).
  await openShell(page);
  await page.getByTestId('nav-settings').click();
  await expect(page.getByTestId('settings-panel')).toBeVisible({ timeout: 20_000 });
  await page.getByTestId('settings-link-nodes').click();
  await expect(page).toHaveURL(/\/settings\/nodes$/);
  const section = page.getByTestId('nodes-section');
  await expect(section).toBeVisible({ timeout: 15_000 });
  await expect(section.getByTestId('nodes-add')).toBeVisible();
  await expect(section.getByTestId('nodes-add')).toHaveAttribute('title', '添加节点');
  await expect(section.getByTestId('nodes-refresh')).toBeVisible();
  await expect(section.getByTestId('nodes-refresh')).toHaveAttribute('title', '刷新');
  await expect(section.getByTestId('nodes-count')).toBeVisible();
  await expect(section.getByTestId('nodes-count')).toContainText('在线');
  await expect(section.getByTestId('nodes-count')).not.toContainText('个 agent');
  await expect(page.getByTestId('settings-link-nodes')).toContainText('节点');
  // The auto-started local node is online on a fresh hub.
  await expect(section.getByTestId('node-row').first()).toBeVisible({ timeout: 15_000 });

  // Join a second (headless, offline) node through the real API.
  const issued = await apiFetch(hub, '/api/v1/nodes/join-token', { method: 'POST', body: '{}' });
  expect(issued.status).toBe(200);
  const token = issued.body.data.token;
  expect(token).toMatch(/^agn_/);
  const joined = await apiFetch(hub, '/api/v1/nodes/join', {
    method: 'POST',
    body: JSON.stringify({
      token,
      name: nodeName,
      version: 'e2e',
      platform: 'linux',
      arch: 'amd64',
      capabilities: { runtimes: [{ id: 'dsh', version: '0.2.2' }] },
    }),
  });
  expect(joined.status).toBe(200);

  await section.getByTestId('nodes-refresh').click();
  const node = (await nodesOf(hub)).find((n) => n.name === nodeName);
  expect(node?.id).toBeTruthy();
  const nodeId = node.id;
  const row = section.locator(`[data-testid="node-row"][data-node-id="${nodeId}"]`);
  await expect(row).toBeVisible({ timeout: 10_000 });
  // Scope the status assertion to the row (T5 removed the status legend).
  await expect(row.getByTestId('node-status')).toContainText('离线');

  // Join dialog displays the real one-time token + command.
  await section.getByTestId('nodes-add').click();
  const dialog = page.getByTestId('node-join-dialog');
  await expect(dialog).toBeVisible();
  await expect(dialog.getByTestId('node-join-token')).toContainText('agn_');
  await expect(dialog.getByTestId('node-join-command')).toContainText('ag node join --hub');
  await dialog.getByTestId('node-join-close').click();
  await expect(dialog).toBeHidden();

  // Inline rename.
  await row.getByTestId('node-rename').click();
  await expect(row.getByTestId('node-rename-input')).toBeVisible();
  await row.getByTestId('node-rename-input').fill(renamed);
  await row.getByTestId('node-rename-save').click();
  await expect(row.getByTestId('node-name')).toHaveText(renamed, { timeout: 15_000 });
  await expect
    .poll(async () => (await nodesOf(hub)).find((n) => n.id === nodeId)?.name, { timeout: 10_000 })
    .toBe(renamed);

  // Revoke with the global confirm dialog; the node moves to the revoked list.
  await row.getByTestId('node-revoke').click();
  await expect(page.getByTestId('confirm-dialog')).toBeVisible();
  await page.getByTestId('node-revoke-confirm').click();
  await expect(section.locator(`[data-testid="node-row"][data-node-id="${nodeId}"]`)).toHaveCount(0, {
    timeout: 15_000,
  });
  await expect(page.locator(`[data-testid="node-revoked-row"][data-node-id="${nodeId}"]`)).toBeVisible();
  expect((await nodesOf(hub)).find((n) => n.id === nodeId)?.status).toBe('revoked');
});
