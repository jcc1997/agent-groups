// Process-tree and temp-directory lifecycle primitives shared by
// global-setup, global-teardown and startIsolatedHub.
//
// E2E hubs are spawned detached on POSIX, so the hub is its own process-group
// leader and the auto-started local node (plus any helper such as caffeinate)
// inherits that group. Signals sent to `-pid` therefore reach the whole tree,
// including when the hub leader already exited and left a child behind.
//
// Cleanup is restricted to directories the harness itself creates:
//   <os.tmpdir()>/ag-e2e-*       (hub data dir)
//   <os.tmpdir()>/ag-e2e-*-node  (local node data dir, beside the hub dir)
// No production data dir (`~/.agent-groups`), `.dev/data` or repo `./data`
// can match these guards.
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

export const POSIX = process.platform !== 'win32';
export const HARNESS_TMP_PREFIX = 'ag-e2e-';

export const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

/**
 * Process-tree exit wait (issue #68 T1 §3.1: a 5s SIGTERM grace was the first
 * thing to elapse under load and force a SIGKILL). Bounded + overridable via
 * E2E_HARNESS_EXIT_MS.
 */
export const HARNESS_EXIT_TIMEOUT_MS = Number(process.env.E2E_HARNESS_EXIT_MS) || 10_000;

export function childExited(child) {
  return !child || child.exitCode !== null || child.signalCode !== null;
}

export function isPidAlive(pid) {
  if (!Number.isInteger(pid) || pid <= 0) return false;
  try {
    process.kill(pid, 0);
    return true;
  } catch (err) {
    return err?.code === 'EPERM';
  }
}

export function isProcessGroupAlive(pgid) {
  if (!POSIX || !Number.isInteger(pgid) || pgid <= 0) return false;
  try {
    process.kill(-pgid, 0);
    return true;
  } catch (err) {
    return err?.code === 'EPERM';
  }
}

/**
 * True while our spawned child or any process in its group is still alive.
 * For a child we own, once it has been reaped we only inspect the group: a
 * reused PID must never make us signal an unrelated process.
 */
export function isTreeAlive(pid, { child = null, processGroup = POSIX } = {}) {
  if (!Number.isInteger(pid) || pid <= 0) return false;
  if (child) {
    if (!childExited(child)) return true;
    return POSIX && processGroup ? isProcessGroupAlive(pid) : false;
  }
  if (POSIX && processGroup && isProcessGroupAlive(pid)) return true;
  return isPidAlive(pid);
}

async function waitForTreeExit(pid, options = {}) {
  const { timeoutMs = HARNESS_EXIT_TIMEOUT_MS, intervalMs = 50 } = options;
  const deadline = Date.now() + timeoutMs;
  do {
    if (!isTreeAlive(pid, options)) return true;
    await sleep(intervalMs);
  } while (Date.now() < deadline);
  return !isTreeAlive(pid, options);
}

function signalTree(pid, signal, processGroup) {
  if (!POSIX) {
    const args = ['/PID', String(pid), '/T'];
    if (signal === 'SIGKILL') args.push('/F');
    try {
      execFileSync('taskkill', args, { stdio: 'ignore' });
    } catch (err) {
      if (isTreeAlive(pid, { processGroup: false })) {
        throw new Error(`failed to ${signal} process tree ${pid}: ${err.message}`);
      }
    }
    return;
  }
  if (processGroup) {
    try {
      process.kill(-pid, signal);
      return;
    } catch (err) {
      if (err?.code !== 'ESRCH') throw err;
      // Group already gone; fall through to the direct process.
    }
  }
  try {
    process.kill(pid, signal);
  } catch (err) {
    if (err?.code !== 'ESRCH') throw err;
  }
}

/**
 * SIGTERM the tree, wait, then SIGKILL if needed. Throws when a process
 * survives both so failures are never reported as clean-up success.
 */
export async function terminateProcessTree(pid, options = {}) {
  const {
    child = null,
    processGroup = POSIX,
    graceMs = HARNESS_EXIT_TIMEOUT_MS,
    killWaitMs = 2000,
    intervalMs = 50,
  } = options;
  const base = { child, processGroup, intervalMs };
  if (!isTreeAlive(pid, base)) return;
  signalTree(pid, 'SIGTERM', processGroup);
  if (!(await waitForTreeExit(pid, { ...base, timeoutMs: graceMs }))) {
    signalTree(pid, 'SIGKILL', processGroup);
    if (!(await waitForTreeExit(pid, { ...base, timeoutMs: killWaitMs }))) {
      throw new Error(`process tree ${pid} is still alive after SIGTERM + SIGKILL`);
    }
  }
}

export function isHarnessTempDir(dir) {
  if (typeof dir !== 'string' || dir === '') return false;
  const resolved = path.resolve(dir);
  if (path.dirname(resolved) !== path.resolve(os.tmpdir())) return false;
  return path.basename(resolved).startsWith(HARNESS_TMP_PREFIX);
}

/** Only the temp data dirs belonging to this harness instance. */
export function harnessTempDirs(record) {
  if (!record || !isHarnessTempDir(record.dataDir)) return [];
  const dataDir = path.resolve(record.dataDir);
  const dirs = [dataDir];
  const nodeDataDir = path.resolve(record.nodeDataDir || `${dataDir}-node`);
  if (nodeDataDir === `${dataDir}-node` && isHarnessTempDir(nodeDataDir)) dirs.push(nodeDataDir);
  return [...new Set(dirs)];
}

export function removeHarnessTempDirs(record) {
  const dirs = harnessTempDirs(record);
  for (const dir of dirs) {
    fs.rmSync(dir, { recursive: true, force: true, maxRetries: 10, retryDelay: 100 });
  }
  return dirs;
}

function processLines() {
  if (!POSIX) return [];
  let out = '';
  try {
    out = execFileSync('ps', ['-axww', '-o', 'pgid=,pid=,command='], {
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'ignore'],
    });
  } catch {
    return [];
  }
  const lines = [];
  for (const line of out.split('\n')) {
    const match = line.trim().match(/^(\d+)\s+(\d+)\s+(.*)$/);
    if (match) lines.push({ pgid: Number(match[1]), pid: Number(match[2]), command: match[3] });
  }
  return lines;
}

/**
 * POSIX identity check for stale records: at least one process in the
 * recorded group (or the recorded pid when not grouped) must carry this
 * instance's unique temp data dir / node data dir in its command line.
 * Prevents a stale state file from killing an unrelated reused PID.
 */
export function processTreeOwnedBy(record) {
  if (!POSIX || !record || typeof record.dataDir !== 'string' || record.dataDir === '') return false;
  const pid = record.pid;
  if (!Number.isInteger(pid) || pid <= 0) return false;
  const dataDir = path.resolve(record.dataDir);
  const nodeDataDir = path.resolve(record.nodeDataDir || `${dataDir}-node`);
  const grouped = record.processGroup === true;
  for (const row of processLines()) {
    if (grouped ? row.pgid !== pid : row.pid !== pid) continue;
    if (row.command.includes(dataDir) || row.command.includes(nodeDataDir)) return true;
  }
  return false;
}

/** Diagnostic/assertion helper: live processes referencing a temp data dir. */
export function listProcessesForDataDir(dataDir, nodeDataDir = `${dataDir}-node`) {
  if (!POSIX || typeof dataDir !== 'string' || dataDir === '') return [];
  const hubDir = path.resolve(dataDir);
  const nodeDir = path.resolve(nodeDataDir || `${hubDir}-node`);
  return processLines().filter(
    (row) => row.command.includes(hubDir) || row.command.includes(nodeDir),
  );
}

/**
 * Stops a recorded hub instance, verifies its process tree is gone, and
 * removes its harness temp dirs unless `keepData` is set.
 *
 * - `child`: live ChildProcess when stopping an instance started by this
 *   process; null for stale/teardown records.
 * - `processGroup`: recorded flag; defaults to false so legacy/unmarked
 *   records never signal the runner's own process group.
 * - `verifyOwnership`: stale cleanup only; skip signalling when the recorded
 *   PID/group no longer belongs to this data dir.
 */
export async function stopHarnessInstance(record, options = {}) {
  if (!record || typeof record !== 'object') throw new Error('invalid harness instance record');
  const {
    child = null,
    verifyOwnership = false,
    keepData = false,
    graceMs = HARNESS_EXIT_TIMEOUT_MS,
    killWaitMs = 2000,
  } = options;
  const processGroup = record.processGroup === true;
  let terminated = false;
  let skippedUnsafe = false;
  if (Number.isInteger(record.pid) && record.pid > 0) {
    if (isTreeAlive(record.pid, { child, processGroup })) {
      if (verifyOwnership && !processTreeOwnedBy(record)) {
        skippedUnsafe = true;
      } else {
        await terminateProcessTree(record.pid, { child, processGroup, graceMs, killWaitMs });
        terminated = true;
      }
    }
  }
  const removedDirs = keepData ? [] : removeHarnessTempDirs(record);
  return { terminated, skippedUnsafe, removedDirs };
}

export function redactHarnessOutput(text) {
  return String(text ?? '')
    .replace(/([?&]token=)[A-Za-z0-9_-]+/g, '$1<redacted>')
    .replace(/(Authorization:\s*Bearer\s+)[A-Za-z0-9._~+/-]+=*/gi, '$1<redacted>');
}
