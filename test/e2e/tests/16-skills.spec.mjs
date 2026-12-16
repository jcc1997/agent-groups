import { test, expect } from '@playwright/test';
import fs from 'node:fs';
import path from 'node:path';
import { apiFetch, createLeaderApi, hubState, mcpTool, openApp } from '../helpers.mjs';

const skillsOf = (detail) => detail?.effectiveConfig?.skills ?? [];
const skillList = (body) => body?.data?.skills ?? body?.data ?? [];
const skillEntity = (body) => body?.data?.skill ?? body?.data;

async function detailOf(hub, agentId) {
  const res = await apiFetch(hub, `/api/v1/agents/${agentId}`);
  expect(res.status).toBe(200);
  return res.body.data;
}

test('S1 skill repository CRUD, independent leader/niuma selections, hot reload', async () => {
  const hub = hubState();

  // The repository is seeded with the platform skills.
  const seeded = await apiFetch(hub, '/api/v1/skills');
  expect(seeded.status).toBe(200);
  expect(skillList(seeded.body).length).toBeGreaterThanOrEqual(8);

  // Create/update/delete a repository entry (boss can manage all).
  const created = await apiFetch(hub, '/api/v1/skills', {
    method: 'POST',
    body: JSON.stringify({
      slug: 'e2e-skill',
      name: 'E2E Skill',
      description: 'created by E2E',
      body: '## E2E\n\n- line one',
      defaultSelected: false,
      enabled: true,
    }),
  });
  expect(created.status).toBe(200);
  const skill = skillEntity(created.body);
  expect(skill.id || skill.slug).toBe('e2e-skill');

  const patched = await apiFetch(hub, '/api/v1/skills/e2e-skill', {
    method: 'PATCH',
    body: JSON.stringify({ body: '## E2E\n\n- updated body' }),
  });
  expect(patched.status).toBe(200);
  expect(JSON.stringify(skillEntity(patched.body))).toContain('updated body');

  // Two leaders select different, independent skill sets.
  const leaderA = await createLeaderApi(hub, { name: 'E2E Skills A' });
  const leaderB = await createLeaderApi(hub, { name: 'E2E Skills B' });
  const setA = await apiFetch(hub, `/api/v1/agents/${leaderA.agentId}/config`, {
    method: 'PATCH',
    body: JSON.stringify({ skills: ['platform-model'] }),
  });
  expect(setA.status).toBe(200);
  const setB = await apiFetch(hub, `/api/v1/agents/${leaderB.agentId}/config`, {
    method: 'PATCH',
    body: JSON.stringify({ skills: ['boss-alignment'] }),
  });
  expect(setB.status).toBe(200);

  const aDetail = await detailOf(hub, leaderA.agentId);
  const bDetail = await detailOf(hub, leaderB.agentId);
  expect(skillsOf(aDetail)).toEqual(['platform-model']);
  expect(skillsOf(bDetail)).toEqual(['boss-alignment']);

  // Leader creates a niuma with its own skills; no inheritance from the leader.
  const spawned = await mcpTool(hub, leaderA.token, 'worker_spawn', {
    name: 'E2E Skills niuma',
    prompt: '负责技能验证与证据。',
    skills: ['git-workflow', 'review-practice'],
  });
  const niumaId = spawned.agent.id;
  let niuma = await detailOf(hub, niumaId);
  expect(skillsOf(niuma)).toEqual(['git-workflow', 'review-practice']);

  // worker_config applies a new skill set and reports/executes the reload.
  const updated = await mcpTool(hub, leaderA.token, 'worker_config', {
    agentId: niumaId,
    skills: ['platform-model', 'review-practice'],
  });
  await expect
    .poll(async () => skillsOf(await detailOf(hub, niumaId)).join(','), { timeout: 15_000 })
    .toBe('platform-model,review-practice');
  expect(updated).toBeTruthy();

  // Prompt artifacts are refreshed from the new selection (skills.json + system.md).
  // M6.3: agents execute on the auto-started local Node, so runtime prompt
  // artifacts live in the local Node data dir (<hubDataDir>-node/agents/<id>).
  const promptDir = path.join(hub.nodeDataDir || `${hub.dataDir}-node`, 'agents', niumaId, 'prompt');
  await expect
    .poll(() => {
      try {
        const skills = JSON.parse(fs.readFileSync(path.join(promptDir, 'skills.json'), 'utf8'));
        return skills.map((s) => s.id).join(',');
      } catch {
        return '';
      }
    }, { timeout: 15_000 })
    .toBe('platform-model,review-practice');
  const system = fs.readFileSync(path.join(promptDir, 'system.md'), 'utf8');
  expect(system).toContain('平台模型');
  expect(system).toContain('评审实践');

  // Deleting a referenced skill is allowed; hydration skips the missing id.
  const setWithCustom = await apiFetch(hub, `/api/v1/agents/${leaderB.agentId}/config`, {
    method: 'PATCH',
    body: JSON.stringify({ skills: ['boss-alignment', 'e2e-skill'] }),
  });
  expect(setWithCustom.status).toBe(200);
  const del = await apiFetch(hub, '/api/v1/skills/e2e-skill', { method: 'DELETE' });
  expect(del.status).toBe(200);
  await expect
    .poll(async () => skillsOf(await detailOf(hub, leaderB.agentId)).join(','), { timeout: 15_000 })
    .toBe('boss-alignment');
});

test('S1-UI skills repo editor and leader skill selection', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: 'E2E Skills UI' });

  await openApp(page);
  await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 20_000 });
  await page.getByRole('link', { name: '设置', exact: true }).click();
  await expect(page).toHaveURL(/\/settings/);
  await expect(page.getByTestId('settings-panel')).toBeVisible({ timeout: 20_000 });
  await page.getByTestId('skills-repo').scrollIntoViewIfNeeded();
  await expect(page.getByTestId('skill-row').first()).toBeVisible({ timeout: 15_000 });

  await page.getByTestId('skills-search').fill('review-practice');
  await expect(page.locator('[data-testid="skill-row"][data-skill-id="review-practice"]')).toBeVisible();
  await page.getByTestId('skills-search').fill('');

  await page.getByTestId('skills-add').click();
  await page.getByTestId('skill-slug-input').fill('e2e-ui-skill');
  await page.getByTestId('skill-name-input').fill('E2E UI Skill');
  await page.getByTestId('skill-description-input').fill('UI 创建的条目');
  await page.getByTestId('skill-body-input').fill('## UI\n\n- **bold** and `code`');
  await page.getByTestId('skill-preview-toggle').click();
  await expect(page.getByTestId('skill-preview')).toContainText('bold');
  await page.getByTestId('skill-save').click();
  const createdRow = page.locator('[data-testid="skill-row"][data-skill-id="e2e-ui-skill"]');
  await expect(createdRow).toBeVisible({ timeout: 15_000 });

  // Slug (skill id) can be renamed from the editor.
  await createdRow.click();
  await expect(page.getByTestId('skill-slug-input')).toHaveValue('e2e-ui-skill');
  await page.getByTestId('skill-slug-input').fill('e2e-ui-skill-renamed');
  await page.getByTestId('skill-save').click();
  const renamedRow = page.locator('[data-testid="skill-row"][data-skill-id="e2e-ui-skill-renamed"]');
  await expect(renamedRow).toBeVisible({ timeout: 15_000 });
  const renamed = await apiFetch(hub, '/api/v1/skills/e2e-ui-skill-renamed');
  expect(renamed.status).toBe(200);
  expect(renamed.body.data.skill.id).toBe('e2e-ui-skill-renamed');

  // Leader config: boss toggles this leader's skill set from the shared repo.
  await page.getByRole('link', { name: 'Leader' }).click();
  await page.locator(`[data-testid="leader-row"][data-agent-id="${leader.agentId}"]`).click();
  await page.getByTestId('leader-config-open').click();
  await expect(page.getByTestId('leader-config-panel')).toBeVisible({ timeout: 20_000 });
  await page.getByTestId('config-tab-skills').click();
  await expect(page.getByTestId('leader-skill-platform-model')).toBeVisible({ timeout: 15_000 });
  await page.getByTestId('leader-skill-platform-model').click();
  await page.getByTestId('config-skills-save').click();
  await expect
    .poll(async () => (await apiFetch(hub, `/api/v1/agents/${leader.agentId}`)).body.data?.effectiveConfig?.skills, {
      timeout: 15_000,
    })
    .not.toContain('platform-model');
});
