import fs from 'node:fs';
import path from 'node:path';
import { test, expect } from '@playwright/test';
import {
  apiFetch,
  createLeaderApi,
  ensureOnboardingCompleted,
  getCoSApi,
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

test('S1 skill repository CRUD, independent leader/niuma selections, next Start refresh', async () => {
  const hub = hubState();
  // Creates the base instance if this spec is run alone (CoS defaults matter below).
  await ensureOnboardingCompleted(hub);

  // prompt-v10 seed: exactly the 9 builtin platform skills, in the fixed
  // CoS 5 → Leader 3 → Niuma 1 order.
  const seeded = await apiFetch(hub, '/api/v1/skills');
  expect(seeded.status).toBe(200);
  const seededList = skillList(seeded.body);
  const seededIds = seededList.map((s) => s.id || s.slug).sort();
  expect(seededIds).toEqual([
    'advance-issue',
    'chat-requirements',
    'do-task',
    'kickoff-project',
    'lead-niuma',
    'review-frame',
    'show-boss-page',
    'talk-to-leaders',
    'write-frame',
  ]);
  expect(seededList.filter((s) => s.createdByKind === 'platform').length).toBe(9);
  for (const retired of [
    'platform-model',
    'managing-up',
    'team-delivery',
    'task-execution',
    'task-framing',
    'project-playbook',
    'review-practice',
    'run-a-track',
    'boss-alignment',
    'team-roles',
    'cos-duty',
    'git-workflow',
    'issue-design',
    'boss-communication',
  ]) {
    expect(seededIds).not.toContain(retired);
  }
  // Boss-controlled default selection: exactly the 3 prompt-v10 Leader
  // defaults. defaultSelected marks only the new-Leader default set; the CoS
  // 5 and Niuma 1 come from their own role default lists.
  const defaultIds = seededList.filter((s) => s.defaultSelected).map((s) => s.id || s.slug).sort();
  expect(defaultIds).toEqual(['advance-issue', 'lead-niuma', 'write-frame']);
  // Fixed prompt-v10 names for all 9 builtins.
  const skillNames = Object.fromEntries(seededList.map((s) => [s.id, s.name]));
  expect(skillNames).toEqual({
    'chat-requirements': '聊需求',
    'kickoff-project': '立项开工',
    'talk-to-leaders': '和 Leader 沟通',
    'review-frame': '看 Frame 和验收',
    'show-boss-page': '带 Boss 看页面',
    'write-frame': '写 Frame',
    'advance-issue': '推进 issue',
    'lead-niuma': '带 Niuma',
    'do-task': '做 task',
  });
  for (const skill of seededList) {
    expect(skill.description, `skill ${skill.id} description`).toBeTruthy();
    expect(skill.description, `skill ${skill.id} description`).not.toMatch(/\*\*/);
  }
  // write-frame is a Leader default-selected builtin: Chinese name, explicit
  // short description, and body without the H1 title.
  const writeFrame = seededList.find((s) => s.id === 'write-frame');
  expect(writeFrame?.name).toBe('写 Frame');
  expect(writeFrame?.description).toContain('先写怎样算完成');
  expect(writeFrame?.defaultSelected).toBe(true);
  for (const id of ['chat-requirements', 'kickoff-project', 'talk-to-leaders', 'review-frame', 'show-boss-page', 'do-task']) {
    expect(seededList.find((s) => s.id === id)?.defaultSelected, `${id} defaultSelected`).toBe(false);
  }
  const writeFrameDetail = await apiFetch(hub, '/api/v1/skills/write-frame');
  expect(writeFrameDetail.status).toBe(200);
  const writeFrameBody = writeFrameDetail.body.data?.skill?.body || writeFrameDetail.body.data?.body || '';
  expect(writeFrameBody).not.toMatch(/^# /);
  expect(writeFrameBody).toContain('先写怎样算完成');
  expect(writeFrameBody).toContain('拆成哪些 task');
  // do-task is the single Niuma builtin: Chinese name, explicit description,
  // and its own body.
  const doTask = seededList.find((s) => s.id === 'do-task');
  expect(doTask?.name).toBe('做 task');
  expect(doTask?.description).toContain('按 Brief 做 task');
  const doTaskDetail = await apiFetch(hub, '/api/v1/skills/do-task');
  expect(doTaskDetail.status).toBe(200);
  const doTaskBody = doTaskDetail.body.data?.skill?.body || doTaskDetail.body.data?.body || '';
  expect(doTaskBody).toContain('读 Brief（`task_read`）和 Playbook（`playbook_read`）');
  expect(doTaskBody).toContain('只动 Brief 里写的地方');
  expect(doTaskBody).toContain('先写没做到和没验证的');

  // CoS singleton defaults to the 5 prompt-v10 CoS skills (sorted ids).
  const cos = await getCoSApi(hub);
  expect(cos?.skills).toEqual([
    'chat-requirements',
    'kickoff-project',
    'review-frame',
    'show-boss-page',
    'talk-to-leaders',
  ]);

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
  // New leaders start from the 3 default-selected Leader skills (prompt-v10).
  expect([...skillsOf(await detailOf(hub, leaderA.agentId))].sort()).toEqual([
    'advance-issue',
    'lead-niuma',
    'write-frame',
  ]);
  expect([...skillsOf(await detailOf(hub, leaderB.agentId))].sort()).toEqual([
    'advance-issue',
    'lead-niuma',
    'write-frame',
  ]);
  const setA = await apiFetch(hub, `/api/v1/agents/${leaderA.agentId}/config`, {
    method: 'PATCH',
    body: JSON.stringify({ skills: ['chat-requirements'] }),
  });
  expect(setA.status).toBe(200);
  const setB = await apiFetch(hub, `/api/v1/agents/${leaderB.agentId}/config`, {
    method: 'PATCH',
    body: JSON.stringify({ skills: ['write-frame'] }),
  });
  expect(setB.status).toBe(200);

  const aDetail = await detailOf(hub, leaderA.agentId);
  const bDetail = await detailOf(hub, leaderB.agentId);
  expect(skillsOf(aDetail)).toEqual(['chat-requirements']);
  expect(skillsOf(bDetail)).toEqual(['write-frame']);

  // Leader creates a niuma with its own skills; no inheritance from the leader.
  const spawned = await mcpTool(hub, leaderA.token, 'worker_spawn', {
    name: uid('E2E Skills niuma'),
    prompt: '负责技能验证与证据。',
    skills: ['advance-issue', 'do-task'],
  });
  const niumaId = spawned.agent.id;
  let niuma = await detailOf(hub, niumaId);
  expect(skillsOf(niuma)).toEqual(['advance-issue', 'do-task']);

  // worker_config applies the new skill set. 8-T3: no in-place hot reload or
  // Stop→Start; the new selection takes effect on the next delivery / fresh Start.
  const updated = await mcpTool(hub, leaderA.token, 'worker_config', {
    agentId: niumaId,
    skills: ['chat-requirements', 'review-frame'],
  });
  await expect
    .poll(async () => skillsOf(await detailOf(hub, niumaId)).join(','), { timeout: 15_000 })
    .toBe('chat-requirements,review-frame');
  expect(updated).toBeTruthy();
  expect(updated.hotReloaded).toBeFalsy();

  // Prompt artifacts are rebuilt from the saved selection on the next
  // Start/Restart (skills.json + system.md). M6.3: agents execute on the
  // auto-started local Node, so runtime prompt artifacts live in the local
  // Node data dir (<hubDataDir>-node/agents/<id>).
  const restarted = await apiFetch(hub, `/api/v1/agents/${niumaId}/restart`, { method: 'POST' });
  expect(restarted.status).toBe(200);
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
    .toBe('chat-requirements,review-frame');
  const system = fs.readFileSync(path.join(promptDir, 'system.md'), 'utf8');
  expect(system).toContain('聊需求');
  expect(system).toContain('看 Frame 和验收');

  // Deleting a referenced skill is allowed; hydration skips the missing id.
  const setWithCustom = await apiFetch(hub, `/api/v1/agents/${leaderB.agentId}/config`, {
    method: 'PATCH',
    body: JSON.stringify({ skills: ['chat-requirements', customSlug] }),
  });
  expect(setWithCustom.status).toBe(200);
  const del = await apiFetch(hub, `/api/v1/skills/${customSlug}`, { method: 'DELETE' });
  expect(del.status).toBe(200);
  await expect
    .poll(async () => skillsOf(await detailOf(hub, leaderB.agentId)).join(','), { timeout: 15_000 })
    .toBe('chat-requirements');
});

test('S1-UI skills repo editor on /settings/skills and leader skill selection on /agents/:id', async ({ page }) => {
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
  const bossRow = page.locator('[data-testid="skill-row"][data-skill-id="write-frame"]');
  await expect(bossRow).toBeVisible({ timeout: 15_000 });
  await expect(bossRow).toHaveAttribute('data-created-by-kind', 'platform');
  await expect(bossRow).toHaveAttribute('data-default-selected', 'true');
  await expect(bossRow.getByTestId('skill-row-owner-tag')).toHaveText('平台自带');
  await expect(bossRow.getByTestId('skill-row-default-tag')).toBeVisible();
  await expect(bossRow).toContainText('写 Frame');
  // advance-issue and lead-niuma are the other two default-selected Leader
  // builtins; chat-requirements / do-task are platform builtins that stay
  // selectable but are not default-selected.
  const issueRow = page.locator('[data-testid="skill-row"][data-skill-id="advance-issue"]');
  await expect(issueRow).toBeVisible({ timeout: 15_000 });
  await expect(issueRow).toHaveAttribute('data-created-by-kind', 'platform');
  await expect(issueRow).toHaveAttribute('data-default-selected', 'true');
  await expect(issueRow.getByTestId('skill-row-default-tag')).toBeVisible();
  await expect(issueRow).toContainText('推进 issue');
  const leadRow = page.locator('[data-testid="skill-row"][data-skill-id="lead-niuma"]');
  await expect(leadRow).toBeVisible({ timeout: 15_000 });
  await expect(leadRow).toHaveAttribute('data-created-by-kind', 'platform');
  await expect(leadRow).toHaveAttribute('data-default-selected', 'true');
  await expect(leadRow).toContainText('带 Niuma');
  const chatRow = page.locator('[data-testid="skill-row"][data-skill-id="chat-requirements"]');
  await expect(chatRow).toBeVisible({ timeout: 15_000 });
  await expect(chatRow).toHaveAttribute('data-created-by-kind', 'platform');
  await expect(chatRow).toHaveAttribute('data-default-selected', 'false');
  await expect(chatRow.getByTestId('skill-row-default-tag')).toHaveCount(0);
  await expect(chatRow).toContainText('聊需求');
  const doTaskRow = page.locator('[data-testid="skill-row"][data-skill-id="do-task"]');
  await expect(doTaskRow).toHaveAttribute('data-created-by-kind', 'platform');
  await expect(doTaskRow).toHaveAttribute('data-default-selected', 'false');
  await expect(doTaskRow.getByTestId('skill-row-default-tag')).toHaveCount(0);
  await expect(doTaskRow).toContainText('做 task');
  for (const retired of [
    'platform-model',
    'managing-up',
    'team-delivery',
    'task-execution',
    'task-framing',
    'project-playbook',
    'review-practice',
    'run-a-track',
    'boss-alignment',
    'team-roles',
    'cos-duty',
    'git-workflow',
    'issue-design',
    'boss-communication',
  ]) {
    await expect(page.locator(`[data-testid="skill-row"][data-skill-id="${retired}"]`)).toHaveCount(0);
  }

  await page.getByTestId('skills-search').fill('review-frame');
  await expect(page.locator('[data-testid="skill-row"][data-skill-id="review-frame"]')).toBeVisible();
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

  // Leader config (route `/agents/:id`): boss toggles this leader's skill set
  // from the shared repo.
  const before = skillsOf(await detailOf(hub, leader.agentId));
  await page.goto(`${hub.baseURL}/agents/${leader.agentId}`, { waitUntil: 'domcontentloaded' });
  await expect(page.getByTestId('leader-config-panel')).toBeVisible({ timeout: 20_000 });
  await page.getByTestId('config-tab-skills').click();

  // LeaderConfig mounts with the shared repo skills before getAgentDetail /
  // applyDetail resolves: the checkbox is visible early but does not yet
  // reflect this leader's effective selection. Wait for the detail-driven
  // state (name value + checked state == before) before toggling; a late
  // applyDetail would otherwise overwrite the click and save would post the
  // default 3-skill set (full-suite flake).
  // Feedback 195: Skills is a two-column enable picker (left = unselected,
  // right = selected) with no detail pane.
  const unselectedCol = page.getByTestId('leader-skill-unselected');
  const selectedCol = page.getByTestId('leader-skill-selected');
  await expect(unselectedCol).toContainText('未启用');
  await expect(selectedCol).toContainText('已启用');
  await expect(page.getByTestId('leader-skill-detail')).toHaveCount(0);
  const wasSelected = before.includes('write-frame');
  const modelBox = page.getByTestId('leader-skill-write-frame');
  await expect(modelBox).toBeVisible({ timeout: 15_000 });
  await expect(page.getByTestId('config-name-input')).toHaveValue(leader.agent.name, { timeout: 15_000 });
  const modelCheckbox = modelBox.locator('input[type="checkbox"]');
  if (wasSelected) {
    await expect(modelCheckbox).toBeChecked({ timeout: 15_000 });
    await expect(selectedCol.getByTestId('leader-skill-write-frame')).toBeVisible();
  } else {
    await expect(modelCheckbox).not.toBeChecked({ timeout: 15_000 });
    await expect(unselectedCol.getByTestId('leader-skill-write-frame')).toBeVisible();
  }
  await expect(page.getByTestId('config-skills-save')).toBeEnabled({ timeout: 15_000 });
  // Feedback 196: clicking the row text does not toggle; only the checkbox does.
  await modelBox.locator('.skill-name').click();
  await expect(modelCheckbox).toBeChecked({ checked: wasSelected, timeout: 5_000 });
  await expect(page.getByTestId('config-skills-save')).toBeEnabled({ timeout: 5_000 });
  await modelCheckbox.click();
  // The click sticks and the row moves to the opposite column (195/196).
  await expect(modelCheckbox).toBeChecked({ checked: !wasSelected, timeout: 10_000 });
  await expect((wasSelected ? unselectedCol : selectedCol).getByTestId('leader-skill-write-frame')).toBeVisible();
  await page.getByTestId('config-skills-save').click();
  await expect(page.getByTestId('config-section-skills')).toContainText('已保存', { timeout: 15_000 });
  const expected = wasSelected
    ? before.filter((id) => id !== 'write-frame')
    : [...before, 'write-frame'];
  await expect
    .poll(async () => skillsOf(await detailOf(hub, leader.agentId)), { timeout: 15_000 })
    .toEqual(expected);
});
