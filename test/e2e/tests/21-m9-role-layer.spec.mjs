import { test, expect } from '@playwright/test';
import {
  apiFetch,
  hubState,
  listAgentsApi,
  openShell,
  uid,
  waitUntilApi,
} from '../helpers.mjs';

const FIXED_KEYS = ['commonPrompt', 'rolePrompt', 'hardRules'];
const expectedFixed = (pd) => ({ commonPrompt: pd.commonPrompt, rolePrompt: pd.leaderPrompt, hardRules: pd.hardRules });
const layerOf = (preview, key) => (preview?.layers || []).find((layer) => layer.key === key);

async function templates(hub, query = '?role=leader&includeDisabled=1') {
  const res = await apiFetch(hub, `/api/v1/persona-templates${query}`);
  expect(res.status).toBe(200);
  return res.body.data.templates || [];
}

async function metaDefaults(hub) {
  const meta = await apiFetch(hub, '/api/v1/meta');
  expect(meta.status).toBe(200);
  return meta.body.data.promptDefaults;
}

async function agentDetail(hub, agentId) {
  const res = await apiFetch(hub, `/api/v1/agents/${encodeURIComponent(agentId)}`);
  expect(res.status).toBe(200);
  return res.body.data;
}

async function promptPreview(hub, agentId) {
  const res = await apiFetch(hub, `/api/v1/agents/${encodeURIComponent(agentId)}/prompt-preview`);
  expect(res.status).toBe(200);
  return res.body.data;
}

// M9 role-layer coverage A: CreateLeaderDialog picks a persona template,
// prefills the editable persona body, keeps edits, and records the source
// template as provenance; LeaderConfig shows the fixed layers read-only,
// saves an edited persona, saves it as a custom template and reapplies it.
// Deleting the template never rewrites the existing leader (copy-on-create).
test('M9 leader persona template: dialog select/prefill/edit → provenance; config fixed layers/save/save-as/reapply', async ({ page }) => {
  const hub = hubState();
  const mark = Date.now().toString(36);
  const pd = await metaDefaults(hub);
  const leaderTemplates = await templates(hub);
  const defaultTpl = leaderTemplates.find((tpl) => tpl.id === 'leader-design-veteran');
  const altTpl = leaderTemplates.find((tpl) => tpl.id === 'leader-eng-pragmatic');
  expect(defaultTpl?.builtin).toBe(true);
  expect(altTpl?.builtin).toBe(true);

  await openShell(page);
  await page.getByTestId('create-leader').click();
  const dialog = page.getByTestId('create-leader-dialog');
  await expect(dialog).toBeVisible({ timeout: 20_000 });

  // Default template + persona prefill come from meta.defaultLeaderTemplateId
  // and the builtin template body; the 3 prompt-v10 Leader default skills are
  // pre-checked.
  const templateSelect = page.getByTestId('leader-template-select');
  await expect(templateSelect).toHaveValue('leader-design-veteran', { timeout: 15_000 });
  await expect(page.getByTestId('dialog-prompt-input')).toHaveValue(defaultTpl.body);
  const dialogSkillBox = (id) =>
    page.getByTestId(`dialog-skill-${id}`).locator('input[type="checkbox"]');
  await expect(dialogSkillBox('write-frame')).toBeChecked({ timeout: 15_000 });
  await expect(dialogSkillBox('advance-issue')).toBeChecked();
  await expect(dialogSkillBox('lead-niuma')).toBeChecked();
  await expect(dialogSkillBox('chat-requirements')).not.toBeChecked();
  await expect(dialogSkillBox('do-task')).not.toBeChecked();
  for (const retired of ['managing-up', 'platform-model', 'project-playbook', 'task-execution', 'task-framing', 'team-delivery', 'review-practice']) {
    await expect(page.getByTestId(`dialog-skill-${retired}`)).toHaveCount(0);
  }
  await expect(page.getByTestId('dialog-skill-cos-duty')).toHaveCount(0);

  // Selecting another builtin template refills the editable persona body.
  await templateSelect.selectOption('leader-eng-pragmatic');
  await expect(page.getByTestId('dialog-prompt-input')).toHaveValue(altTpl.body);

  // Edit the prefilled body and create the leader on the fake runtime.
  const leaderName = `M9 模板 Leader ${mark}`;
  const editedPrompt = `${altTpl.body}\n\nE2E 个性化补充 ${mark}`;
  await page.getByTestId('dialog-name-input').fill(leaderName);
  await page.getByTestId('dialog-prompt-input').fill(editedPrompt);
  await page.getByTestId('dialog-runtime-select').selectOption('fake');
  await expect(page.getByTestId('dialog-submit')).toBeEnabled({ timeout: 15_000 });
  await page.getByTestId('dialog-submit').click();
  await expect(dialog).toHaveCount(0, { timeout: 25_000 });

  const created = await waitUntilApi(async () => {
    const list = await listAgentsApi(hub, '?role=leader');
    return list.find((agent) => agent.name === leaderName) || null;
  }, { timeout: 20_000, message: 'leader created from CreateLeaderDialog' });
  const leaderId = created.id;
  await expect(page).toHaveURL(new RegExp(`/rooms/[^/]+$`), { timeout: 20_000 });
  await expect(page.getByTestId('room-name')).toHaveText(leaderName, { timeout: 20_000 });

  // Persisted config: edited persona is stored verbatim, provenance points to
  // the selected template, and the 3 prompt-v10 Leader default skills are
  // selected.
  const detail = await agentDetail(hub, leaderId);
  expect(detail.config.prompt).toBe(editedPrompt);
  expect(detail.config.personaTemplateId).toBe('leader-eng-pragmatic');
  expect(detail.effectiveConfig.prompt).toBe(editedPrompt);
  expect([...(detail.effectiveConfig.skills || [])].sort()).toEqual([
    'advance-issue',
    'lead-niuma',
    'write-frame',
  ]);

  // Prompt preview: fixed layers from meta + edited persona + skills + hard rules.
  const preview0 = await promptPreview(hub, leaderId);
  expect((preview0.layers || []).map((layer) => layer.key)).toEqual([
    'commonPrompt',
    'rolePrompt',
    'persona',
    'skills',
    'hardRules',
  ]);
  const leaderFixed = expectedFixed(pd);
  for (const key of FIXED_KEYS) {
    expect(layerOf(preview0, key)?.text, `preview ${key}`).toBe(leaderFixed[key]);
    expect(layerOf(preview0, key)?.source).toBe('fixed');
    expect(preview0.text).toContain(leaderFixed[key]);
  }
  expect(layerOf(preview0, 'persona')?.text).toBe(editedPrompt);
  expect(layerOf(preview0, 'persona')?.source).toBe('custom');
  expect(layerOf(preview0, 'persona')?.templateId).toBe('leader-eng-pragmatic');
  expect(preview0.personaTemplateId).toBe('leader-eng-pragmatic');
  expect(preview0.personaSource).toBe('custom');
  expect(layerOf(preview0, 'skills')?.source).toBe('prompt');
  expect(preview0.text).toContain(editedPrompt);

  // LeaderConfig: fixed layers read-only preview + provenance + editable persona.
  await expect(page.locator('.room [data-testid="chat-composer"]')).toBeVisible({ timeout: 20_000 });
  await page.locator('.room-head [data-testid="room-info"]').click();
  await expect(page).toHaveURL(new RegExp(`/agents/${leaderId}$`), { timeout: 15_000 });
  await expect(page.getByTestId('leader-config-panel')).toBeVisible({ timeout: 20_000 });
  await expect(page.getByTestId('config-prompt-input')).toHaveValue(editedPrompt, { timeout: 15_000 });
  await expect(page.getByTestId('config-template-select')).toHaveValue('leader-eng-pragmatic');
  await expect(page.getByTestId('config-layer-common')).toContainText(pd.commonPrompt);
  await expect(page.getByTestId('config-layer-role')).toContainText(pd.leaderPrompt);
  await expect(page.getByTestId('config-layer-hardrules')).toContainText(pd.hardRules);
  const fixedLayers = page.locator('[data-testid="config-layer-common"], [data-testid="config-layer-role"], [data-testid="config-layer-hardrules"]');
  await expect(fixedLayers).toHaveCount(3);
  await expect(fixedLayers.locator('textarea, input, select, [contenteditable="true"]')).toHaveCount(0);
  await expect(page.getByTestId('config-persona-source')).toContainText('leader-eng-pragmatic', { timeout: 15_000 });

  // Save an edited persona; provenance and fixed layers stay.
  const configPrompt = `${editedPrompt}\nconfig 补充 ${mark}`;
  await page.getByTestId('config-prompt-input').fill(configPrompt);
  await page.getByTestId('config-save').click();
  await waitUntilApi(async () => {
    const next = await agentDetail(hub, leaderId);
    return next.config.prompt === configPrompt;
  }, { timeout: 20_000, message: 'config persona saved' });
  const savedDetail = await agentDetail(hub, leaderId);
  expect(savedDetail.config.personaTemplateId).toBe('leader-eng-pragmatic');
  const preview1 = await promptPreview(hub, leaderId);
  expect(layerOf(preview1, 'persona')?.text).toBe(configPrompt);
  for (const key of FIXED_KEYS) expect(layerOf(preview1, key)?.text).toBe(leaderFixed[key]);
  await expect(page.getByTestId('config-prompt-input')).toHaveValue(configPrompt, { timeout: 15_000 });

  // 另存为我的模板: copies the current persona body into a custom template and
  // selects it as provenance.
  const savedTemplateName = `M9 另存人格 ${mark}`;
  await page.getByTestId('config-save-template').click();
  const saveDialog = page.getByTestId('config-template-save-dialog');
  await expect(saveDialog).toBeVisible({ timeout: 10_000 });
  await page.getByTestId('config-template-name').fill(savedTemplateName);
  // Feedback 103: the save-as dialog only asks for the template name + body;
  // the old optional description field (and its prefilled value) is gone.
  await expect(saveDialog).not.toContainText('说明（可选）');
  await expect(page.getByTestId('config-template-desc-input')).toHaveCount(0);
  await page.getByTestId('config-template-save-confirm').click();
  await expect(saveDialog).toHaveCount(0, { timeout: 15_000 });
  await expect(page.getByTestId('config-template-saved')).toContainText('已保存为我的模板', { timeout: 15_000 });
  const customTpl = await waitUntilApi(async () => {
    const list = await templates(hub);
    return list.find((tpl) => tpl.name === savedTemplateName && tpl.builtin === false) || null;
  }, { timeout: 15_000, message: 'custom persona template from config' });
  const customId = customTpl.id;
  expect(customTpl.body).toBe(configPrompt);
  expect(customTpl.role).toBe('leader');
  expect(customTpl.createdByKind).toBe('boss');
  await expect(page.getByTestId('config-template-select')).toHaveValue(customId, { timeout: 15_000 });

  // Reapply from template: a temporary edit is overwritten by the template body.
  await page.getByTestId('config-prompt-input').fill('临时改动，等待重新套用模板');
  await page.getByTestId('config-template-apply').click();
  await expect(page.getByTestId('config-prompt-input')).toHaveValue(configPrompt, { timeout: 10_000 });
  await page.getByTestId('config-save').click();
  const savedWithTemplate = await waitUntilApi(async () => {
    const next = await agentDetail(hub, leaderId);
    return next.config.prompt === configPrompt && next.config.personaTemplateId === customId ? next : null;
  }, { timeout: 20_000, message: 'config saved with custom template provenance' });
  expect(savedWithTemplate.config.prompt).toBe(configPrompt);

  // Copy-on-create: deleting the template never rewrites the existing leader.
  const del = await apiFetch(hub, `/api/v1/persona-templates/${encodeURIComponent(customId)}`, { method: 'DELETE' });
  expect(del.status).toBe(200);
  const afterDelete = await agentDetail(hub, leaderId);
  expect(afterDelete.config.prompt).toBe(configPrompt);
  expect(afterDelete.config.personaTemplateId).toBe(customId);
  const preview2 = await promptPreview(hub, leaderId);
  expect(layerOf(preview2, 'persona')?.text).toBe(configPrompt);
  for (const key of FIXED_KEYS) expect(layerOf(preview2, key)?.text).toBe(leaderFixed[key]);
  expect(preview2.text).toContain(configPrompt);
});

// M9 role-layer coverage B: persona template API CRUD (builtin read-only,
// custom create/edit/delete) and copy-on-create semantics: editing or deleting
// a template never rewrites an existing leader's copied persona; provenance stays.
test('M9 persona template CRUD is copy-on-create: editing a template never rewrites an existing leader; builtin read-only', async () => {
  const hub = hubState();
  const mark = uid('api-tpl');
  const body = `M9 API 人格正文 ${mark}`;
  const tplName = `M9 API 模板 ${mark}`;

  const createdRes = await apiFetch(hub, '/api/v1/persona-templates', {
    method: 'POST',
    body: JSON.stringify({ name: tplName, description: 'api created', body, role: 'leader' }),
  });
  expect(createdRes.status).toBe(200);
  const tpl = createdRes.body.data.template;
  expect(tpl.id).toBeTruthy();
  expect(tpl.builtin).toBe(false);
  expect(tpl.role).toBe('leader');
  expect(tpl.body).toBe(body);
  expect(tpl.enabled).toBe(true);
  expect(tpl.createdByKind).toBe('boss');

  // A leader created with a template id and empty prompt copies the template
  // body into its own config at creation and records provenance.
  const createdLeader = await apiFetch(hub, '/api/v1/agents', {
    method: 'POST',
    body: JSON.stringify({
      role: 'leader',
      runtime: 'fake',
      name: uid('M9 API Leader'),
      personaTemplateId: tpl.id,
    }),
  });
  expect(createdLeader.status).toBe(200);
  const leaderId = createdLeader.body.data.agent.id;
  const before = await agentDetail(hub, leaderId);
  expect(before.config.prompt).toBe(body);
  expect(before.config.personaTemplateId).toBe(tpl.id);
  const pd = await metaDefaults(hub);
  const pv0 = await promptPreview(hub, leaderId);
  expect(layerOf(pv0, 'persona')?.text).toBe(body);
  expect(layerOf(pv0, 'persona')?.templateId).toBe(tpl.id);
  expect(pv0.personaTemplateId).toBe(tpl.id);
  const leaderFixed = expectedFixed(pd);
  for (const key of FIXED_KEYS) {
    expect(layerOf(pv0, key)?.text, `preview ${key}`).toBe(leaderFixed[key]);
  }

  // Editing the template (name/description/body, disabling it) must not touch
  // the existing leader's copied persona or provenance.
  const newBody = `${body} — 模板已更新 ${mark}`;
  const patched = await apiFetch(hub, `/api/v1/persona-templates/${encodeURIComponent(tpl.id)}`, {
    method: 'PATCH',
    body: JSON.stringify({ name: `${tplName} v2`, description: 'edited', body: newBody, enabled: false }),
  });
  expect(patched.status).toBe(200);
  expect(patched.body.data.template.name).toBe(`${tplName} v2`);
  expect(patched.body.data.template.body).toBe(newBody);
  expect(patched.body.data.template.enabled).toBe(false);

  const afterEdit = await agentDetail(hub, leaderId);
  expect(afterEdit.config.prompt).toBe(body);
  expect(afterEdit.config.personaTemplateId).toBe(tpl.id);
  const pv1 = await promptPreview(hub, leaderId);
  expect(layerOf(pv1, 'persona')?.text).toBe(body);
  expect(layerOf(pv1, 'persona')?.templateId).toBe(tpl.id);
  expect(pv1.personaTemplateId).toBe(tpl.id);
  // Disabled template is hidden from the default picker list but listed with includeDisabled=1.
  expect((await templates(hub, '?role=leader')).some((item) => item.id === tpl.id)).toBe(false);
  expect((await templates(hub, '?role=leader&includeDisabled=1')).find((item) => item.id === tpl.id)?.enabled).toBe(false);

  // Re-enable: it is selectable again.
  const reenabled = await apiFetch(hub, `/api/v1/persona-templates/${encodeURIComponent(tpl.id)}`, {
    method: 'PATCH',
    body: JSON.stringify({ enabled: true }),
  });
  expect(reenabled.status).toBe(200);
  expect((await templates(hub, '?role=leader')).some((item) => item.id === tpl.id)).toBe(true);

  // Builtin templates are read-only through the API (PATCH and DELETE → 403 FORBIDDEN).
  for (const method of ['PATCH', 'DELETE']) {
    const res = await apiFetch(hub, '/api/v1/persona-templates/leader-design-veteran', {
      method,
      body: method === 'PATCH' ? JSON.stringify({ body: 'hacked' }) : undefined,
    });
    expect(res.status, `${method} builtin`).toBe(403);
    expect(res.body.error?.code).toBe('FORBIDDEN');
  }
  const veteran = (await templates(hub)).find((item) => item.id === 'leader-design-veteran');
  expect(veteran.body).not.toBe('hacked');

  // Deleting the custom template never rewrites the existing leader (copy-on-create).
  const del = await apiFetch(hub, `/api/v1/persona-templates/${encodeURIComponent(tpl.id)}`, { method: 'DELETE' });
  expect(del.status).toBe(200);
  expect((await templates(hub, '?includeDisabled=1')).some((item) => item.id === tpl.id)).toBe(false);
  const afterDelete = await agentDetail(hub, leaderId);
  expect(afterDelete.config.prompt).toBe(body);
  expect(afterDelete.config.personaTemplateId).toBe(tpl.id);
  const pv2 = await promptPreview(hub, leaderId);
  expect(layerOf(pv2, 'persona')?.text).toBe(body);
  expect(layerOf(pv2, 'persona')?.templateId).toBe(tpl.id);
  for (const key of FIXED_KEYS) expect(layerOf(pv2, key)?.text).toBe(leaderFixed[key]);
});
