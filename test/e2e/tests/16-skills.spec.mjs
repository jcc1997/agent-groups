import fs from 'node:fs';
import path from 'node:path';
import { test, expect } from '@playwright/test';
import {
  apiFetch,
  createLeaderApi,
  ensureOnboardingCompleted,
  getSecretaryApi,
  hubState,
  mcpTool,
  openShell,
  uid,
} from '../helpers.mjs';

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
  // Creates the base instance if this spec is run alone (secretary defaults matter below).
  await ensureOnboardingCompleted(hub);

  // M10 seed: exactly the 7 builtin platform skills (project-playbook added;
  // task-framing replaces requirement-design; managing-up is the renamed
  // boss-communication).
  const seeded = await apiFetch(hub, '/api/v1/skills');
  expect(seeded.status).toBe(200);
  const seededList = skillList(seeded.body);
  const seededIds = seededList.map((s) => s.id || s.slug).sort();
  expect(seededIds).toEqual([
    'managing-up',
    'platform-model',
    'project-playbook',
    'review-practice',
    'task-execution',
    'task-framing',
    'team-delivery',
  ]);
  expect(seededList.filter((s) => s.createdByKind === 'platform').length).toBe(7);
  for (const retired of ['boss-alignment', 'team-roles', 'secretary-duty', 'git-workflow', 'requirement-design', 'boss-communication']) {
    expect(seededIds).not.toContain(retired);
  }
  // Boss-controlled default selection: exactly the 6 M10 defaults
  // (review-practice stays selectable but is not default-selected).
  const defaultIds = seededList.filter((s) => s.defaultSelected).map((s) => s.id || s.slug).sort();
  expect(defaultIds).toEqual([
    'managing-up',
    'platform-model',
    'project-playbook',
    'task-execution',
    'task-framing',
    'team-delivery',
  ]);
  expect(seededList.find((s) => s.id === 'managing-up')?.name).toBe('与 boss 沟通');
  // project-playbook is the 7th builtin (M10), default-selected for leaders.
  const playbook = seededList.find((s) => s.id === 'project-playbook');
  expect(playbook?.name).toBe('项目 playbook 的生长');
  expect(playbook?.description).toContain('build and keep its own project playbook');
  expect(playbook?.defaultSelected).toBe(true);
  const playbookDetail = await apiFetch(hub, '/api/v1/skills/project-playbook');
  expect(playbookDetail.status).toBe(200);
  const playbookBody = playbookDetail.body.data?.skill?.body || playbookDetail.body.data?.body || '';
  expect(playbookBody).toContain('**Goal:**');
  expect(playbookBody.toLowerCase()).toContain('workflow');
  // task-framing replaces requirement-design: Chinese name, English description
  // and body includes its Goal + the formal-requirement rules.
  const framing = seededList.find((s) => s.id === 'task-framing');
  expect(framing?.name).toBe('接任务先定框');
  expect(framing?.description).toContain('clear, agreed frame');
  const framingDetail = await apiFetch(hub, '/api/v1/skills/task-framing');
  expect(framingDetail.status).toBe(200);
  const framingBody = framingDetail.body.data?.skill?.body || framingDetail.body.data?.body || '';
  expect(framingBody).toContain('**Goal:**');
  expect(framingBody).toContain('can only be closed through acceptance');
  expect(framingBody).not.toContain('requirement-design');

  // Secretary singleton defaults to the new secretary skill (managing-up).
  const secretary = await getSecretaryApi(hub);
  expect(secretary?.skills).toEqual(['managing-up']);

  // Create/update/delete a repository entry (boss can manage all).
  const customSlug = uid('e2e-skill');
  const created = await apiFetch(hub, '/api/v1/skills', {
    method: 'POST',
    body: JSON.stringify({
      slug: customSlug,
      name: 'E2E Skill',
      description: 'created by E2E',
      body: '## E2E\n\n- line one',
      defaultSelected: false,
      enabled: true,
    }),
  });
  expect(created.status).toBe(200);
  const skill = skillEntity(created.body);
  expect(skill.id || skill.slug).toBe(customSlug);

  const patched = await apiFetch(hub, `/api/v1/skills/${customSlug}`, {
    method: 'PATCH',
    body: JSON.stringify({ body: '## E2E\n\n- updated body' }),
  });
  expect(patched.status).toBe(200);
  expect(JSON.stringify(skillEntity(patched.body))).toContain('updated body');

  // Two leaders select different, independent skill sets.
  const leaderA = await createLeaderApi(hub, { name: uid('E2E Skills A') });
  const leaderB = await createLeaderApi(hub, { name: uid('E2E Skills B') });
  // New leaders start from the 6 default-selected skills (M10 default = 6).
  expect([...skillsOf(await detailOf(hub, leaderA.agentId))].sort()).toEqual([
    'managing-up',
    'platform-model',
    'project-playbook',
    'task-execution',
    'task-framing',
    'team-delivery',
  ]);
  expect([...skillsOf(await detailOf(hub, leaderB.agentId))].sort()).toEqual([
    'managing-up',
    'platform-model',
    'project-playbook',
    'task-execution',
    'task-framing',
    'team-delivery',
  ]);
  const setA = await apiFetch(hub, `/api/v1/agents/${leaderA.agentId}/config`, {
    method: 'PATCH',
    body: JSON.stringify({ skills: ['platform-model'] }),
  });
  expect(setA.status).toBe(200);
  const setB = await apiFetch(hub, `/api/v1/agents/${leaderB.agentId}/config`, {
    method: 'PATCH',
    body: JSON.stringify({ skills: ['managing-up'] }),
  });
  expect(setB.status).toBe(200);

  const aDetail = await detailOf(hub, leaderA.agentId);
  const bDetail = await detailOf(hub, leaderB.agentId);
  expect(skillsOf(aDetail)).toEqual(['platform-model']);
  expect(skillsOf(bDetail)).toEqual(['managing-up']);

  // Leader creates a niuma with its own skills; no inheritance from the leader.
  const spawned = await mcpTool(hub, leaderA.token, 'worker_spawn', {
    name: uid('E2E Skills niuma'),
    prompt: '负责技能验证与证据。',
    skills: ['managing-up', 'review-practice'],
  });
  const niumaId = spawned.agent.id;
  let niuma = await detailOf(hub, niumaId);
  expect(skillsOf(niuma)).toEqual(['managing-up', 'review-practice']);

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
    body: JSON.stringify({ skills: ['managing-up', customSlug] }),
  });
  expect(setWithCustom.status).toBe(200);
  const del = await apiFetch(hub, `/api/v1/skills/${customSlug}`, { method: 'DELETE' });
  expect(del.status).toBe(200);
  await expect
    .poll(async () => skillsOf(await detailOf(hub, leaderB.agentId)).join(','), { timeout: 15_000 })
    .toBe('managing-up');
});

test('S1-UI skills repo editor on /settings/skills and leader skill selection on /leaders/:id/config', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('E2E Skills UI') });
  const slug = uid('e2e-ui-skill');
  const renamedSlug = `${slug}-renamed`;

  await openShell(page, { path: '/settings/skills' });
  await expect(page.getByTestId('settings-panel')).toBeVisible({ timeout: 20_000 });
  await expect(page.getByTestId('skills-repo')).toBeVisible({ timeout: 20_000 });
  await expect(page.getByTestId('skill-row').first()).toBeVisible({ timeout: 15_000 });

  // M9 ownership/default explanation in the repository UI + per-row ownership.
  const ownershipNote = page.getByTestId('skills-ownership-note');
  await expect(ownershipNote).toBeVisible();
  await expect(ownershipNote).toContainText('归属');
  await expect(ownershipNote).toContainText('默认选中');
  const bossRow = page.locator('[data-testid="skill-row"][data-skill-id="managing-up"]');
  await expect(bossRow).toBeVisible({ timeout: 15_000 });
  await expect(bossRow).toHaveAttribute('data-created-by-kind', 'platform');
  await expect(bossRow).toHaveAttribute('data-default-selected', 'true');
  await expect(bossRow.getByTestId('skill-row-owner-tag')).toHaveText('平台自带');
  await expect(bossRow.getByTestId('skill-row-default-tag')).toBeVisible();
  // task-framing is a default-selected builtin now; review-practice is the
  // only builtin that stays selectable but non-default.
  const framingRow = page.locator('[data-testid="skill-row"][data-skill-id="task-framing"]');
  await expect(framingRow).toBeVisible({ timeout: 15_000 });
  await expect(framingRow).toHaveAttribute('data-created-by-kind', 'platform');
  await expect(framingRow).toHaveAttribute('data-default-selected', 'true');
  await expect(framingRow.getByTestId('skill-row-default-tag')).toBeVisible();
  await expect(framingRow).toContainText('接任务先定框');
  const playbookRow = page.locator('[data-testid="skill-row"][data-skill-id="project-playbook"]');
  await expect(playbookRow).toBeVisible({ timeout: 15_000 });
  await expect(playbookRow).toHaveAttribute('data-created-by-kind', 'platform');
  await expect(playbookRow).toHaveAttribute('data-default-selected', 'true');
  await expect(playbookRow.getByTestId('skill-row-default-tag')).toBeVisible();
  await expect(playbookRow).toContainText('项目 playbook 的生长');
  const reviewRow = page.locator('[data-testid="skill-row"][data-skill-id="review-practice"]');
  await expect(reviewRow).toHaveAttribute('data-created-by-kind', 'platform');
  await expect(reviewRow).toHaveAttribute('data-default-selected', 'false');
  await expect(reviewRow.getByTestId('skill-row-default-tag')).toHaveCount(0);
  for (const retired of ['boss-alignment', 'team-roles', 'secretary-duty', 'git-workflow', 'requirement-design', 'boss-communication']) {
    await expect(page.locator(`[data-testid="skill-row"][data-skill-id="${retired}"]`)).toHaveCount(0);
  }

  await page.getByTestId('skills-search').fill('review-practice');
  await expect(page.locator('[data-testid="skill-row"][data-skill-id="review-practice"]')).toBeVisible();
  await page.getByTestId('skills-search').fill('');
  await expect(bossRow).toBeVisible();

  await page.getByTestId('skills-add').click();
  await expect(page.getByTestId('skill-editor')).toBeVisible();
  await expect(page.getByTestId('skill-default-hint')).toContainText('默认选中');
  await page.getByTestId('skill-slug-input').fill(slug);
  await page.getByTestId('skill-name-input').fill('E2E UI Skill');
  await page.getByTestId('skill-description-input').fill('UI 创建的条目');
  await page.getByTestId('skill-body-input').fill('## UI\n\n- **bold** and `code`');
  await page.getByTestId('skill-preview-toggle').click();
  await expect(page.getByTestId('skill-preview')).toContainText('bold');
  await page.getByTestId('skill-save').click();
  const createdRow = page.locator(`[data-testid="skill-row"][data-skill-id="${slug}"]`);
  await expect(createdRow).toBeVisible({ timeout: 15_000 });
  await expect(createdRow).toHaveAttribute('data-created-by-kind', 'boss');
  await expect(createdRow).toHaveAttribute('data-default-selected', 'false');
  await expect(createdRow.getByTestId('skill-row-owner-tag')).toHaveText('老板');
  await expect(createdRow.getByTestId('skill-row-default-tag')).toHaveCount(0);

  // Slug (skill id) can be renamed from the editor.
  await createdRow.click();
  await expect(page.getByTestId('skill-slug-input')).toHaveValue(slug);
  await expect(page.getByTestId('skill-owner-tag')).toContainText('老板');
  await expect(page.getByTestId('skill-default-hint')).toContainText('仅 boss');
  await page.getByTestId('skill-slug-input').fill(renamedSlug);
  await page.getByTestId('skill-save').click();
  const renamedRow = page.locator(`[data-testid="skill-row"][data-skill-id="${renamedSlug}"]`);
  await expect(renamedRow).toBeVisible({ timeout: 15_000 });
  const renamed = await apiFetch(hub, `/api/v1/skills/${renamedSlug}`);
  expect(renamed.status).toBe(200);
  expect(renamed.body.data.skill.id).toBe(renamedSlug);

  // Leader config (new route `/leaders/:id/config`): boss toggles this
  // leader's skill set from the shared repo.
  const before = skillsOf(await detailOf(hub, leader.agentId));
  await page.goto(`${hub.baseURL}/leaders/${leader.agentId}/config`, { waitUntil: 'domcontentloaded' });
  await expect(page.getByTestId('leader-config-panel')).toBeVisible({ timeout: 20_000 });
  await page.getByTestId('config-tab-skills').click();

  // LeaderConfig mounts with the shared repo skills before getAgentDetail /
  // applyDetail resolves: the checkbox is visible early but does not yet
  // reflect this leader's effective selection. Wait for the detail-driven
  // state (name value + checked state == before) before toggling; a late
  // applyDetail would otherwise overwrite the click and save would post the
  // default 6-skill set (full-suite flake).
  const modelBox = page.getByTestId('leader-skill-platform-model');
  await expect(modelBox).toBeVisible({ timeout: 15_000 });
  await expect(page.getByTestId('config-name-input')).toHaveValue(leader.agent.name, { timeout: 15_000 });
  const modelCheckbox = modelBox.locator('input[type="checkbox"]');
  if (before.includes('platform-model')) {
    await expect(modelCheckbox).toBeChecked({ timeout: 15_000 });
  } else {
    await expect(modelCheckbox).not.toBeChecked({ timeout: 15_000 });
  }
  await expect(page.getByTestId('config-skills-save')).toBeEnabled({ timeout: 15_000 });
  await modelBox.click();
  // The click sticks: the checkbox now reflects the inverted selection.
  await expect(modelCheckbox).toBeChecked({ checked: !before.includes('platform-model'), timeout: 10_000 });
  await page.getByTestId('config-skills-save').click();
  await expect(page.getByTestId('config-section-skills')).toContainText('已保存', { timeout: 15_000 });
  const expected = before.includes('platform-model')
    ? before.filter((id) => id !== 'platform-model')
    : [...before, 'platform-model'];
  await expect
    .poll(async () => skillsOf(await detailOf(hub, leader.agentId)), { timeout: 15_000 })
    .toEqual(expected);
});
