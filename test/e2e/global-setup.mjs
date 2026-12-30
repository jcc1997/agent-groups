// Stage 4/E1 E2E harness: starts a real hub binary with a throwaway data dir
// for the shared serial suite, extracts the first-run boss token from stdout,
// and exposes it (plus the data dir / pid / log path) to tests via
// `.tmp/hub-<port>.json`.
//
// Isolation rules (AGENTS.md):
//   - the data dir is always a fresh mkdtemp under the OS temp dir; never
//     `.dev/data`, repo `./data` and never `~/.agent-groups`;
//   - the hub runs detached in its own process group on an E2E-only port
//     (default 45995, override E2E_HUB_PORT) so it can never collide with
//     `make dev` (4517); shutdown signals the whole tree (hub + auto-started
//     local node, whose data dir is `<dataDir>-node`, + helpers);
//   - global-teardown removes the temp dirs on normal exit; if the runner
//     dies before teardown, the next global-setup cleans stale shared/isolated
//     records before starting; only `ag-e2e-*` dirs under os.tmpdir() are ever
//     deleted and stale PIDs are identity-checked before signalling.
import { spawn } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { resolveHubPort } from './fixtures/harness-config.mjs';
import {
  childExited,
  isTreeAlive,
  POSIX,
  redactHarnessOutput,
  removeHarnessTempDirs,
  sleep,
  stopHarnessInstance,
} from './fixtures/harness-lifecycle.mjs';
import { cleanupIsolatedRegistry } from './fixtures/harness-registry.mjs';
import { waitForLocalNodeOnline } from './helpers.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(here, '../..');
const tmpDir = path.join(here, '.tmp');
const portKey = String(resolveHubPort(process.env));
const stateFile = path.join(tmpDir, `hub-${portKey}.json`);
const sharedFile = path.join(tmpDir, `shared-${portKey}.json`);
const logFile = path.join(tmpDir, `hub-${portKey}.log`);
const isolatedRegistryFile = path.join(tmpDir, `isolated-${portKey}.json`);

async function removeStaleSharedState() {
  if (!fs.existsSync(stateFile)) return;
  let stale = null;
  try {
    stale = JSON.parse(fs.readFileSync(stateFile, 'utf8'));
  } catch {
    // Unreadable state: nothing safe to signal, only the stale file goes.
  }
  try {
    if (stale && Number.isInteger(stale.pid) && stale.pid > 0) {
      await stopHarnessInstance(stale, { verifyOwnership: true });
    } else if (stale) {
      removeHarnessTempDirs(stale);
    }
  } catch (err) {
    throw new Error(`failed to clean stale shared hub on port ${portKey}: ${err.message}`);
  }
  fs.rmSync(stateFile, { force: true });
}

export default async function globalSetup() {
  fs.mkdirSync(tmpDir, { recursive: true });
  const port = resolveHubPort(process.env);
  const bin = process.env.E2E_HUB_BIN || path.join(repoRoot, 'bin', 'agent-groups');
  if (!fs.existsSync(bin)) {
    throw new Error(`hub binary not found at ${bin}; run "make build" first`);
  }

  // Clean state from a previous interrupted run for THIS port only; a
  // concurrent run on another E2E_HUB_PORT has its own files/registry.
  await removeStaleSharedState();
  await cleanupIsolatedRegistry(isolatedRegistryFile, { verifyOwnership: true });
  fs.rmSync(sharedFile, { force: true });

  // Deterministic runtime detection for the shared hub: Settings → CoS lets
  // the Boss switch the runtime between fake and codex, and the UI only lists
  // ready runtimes. CI has no codex CLI, so prepend a tiny --version-only stub
  // (no shared test starts a real codex turn; m7-03 switches back to fake
  // before restarting).
  const stubBin = path.join(tmpDir, `stub-bin-${portKey}`);
  fs.mkdirSync(stubBin, { recursive: true });
  const codexStub = path.join(stubBin, 'codex');
  fs.writeFileSync(codexStub, '#!/bin/sh\nif [ "${1:-}" = "--version" ]; then echo "codex-cli 0.0.0-e2e"; fi\nexit 0\n', { mode: 0o755 });
  fs.chmodSync(codexStub, 0o755);

  const detached = POSIX;
  const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-e2e-'));
  const workspaceDir = path.join(dataDir, 'workspace');
  const record = {
    dataDir,
    workspaceDir,
    nodeDataDir: `${dataDir}-node`,
    pid: null,
    processGroup: detached,
  };
  let hub = null;
  let out = null;

  try {
    out = fs.createWriteStream(logFile, { flags: 'w' });
    out.on('error', () => {});
    hub = spawn(bin, ['hub', '--data-dir', dataDir, '--port', String(port)], {
      cwd: repoRoot,
      stdio: ['ignore', 'pipe', 'pipe'],
      detached,
      env: {
        ...process.env,
        PATH: `${stubBin}${path.delimiter}${process.env.PATH || ''}`,
        AG_E2E_FAKE_RUNTIME: '1',
        AG_NODE_WORKSPACE_ROOT: workspaceDir,
      },
    });
    record.pid = hub.pid;

    let output = '';
    hub.stdout.on('data', (c) => { output += c.toString(); out.write(c); });
    hub.stderr.on('data', (c) => { output += c.toString(); out.write(c); });

    const deadline = Date.now() + 30_000;
    let token = '';
    while (Date.now() < deadline) {
      const match = output.match(/[?&]token=([A-Za-z0-9_-]+)/);
      if (match) { token = match[1]; break; }
      if (childExited(hub)) break;
      await sleep(100);
    }
    if (!token) {
      throw new Error(`hub did not print a boss token. output:\n${redactHarnessOutput(output)}`);
    }

    // The token is printed before the HTTP listener is guaranteed ready; wait
    // for health so the first test can never race the boot.
    let healthy = false;
    while (Date.now() < deadline) {
      try {
        const resp = await fetch(`http://127.0.0.1:${port}/api/v1/health`, {
          signal: AbortSignal.timeout(1500),
        });
        if (resp.ok) { healthy = true; break; }
      } catch {
        // not listening yet
      }
      if (childExited(hub)) break;
      await sleep(100);
    }
    if (!healthy) {
      throw new Error(`hub did not become healthy on port ${port}. output:\n${redactHarnessOutput(output)}`);
    }

    const state = {
      dataDir,
      workspaceDir,
      nodeDataDir: record.nodeDataDir,
      port,
      baseURL: `http://127.0.0.1:${port}`,
      token,
      pid: hub.pid,
      processGroup: detached,
      logFile,
      startedAt: new Date().toISOString(),
    };
    // The hub can be healthy before its auto-started local execution node has
    // connected; wait for the node so the first test's agent/cos POSTs never
    // race NODE_OFFLINE.
    await waitForLocalNodeOnline(state, 'local node online before shared hub is ready');
    const tmpState = `${stateFile}.${process.pid}.tmp`;
    fs.writeFileSync(tmpState, JSON.stringify(state, null, 2));
    fs.renameSync(tmpState, stateFile);

    // Best-effort synchronous safety net if the runner exits without running
    // global teardown. Normal runs are cleaned asynchronously by teardown.
    process.once('exit', () => {
      try {
        if (isTreeAlive(state.pid, { processGroup: state.processGroup })) {
          if (POSIX && state.processGroup) {
            try { process.kill(-state.pid, 'SIGTERM'); } catch {}
            try { process.kill(-state.pid, 'SIGKILL'); } catch {}
          }
          try { process.kill(state.pid, 'SIGKILL'); } catch {}
        }
        removeHarnessTempDirs(state);
        fs.rmSync(stateFile, { force: true });
        fs.rmSync(sharedFile, { force: true });
      } catch {
        // exit handlers cannot await; teardown/next setup handles leftovers.
      }
    });
  } catch (err) {
    const cleanupErrors = [];
    try {
      if (hub) {
        await stopHarnessInstance(record, { child: hub, processGroup: detached });
      } else {
        removeHarnessTempDirs(record);
      }
    } catch (cleanupErr) {
      cleanupErrors.push(cleanupErr);
    }
    fs.rmSync(stateFile, { force: true });
    fs.rmSync(`${stateFile}.${process.pid}.tmp`, { force: true });
    try { out?.destroy(); } catch {}
    const cleanupNote = cleanupErrors.length
      ? `; cleanup failed: ${cleanupErrors.map((e) => e?.message || e).join('; ')}`
      : '';
    throw new Error(
      `E2E global setup failed on port ${port}: ${redactHarnessOutput(err?.message || String(err))}${cleanupNote}`,
    );
  }
}
