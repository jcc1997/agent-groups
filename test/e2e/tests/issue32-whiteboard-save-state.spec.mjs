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

// Issue #32 / feedback #218: after a whiteboard edit the docs header must show
// a saving/saved status (and a failed state when the save fails).
//
// One throwaway isolated Hub + embedded SPA hosts a 3-node board. A Playwright
// route holds the board-op POST open so the "保存中…" state is observable, then
// lets it through for "已保存". A second edit gets a 500 to prove the failure
// state, then the inline retry succeeds. Screenshots are written to
// deliverables/issue-32/.

const OUT_DIR =
  process.env.ISSUE32_OUT_DIR ||
  '/Users/jinchao.chen/.agent-groups-workspace/perceptive-monica/deliverables/issue-32';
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
    body: JSON.stringify({ role: 'leader', runtime: 'fake', name: uid('issue32 save leader') }),
  });
  if (created.status !== 200) {
    throw new Error(`create leader failed: HTTP ${created.status} ${JSON.stringify(created.body)}`);
  }
  const token = created.body?.data?.token || '';
  if (!token) throw new Error(`create leader response missing token: ${JSON.stringify(created.body)}`);
  return token;
}

test('issue32 whiteboard save state: 保存中… → 已保存, failure state, retry, and no idle flicker', async ({ page }) => {
  test.setTimeout(180_000);
  fs.mkdirSync(OUT_DIR, { recursive: true });
  const iso = await startIsolatedHub();
  const hub = iso.hub;
  try {
    await ensureOnboarding(hub);
    const leaderToken = await createLeaderToken(hub);
    const project = await createProjectApi(hub, uid('issue32 save'));

    const texts = ['# 目标', '记账本断网时也能记一笔，联网后自动同步。', '## 待定'];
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

    const saveState = page.getByTestId('docs-save-state');
    // No save action has happened yet: no status is shown (no idle flicker).
    await expect(saveState).toHaveCount(0);
    // The status must be actually visible at the top (not covered by the TOC).
    const notOccluded = () =>
      saveState.evaluate((el) => {
        const r = el.getBoundingClientRect();
        if (!r.width || !r.height) return false;
        const top = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
        return Boolean(top) && (top === el || el.contains(top));
      });

    // Hold the board-op POST so "保存中…" is observable, or fail it on demand.
    let mode = 'delay';
    await page.route('**/board/ops', async (route) => {
      if (mode === 'fail') {
        await route.fulfill({
          status: 500,
          contentType: 'application/json',
          body: JSON.stringify({ ok: false, error: { code: 'INTERNAL', message: '模拟保存失败' } }),
        });
        return;
      }
      if (mode === 'delay') await sleep(1200);
      await route.continue();
    });

    const target = nodeLocator(page, ids[1]);
    const editNodeText = async (text) => {
      await target.scrollIntoViewIfNeeded();
      await target.click();
      const editor = target.getByTestId('board-node-editor');
      await expect(editor).toBeVisible({ timeout: 10_000 });
      await editor.click();
      await page.keyboard.press('ControlOrMeta+A');
      await page.keyboard.press('Backspace');
      await page.keyboard.type(text);
      // Ctrl/Cmd+Enter flushes the draft and fires the board op.
      await page.keyboard.press('ControlOrMeta+Enter');
    };

    /* ---------------- saving → saved ---------------- */
    await editNodeText('更新后的正文一');
    await expect(saveState, 'saving state while POST is in flight').toHaveAttribute(
      'data-save-state',
      'saving',
    );
    await expect(saveState).toContainText('保存中…');
    await expect(saveState).toBeVisible();
    expect(await notOccluded(), 'saving state is not covered').toBe(true);
    await page.screenshot({ path: path.join(OUT_DIR, '32-saving.png') });

    await expect(saveState, 'saved state after the op lands').toHaveAttribute(
      'data-save-state',
      'saved',
      { timeout: 15_000 },
    );
    await expect(saveState).toContainText('已保存');
    expect(await notOccluded(), 'saved state is not covered').toBe(true);
    await expect(target).toContainText('更新后的正文一');
    await page.screenshot({ path: path.join(OUT_DIR, '32-saved.png') });

    /* ---------------- failure state + retry ---------------- */
    mode = 'fail';
    await editNodeText('更新后的正文二');
    await expect(saveState, 'failure state').toHaveAttribute('data-save-state', 'error');
    await expect(saveState).toContainText('保存失败');
    await expect(saveState).toHaveAttribute('title', /模拟保存失败/);
    await page.screenshot({ path: path.join(OUT_DIR, '32-error.png') });

    // Retry from the inline error: the next save succeeds and flips back to 已保存.
    mode = 'delay';
    await target.getByTestId('board-node-retry').click();
    await expect(saveState).toHaveAttribute('data-save-state', 'saving');
    await expect(saveState).toHaveAttribute('data-save-state', 'saved', { timeout: 15_000 });
    await expect(saveState).toContainText('已保存');

    /* ---------------- reload: no stale status without a save ---------------- */
    await page.reload({ waitUntil: 'domcontentloaded' });
    await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
    await expect(page.locator('[data-testid="board-node"]')).toHaveCount(texts.length, { timeout: 20_000 });
    await expect(page.getByTestId('docs-save-state')).toHaveCount(0);
  } finally {
    await iso.stop();
  }
});
