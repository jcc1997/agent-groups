import { spawn } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { test, expect } from '@playwright/test';
import { apiFetch } from '../helpers.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(here, '../../..');
const stateFile = path.join(here, '..', '.tmp', 'hub.json');
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

// E9: restart the hub on the same data dir; schema stays migrated and data is
// still readable (real SQLite migrations already applied at first boot).
test('E9 hub restarts on the same data dir with migrated schema and data intact', async () => {
  const state = JSON.parse(fs.readFileSync(stateFile, 'utf8'));

  try { process.kill(state.pid, 'SIGTERM'); } catch {}
  await sleep(1200);

  const bin = process.env.E2E_HUB_BIN || path.join(repoRoot, 'bin', 'agent-groups');
  const hub = spawn(bin, ['hub', '--data-dir', state.dataDir, '--port', String(state.port)], {
    cwd: repoRoot,
    stdio: ['ignore', 'pipe', 'pipe'],
    env: { ...process.env, AG_E2E_FAKE_RUNTIME: '1', AG_FAKE_DOCKER: '1' },
  });
  let output = '';
  hub.stdout.on('data', (c) => { output += c.toString(); });
  hub.stderr.on('data', (c) => { output += c.toString(); });

  let healthy = false;
  for (let i = 0; i < 100; i += 1) {
    try {
      const resp = await fetch(`http://127.0.0.1:${state.port}/api/v1/health`);
      if (resp.ok) { healthy = true; break; }
    } catch {}
    if (hub.exitCode !== null) break;
    await sleep(150);
  }
  expect(healthy, `hub should restart. output:\n${output}`).toBe(true);

  state.pid = hub.pid;
  fs.writeFileSync(stateFile, JSON.stringify(state, null, 2));

  const meta = await apiFetch(state, '/api/v1/meta');
  expect(meta.body.data.db_schema_version).toBeGreaterThanOrEqual(2);

  // data written before the restart is still there.
  const agents = await apiFetch(state, '/api/v1/agents');
  expect((agents.body.data.agents || []).length).toBeGreaterThan(0);
});
