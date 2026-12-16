import { test, expect } from '@playwright/test';
import {
  apiFetch,
  createLeaderApi,
  ensureSecretaryAlive,
  getSecretaryApi,
  hubState,
  listMessagesApi,
  listSitesApi,
  openShell,
  postBossMessage,
  uid,
  waitForStableSeq,
  waitUntilApi,
} from '../helpers.mjs';

// E-M7-04: composer `/skill` candidates come from the real shared skills repo
// (restricted to the room agent's selected skills), and the `@` mention picker
// lists the real room members (Secretary + leader). Picking Secretary inserts
// a mention token; sending persists `mentions: ['secretary']` and both fake
// participants reply through the real delivery path.
test('M7-04 @secretary mention + /skill candidates use real members and real skills', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('M7 提及') });
  const detail = await apiFetch(hub, `/api/v1/agents/${leader.agentId}`);
  const selectedSkills = detail.body.data.effectiveConfig?.skills || [];
  expect(selectedSkills.length).toBeGreaterThan(0);

  const repoRes = await apiFetch(hub, '/api/v1/skills');
  const repoSkills = (repoRes.body.data.skills || []).filter((s) => s.enabled !== false);
  const repoIds = new Set(repoSkills.map((s) => s.id));

  await openShell(page);
  // E9 restarted the shared hub earlier in the suite; make the Secretary live again.
  await ensureSecretaryAlive(hub);
  await page.locator(`[data-testid="leader-row"][data-agent-id="${leader.agentId}"]`).click();
  await expect(page).toHaveURL(new RegExp(`/leaders/${leader.agentId}/direct`), { timeout: 15_000 });
  const composer = page.getByTestId('chat-composer');
  await expect(composer).toBeVisible({ timeout: 20_000 });

  // Cold recall: make sure the boss is in the boss room first, so the mention
  // message has to recall BOTH the leader and the Secretary into the leader
  // room (the fake runtime's mixed-delivery handling must still let both reply).
  const sec = await getSecretaryApi(hub);
  const bossRoomId = sec.roomId || sec.currentRoomId;
  await postBossMessage(hub, bossRoomId, `回到老板房 ${uid('home')}`);
  await waitUntilApi(async () => {
    const byId = Object.fromEntries((await listSitesApi(hub)).map((row) => [row.agentId, row]));
    return byId.boss.currentRoomId === bossRoomId && byId.secretary.currentRoomId === bossRoomId;
  }, { timeout: 15_000, message: 'boss back in boss room' });
  await waitForStableSeq(hub, bossRoomId, { quietMs: 1600, timeout: 12_000 });

  /* ------------------------------ /skill picker ---------------------------- */
  await composer.fill('/skill');
  const candidates = page.getByTestId('composer-candidates');
  await expect(candidates).toBeVisible({ timeout: 10_000 });
  const skillCandidates = page.locator('[data-testid="composer-candidate"][data-candidate-type="skill"]');
  await expect(skillCandidates.first()).toBeVisible({ timeout: 10_000 });
  const skillTokens = await skillCandidates.evaluateAll((els) => els.map((el) => el.getAttribute('data-candidate-token')));
  expect(skillTokens.length).toBeGreaterThan(0);
  // Every candidate is a real, enabled repository skill and one of the leader's selected skills.
  for (const id of skillTokens) {
    expect(repoIds.has(id), `skill candidate ${id} must exist in the real repo`).toBe(true);
    expect(selectedSkills.includes(id), `skill candidate ${id} must be selected for this leader`).toBe(true);
  }
  await expect(page.locator('[data-testid="composer-candidate"][data-candidate-token="platform-model"]')).toBeVisible();

  // Picking a candidate inserts a real skill token in the composer.
  await page.locator('[data-testid="composer-candidate"][data-candidate-token="platform-model"]').click();
  const skillToken = page.locator('[data-testid="composer-candidate-token"][data-token-type="skill"][data-token-id="platform-model"]');
  await expect(skillToken).toBeVisible({ timeout: 10_000 });
  await expect(candidates).toHaveCount(0);

  // Clear the draft and switch to @ mentions.
  await composer.fill('');
  await expect(page.locator('[data-testid="composer-candidate-token"]')).toHaveCount(0);
  await composer.fill('@');
  await expect(candidates).toBeVisible({ timeout: 10_000 });
  const mentionCandidates = page.locator('[data-testid="composer-candidate"][data-candidate-type="mention"]');
  await expect(mentionCandidates.first()).toBeVisible({ timeout: 10_000 });
  const mentionTokens = await mentionCandidates.evaluateAll((els) => els.map((el) => el.getAttribute('data-candidate-token')));
  expect(mentionTokens).toContain('secretary');
  expect(mentionTokens).toContain(leader.agentId);
  await expect(page.locator('[data-testid="composer-candidate"][data-candidate-token="secretary"]')).toContainText('Secretary');
  await expect(page.locator(`[data-testid="composer-candidate"][data-candidate-token="${leader.agentId}"]`)).toContainText(leader.agent.name);

  await page.locator('[data-testid="composer-candidate"][data-candidate-token="secretary"]').click();
  await expect(
    page.locator('[data-testid="composer-candidate-token"][data-token-type="mention"][data-token-id="secretary"]'),
  ).toBeVisible({ timeout: 10_000 });
  await expect(candidates).toHaveCount(0);

  // Append text after the mention token and send with the real send button.
  await page.keyboard.type(' 请看下当前进度');
  await expect(composer).toContainText('请看下当前进度');
  await page.getByTestId('chat-send').click();

  await expect(page.getByTestId('message-item').filter({ hasText: '请看下当前进度' }).first()).toBeVisible({ timeout: 20_000 });
  const sent = await waitUntilApi(async () => {
    const msgs = await listMessagesApi(hub, leader.roomId);
    const found = msgs.find((m) => m.authorKind === 'boss' && (m.text || '').includes('请看下当前进度'));
    return found && Array.isArray(found.mentions) ? found : null;
  }, { timeout: 15_000, message: 'boss message with mentions persisted' });
  expect(sent.mentions).toContain('secretary');
  expect(sent.text).toContain('请看下当前进度');
  expect(sent.text.toLowerCase()).toContain('secretary');

  // Both the mentioned Secretary and the leader reply through the real runtime path.
  await waitUntilApi(async () => {
    const msgs = await listMessagesApi(hub, leader.roomId);
    const leaderReply = msgs.some((m) => m.authorKind === 'leader' && m.seq > sent.seq && (m.text || '').includes('收到:'));
    const secretaryReply = msgs.some((m) => m.authorKind === 'secretary' && m.seq > sent.seq && (m.text || '').includes('收到:'));
    return leaderReply && secretaryReply;
  }, { timeout: 25_000, message: 'leader + secretary replies after mention' });
  await expect(page.getByTestId('message-item').filter({ hasText: '收到:' }).first()).toBeVisible({ timeout: 20_000 });

  // Both participants are (and stay) in the leader room site; the mention caused a real delivery.
  await waitUntilApi(async () => {
    const sites = await listSitesApi(hub);
    const byId = Object.fromEntries(sites.map((row) => [row.agentId, row]));
    return (
      byId.boss.currentRoomId === leader.roomId &&
      byId.secretary.currentRoomId === leader.roomId &&
      byId[leader.agentId].currentRoomId === leader.roomId
    );
  }, { timeout: 15_000, message: 'sites in leader room' });
});
