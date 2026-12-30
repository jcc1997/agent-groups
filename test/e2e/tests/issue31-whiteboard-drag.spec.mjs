import fs from 'node:fs';
import path from 'node:path';
import { test, expect } from '@playwright/test';
import {
  apiFetch,
  createProjectApi,
  hideCosChat,
  mcpTool,
  openApp,
  sleep,
  startIsolatedHub,
  uid,
} from '../helpers.mjs';

// Issue #31 / feedback #217: the whiteboard block handler must actually drag.
//
// One throwaway isolated Hub + embedded SPA hosts a 5-node board in a
// 1440×900 viewport. The test presses the real pointer on the left handler,
// drags the last block before the first one, checks the lifted block + drop
// line during the drag, releases and asserts:
//   - DOM order changed,
//   - the server projection and the on-disk .board.jsonl hold the new order,
//   - no node/text was lost, and the order survives a page reload,
//   - dropping in place and Escape-cancel do not write anything.

const OUT_DIR =
  process.env.ISSUE31_OUT_DIR ||
  '/Users/jinchao.chen/.agent-groups-workspace/perceptive-monica/deliverables/issue-31';
const BOARD_PATH = 'prd.board.jsonl';

function nodeLocator(page, id) {
  return page.locator(`[data-testid="board-node"][data-node-id="${id}"]`);
}

function unwrapToolResult(result) {
  if (result && typeof result === 'object' && result.tmpDir && result.file) {
    return JSON.parse(fs.readFileSync(path.join(result.tmpDir, result.file), 'utf8'));
  }
  return result;
}

async function ensureOnboarding(hub) {
  const meta = await apiFetch(hub, '/api/v1/meta');
  if (meta.body?.data?.onboardingCompleted === true) return;
  const existingCos = await apiFetch(hub, '/api/v1/cos');
  if (existingCos.status === 404) {
    const createdCos = await apiFetch(hub, '/api/v1/cos', {
      method: 'POST',
      body: JSON.stringify({ runtime: 'fake', name: 'E2E CoS' }),
    });
    if (createdCos.status !== 200 && createdCos.status !== 409) {
      throw new Error(`create cos failed: HTTP ${createdCos.status} ${JSON.stringify(createdCos.body)}`);
    }
  }
  const patched = await apiFetch(hub, '/api/v1/settings', {
    method: 'PATCH',
    body: JSON.stringify({ onboarding: { completed: true }, autogit: { enabled: true } }),
  });
  if (patched.status !== 200) {
    throw new Error(`complete onboarding failed: HTTP ${patched.status} ${JSON.stringify(patched.body)}`);
  }
  for (let i = 0; i < 20; i += 1) {
    const next = await apiFetch(hub, '/api/v1/meta');
    if (next.body?.data?.onboardingCompleted === true) return;
    await sleep(250);
  }
  throw new Error('onboardingCompleted did not become true');
}

async function createLeaderToken(hub) {
  const created = await apiFetch(hub, '/api/v1/agents', {
    method: 'POST',
    body: JSON.stringify({ role: 'leader', runtime: 'fake', name: uid('issue31 drag leader') }),
  });
  if (created.status !== 200) {
    throw new Error(`create leader failed: HTTP ${created.status} ${JSON.stringify(created.body)}`);
  }
  const token = created.body?.data?.token || '';
  if (!token) throw new Error(`create leader response missing token: ${JSON.stringify(created.body)}`);
  return token;
}

function diskBoardIds(hub, projectId) {
  const file = path.join(hub.dataDir, 'projects', projectId, 'knowledge', BOARD_PATH);
  return fs
    .readFileSync(file, 'utf8')
    .split('\n')
    .filter((line) => line.trim() !== '')
    .map((line) => JSON.parse(line).id);
}

async function apiBoardIds(hub, projectId) {
  const res = await apiFetch(
    hub,
    `/api/v1/projects/${encodeURIComponent(projectId)}/board?path=${encodeURIComponent(BOARD_PATH)}`,
  );
  expect(res.status, JSON.stringify(res.body)).toBe(200);
  return res.body.data;
}

test('issue31 whiteboard drag: real pointer drag reorders nodes, persists to .board.jsonl, and survives reload', async ({ page }) => {
  test.setTimeout(180_000);
  fs.mkdirSync(OUT_DIR, { recursive: true });
  const iso = await startIsolatedHub();
  const hub = iso.hub;
  try {
    await ensureOnboarding(hub);
    const leaderToken = await createLeaderToken(hub);
    const project = await createProjectApi(hub, uid('issue31 drag'));

    const texts = [
      '# 目标',
      '记账本断网时也能记一笔，联网后自动同步。',
      '## 待定',
      '同步冲突时以哪边为准？建议以最后修改时间为准。',
      '## 关键流程',
    ];
    const edited = unwrapToolResult(
      await mcpTool(hub, leaderToken, 'board_edit', {
        projectId: project.id,
        path: BOARD_PATH,
        ops: texts.map((text) => ({ op: 'insert', type: 'markdown', text })),
      }),
    );
    const ids = edited.changed.map((c) => c.id);
    expect(ids).toHaveLength(texts.length);

    await openApp(page, { hub, path: `/projects/${project.id}/docs/${BOARD_PATH}` });
    await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
    await expect(page.getByTestId('docs-panel')).toBeVisible({ timeout: 25_000 });
    await expect(page.locator('[data-testid="board-node"]')).toHaveCount(texts.length, { timeout: 20_000 });
    await hideCosChat(page);
    await page.mouse.move(12, 12);

    const opsPosts = [];
    page.on('request', (req) => {
      if (req.method() === 'POST' && req.url().includes('/board/ops')) opsPosts.push(req);
    });
    const domOrder = () =>
      page
        .locator('[data-testid="board-node"]')
        .evaluateAll((els) => els.map((el) => el.dataset.nodeId));

    /* ---------------- drag the last node before the first node ---------------- */
    const sourceId = ids[4];
    const firstId = ids[0];
    const expectedOrder = [sourceId, ids[0], ids[1], ids[2], ids[3]];

    const srcNode = nodeLocator(page, sourceId);
    await srcNode.scrollIntoViewIfNeeded();
    await srcNode.hover();
    const tools = page.getByTestId('board-node-tools');
    await expect(tools).toHaveAttribute('data-node-id', sourceId);
    const handler = tools.getByTestId('board-node-handler');
    const hb = await handler.boundingBox();
    expect(hb, 'handler bounding box').toBeTruthy();

    const startX = hb.x + hb.width / 2;
    const startY = hb.y + hb.height / 2;
    await page.mouse.move(startX, startY);
    await page.mouse.down();
    // First small move crosses the 4px drag threshold and lifts the block.
    await page.mouse.move(startX, startY - 8);

    const firstBox = await nodeLocator(page, firstId).boundingBox();
    expect(firstBox, 'first node box').toBeTruthy();
    const targetX = firstBox.x + Math.min(240, firstBox.width * 0.5);
    const targetY = firstBox.y + firstBox.height * 0.25;
    const steps = 12;
    for (let i = 1; i <= steps; i += 1) {
      await page.mouse.move(
        startX + ((targetX - startX) * i) / steps,
        startY - 8 + ((targetY - (startY - 8)) * i) / steps,
      );
    }

    // Mid-drag feedback: lifted source block, floating ghost, drop line before target.
    await expect(nodeLocator(page, sourceId), 'source block is lifted').toHaveClass(/is-dragging/);
    await expect(page.locator('.docs-board-drag-ghost'), 'floating drag ghost').toBeVisible();
    await expect(page.locator('.docs-board-drag-ghost')).toContainText('关键流程');
    await expect(nodeLocator(page, firstId), 'drop line before target').toHaveAttribute(
      'data-drop-position',
      'before',
    );
    await expect(nodeLocator(page, firstId)).toHaveClass(/is-drop-before/);
    // The hover toolbar stays pinned to the dragged block, not the target row.
    await expect(tools, 'toolbar stays on dragged block').toHaveAttribute('data-node-id', sourceId);
    await page.screenshot({ path: path.join(OUT_DIR, '31-drag.png') });

    await page.mouse.up();
    await expect.poll(domOrder, { timeout: 20_000 }).toEqual(expectedOrder);
    expect(opsPosts.length, 'exactly one board move op written').toBe(1);

    const apiBoard = await apiBoardIds(hub, project.id);
    expect(apiBoard.nodes.map((n) => n.id), 'server projection order').toEqual(expectedOrder);
    expect(apiBoard.nodes.map((n) => n.text), 'node texts preserved').toEqual([
      texts[4],
      texts[0],
      texts[1],
      texts[2],
      texts[3],
    ]);
    expect(diskBoardIds(hub, project.id), '.board.jsonl order').toEqual(expectedOrder);
    await page.screenshot({ path: path.join(OUT_DIR, '31-after.png') });

    /* ---------------- reload keeps the new order ---------------- */
    await page.reload({ waitUntil: 'domcontentloaded' });
    await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
    await expect(page.locator('[data-testid="board-node"]')).toHaveCount(texts.length, { timeout: 20_000 });
    await hideCosChat(page);
    await expect.poll(domOrder, { timeout: 20_000 }).toEqual(expectedOrder);
    await page.screenshot({ path: path.join(OUT_DIR, '31-reload.png') });

    /* ---------------- dropping in place is a no-op ---------------- */
    await page.mouse.move(12, 12);
    const firstNow = nodeLocator(page, sourceId);
    await firstNow.hover();
    await expect(tools).toHaveAttribute('data-node-id', sourceId);
    const hb2 = await tools.getByTestId('board-node-handler').boundingBox();
    expect(hb2).toBeTruthy();
    const sx2 = hb2.x + hb2.width / 2;
    const sy2 = hb2.y + hb2.height / 2;
    await page.mouse.move(sx2, sy2);
    await page.mouse.down();
    await page.mouse.move(sx2, sy2 + 8);
    await expect(firstNow).toHaveClass(/is-dragging/);
    const ownBox = await firstNow.boundingBox();
    await page.mouse.move(ownBox.x + Math.min(200, ownBox.width * 0.5), ownBox.y + ownBox.height / 2);
    await page.mouse.up();
    await sleep(300);
    expect(opsPosts.length, 'drop in place does not write').toBe(1);
    expect(await domOrder(), 'order unchanged after in-place drop').toEqual(expectedOrder);

    /* ---------------- Escape cancels the drag ---------------- */
    await page.mouse.move(12, 12);
    await firstNow.hover();
    await expect(tools).toHaveAttribute('data-node-id', sourceId);
    const hb3 = await tools.getByTestId('board-node-handler').boundingBox();
    expect(hb3).toBeTruthy();
    const sx3 = hb3.x + hb3.width / 2;
    const sy3 = hb3.y + hb3.height / 2;
    await page.mouse.move(sx3, sy3);
    await page.mouse.down();
    await page.mouse.move(sx3 + 6, sy3 + 30);
    await expect(firstNow).toHaveClass(/is-dragging/);
    await page.keyboard.press('Escape');
    await expect(firstNow).not.toHaveClass(/is-dragging/);
    await expect(page.locator('.docs-board-drag-ghost')).toBeHidden();
    await page.mouse.up();
    await sleep(300);
    expect(opsPosts.length, 'Escape cancels without writing').toBe(1);
    expect(await domOrder(), 'order unchanged after cancel').toEqual(expectedOrder);
    expect(diskBoardIds(hub, project.id)).toEqual(expectedOrder);
  } finally {
    await iso.stop();
  }
});
