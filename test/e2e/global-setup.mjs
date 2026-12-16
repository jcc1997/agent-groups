// Stage 4 E2E harness: starts a real hub binary with a throwaway data dir for
// the whole Playwright run, extracts the first-run boss token from stdout, and
// exposes it (plus the data dir / pid / log path) to tests via `.tmp/hub.json`.
//
// Isolation rules (AGENTS.md):
//   - the data dir is always a fresh mkdtemp under the OS temp dir; never
//     `.dev/data` and never `~/.agent-groups`;
//   - the hub runs on an E2E-only port (default 45995, override E2E_HUB_PORT)
//     so it can never collide with `make dev` (4517);
//   - the local execution node's data dir is `<dataDir>-node` and its workspace
//     is a temp dir, both removed by global-teardown.
import { spawn } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(here, '../..');
const tmpDir = path.join(here, '.tmp');
const portKey = process.env.E2E_HUB_PORT || '45995';
const stateFile = path.join(tmpDir, `hub-${portKey}.json`);
const logFile = path.join(tmpDir, `hub-${portKey}.log`);
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function waitForHealth(baseURL, hub, deadline) {
  while (Date.now() < deadline) {
    try {
      const resp = await fetch(`${baseURL}/api/v1/health`);
      if (resp.ok) return true;
    } catch {
      // not listening yet
    }
    if (hub.exitCode !== null) return false;
    await sleep(100);
  }
  return false;
}

export default async function globalSetup() {
  fs.mkdirSync(tmpDir, { recursive: true });
  // Remove state from a previous interrupted run before starting a new hub.
  for (const name of [`hub-${portKey}.json`, `shared-${portKey}.json`]) {
    fs.rmSync(path.join(tmpDir, name), { force: true });
  }

  const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-e2e-'));
  const workspaceDir = path.join(dataDir, 'workspace');
  const nodeDataDir = `${dataDir}-node`;
  const port = Number(process.env.E2E_HUB_PORT || 45995);
  const bin = process.env.E2E_HUB_BIN || path.join(repoRoot, 'bin', 'agent-groups');

  if (!fs.existsSync(bin)) {
    throw new Error(`hub binary not found at ${bin}; run "make build" first`);
  }

  const out = fs.createWriteStream(logFile, { flags: 'w' });
  const hub = spawn(bin, ['hub', '--data-dir', dataDir, '--port', String(port)], {
    cwd: repoRoot,
    stdio: ['ignore', 'pipe', 'pipe'],
    env: {
      ...process.env,
      AG_E2E_FAKE_RUNTIME: '1',
      AG_NODE_WORKSPACE_ROOT: workspaceDir,
    },
  });

  let output = '';
  hub.stdout.on('data', (c) => { output += c.toString(); out.write(c); });
  hub.stderr.on('data', (c) => { output += c.toString(); out.write(c); });

  const deadline = Date.now() + 30_000;
  let token = '';
  while (Date.now() < deadline) {
    const match = output.match(/[?&]token=([A-Za-z0-9_-]+)/);
    if (match) { token = match[1]; break; }
    if (hub.exitCode !== null) break;
    await sleep(100);
  }
  if (!token) {
    try { hub.kill('SIGTERM'); } catch {}
    throw new Error(`hub did not print a boss token. output:\n${output}`);
  }

  // The token is printed before the HTTP listener is guaranteed ready; wait for
  // health so the first test can never race the boot.
  if (!(await waitForHealth(`http://127.0.0.1:${port}`, hub, deadline))) {
    try { hub.kill('SIGTERM'); } catch {}
    throw new Error(`hub did not become healthy on port ${port}. output:\n${output}`);
  }

  const state = {
    dataDir,
    workspaceDir,
    nodeDataDir,
    port,
    baseURL: `http://127.0.0.1:${port}`,
    token,
    pid: hub.pid,
    logFile,
    startedAt: new Date().toISOString(),
  };
  fs.writeFileSync(stateFile, JSON.stringify(state, null, 2));

  process.on('exit', () => {
    try { hub.kill('SIGTERM'); } catch {}
  });
}
