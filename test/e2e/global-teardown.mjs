// Stops the throwaway hub started by global-setup and removes its temp data.
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const portKey = process.env.E2E_HUB_PORT || '45995';
const stateFile = path.join(here, '.tmp', `hub-${portKey}.json`);
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

function alive(pid) {
  try {
    process.kill(pid, 0);
    return true;
  } catch {
    return false;
  }
}

export default async function globalTeardown() {
  if (!fs.existsSync(stateFile)) return;
  let state;
  try {
    state = JSON.parse(fs.readFileSync(stateFile, 'utf8'));
  } catch {
    fs.rmSync(stateFile, { force: true });
    return;
  }

  try { process.kill(state.pid, 'SIGTERM'); } catch {}
  // Give the hub a moment to stop its local node and flush SQLite/WAL files.
  for (let i = 0; i < 20 && alive(state.pid); i += 1) await sleep(100);
  if (alive(state.pid)) {
    try { process.kill(state.pid, 'SIGKILL'); } catch {}
    await sleep(200);
  }
  await sleep(300);

  for (const dir of [state.dataDir, state.nodeDataDir, state.workspaceDir]) {
    if (!dir) continue;
    // Only ever delete directories the harness created under the OS temp dir.
    if (!String(dir).startsWith(state.dataDir) && dir !== state.dataDir) continue;
    fs.rmSync(dir, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 });
  }
  fs.rmSync(stateFile, { force: true });
  fs.rmSync(path.join(here, '.tmp', `shared-${portKey}.json`), { force: true });
}
