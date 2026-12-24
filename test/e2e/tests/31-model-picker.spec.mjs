import { test, expect } from '@playwright/test';
import { openShell } from '../helpers.mjs';

// Model picker (contract v1): CreateLeaderDialog loads model candidates from
// the selected node's capabilities (probe = 节点实测, catalog = 候选), searches
// and submits the raw model id, clears the value on node/runtime switch,
// keeps default + custom entry, and retries a failed probe through the
// explicit POST /nodes/{id}/models/refresh endpoint.
//
// The shared E2E hub's real local node reports no model lists (backend probe
// lands separately), so these specs stub the nodes endpoints at the browser
// boundary with contract-v1 payloads and capture the POST /agents body the
// dialog submits. Hub/API behaviour itself is covered by the Go suites.

function opencodeProbe(models) {
  return { id: 'opencode', version: '1.0.0', models, modelsSource: 'probe', modelsStatus: 'ok', modelsFetchedAt: '2026-12-24T08:30:00Z' };
}

function claudeCatalog() {
  return { id: 'claude', version: '2.0.0', models: ['sonnet', 'opus', 'haiku'], modelsSource: 'catalog', modelsStatus: 'ok' };
}

function fakeUnsupported() {
  return { id: 'fake', models: [], modelsSource: 'none', modelsStatus: 'unsupported' };
}

function stubNode(id, name, runtimes) {
  return {
    id,
    name,
    status: 'online',
    version: '1.2.0',
    platform: 'linux',
    arch: 'amd64',
    compatible: true,
    capabilities: { modelsRefresh: true, runtimes },
  };
}

const nodeA = () => stubNode('node-a', 'Model Node A', [
  opencodeProbe(['opencode-go/hy4-flash', 'opencode-go/deepseek-v4.1-flash-free']),
  claudeCatalog(),
]);

const nodeB = () => stubNode('node-b', 'Model Node B', [
  opencodeProbe(['other/model-x']),
  fakeUnsupported(),
]);

const failingNodeA = () => stubNode('node-a', 'Model Node A', [
  { id: 'opencode', models: [], modelsSource: 'probe', modelsStatus: 'error', modelsError: '探测超时（stub）' },
]);

function envelope(data) {
  return { status: 200, contentType: 'application/json', body: JSON.stringify({ ok: true, data }) };
}

function errorEnvelope(status, code, message) {
  return {
    status,
    contentType: 'application/json',
    body: JSON.stringify({ ok: false, error: { code, message, retryable: status >= 500 } }),
  };
}

// Installs the contract-v1 nodes stub + agent-create capture on this page.
// `state.refreshPlan` is a queue of 'offline' | 'ok' consumed per refresh call;
// a successful refresh swaps `state.nodes` to `state.refreshedNodes`.
async function installStubs(page, nodes) {
  const state = {
    nodes,
    refreshedNodes: null,
    refreshPlan: [],
    refreshCalls: [],
    createCalls: [],
  };

  await page.route('**/api/v1/nodes**', async (route) => {
    const request = route.request();
    const path = new URL(request.url()).pathname;
    if (path === '/api/v1/nodes' && request.method() === 'GET') {
      await route.fulfill(envelope({ nodes: state.nodes }));
      return;
    }
    if (/^\/api\/v1\/nodes\/[^/]+\/models\/refresh$/.test(path) && request.method() === 'POST') {
      state.refreshCalls.push(request.postDataJSON() || {});
      const step = state.refreshPlan.shift() || 'ok';
      if (step === 'offline') {
        await route.fulfill(errorEnvelope(503, 'NODE_OFFLINE', '节点离线，无法刷新模型列表'));
        return;
      }
      if (state.refreshedNodes) state.nodes = state.refreshedNodes;
      await route.fulfill(envelope({ node: state.nodes[0] }));
      return;
    }
    await route.continue();
  });

  await page.route('**/api/v1/agents/*/start', async (route) => {
    await route.fulfill(envelope({ agent: { id: 'leader-model-e2e', role: 'leader', status: 'idle' } }));
  });

  await page.route('**/api/v1/agents', async (route) => {
    const request = route.request();
    if (request.method() !== 'POST') {
      await route.continue();
      return;
    }
    const body = request.postDataJSON() || {};
    state.createCalls.push(body);
    await route.fulfill(envelope({
      agent: {
        id: 'leader-model-e2e',
        name: body.name || 'Model Leader',
        role: 'leader',
        runtime: body.runtime || 'opencode',
        ...(body.model ? { model: body.model } : {}),
        status: 'idle',
      },
      token: 'e2e-model-token',
      roomId: 'room-model-e2e',
    }));
  });

  return state;
}

async function openCreateDialog(page) {
  await openShell(page);
  await page.getByTestId('create-leader').click();
  const dialog = page.getByTestId('create-leader-dialog');
  await expect(dialog).toBeVisible({ timeout: 20_000 });
  await expect(page.getByTestId('dialog-node-select')).toBeVisible({ timeout: 15_000 });
  return dialog;
}

async function expectCreateCall(state, index, expected) {
  await expect.poll(() => state.createCalls[index] || null, { timeout: 15_000 }).not.toBeNull();
  expect(state.createCalls[index]).toMatchObject(expected);
}

test('model picker: search hy4 selects HY4 Flash (probe) and submits opencode-go/hy4-flash', async ({ page }) => {
  const state = await installStubs(page, [nodeA(), nodeB()]);
  await openCreateDialog(page);

  await page.getByTestId('model-search-input').fill('hy4');
  const row = page.locator('[data-testid="model-option"][data-model-id="opencode-go/hy4-flash"]');
  await expect(row).toBeVisible({ timeout: 15_000 });
  await expect(row).toContainText('HY4 Flash');
  await expect(row).toContainText('节点实测');
  await row.click();

  const chip = page.getByTestId('model-selected');
  await expect(chip).toBeVisible();
  await expect(chip).toContainText('HY4 Flash');
  await expect(chip).toContainText('opencode-go/hy4-flash');

  await page.getByTestId('dialog-submit').click();
  await expectCreateCall(state, 0, { role: 'leader', runtime: 'opencode', model: 'opencode-go/hy4-flash', nodeId: 'node-a' });
});

test('model picker: switching runtime clears the model; Claude Sonnet submits as catalog candidate', async ({ page }) => {
  const state = await installStubs(page, [nodeA(), nodeB()]);
  await openCreateDialog(page);

  await page.getByTestId('model-search-input').fill('hy4');
  await page.locator('[data-testid="model-option"][data-model-id="opencode-go/hy4-flash"]').click();
  await expect(page.getByTestId('model-selected')).toBeVisible();

  await page.getByTestId('dialog-runtime-select').selectOption('claude');
  await expect(page.getByTestId('model-selected')).toHaveCount(0);

  await page.getByTestId('model-search-input').fill('sonnet');
  const row = page.locator('[data-testid="model-option"][data-model-id="sonnet"]');
  await expect(row).toBeVisible();
  await expect(row).toContainText('候选');
  await row.click();

  await page.getByTestId('dialog-submit').click();
  await expectCreateCall(state, 0, { runtime: 'claude', model: 'sonnet', nodeId: 'node-a' });
});

test('model picker: switching node clears the model; default row submits no model', async ({ page }) => {
  const state = await installStubs(page, [nodeA(), nodeB()]);
  await openCreateDialog(page);

  await page.getByTestId('model-search-input').fill('hy4');
  await page.locator('[data-testid="model-option"][data-model-id="opencode-go/hy4-flash"]').click();
  await expect(page.getByTestId('model-selected')).toBeVisible();

  await page.getByTestId('dialog-node-select').selectOption('node-b');
  await expect(page.getByTestId('model-selected')).toHaveCount(0);

  await page.getByTestId('model-option-default').click();
  await page.getByTestId('dialog-submit').click();
  await expectCreateCall(state, 0, { runtime: 'opencode', nodeId: 'node-b' });
  expect(state.createCalls[0]?.model).toBeUndefined();
});

test('model picker: unsupported runtime keeps default + custom text entry', async ({ page }) => {
  const state = await installStubs(page, [nodeB()]);
  await openCreateDialog(page);

  await page.getByTestId('dialog-runtime-select').selectOption('fake');
  const input = page.getByTestId('dialog-model-input');
  await expect(input).toBeVisible({ timeout: 15_000 });
  await expect(page.getByTestId('create-leader-dialog')).toContainText('暂不支持自动获取模型列表');
  await input.fill('acme/custom-1');

  await page.getByTestId('dialog-submit').click();
  await expectCreateCall(state, 0, { runtime: 'fake', model: 'acme/custom-1', nodeId: 'node-b' });
});

test('model picker: probe failure shows error + retry; offline refresh keeps it, successful refresh recovers', async ({ page }) => {
  const state = await installStubs(page, [failingNodeA()]);
  state.refreshPlan = ['offline', 'ok'];
  state.refreshedNodes = [nodeA()];
  await openCreateDialog(page);

  const error = page.getByTestId('model-fetch-error');
  await expect(error).toBeVisible({ timeout: 15_000 });
  await expect(error).toContainText('探测超时');
  await expect(page.getByTestId('dialog-model-input')).toBeVisible();

  await page.getByTestId('model-retry').click();
  await expect.poll(() => state.refreshCalls.length, { timeout: 15_000 }).toBe(1);
  expect(state.refreshCalls[0]).toEqual({ runtime: 'opencode' });
  await expect(page.getByTestId('model-fetch-error')).toBeVisible();
  await expect(page.getByTestId('model-retry')).toBeEnabled();

  await page.getByTestId('model-retry').click();
  await expect.poll(() => state.refreshCalls.length, { timeout: 15_000 }).toBe(2);
  await expect(page.getByTestId('model-fetch-error')).toHaveCount(0, { timeout: 15_000 });
  await expect(page.getByTestId('model-search-input')).toBeVisible();

  await page.getByTestId('model-search-input').fill('hy4');
  await expect(page.locator('[data-testid="model-option"][data-model-id="opencode-go/hy4-flash"]')).toBeVisible();
});

test('model picker: 390px viewport keeps the dialog and picker inside the screen', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const state = await installStubs(page, [nodeA(), nodeB()]);
  const dialog = await openCreateDialog(page);

  await page.getByTestId('model-search-input').fill('hy4');
  await page.locator('[data-testid="model-option"][data-model-id="opencode-go/hy4-flash"]').click();
  await expect(page.getByTestId('model-selected')).toBeVisible();

  const metrics = await dialog.evaluate((el) => {
    const rect = el.getBoundingClientRect();
    const picker = el.querySelector('[data-testid="model-picker"]')?.getBoundingClientRect();
    const search = el.querySelector('[data-testid="model-search-input"]')?.getBoundingClientRect();
    return {
      innerWidth: window.innerWidth,
      dialogLeft: rect.left,
      dialogRight: rect.right,
      pickerLeft: picker?.left ?? -1,
      pickerRight: picker?.right ?? -1,
      searchRight: search?.right ?? -1,
      dialogScrollOverflow: el.scrollWidth - el.clientWidth,
    };
  });
  expect(metrics.innerWidth).toBe(390);
  expect(metrics.dialogLeft).toBeGreaterThanOrEqual(0);
  expect(metrics.dialogRight).toBeLessThanOrEqual(391);
  expect(metrics.pickerLeft).toBeGreaterThanOrEqual(0);
  expect(metrics.pickerRight).toBeLessThanOrEqual(391);
  expect(metrics.searchRight).toBeLessThanOrEqual(391);
  expect(metrics.dialogScrollOverflow).toBeLessThanOrEqual(1);

  // The narrowed layout still submits the picked raw model id.
  await page.getByTestId('dialog-submit').click();
  await expectCreateCall(state, 0, { runtime: 'opencode', model: 'opencode-go/hy4-flash', nodeId: 'node-a' });
});
