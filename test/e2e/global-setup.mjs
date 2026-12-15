// Starts a real hub binary with a throwaway data dir for the E2E run, extracts
// the first-run boss token from stdout, and exposes it to tests via a JSON file.
import { spawn } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(here, '../..');
const stateFile = path.join(here, '.tmp', 'hub.json');
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

export default async function globalSetup() {
  fs.mkdirSync(path.join(here, '.tmp'), { recursive: true });
  const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-e2e-'));
  const port = Number(process.env.E2E_HUB_PORT || 45990);
  const bin = process.env.E2E_HUB_BIN || path.join(repoRoot, 'bin', 'agent-groups');

  if (!fs.existsSync(bin)) {
    throw new Error(`hub binary not found at ${bin}; run "make build" first`);
  }

  const hub = spawn(bin, ['hub', '--data-dir', dataDir, '--port', String(port)], {
    cwd: repoRoot,
    stdio: ['ignore', 'pipe', 'pipe'],
    env: { ...process.env, AG_E2E_FAKE_RUNTIME: '1', AG_FAKE_DOCKER: '1', AG_NODE_WORKSPACE_ROOT: path.join(dataDir, 'workspace') },
  });

  let output = '';
  hub.stdout.on('data', (c) => { output += c.toString(); });
  hub.stderr.on('data', (c) => { output += c.toString(); });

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

  const state = {
    dataDir,
    port,
    baseURL: `http://127.0.0.1:${port}`,
    token,
    pid: hub.pid,
    nodeDataDir: `${dataDir}-node`,
  };
  fs.writeFileSync(stateFile, JSON.stringify(state, null, 2));

  process.on('exit', () => {
    try { hub.kill('SIGTERM'); } catch {}
  });
}
