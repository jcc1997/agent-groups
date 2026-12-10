import { execFileSync, spawn } from 'node:child_process';
import crypto from 'node:crypto';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { test, expect } from '@playwright/test';

const here = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(here, '../../..');
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

// B8/T3 (D6 §5.2 E9): an old v1 data dir (schema_v1 + user_version=1) must be
// migrated to v2 by the new binary with data intact.
test('T3 E9 upgrades a v1 data dir fixture and keeps data readable', async () => {
  const bin = process.env.E2E_HUB_BIN || path.join(repoRoot, 'bin', 'agent-groups');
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
  expect(
    execFileSync('sqlite3', [dbPath, 'PRAGMA user_version;'], { encoding: 'utf8' }).trim(),
  ).toBe('1');

  const port = Number(process.env.E2E_MIGRATE_PORT || 45991);
  const hub = spawn(bin, ['hub', '--data-dir', fixtureDir, '--port', String(port)], {
    cwd: repoRoot,
    stdio: ['ignore', 'pipe', 'pipe'],
    env: { ...process.env, AG_E2E_FAKE_RUNTIME: '1', AG_FAKE_DOCKER: '1' },
  });
  let output = '';
  hub.stdout.on('data', (c) => { output += c.toString(); });
  hub.stderr.on('data', (c) => { output += c.toString(); });

  try {
    let healthy = false;
    for (let i = 0; i < 100; i += 1) {
      try {
        const resp = await fetch(`http://127.0.0.1:${port}/api/v1/health`);
        if (resp.ok) { healthy = true; break; }
      } catch {}
      if (hub.exitCode !== null) break;
      await sleep(150);
    }
    expect(healthy, `upgraded hub should start. output:\n${output}`).toBe(true);

    const metaResp = await fetch(`http://127.0.0.1:${port}/api/v1/meta`, {
      headers: { Authorization: `Bearer ${rawToken}` },
    });
    expect(metaResp.status).toBe(200);
    const meta = await metaResp.json();
    expect(meta.data.db_schema_version).toBeGreaterThanOrEqual(2);

    const projectsResp = await fetch(`http://127.0.0.1:${port}/api/v1/projects`, {
      headers: { Authorization: `Bearer ${rawToken}` },
    });
    expect(projectsResp.status).toBe(200);
    const projects = await projectsResp.json();
    const names = (projects.data.projects || []).map((p) => p.name);
    expect(names).toContain('旧版本项目');

    const version = Number(
      execFileSync('sqlite3', [dbPath, 'PRAGMA user_version;'], { encoding: 'utf8' }).trim(),
    );
    expect(version).toBeGreaterThanOrEqual(2);
    expect(version).toBe(meta.data.db_schema_version);
  } finally {
    try { hub.kill('SIGTERM'); } catch {}
    await sleep(300);
    fs.rmSync(fixtureDir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 });
  }
});
