import { test, expect } from '@playwright/test';
import {
  apiFetch,
  createLeaderApi,
  getSecretaryApi,
  go,
  hubState,
  openShell,
  uid,
  waitUntilApi,
} from '../helpers.mjs';

const FIXED_KEYS = ['platformIntro', 'collaborationWorkflow', 'hardRules'];

function layerOf(preview, key) {
  return (preview?.layers || []).find((layer) => layer.key === key);
}

async function metaPromptDefaults(hub) {
  const meta = await apiFetch(hub, '/api/v1/meta');
  expect(meta.status).toBe(200);
  return meta.body.data.promptDefaults;
}

async function previewOf(hub, agentId) {
  const res = await apiFetch(hub, `/api/v1/agents/${encodeURIComponent(agentId)}/prompt-preview`);
  expect(res.status).toBe(200);
  return res.body.data;
}

// T8 (M9 rewrite): Settings → 05 提示词 is no longer an editable global role
// prompt form. The three fixed layers and the default Secretary / Niuma
// personas are read-only previews; /meta exposes the 7 M9 promptDefaults and
// no legacy role_* fields; legacy [prompts] role_* overrides are ignored by the
// runtime prompt assembly (Secretary old-role bug fixed).
test('T8 Settings 06 fixed layers + default personas are read-only; meta promptDefaults are M9 and legacy role_* overrides are ignored', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('T8 固定层') });
  const pd = await metaPromptDefaults(hub);

  // /meta promptDefaults: exactly the 7 M9 fields, no legacy role_*.
  expect(Object.keys(pd).sort()).toEqual([
    'collaborationWorkflow',
    'defaultLeaderTemplateId',
    'defaultNiumaPersona',
    'defaultSecretaryPersona',
    'hardRules',
    'platformIntro',
    'promptVersion',
  ]);
  for (const retired of ['roleLeader', 'roleNiuma', 'roleSecretary']) {
    expect(pd).not.toHaveProperty(retired);
  }
  expect(pd.defaultLeaderTemplateId).toBe('leader-design-veteran');
  expect(pd.promptVersion).toBe('prompt-v8');
  for (const key of ['platformIntro', 'collaborationWorkflow', 'hardRules', 'defaultSecretaryPersona', 'defaultNiumaPersona']) {
    expect(typeof pd[key], `promptDefaults.${key}`).toBe('string');
    expect(pd[key].length, `promptDefaults.${key} length`).toBeGreaterThan(40);
  }
  expect(pd.collaborationWorkflow).toContain('The secretary helps the boss');
  // prompt-v6 fixed L0 additions (kept in v7): let the niuma own the Brief
  // (no repeated check-ins) and use a reviewer from a different model family
  // when possible.
  expect(pd.collaborationWorkflow).toContain('After you give a Brief, let the niuma own it');
  expect(pd.collaborationWorkflow).toContain("don't check in repeatedly");
  expect(pd.collaborationWorkflow).toContain('different model family');
  // prompt-v7 fixed L0 additions: reply first then work, room member
  // awareness, and requirement_owner-only ownership changes.
  expect(pd.collaborationWorkflow).toContain('Reply first, then work');
  expect(pd.collaborationWorkflow).toContain('room_members');
  expect(pd.collaborationWorkflow).toContain('currentRoomMembers');
  expect(pd.collaborationWorkflow).toContain('requirement_owner');
  expect(pd.collaborationWorkflow).toContain('requirement_update');
  expect(pd.collaborationWorkflow).toContain('in-flight');
  // prompt-v8 fixed L0 additions: ack-first for leaders and niuma alike with
  // own-words restatement + next step, no_reply boundary, working/thinking
  // indicator is status only, and Rollup default = task-by-task status.
  expect(pd.collaborationWorkflow).toContain('for leaders and niuma alike');
  expect(pd.collaborationWorkflow).toContain('own-words restatement');
  expect(pd.collaborationWorkflow).toContain('purely informational or unrelated messages');
  expect(pd.collaborationWorkflow).toContain('working/thinking indicator');
  expect(pd.collaborationWorkflow).toContain('task-by-task status');
  expect(pd.collaborationWorkflow).toContain('acceptance Rollup');

  // No editable global role prompt fields anywhere in Settings 06.
  await openShell(page, { path: '/settings/prompts' });
  await expect(page.getByTestId('settings-panel')).toBeVisible({ timeout: 20_000 });
  const section = page.getByTestId('settings-section-prompts');
  await expect(section).toBeVisible({ timeout: 20_000 });
  await expect(page.getByTestId('prompts-section')).toBeVisible({ timeout: 20_000 });
  await expect(section.getByTestId('settings-save')).toHaveCount(0);
  await expect(page.locator('[data-testid^="settings-prompt-role-"]')).toHaveCount(0);

  // Fixed layers: read-only text, version tag, all three product-fixed layers.
  const fixedBlock = page.getByTestId('prompt-fixed-layers');
  await expect(fixedBlock).toBeVisible();
  await expect(page.getByTestId('prompt-layer-version')).toHaveText(pd.promptVersion);
  await expect(page.getByTestId('prompt-layer-platform')).toContainText(pd.platformIntro);
  await expect(page.getByTestId('prompt-layer-workflow')).toContainText(pd.collaborationWorkflow);
  await expect(page.getByTestId('prompt-layer-workflow')).toContainText('After you give a Brief, let the niuma own it');
  await expect(page.getByTestId('prompt-layer-workflow')).toContainText('different model family');
  await expect(page.getByTestId('prompt-layer-hardrules')).toContainText(pd.hardRules);
  await expect(fixedBlock.locator('textarea, input, select, [contenteditable="true"]')).toHaveCount(0);

  // Default Secretary / Niuma personas: read-only, from meta.
  const defaults = page.getByTestId('prompt-default-personas');
  await expect(defaults).toBeVisible();
  await expect(page.getByTestId('prompt-default-secretary')).toContainText(pd.defaultSecretaryPersona);
  await expect(page.getByTestId('prompt-default-niuma')).toContainText(pd.defaultNiumaPersona);
  await expect(defaults.locator('textarea, input, select, [contenteditable="true"]')).toHaveCount(0);

  // The Secretary entry links to Settings → Secretary.
  await page.getByTestId('prompt-open-secretary').click();
  await expect(page).toHaveURL(/\/settings\/secretary$/, { timeout: 15_000 });
  await expect(page.getByTestId('settings-section-secretary')).toBeVisible({ timeout: 15_000 });
  await expect(page.getByTestId('settings-section-secretary')).toContainText('Secretary 人格（Persona）');
  await go(page, '/settings/prompts');
  await expect(page.getByTestId('prompts-section')).toBeVisible({ timeout: 20_000 });

  // Prompt preview: fixed L0/L1 layers + hard rules always injected; leader
  // persona comes from the default builtin template; Secretary gets its own
  // default persona (not the leader role layer).
  const templates = (await apiFetch(hub, '/api/v1/persona-templates?role=leader')).body.data.templates;
  const defaultLeaderTemplate = templates.find((tpl) => tpl.id === 'leader-design-veteran');
  expect(defaultLeaderTemplate?.builtin).toBe(true);

  const leaderPreview = await previewOf(hub, leader.agentId);
  expect(leaderPreview.role).toBe('leader');
  expect(leaderPreview.promptVersion).toBe(pd.promptVersion);
  expect((leaderPreview.layers || []).map((layer) => layer.key)).toEqual([
    'platformIntro',
    'collaborationWorkflow',
    'persona',
    'skills',
    'hardRules',
  ]);
  for (const key of FIXED_KEYS) {
    expect(layerOf(leaderPreview, key)?.text, `leader preview ${key}`).toBe(pd[key]);
    expect(layerOf(leaderPreview, key)?.source).toBe('fixed');
    expect(layerOf(leaderPreview, key)?.included).toBe(true);
    expect(leaderPreview.text).toContain(pd[key]);
  }
  expect(layerOf(leaderPreview, 'persona')?.text).toBe(defaultLeaderTemplate.body);
  expect(layerOf(leaderPreview, 'persona')?.included).toBe(true);
  // prompt-v6 + prompt-v7 + prompt-v8 additions are present in the real
  // assembled prompt text too.
  expect(leaderPreview.text).toContain('After you give a Brief, let the niuma own it');
  expect(leaderPreview.text).toContain("don't check in repeatedly");
  expect(leaderPreview.text).toContain('different model family');
  expect(leaderPreview.text).toContain('Reply first, then work');
  expect(leaderPreview.text).toContain('for leaders and niuma alike');
  expect(leaderPreview.text).toContain('working/thinking indicator');
  expect(leaderPreview.text).toContain('task-by-task status');
  expect(leaderPreview.text).toContain('room_members');
  expect(leaderPreview.text).toContain('requirement_owner');
  expect(layerOf(leaderPreview, 'skills')?.source).toBe('prompt');
  expect([...(leaderPreview.skillIds || [])].sort()).toEqual([
    'managing-up',
    'platform-model',
    'project-playbook',
    'task-execution',
    'task-framing',
    'team-delivery',
  ]);

  const secretary = await getSecretaryApi(hub);
  const secretaryPreview = await previewOf(hub, 'secretary');
  expect(secretaryPreview.role).toBe('secretary');
  expect(secretaryPreview.promptVersion).toBe(pd.promptVersion);
  expect((secretaryPreview.layers || []).map((layer) => layer.key)).toEqual([
    'platformIntro',
    'collaborationWorkflow',
    'persona',
    'skills',
    'hardRules',
  ]);
  for (const key of FIXED_KEYS) {
    expect(layerOf(secretaryPreview, key)?.text, `secretary preview ${key}`).toBe(pd[key]);
  }
  expect(layerOf(secretaryPreview, 'persona')?.text).toBe(secretary.prompt || pd.defaultSecretaryPersona);
  expect(layerOf(secretaryPreview, 'persona')?.text).not.toBe(defaultLeaderTemplate.body);
  expect(secretaryPreview.text).toContain('The secretary helps the boss');
  expect(secretaryPreview.text).toContain('After you give a Brief, let the niuma own it');
  expect(secretaryPreview.text).toContain('different model family');
  expect([...(secretaryPreview.skillIds || [])]).toEqual(['managing-up']);

  // Fixed layers are always present even for the explicit no-persona baseline.
  const noneRes = await apiFetch(hub, '/api/v1/agents', {
    method: 'POST',
    body: JSON.stringify({ role: 'leader', runtime: 'fake', name: uid('T8 无人格'), personaTemplateId: 'none' }),
  });
  expect(noneRes.status).toBe(200);
  const noneId = noneRes.body.data.agent.id;
  const nonePreview = await previewOf(hub, noneId);
  expect(nonePreview.personaSource).toBe('none');
  expect(nonePreview.personaTemplateId).toBe('none');
  expect(layerOf(nonePreview, 'persona')?.text).toBe('');
  expect(layerOf(nonePreview, 'persona')?.included).toBe(false);
  for (const key of FIXED_KEYS) {
    expect(layerOf(nonePreview, key)?.text, `none preview ${key}`).toBe(pd[key]);
    expect(layerOf(nonePreview, key)?.included).toBe(true);
  }
  expect(layerOf(nonePreview, 'skills')?.included).toBe(true);

  // Legacy [prompts] role_* overrides remain parseable (compat) but are NOT
  // active: meta and prompt assembly stay unchanged (old Secretary role bug).
  const legacy = await apiFetch(hub, '/api/v1/settings', {
    method: 'PATCH',
    body: JSON.stringify({
      prompts: {
        roleLeader: 'LEGACY-LEADER-ROLE-SHOULD-BE-IGNORED',
        roleNiuma: 'LEGACY-NIUMA-ROLE-SHOULD-BE-IGNORED',
        roleSecretary: 'LEGACY-SECRETARY-ROLE-SHOULD-BE-IGNORED',
      },
    }),
  });
  expect(legacy.status).toBe(200);
  const pdAfter = await metaPromptDefaults(hub);
  expect(JSON.stringify(pdAfter)).toBe(JSON.stringify(pd));
  expect(pdAfter).not.toHaveProperty('roleSecretary');
  const leaderAfter = await previewOf(hub, leader.agentId);
  const secretaryAfter = await previewOf(hub, 'secretary');
  expect(JSON.stringify(leaderAfter)).toBe(JSON.stringify(leaderPreview));
  expect(JSON.stringify(secretaryAfter)).toBe(JSON.stringify(secretaryPreview));
  expect(JSON.stringify(leaderAfter)).not.toContain('LEGACY-');
  expect(JSON.stringify(secretaryAfter)).not.toContain('LEGACY-');
});

// T8 (M9 leader template library): 3 builtin leader templates read-only;
// custom template create → edit → apply/open → delete through the real Settings
// 06 UI; builtin PATCH/DELETE are refused by the API.
test('T8 Leader template library: 3 builtin read-only, custom create/edit/apply/delete via Settings 06', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('T8 模板 Leader') });
  const templateName = `E2E 人格模板 ${uid('tpl')}`;
  const editedName = `${templateName} 改`;
  const bodyText = `M9 自定义人格正文 ${uid('body')}：先给结论，再给证据。`;
  const editedBody = `${bodyText}（已编辑）`;

  await openShell(page, { path: '/settings/prompts' });
  await expect(page.getByTestId('prompts-section')).toBeVisible({ timeout: 20_000 });
  const library = page.getByTestId('prompt-template-library');
  await expect(library).toBeVisible();
  await expect(page.getByTestId('prompt-template-new')).toBeVisible();

  // Only the 3 builtin leader templates are in the leader library (secretary /
  // niuma defaults are exposed in the read-only block, not as leader choices).
  const builtinRows = page.locator('[data-testid="prompt-template-row"][data-builtin="true"]');
  await expect(builtinRows).toHaveCount(3, { timeout: 15_000 });
  expect(await builtinRows.evaluateAll((els) => els.map((el) => el.getAttribute('data-template-id')))).toEqual([
    'leader-design-veteran',
    'leader-eng-pragmatic',
    'leader-product-delivery',
  ]);
  for (const other of ['secretary-default', 'niuma-default']) {
    await expect(page.locator(`[data-testid="prompt-template-row"][data-template-id="${other}"]`)).toHaveCount(0);
  }
  for (const id of ['leader-design-veteran', 'leader-eng-pragmatic', 'leader-product-delivery']) {
    const row = page.locator(`[data-testid="prompt-template-row"][data-template-id="${id}"]`);
    await expect(row.getByTestId('prompt-template-origin')).toHaveText('内置 · 只读');
    await expect(row.getByTestId('prompt-template-view')).toBeVisible();
    await expect(row.getByTestId('prompt-template-edit')).toHaveCount(0);
    await expect(row.getByTestId('prompt-template-delete')).toHaveCount(0);
  }

  // Viewing a builtin opens the editor read-only (no save, disabled fields).
  const builtinTemplates = (await apiFetch(hub, '/api/v1/persona-templates?role=leader')).body.data.templates;
  const veteran = builtinTemplates.find((tpl) => tpl.id === 'leader-design-veteran');
  await page
    .locator('[data-testid="prompt-template-row"][data-template-id="leader-design-veteran"]')
    .getByTestId('prompt-template-view')
    .click();
  const editor = page.getByTestId('persona-template-editor');
  await expect(editor).toBeVisible({ timeout: 10_000 });
  await expect(editor).toHaveAttribute('data-readonly', 'true');
  await expect(page.getByTestId('persona-template-editor-readonly-note')).toBeVisible();
  await expect(page.getByTestId('persona-template-editor-name')).toBeDisabled();
  await expect(page.getByTestId('persona-template-editor-name')).toHaveValue(veteran.name);
  await expect(page.getByTestId('persona-template-editor-body')).toBeDisabled();
  await expect(page.getByTestId('persona-template-editor-body')).toHaveValue(veteran.body);
  await expect(page.getByTestId('persona-template-editor-save')).toHaveCount(0);
  await page.getByTestId('persona-template-editor-cancel').click();
  await expect(editor).toHaveCount(0);

  // Builtin templates are read-only through the API too.
  for (const method of ['PATCH', 'DELETE']) {
    const res = await apiFetch(hub, '/api/v1/persona-templates/leader-design-veteran', {
      method,
      body: method === 'PATCH' ? JSON.stringify({ name: 'hacked' }) : undefined,
    });
    expect(res.status, `${method} builtin`).toBe(403);
    expect(res.body.error?.code).toBe('FORBIDDEN');
  }
  const veteranAfter = (await apiFetch(hub, '/api/v1/persona-templates?role=leader')).body.data.templates.find(
    (tpl) => tpl.id === 'leader-design-veteran',
  );
  expect(veteranAfter.name).toBe(veteran.name);
  expect(veteranAfter.body).toBe(veteran.body);

  // Create a custom template through the editor dialog.
  await page.getByTestId('prompt-template-new').click();
  await expect(editor).toBeVisible({ timeout: 10_000 });
  await expect(editor).toHaveAttribute('data-readonly', 'false');
  await page.getByTestId('persona-template-editor-name').fill(templateName);
  await page.getByTestId('persona-template-editor-description').fill('E2E 自定义 Leader 人格');
  await page.getByTestId('persona-template-editor-body').fill(bodyText);
  await expect(page.getByTestId('persona-template-editor-save')).toBeEnabled();
  await page.getByTestId('persona-template-editor-save').click();
  await expect(editor).toHaveCount(0, { timeout: 15_000 });

  const created = await waitUntilApi(async () => {
    const res = await apiFetch(hub, '/api/v1/persona-templates?includeDisabled=1');
    return res.body?.data?.templates?.find((tpl) => tpl.name === templateName && tpl.builtin === false) || null;
  }, { timeout: 15_000, message: 'custom persona template created' });
  const customId = created.id;
  expect(created.builtin).toBe(false);
  expect(created.role).toBe('leader');
  expect(created.enabled).toBe(true);
  expect(created.description).toBe('E2E 自定义 Leader 人格');
  expect(created.body).toBe(bodyText);
  expect(created.createdByKind).toBe('boss');

  const customRow = page.locator(`[data-testid="prompt-template-row"][data-template-id="${customId}"]`);
  await expect(customRow).toBeVisible({ timeout: 15_000 });
  await expect(customRow).toHaveAttribute('data-builtin', 'false');
  await expect(customRow.getByTestId('prompt-template-origin')).toHaveText('自定义');
  await expect(customRow).toContainText(templateName);
  await expect(customRow.getByTestId('prompt-template-edit')).toBeVisible();
  await expect(customRow.getByTestId('prompt-template-delete')).toBeVisible();

  // Edit the custom template (name + body) and persist through the API.
  await customRow.getByTestId('prompt-template-edit').click();
  await expect(editor).toBeVisible({ timeout: 10_000 });
  await expect(editor).toHaveAttribute('data-readonly', 'false');
  await expect(page.getByTestId('persona-template-editor-name')).toHaveValue(templateName);
  await page.getByTestId('persona-template-editor-name').fill(editedName);
  await page.getByTestId('persona-template-editor-body').fill(editedBody);
  await page.getByTestId('persona-template-editor-save').click();
  await expect(editor).toHaveCount(0, { timeout: 15_000 });
  await expect(customRow).toContainText(editedName, { timeout: 15_000 });
  const edited = await waitUntilApi(async () => {
    const res = await apiFetch(hub, '/api/v1/persona-templates?includeDisabled=1');
    const found = res.body?.data?.templates?.find((tpl) => tpl.id === customId);
    return found?.name === editedName && found?.body === editedBody ? found : null;
  }, { timeout: 15_000, message: 'custom persona template edited' });
  expect(edited.builtin).toBe(false);

  // Apply selector opens the chosen leader's config; it does not mutate the
  // leader by itself and the picker lists only custom/builtin leader templates.
  const applySelect = page.getByTestId('prompt-template-apply-leader-select');
  await expect(page.getByTestId('prompt-template-apply-open')).toBeDisabled();
  const applyOptions = await applySelect.locator('option').allTextContents();
  expect(applyOptions.some((label) => label.includes(leader.agentId))).toBe(true);
  await applySelect.selectOption(leader.agentId);
  await expect(page.getByTestId('prompt-template-apply-open')).toBeEnabled();
  await page.getByTestId('prompt-template-apply-open').click();
  await expect(page).toHaveURL(new RegExp(`/leaders/${leader.agentId}/config$`), { timeout: 15_000 });
  await expect(page.getByTestId('leader-config-panel')).toBeVisible({ timeout: 20_000 });
  // Opening the config does not auto-apply our custom template.
  const detailBeforeApply = await apiFetch(hub, `/api/v1/agents/${leader.agentId}`);
  expect(detailBeforeApply.body.data.config.personaTemplateId || '').not.toBe(customId);

  // Delete the custom template through the library UI with the confirm dialog.
  await go(page, '/settings/prompts');
  await expect(page.getByTestId('prompt-template-library')).toBeVisible({ timeout: 20_000 });
  await expect(customRow).toBeVisible({ timeout: 15_000 });
  await customRow.getByTestId('prompt-template-delete').click();
  await expect(page.getByTestId('confirm-dialog')).toBeVisible();
  await page.getByTestId('prompt-template-delete-confirm').click();
  await expect(customRow).toHaveCount(0, { timeout: 15_000 });
  await waitUntilApi(async () => {
    const res = await apiFetch(hub, '/api/v1/persona-templates?includeDisabled=1');
    return !(res.body?.data?.templates || []).some((tpl) => tpl.id === customId);
  }, { timeout: 15_000, message: 'custom persona template deleted' });
  await expect(builtinRows).toHaveCount(3);
});
