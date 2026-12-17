import { execFileSync } from 'node:child_process';
import crypto from 'node:crypto';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { test, expect } from '@playwright/test';
import { freePort, repoRoot, startIsolatedHub } from '../helpers.mjs';

const sqlite = (dbPath, sql) => execFileSync('sqlite3', [dbPath, sql], { encoding: 'utf8' }).trim();

// B8/T3 (Stage 4): an old v1 data dir fixture (schema_v1 + user_version=1,
// only a boss token and one project) must be mechanically migrated to v9 by
// the new binary: user_version=9, old tables gone, new tables present, seed
// skills installed, and the existing project still readable through the API.
test('T3 v1 data dir fixture upgrades to schema v9 with old tables dropped and project readable', async () => {
  const schema = fs.readFileSync(path.join(repoRoot, 'internal/infra/sqlite/schema_v1.sql'), 'utf8');
  const fixtureDir = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-e2e-v1-'));
  const dbPath = path.join(fixtureDir, 'hub.db');

  const rawToken = `agb_${crypto.randomBytes(24).toString('base64url')}`;
  const hash = crypto.createHash('sha256').update(rawToken).digest('hex');
  const now = new Date().toISOString();
  const projectID = 'proj_e2e_v1_fixture';
  const script = `
${schema}
PRAGMA user_version = 1;
INSERT INTO access_tokens (id, token_hash, kind, agent_id, created_at)
  VALUES ('tok_e2e_v1', '${hash}', 'boss', NULL, '${now}');
INSERT INTO projects (id, name, description, status, created_at, updated_at)
  VALUES ('${projectID}', '旧版本项目', '迁移前数据', 'active', '${now}', '${now}');
`;

  execFileSync('sqlite3', [dbPath], { input: script });
  expect(sqlite(dbPath, 'PRAGMA user_version;')).toBe('1');

  const port = await freePort();
  const iso = await startIsolatedHub({ dataDir: fixtureDir, port, token: rawToken });
  try {
    const hub = iso.hub;
    // no startup token was printed (existing DB), so authenticate with the
    // fixture's raw boss token.
    const metaResp = await fetch(`${hub.baseURL}/api/v1/meta`, {
      headers: { Authorization: `Bearer ${rawToken}` },
    });
    expect(metaResp.status).toBe(200);
    const meta = await metaResp.json();
    expect(meta.data.db_schema_version).toBe(9);

    // The migrated project is readable through the real API.
    const projectsResp = await fetch(`${hub.baseURL}/api/v1/projects`, {
      headers: { Authorization: `Bearer ${rawToken}` },
    });
    expect(projectsResp.status).toBe(200);
    const projects = await projectsResp.json();
    const names = (projects.data.projects || []).map((p) => p.name);
    expect(names).toContain('旧版本项目');

    // File-level DB assertions after migration.
    expect(sqlite(dbPath, 'PRAGMA user_version;')).toBe('9');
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
  } finally {
    await iso.stop();
    fs.rmSync(fixtureDir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 });
    fs.rmSync(`${fixtureDir}-node`, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 });
    fs.rmSync(path.join(fixtureDir, 'workspace'), { recursive: true, force: true, maxRetries: 5, retryDelay: 100 });
  }
});
