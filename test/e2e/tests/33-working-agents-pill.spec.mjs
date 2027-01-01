import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { test, expect } from '@playwright/test';
import {
  createLeaderApi,
  ensureOnboardingCompleted,
  getCoSApi,
  listAgentsApi,
  openShell,
  postBossMessage,
  startIsolatedHub,
  uid,
  waitForLocalNodeOnline,
  waitUntilApi,
} from '../helpers.mjs';

// #21 sidebar working-agents pill (Working Pill): real browser coverage for
// Frame items 2/3/4 — count excludes CoS, expand the list, click an entry to
// navigate to its room, live decrement when turns finish, and restore after a
// page reload straight from the Hub's read-only `working` projection.
//
// A dedicated isolated hub holds each fake turn open (AG_FAKE_TURN_HOLD_MS) so
// the working state is deterministically observable, while CoS and two Leaders
// run concurrently to prove CoS is neither counted nor listed.
// Long enough that both turns are still held after expand → navigate → reload.
const HOLD_MS = 30_000;
const HERE = path.dirname(fileURLToPath(import.meta.url));
const EVIDENCE_DIR =
  process.env.WORKING_PILL_EVIDENCE_DIR || path.resolve(HERE, '../../../.dev/evidence');

async function shot(page, name) {
  fs.mkdirSync(EVIDENCE_DIR, { recursive: true });
  const target = path.join(EVIDENCE_DIR, name);
  await page.screenshot({ path: target });
  return target;
}

async function waitAgentWorking(hub, agentId) {
  return waitUntilApi(
    async () => {
      const agents = await listAgentsApi(hub);
      const agent = agents.find((item) => item.id === agentId);
      return Boolean(agent?.working);
    },
    { timeout: 12_000, message: `agent ${agentId} working` },
  );
}

test('#21 working pill: excludes CoS, expands, navigates, survives reload and clears when turns end', async ({ page }) => {
  const iso = await startIsolatedHub({ env: { AG_FAKE_TURN_HOLD_MS: String(HOLD_MS) } });
  try {
    const hub = iso.hub;
    // The isolated hub's auto-started local node connects asynchronously; CoS
    // creation starts it immediately, so wait for the node first.
    await waitForLocalNodeOnline(hub, 'local node online before onboarding');
    await ensureOnboardingCompleted(hub);
    const leaderA = await createLeaderApi(hub, { name: uid('Pill Leader A') });
    const leaderB = await createLeaderApi(hub, { name: uid('Pill Leader B') });
    const cos = await getCoSApi(hub);
    const cosRoomId = cos?.roomId || cos?.agent?.roomId;
    expect(cosRoomId).toBeTruthy();

    await openShell(page, { hub, path: '/rooms' });
    const pill = page.getByTestId('working-agents-pill');
    await expect(pill).toBeVisible({ timeout: 20_000 });
    await expect(pill).toContainText('0 个 Agent 工作中', { timeout: 15_000 });

    // ---- CoS starts a turn: it must never be counted or listed. ----
    await postBossMessage(hub, cosRoomId, { text: `Pill CoS ${uid('work')}` });
    await waitUntilApi(
      async () => {
        const info = await getCoSApi(hub);
        return Boolean(info?.agent?.working);
      },
      { timeout: 12_000, message: 'cos working' },
    );
    await expect(pill).toContainText('0 个 Agent 工作中');

    // ---- Two non-CoS Leaders start turns while CoS is still working → N=2. ----
    await postBossMessage(hub, leaderA.roomId, { text: `Pill A ${uid('work')}` });
    await postBossMessage(hub, leaderB.roomId, { text: `Pill B ${uid('work')}` });
    await waitAgentWorking(hub, leaderA.agentId);
    await waitAgentWorking(hub, leaderB.agentId);
    // CoS must still be mid-turn here, so the count below proves CoS is excluded.
    expect((await getCoSApi(hub))?.agent?.working).toBe(true);

    await expect(pill).toContainText('2 个 Agent 工作中', { timeout: 10_000 });
    await expect(page.getByTestId('working-agents-list')).toHaveCount(0);
    await shot(page, 'pill-two-working.png');

    // ---- Expand: list shows the two Leaders (never CoS). ----
    await pill.click();
    const list = page.getByTestId('working-agents-list');
    await expect(list).toBeVisible({ timeout: 10_000 });
    const items = list.getByTestId('working-agent-item');
    await expect(items).toHaveCount(2, { timeout: 10_000 });
    const names = await items.locator('.working-pill__name').allTextContents();
    expect(names.sort()).toEqual([leaderA.agent.name, leaderB.agent.name].sort());
    await expect(list).not.toContainText('CoS');
    await shot(page, 'pill-expanded.png');

    // ---- Click one entry → navigates to that agent's current site room. ----
    await list.locator(`[data-testid="working-agent-item"][data-agent-id="${leaderA.agentId}"]`).click();
    await expect(page).toHaveURL(new RegExp(`/rooms/${leaderA.roomId}$`), { timeout: 15_000 });
    await expect(page.locator('section.room [data-testid="chat-composer"]')).toBeVisible({ timeout: 20_000 });
    await expect(page.getByTestId('working-agents-list')).toHaveCount(0);
    await shot(page, 'pill-after-navigate.png');

    // ---- Reload mid-turn: pill restores from the Hub working projection. ----
    await page.reload({ waitUntil: 'domcontentloaded' });
    await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
    await expect(page.locator('section.room [data-testid="chat-composer"]')).toBeVisible({ timeout: 20_000 });
    await expect(page.getByTestId('working-agents-pill')).toContainText('2 个 Agent 工作中', { timeout: 12_000 });
    await shot(page, 'pill-after-reload.png');

    // ---- Held turns finish: replies arrive and the pill counts down to 0. ----
    await expect(page.locator('[data-testid="message-item"]').filter({ hasText: '收到:' }).first()).toBeVisible({
      timeout: 30_000,
    });
    await expect(page.getByTestId('working-agents-pill')).toContainText('0 个 Agent 工作中', { timeout: 30_000 });

    // ---- Idle reload keeps 0, and expanding shows the empty state. ----
    await page.reload({ waitUntil: 'domcontentloaded' });
    await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
    const idlePill = page.getByTestId('working-agents-pill');
    await expect(idlePill).toContainText('0 个 Agent 工作中', { timeout: 15_000 });
    await idlePill.click();
    await expect(page.getByTestId('working-agents-list')).toBeVisible({ timeout: 10_000 });
    await expect(page.getByTestId('working-agent-item')).toHaveCount(0);
    await expect(page.getByTestId('working-agents-empty')).toHaveText('当前没有 Agent 在工作');
    await shot(page, 'pill-idle-empty.png');
  } finally {
    await iso.stop();
  }
});

// #141 (feedback #002): in the icon-only sidebar the expanded list used to be
// squeezed into the ~39px column. It must fly out beside the sidebar instead,
// stay inside the viewport, and close on Escape / an outside click.
test('#141 narrow sidebar: the working list flies out instead of squeezing', async ({ page }) => {
  const FLYOUT_HOLD_MS = 60_000;
  const iso = await startIsolatedHub({ env: { AG_FAKE_TURN_HOLD_MS: String(FLYOUT_HOLD_MS) } });
  try {
    const hub = iso.hub;
    await waitForLocalNodeOnline(hub, 'local node online before onboarding');
    await ensureOnboardingCompleted(hub);
    const leaderA = await createLeaderApi(hub, { name: uid('Flyout Leader A') });
    const leaderB = await createLeaderApi(hub, { name: uid('Flyout Leader B') });

    await openShell(page, { hub, path: '/rooms' });
    const pill = page.getByTestId('working-agents-pill');
    await expect(pill).toBeVisible({ timeout: 20_000 });
    await postBossMessage(hub, leaderA.roomId, { text: `Flyout A ${uid('work')}` });
    await postBossMessage(hub, leaderB.roomId, { text: `Flyout B ${uid('work')}` });
    await waitAgentWorking(hub, leaderA.agentId);
    await waitAgentWorking(hub, leaderB.agentId);
    await expect(pill).toContainText('2 个 Agent 工作中', { timeout: 15_000 });

    // Narrow the sidebar to its 56px minimum → icon-only (compact) mode.
    await page.evaluate(() => localStorage.setItem('ag.navSidebarWidth', '56'));
    await page.reload({ waitUntil: 'domcontentloaded' });
    await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
    await expect(page.locator('.global-nav')).toHaveClass(/compact/, { timeout: 15_000 });
    await expect(pill).toContainText('2 个 Agent 工作中', { timeout: 15_000 });

    await pill.click();
    const list = page.getByTestId('working-agents-list');
    await expect(list).toBeVisible({ timeout: 10_000 });
    await expect(list).toHaveClass(/working-pill__list--flyout/);
    await expect(pill).toHaveAttribute('aria-haspopup', 'true');

    const box = await list.boundingBox();
    const navBox = await page.locator('.global-nav').boundingBox();
    const viewport = page.viewportSize();
    expect(box.width, 'flyout is a readable panel, not the 39px sidebar column').toBeGreaterThanOrEqual(200);
    expect(box.x, 'flyout is anchored at the pill, not squeezed into the column').toBeGreaterThanOrEqual(navBox.x);
    expect(box.x, 'flyout starts at the sidebar edge').toBeLessThanOrEqual(navBox.x + navBox.width + 16);
    expect(box.x + box.width, 'flyout extends past the sidebar').toBeGreaterThan(navBox.x + navBox.width + 100);
    expect(box.x + box.width, 'flyout stays inside the viewport (right)').toBeLessThanOrEqual(viewport.width);
    expect(box.y, 'flyout stays inside the viewport (top)').toBeGreaterThanOrEqual(0);
    expect(box.y + box.height, 'flyout stays inside the viewport (bottom)').toBeLessThanOrEqual(viewport.height);
    // The name gets real width instead of the squeezed column.
    const nameBox = await list.locator('.working-pill__name').first().boundingBox();
    expect(nameBox.width).toBeGreaterThan(80);
    await shot(page, 'pill-flyout-narrow-56.png');

    // Escape closes the flyout and hands focus back to the pill button.
    await page.keyboard.press('Escape');
    await expect(page.getByTestId('working-agents-list')).toHaveCount(0);
    await expect(pill).toBeFocused();

    // Reopen, then a click outside (on the page title) closes it too.
    await pill.click();
    await expect(page.getByTestId('working-agents-list')).toBeVisible({ timeout: 10_000 });
    await page.locator('.page-title').first().click();
    await expect(page.getByTestId('working-agents-list')).toHaveCount(0);

    // A wide sidebar keeps the existing inline list (no flyout).
    await page.evaluate(() => localStorage.setItem('ag.navSidebarWidth', '208'));
    await page.reload({ waitUntil: 'domcontentloaded' });
    await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
    await pill.click();
    const inlineList = page.getByTestId('working-agents-list');
    await expect(inlineList).toBeVisible({ timeout: 10_000 });
    await expect(inlineList).not.toHaveClass(/working-pill__list--flyout/);
    await shot(page, 'pill-inline-wide-208.png');
  } finally {
    await iso.stop();
  }
});
