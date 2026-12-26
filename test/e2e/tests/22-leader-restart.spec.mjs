import { test, expect } from '@playwright/test';
import { apiFetch, createLeaderApi, hubState, openShell, uid, waitUntilApi } from '../helpers.mjs';

// Leader settings restart: the config page exposes 重启 behind the shared
// confirm dialog (cancel never calls the API), warns when unsaved edits would
// be discarded, restarts through the real hub API while preserving the session,
// reports real failures inline, and explains archived leaders.
//
// The boss recovery path (Leader status `error`) uses the same config action;
// the e2e fake runtime starts leaders idle, so these tests assert the real
// stop → start result (idle, same sessionId) and the actual 409 for archived.

async function agentDetail(hub, agentId) {
  const res = await apiFetch(hub, `/api/v1/agents/${encodeURIComponent(agentId)}`);
  expect(res.status).toBe(200);
  return res.body.data;
}

// StartAgent returns once the runtime acknowledged spawn; the session id is
// persisted from the spawn/ready event slightly later. Wait for the settled
// detail instead of racing it.
async function readyLeaderDetail(hub, agentId) {
  return waitUntilApi(async () => {
    const detail = await agentDetail(hub, agentId);
    return detail.agent.status === 'idle' && detail.agent.sessionId ? detail : null;
  }, { timeout: 15_000, message: 'leader idle with a session id' });
}

// After restart the session must come back with the same id.
async function restartedLeaderDetail(hub, agentId, sessionId) {
  return waitUntilApi(async () => {
    const detail = await agentDetail(hub, agentId);
    return detail.agent.status === 'idle' && detail.agent.sessionId === sessionId ? detail : null;
  }, { timeout: 15_000, message: 'restarted leader idle with the same session id' });
}

function isRestartResponse(agentId) {
  return (response) =>
    response.request().method() === 'POST' &&
    new URL(response.url()).pathname === `/api/v1/agents/${agentId}/restart`;
}

test('Leader settings restart confirms first, warns on unsaved edits, preserves session and reflects idle', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('重启 Leader') });
  const leaderId = leader.agentId;

  const before = await readyLeaderDetail(hub, leaderId);
  expect(before.agent.status).toBe('idle');
  expect(before.agent.sessionId).toBeTruthy();

  await openShell(page, { path: `/leaders/${leaderId}/config` });
  const config = page.getByTestId('leader-config-panel');
  await expect(config).toBeVisible({ timeout: 20_000 });
  const restart = config.getByTestId('config-restart');
  await expect(restart).toBeVisible();
  await expect(restart).toHaveText('');
  await expect(restart).toHaveAttribute('aria-label', '重启 Leader');
  await expect(restart).toHaveAttribute('title', /重启 Leader/);
  await expect(restart.locator('svg')).toBeVisible();
  await expect(restart).toBeEnabled({ timeout: 15_000 });
  await expect(config.getByTestId('config-cancel')).toHaveCount(0);
  await expect(config.getByTestId('config-back')).toBeVisible();
  await expect(config.getByTestId('config-save')).toBeVisible();
  await expect(config.getByTestId('config-save')).toHaveAttribute('aria-label', '保存配置');
  await expect(config.getByTestId('config-agent-status')).toHaveText('空闲');

  // Track the real restart endpoint so cancel can be proven side-effect-free.
  const restartRequests = [];
  page.on('request', (request) => {
    if (request.method() === 'POST' && new URL(request.url()).pathname === `/api/v1/agents/${leaderId}/restart`) {
      restartRequests.push(request.url());
    }
  });
  const dialog = page.getByTestId('confirm-dialog');

  // Clean editor: base confirmation copy; cancel does nothing at all.
  await restart.click();
  await expect(dialog).toBeVisible();
  await expect(dialog).toContainText('重启 Leader？');
  await expect(dialog).toContainText('中断正在进行的回复');
  await expect(dialog).toContainText('会话、工作区与知识库会保留');
  await expect(dialog).not.toContainText('未保存');
  await expect(page.getByTestId('config-restart-confirm')).toHaveText('重启');
  await expect(page.getByTestId('config-restart-cancel')).toHaveText('取消');
  await page.getByTestId('config-restart-cancel').click();
  await expect(dialog).toHaveCount(0);
  expect(restartRequests).toEqual([]);
  const afterCancel = await agentDetail(hub, leaderId);
  expect(afterCancel.agent.status).toBe('idle');
  expect(afterCancel.agent.sessionId).toBe(before.agent.sessionId);

  // Dirty editor: the dialog warns that unsaved edits will be discarded; cancel
  // leaves both the edits and the running Leader untouched.
  const promptInput = config.getByTestId('config-prompt-input');
  const originalPrompt = await promptInput.inputValue();
  const editedPrompt = `${originalPrompt}\n未保存的重启前修改 ${Date.now()}`;
  await promptInput.fill(editedPrompt);
  await expect(config.getByTestId('config-dirty')).toBeVisible();
  await restart.click();
  await expect(dialog).toBeVisible();
  await expect(dialog).toContainText('中断正在进行的回复');
  await expect(dialog).toContainText('未保存');
  await expect(dialog).toContainText('丢弃');
  await page.getByTestId('config-restart-cancel').click();
  await expect(dialog).toHaveCount(0);
  await expect(config.getByTestId('config-dirty')).toBeVisible();
  await expect(promptInput).toHaveValue(editedPrompt);
  expect(restartRequests).toEqual([]);
  // Restore the clean state before confirming the real restart.
  await promptInput.fill(originalPrompt);
  await expect(config.getByTestId('config-dirty')).toHaveCount(0);

  await restart.click();
  await expect(dialog).toBeVisible();
  const responsePromise = page.waitForResponse(isRestartResponse(leaderId));
  await page.getByTestId('config-restart-confirm').click();
  const response = await responsePromise;
  expect(response.status()).toBe(200);
  await expect(dialog).toHaveCount(0);

  // Success is shown inline and via toast; loading stops; the refreshed status
  // is reflected in the page (idle, not stale).
  await expect(config.getByTestId('config-feedback')).toContainText('Leader 已重启；会话与工作区保留。');
  await expect(page.locator('[data-testid="toast"]').filter({ hasText: 'Leader 已重启' })).toBeVisible();
  await expect(config.getByTestId('config-agent-status')).toHaveText('空闲');
  await expect(config.getByTestId('config-restart')).toBeEnabled({ timeout: 20_000 });
  await expect(config.getByTestId('config-dirty')).toHaveCount(0);
  await expect(promptInput).toHaveValue(originalPrompt);
  expect(restartRequests.length).toBe(1);

  // Persisted result: idle again with the very same session id (session kept).
  const after = await restartedLeaderDetail(hub, leaderId, before.agent.sessionId);
  expect(after.agent.status).toBe('idle');
  expect(after.agent.sessionId).toBe(before.agent.sessionId);
  expect(after.agent.sessionId).toBeTruthy();
});

test('Leader settings restart stays available when the Leader status is error', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('异常恢复 Leader') });
  const leaderId = leader.agentId;
  const before = await readyLeaderDetail(hub, leaderId);
  expect(before.agent.status).toBe('idle');
  expect(before.agent.sessionId).toBeTruthy();

  // The e2e fake runtime cannot fail a turn on demand, so project the real
  // detail response once with status=error to exercise the recovery UI. The
  // restart POST and the refreshed detail afterwards are real hub responses.
  let projectedError = false;
  await page.route(`**/api/v1/agents/${leaderId}`, async (route) => {
    if (route.request().method() !== 'GET' || projectedError) {
      await route.continue();
      return;
    }
    const response = await route.fetch();
    const body = await response.json();
    projectedError = true;
    if (body?.data?.agent) body.data.agent.status = 'error';
    await route.fulfill({ response, json: body });
  });

  await openShell(page, { path: `/leaders/${leaderId}/config` });
  const config = page.getByTestId('leader-config-panel');
  await expect(config).toBeVisible({ timeout: 20_000 });
  const restart = config.getByTestId('config-restart');
  // An error status must not block the recovery action.
  await expect(config.getByTestId('config-agent-status')).toHaveText('异常', { timeout: 15_000 });
  await expect(restart).toBeVisible();
  await expect(restart).toBeEnabled();
  await expect(config.getByTestId('config-restart-archived-note')).toHaveCount(0);

  await restart.click();
  const dialog = page.getByTestId('confirm-dialog');
  await expect(dialog).toBeVisible();
  await expect(dialog).toContainText('重启 Leader？');
  const responsePromise = page.waitForResponse(isRestartResponse(leaderId));
  await page.getByTestId('config-restart-confirm').click();
  const response = await responsePromise;
  expect(response.status()).toBe(200);
  await expect(dialog).toHaveCount(0);

  // Recovery completes and the refreshed status (idle) replaces the error.
  await expect(config.getByTestId('config-feedback')).toContainText('Leader 已重启；会话与工作区保留。');
  await expect(config.getByTestId('config-agent-status')).toHaveText('空闲');
  await expect(restart).toBeEnabled({ timeout: 20_000 });

  const after = await restartedLeaderDetail(hub, leaderId, before.agent.sessionId);
  expect(after.agent.status).toBe('idle');
  expect(after.agent.sessionId).toBe(before.agent.sessionId);
});

test('Leader settings restart surfaces a real failure and archived leaders are not restartable', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('归档 Leader') });
  const leaderId = leader.agentId;

  await openShell(page, { path: `/leaders/${leaderId}/config` });
  const config = page.getByTestId('leader-config-panel');
  await expect(config).toBeVisible({ timeout: 20_000 });
  const restart = config.getByTestId('config-restart');
  await expect(restart).toBeEnabled({ timeout: 15_000 });
  await expect(config.getByTestId('config-restart-archived-note')).toHaveCount(0);

  // The page still holds the pre-archive row; archive the Leader out-of-band.
  const archived = await apiFetch(hub, `/api/v1/agents/${encodeURIComponent(leaderId)}`, { method: 'DELETE' });
  expect(archived.status).toBe(200);

  // Confirming hits the real hub endpoint, which rejects archived agents (409).
  await restart.click();
  const dialog = page.getByTestId('confirm-dialog');
  await expect(dialog).toBeVisible();
  const responsePromise = page.waitForResponse(isRestartResponse(leaderId));
  await page.getByTestId('config-restart-confirm').click();
  const response = await responsePromise;
  expect(response.status()).toBe(409);
  await expect(dialog).toHaveCount(0);

  // Failure is reported inline with the real error and via an error toast;
  // loading stops and the dialog stays closed.
  const errorBox = config.getByTestId('config-error');
  await expect(errorBox).toBeVisible();
  await expect(errorBox).toContainText('重启失败：');
  await expect(errorBox).toContainText('archived');
  await expect(page.locator('[data-testid="toast"]').filter({ hasText: '重启失败' })).toBeVisible();
  await expect(restart).toBeEnabled({ timeout: 10_000 });

  // Reopening the archived Leader's config disables restart and explains why.
  await page.reload({ waitUntil: 'domcontentloaded' });
  await expect(config).toBeVisible({ timeout: 20_000 });
  await expect(config.getByTestId('config-restart')).toBeDisabled({ timeout: 15_000 });
  const archivedNote = config.getByTestId('config-restart-archived-note');
  await expect(archivedNote).toBeVisible();
  await expect(archivedNote).toContainText('已归档');
  await expect(archivedNote).toContainText('不可重启');
  await expect(config.getByTestId('config-agent-status')).toHaveText('已归档');
});

test('Leader settings restart works at phone width without horizontal overflow', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('移动端重启') });
  const leaderId = leader.agentId;

  await openShell(page, { path: `/leaders/${leaderId}/config` });
  const config = page.getByTestId('leader-config-panel');
  await expect(config).toBeVisible({ timeout: 20_000 });
  const restart = config.getByTestId('config-restart');
  await expect(restart).toBeVisible();
  await expect(restart).toBeEnabled({ timeout: 15_000 });

  // 返回 / 重启 / 保存 all stay inside the narrow viewport (no clipped action).
  for (const id of ['config-back', 'config-restart', 'config-save']) {
    const box = await config.getByTestId(id).boundingBox();
    expect(box, `${id} has a bounding box`).not.toBeNull();
    expect(box.x, `${id} left edge`).toBeGreaterThanOrEqual(0);
    expect(box.x + box.width, `${id} right edge`).toBeLessThanOrEqual(390);
    expect(box.y, `${id} top edge`).toBeGreaterThanOrEqual(0);
    expect(box.y + box.height, `${id} bottom edge`).toBeLessThanOrEqual(844);
  }

  // The shared confirm dialog and its actions also fit, and a real restart
  // completes on the phone-width layout.
  await restart.click();
  const dialog = page.getByTestId('confirm-dialog');
  await expect(dialog).toBeVisible();
  const confirmBox = await page.getByTestId('config-restart-confirm').boundingBox();
  expect(confirmBox).not.toBeNull();
  expect(confirmBox.x).toBeGreaterThanOrEqual(0);
  expect(confirmBox.x + confirmBox.width).toBeLessThanOrEqual(390);
  const responsePromise = page.waitForResponse(isRestartResponse(leaderId));
  await page.getByTestId('config-restart-confirm').click();
  const response = await responsePromise;
  expect(response.status()).toBe(200);
  await expect(dialog).toHaveCount(0);
  await expect(config.getByTestId('config-feedback')).toContainText('Leader 已重启');
  await expect(config.getByTestId('config-restart')).toBeEnabled({ timeout: 20_000 });

  const after = await agentDetail(hub, leaderId);
  expect(after.agent.status).toBe('idle');
});
