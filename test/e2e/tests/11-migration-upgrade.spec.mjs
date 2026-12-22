import { EXPECTED_SCHEMA_VERSION } from '../fixtures/schema-version.mjs';
import { test, expect } from '../fixtures/isolated-hub.mjs';
import { assertIsolatedHub, expectHubStopped } from '../fixtures/isolation-assertions.mjs';
import { createV1DatabaseFixture, sqliteQuery } from '../fixtures/v1-database.mjs';

const sqlite = (dbPath, sql) => sqliteQuery(dbPath, sql);

// B8/T3 (Stage 4 + E1): an old v1 data dir fixture (schema_v1 + user_version=1,
// only a boss token and one project) must be mechanically migrated to the current schema by
// the new binary: current user_version, old tables gone, new tables present, seed
// skills installed, and the existing project still readable through the API.
//
// E1: the fixture is a fresh `ag-e2e-v1-*` temp dir built deterministically by
// fixtures/v1-database.mjs and served by a per-test isolated hub on its own
// ephemeral port. The isolatedHubs fixture tears down the process tree and
// removes both temp dirs on success and on failure; the explicit stop below
// proves cleanup on the successful path.
test('T3 v1 data dir fixture upgrades to the current schema with old tables dropped and project readable', async ({ isolatedHubs }) => {
  const fixture = createV1DatabaseFixture();
  const { dataDir, dbPath, rawToken } = fixture;
  expect(sqlite(dbPath, 'PRAGMA user_version;')).toBe('1');

  const iso = await isolatedHubs.start({ dataDir, token: rawToken });
  const hub = iso.hub;
  assertIsolatedHub(hub);
  expect(hub.dataDir).toBe(dataDir);

  // no startup token was printed (existing DB), so authenticate with the
  // fixture's raw boss token.
  const metaResp = await fetch(`${hub.baseURL}/api/v1/meta`, {
    headers: { Authorization: `Bearer ${rawToken}` },
  });
  expect(metaResp.status).toBe(200);
  const meta = await metaResp.json();
  expect(meta.data.db_schema_version).toBe(EXPECTED_SCHEMA_VERSION);

  // The migrated project is readable through the real API.
  const projectsResp = await fetch(`${hub.baseURL}/api/v1/projects`, {
    headers: { Authorization: `Bearer ${rawToken}` },
  });
  expect(projectsResp.status).toBe(200);
  const projects = await projectsResp.json();
  const names = (projects.data.projects || []).map((p) => p.name);
  expect(names).toContain(fixture.projectName);

  // File-level DB assertions after migration.
  expect(sqlite(dbPath, 'PRAGMA user_version;')).toBe(String(EXPECTED_SCHEMA_VERSION));
  const deliveryColumns = sqlite(dbPath, "SELECT name FROM pragma_table_info('deliveries');").split('\n');
  expect(deliveryColumns).toEqual(expect.arrayContaining(['failure_class', 'requeued_at']));
  const tables = sqlite(dbPath, "SELECT name FROM sqlite_master WHERE type='table' ORDER BY name;")
    .split('\n')
    .filter(Boolean);
  expect(tables).not.toContain('todos');
  expect(tables).not.toContain('boss_memories');
  expect(tables).not.toContain('subscriptions');
  expect(tables).toContain('agent_sites');
  expect(tables).toContain('meeting_participants');
  expect(tables).toContain('persona_templates');
  // M10 seed: 7 builtin platform skills (project-playbook added), task-framing
  // replaces requirement-design, managing-up is the renamed boss-communication.
  // Retired platform ids are gone.
  const skillIds = sqlite(dbPath, 'SELECT id FROM skills ORDER BY id;').split('\n').filter(Boolean);
  expect(skillIds).toEqual([
    'managing-up',
    'platform-model',
    'project-playbook',
    'review-practice',
    'task-execution',
    'task-framing',
    'team-delivery',
  ]);
  for (const retired of ['boss-alignment', 'team-roles', 'secretary-duty', 'git-workflow', 'requirement-design', 'boss-communication']) {
    expect(skillIds).not.toContain(retired);
  }
  const defaultSkillIds = sqlite(dbPath, 'SELECT id FROM skills WHERE default_selected = 1 ORDER BY id;')
    .split('\n')
    .filter(Boolean);
  expect(defaultSkillIds).toEqual([
    'managing-up',
    'platform-model',
    'project-playbook',
    'task-execution',
    'task-framing',
    'team-delivery',
  ]);
  // M9 persona templates: 5 builtin read-only rows (3 leader, 1 secretary, 1 niuma).
  expect(Number(sqlite(dbPath, 'SELECT COUNT(*) FROM persona_templates;'))).toBe(5);
  expect(Number(sqlite(dbPath, 'SELECT COUNT(*) FROM persona_templates WHERE builtin = 1;'))).toBe(5);
  expect(sqlite(dbPath, "SELECT role || ':' || id FROM persona_templates WHERE role IN ('secretary','niuma') ORDER BY id;"))
    .toBe('niuma:niuma-default\nsecretary:secretary-default');

  // M9 meta: fixed layers + default personas + default leader template, and
  // no legacy global role_* overrides.
  const promptDefaults = meta.data.promptDefaults || {};
  expect(promptDefaults.platformIntro).toBeTruthy();
  expect(promptDefaults.collaborationWorkflow).toBeTruthy();
  expect(promptDefaults.hardRules).toBeTruthy();
  expect(promptDefaults.defaultSecretaryPersona).toBeTruthy();
  expect(promptDefaults.defaultNiumaPersona).toBeTruthy();
  expect(promptDefaults.defaultLeaderTemplateId).toBe('leader-design-veteran');
  expect(promptDefaults.promptVersion).toBeTruthy();
  for (const retired of ['roleLeader', 'roleNiuma', 'roleSecretary']) {
    expect(promptDefaults).not.toHaveProperty(retired);
  }

  // CR-004: the old todos endpoint is gone for real.
  const todos = await fetch(`${hub.baseURL}/api/v1/todos?status=all`, {
    headers: { Authorization: `Bearer ${rawToken}` },
  });
  expect(todos.status).toBe(404);
  expect(todos.headers.get('content-type') || '').toContain('application/json');

  // A migrated instance has no secretary yet: the one-time bootstrap path is
  // exposed rather than replaying onboarding.
  expect(meta.data.onboardingCompleted).toBe(false);
  expect(meta.data.needsSecretary === true || meta.data.needsSecretary === undefined).toBe(true);

  await iso.stop();
  expectHubStopped(hub);
});
