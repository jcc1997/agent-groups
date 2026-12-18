// Stops the throwaway hubs started for this suite port and removes their temp
// data dirs, including any isolated hub left in the isolated registry.
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { resolveHubPort } from './fixtures/harness-config.mjs';
import {
  removeHarnessTempDirs,
  stopHarnessInstance,
} from './fixtures/harness-lifecycle.mjs';
import { cleanupIsolatedRegistry } from './fixtures/harness-registry.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const tmpDir = path.join(here, '.tmp');
const portKey = String(resolveHubPort(process.env));
const stateFile = path.join(tmpDir, `hub-${portKey}.json`);
const sharedFile = path.join(tmpDir, `shared-${portKey}.json`);
const isolatedRegistryFile = path.join(tmpDir, `isolated-${portKey}.json`);

export default async function globalTeardown() {
  const errors = [];

  // Isolated hubs are normally stopped by the test fixture; this sweeps any
  // leftovers (e.g. fixture teardown failed) before the runner exits.
  try {
    await cleanupIsolatedRegistry(isolatedRegistryFile, { verifyOwnership: false });
  } catch (err) {
    errors.push(err);
  }

  let stateRemoved = false;
  if (fs.existsSync(stateFile)) {
    let state = null;
    try {
      state = JSON.parse(fs.readFileSync(stateFile, 'utf8'));
    } catch {
      // Unreadable state: nothing safe to signal, only the stale file goes.
    }
    try {
      if (state && Number.isInteger(state.pid) && state.pid > 0) {
        await stopHarnessInstance(state, { verifyOwnership: false });
      } else if (state) {
        removeHarnessTempDirs(state);
      }
      stateRemoved = true;
    } catch (err) {
      errors.push(err);
    }
  } else {
    stateRemoved = true;
  }

  // Never discard a state file whose process tree/dirs failed to clean: the
  // next global setup needs it to retry the same instance.
  if (stateRemoved) fs.rmSync(stateFile, { force: true });
  fs.rmSync(sharedFile, { force: true });

  if (errors.length) {
    throw new Error(
      `E2E teardown failed on port ${portKey}: ${errors.map((e) => e?.message || e).join('; ')}`,
    );
  }
}
