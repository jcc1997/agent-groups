import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const stateFile = path.join(here, '.tmp', 'hub.json');

export default async function globalTeardown() {
  if (!fs.existsSync(stateFile)) return;
  const state = JSON.parse(fs.readFileSync(stateFile, 'utf8'));
  try {
    process.kill(state.pid, 'SIGTERM');
  } catch {
    // already gone
  }
  // Give the process a moment to release SQLite/WAL files before removing the dir.
  await new Promise((resolve) => setTimeout(resolve, 500));
  fs.rmSync(state.dataDir, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 });
  if (state.nodeDataDir) fs.rmSync(state.nodeDataDir, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 });
  fs.rmSync(stateFile, { force: true });
}
