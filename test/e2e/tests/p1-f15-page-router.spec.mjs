import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { test, expect } from '@playwright/test';
import {
  apiFetch,
  assertNoFakeScriptFailures,
  createCoSApi,
  createLeaderApi,
  getAgentApi,
  openApp,
  showCosChat,
  startIsolatedHub,
  waitForFakeScriptLog,
  waitUntilApi,
} from '../helpers.mjs';

// Issue 12 T6 — PRD 7.3 P1 F15「CoS 带 Boss 看页面」.
//
// From a pristine Hub: the fake script (`p1-f15-page-router.yaml`) prepares the
// project and greets the Boss in CoS Chat. The Boss sends a message, then starts
// typing a half sentence in the composer without sending. While that draft is
// still in the composer, CoS changes Leader 小周's model, then calls
// `page_router` to open `/agents/xiaozhou#model` and finally a missing issue.
//
// Passing criteria checked here:
// - the page jumps straight to the Leader config with the model item in view,
//   and CoS receives `ok`;
// - the floating chat window and the half-typed sentence are still there;
// - the second call gets `not_found` and the page explains the issue is missing.

const here = path.dirname(fileURLToPath(import.meta.url));
const scriptPath = path.resolve(here, '../scripts/p1-f15-page-router.yaml');

const LEADER_SLUG = 'xiaozhou';
const NEW_MODEL = 'e2e-f15-model';
const MISSING_ISSUE = 'iss_f15_missing';
const BOSS_MESSAGE = '帮我把小周的模型换好，再带我看一下他的配置页。';
const BOSS_DRAFT = '等一下，我还想看看他的 Skill';

function readSaved(nodeDataDir, name) {
  const file = path.join(nodeDataDir, 'fake-script-state.json');
  const raw = JSON.parse(fs.readFileSync(file, 'utf8'));
  return raw?.saved?.[name];
}

async function waitSaved(nodeDataDir, name, predicate, message) {
  return waitUntilApi(() => {
    try {
      const value = readSaved(nodeDataDir, name);
      return value && predicate(value) ? value : null;
    } catch {
      return null;
    }
  }, { timeout: 15_000, message });
}

test('P1 F15 CoS brings Boss to a page: model config jumps into view with ok, missing issue returns not_found', async ({ page }) => {
  test.setTimeout(120_000);
  const iso = await startIsolatedHub({
    env: {
      AG_E2E_FAKE_RUNTIME: '1',
      AG_FAKE_SCRIPT: scriptPath,
      AG_FAKE_SCRIPT_SPEED: '1',
    },
  });
  const hub = iso.hub;
  const nodeDataDir = iso.state.nodeDataDir;
  const pageErrors = [];
  page.on('pageerror', (err) => pageErrors.push(err.message));

  try {
    // Clean Hub base: CoS + the single Leader 小周. Completing onboarding
    // triggers the onboarding kickoff that wakes CoS segment 1.
    await createCoSApi(hub, { runtime: 'fake', name: '阿智' });
    const leader = await createLeaderApi(hub, { name: '小周', slug: LEADER_SLUG, runtime: 'fake' });
    expect(leader.agentId).toBe(LEADER_SLUG);
    const patched = await apiFetch(hub, '/api/v1/settings', {
      method: 'PATCH',
      body: JSON.stringify({ onboarding: { completed: true } }),
    });
    expect(patched.status, `PATCH settings: ${JSON.stringify(patched.body)}`).toBe(200);

    // Segment 1: CoS creates the project and greets the Boss.
    const stepDone = (rows, segment, tool) =>
      rows.some(
        (row) =>
          row.type === 'step' &&
          row.ok === true &&
          row.agent === 'CoS' &&
          row.segment === segment &&
          row.tool === tool,
      );
    await waitForFakeScriptLog(
      nodeDataDir,
      (rows) => stepDone(rows, 1, 'project_create') && stepDone(rows, 1, 'room_say'),
      { timeout: 20_000, message: 'CoS 第 1 段（建项目 + 打招呼）演完' },
    );
    const projectId = readSaved(nodeDataDir, '项目')?.data?.id;
    expect(projectId, '项目 created by CoS 第 1 段').toBeTruthy();

    // Boss opens the app; CoS Chat is floating and open with the greeting.
    await openApp(page, { hub, path: '/rooms' });
    await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
    const cosChat = page.locator('[data-testid="cos-chat"]');
    // Feedback 174: CoS Chat starts hidden on page entry; open it explicitly.
    await showCosChat(page);
    await expect(cosChat).toHaveAttribute('data-cos-chat-state', 'open', { timeout: 20_000 });
    const composer = cosChat.locator('[data-testid="chat-composer"]');
    const greeting = cosChat
      .locator('[data-testid="message-item"]')
      .filter({ hasText: '项目「记账本」已经建好' });
    await expect(greeting).toBeVisible({ timeout: 20_000 });
    // Both page_router jumps are client-side navigations (no full reload).
    await page.evaluate(() => {
      window.__f15NoReload = 'kept';
    });

    // Boss asks CoS to change the model and show the config page.
    await composer.fill(BOSS_MESSAGE);
    await cosChat.locator('[data-testid="chat-send"]').click();
    await expect(
      cosChat.locator('[data-testid="message-item"]').filter({ hasText: BOSS_MESSAGE }),
    ).toBeVisible({ timeout: 20_000 });

    // CoS changed 小周's model through agent_update (real API reflects it).
    await waitUntilApi(async () => {
      const detail = await getAgentApi(hub, LEADER_SLUG);
      return (
        detail?.agent?.model === NEW_MODEL ||
        detail?.effectiveConfig?.model === NEW_MODEL
      );
    }, { timeout: 15_000, message: 'CoS 换好小周的模型' });

    // Boss starts typing a half sentence and does not send it. This happens
    // while the script is pausing before the first page_router call.
    await composer.fill(BOSS_DRAFT);
    await expect(composer).toContainText(BOSS_DRAFT);
    await expect(page).toHaveURL(new URL('/rooms', hub.baseURL).toString());
    await expect(
      cosChat.locator('[data-testid="message-item"]').filter({ hasText: BOSS_DRAFT }),
    ).toHaveCount(0);

    // First page_router: straight to the Leader config, anchored at #model.
    await expect(page).toHaveURL(`${hub.baseURL}/agents/${LEADER_SLUG}#model`, { timeout: 15_000 });
    expect(await page.evaluate(() => window.__f15NoReload), 'client-side navigation (no reload)').toBe('kept');
    const modelField = page.locator('#model');
    await expect(modelField).toBeVisible({ timeout: 15_000 });
    await expect(modelField).toContainText('模型');
    await expect(modelField).toBeInViewport();
    // The config page may still be re-rendering: accept either UI shape (an
    // input whose value is the model, or plain field text mentioning it).
    await expect.poll(async () => {
      const modelInput = modelField.getByTestId('config-model-input');
      if ((await modelInput.count()) > 0) {
        return (await modelInput.inputValue()) === NEW_MODEL;
      }
      return ((await modelField.textContent()) || '').includes(NEW_MODEL);
    }, { timeout: 15_000 }).toBe(true);

    // The floating chat window and the half-typed sentence are still there.
    await expect(cosChat).toBeVisible();
    await expect(cosChat).toHaveAttribute('data-cos-chat-state', 'open');
    await expect(composer).toContainText(BOSS_DRAFT);
    await expect(
      cosChat.locator('[data-testid="message-item"]').filter({ hasText: BOSS_DRAFT }),
    ).toHaveCount(0);

    // CoS received `ok` for the first navigation.
    const hop1 = await waitSaved(
      nodeDataDir,
      '跳转1',
      (v) => v?.data?.status === 'ok',
      'page_router 第一次返回 ok',
    );
    expect(hop1.ok).toBe(true);
    expect(hop1.data.status).toBe('ok');
    expect(hop1.data.url).toBe(`/agents/${LEADER_SLUG}#model`);

    // Second page_router: a missing issue inside the real project.
    const missingIssuePath = `/projects/${projectId}/issues/${MISSING_ISSUE}`;
    await expect(page).toHaveURL(`${hub.baseURL}${missingIssuePath}`, { timeout: 15_000 });
    expect(await page.evaluate(() => window.__f15NoReload), 'client-side navigation (no reload)').toBe('kept');
    const issueNotFound = page.getByTestId('issue-not-found');
    await expect(issueNotFound).toBeVisible({ timeout: 15_000 });
    await expect(issueNotFound).toContainText('issue 不存在');

    // Chat window and the half-typed sentence still survive on the missing-issue page.
    await expect(cosChat).toBeVisible();
    await expect(cosChat).toHaveAttribute('data-cos-chat-state', 'open');
    await expect(composer).toContainText(BOSS_DRAFT);

    // CoS received `not_found` for the second navigation.
    const hop2 = await waitSaved(
      nodeDataDir,
      '跳转2',
      (v) => v?.data?.status === 'not_found',
      'page_router 第二次返回 not_found',
    );
    expect(hop2.ok).toBe(true);
    expect(hop2.data.status).toBe('not_found');
    expect(hop2.data.url).toBe(missingIssuePath);

    assertNoFakeScriptFailures(nodeDataDir);
    expect(pageErrors).toEqual([]);
  } finally {
    await iso.stop();
  }
});
