// Persistent registry of short-lived isolated hubs keyed by the shared suite
// port. It lets a later global setup / teardown find and clean isolated hubs
// left behind by a crashed Playwright process. Records never contain tokens.
import fs from 'node:fs';
import path from 'node:path';
import { stopHarnessInstance } from './harness-lifecycle.mjs';

export function readIsolatedRegistry(file) {
  try {
    const parsed = JSON.parse(fs.readFileSync(file, 'utf8'));
    return Array.isArray(parsed) ? parsed : [];
  } catch {
    return [];
  }
}

function writeIsolatedRegistry(file, records) {
  fs.mkdirSync(path.dirname(file), { recursive: true });
  if (records.length === 0) {
    fs.rmSync(file, { force: true });
    return;
  }
  const tmp = `${file}.${process.pid}.${Date.now()}.tmp`;
  fs.writeFileSync(tmp, JSON.stringify(records, null, 2));
  fs.renameSync(tmp, file);
}

export function registerIsolatedInstance(file, record) {
  // A restart on the same data dir replaces the previous (dead) record; this
  // keeps stale cleanup from removing a data dir a restarted hub is using.
  const records = readIsolatedRegistry(file).filter(
    (entry) => entry.dataDir !== record.dataDir && entry.pid !== record.pid,
  );
  records.push({
    dataDir: record.dataDir,
    nodeDataDir: record.nodeDataDir,
    workspaceDir: record.workspaceDir,
    port: record.port,
    pid: record.pid,
    processGroup: record.processGroup === true,
    startedAt: record.startedAt,
  });
  writeIsolatedRegistry(file, records);
}

export function unregisterIsolatedInstance(file, { pid, dataDir }) {
  const records = readIsolatedRegistry(file).filter(
    (entry) => !(entry.pid === pid && entry.dataDir === dataDir),
  );
  writeIsolatedRegistry(file, records);
}

/**
 * Cleans every isolated hub recorded for this E2E suite port. Used by global
 * setup (crashed previous run) and as a safety net in global teardown.
 * On partial failure the registry is kept so the next attempt can retry.
 */
export async function cleanupIsolatedRegistry(file, options = {}) {
  if (!fs.existsSync(file)) return [];
  const records = readIsolatedRegistry(file);
  const results = [];
  const errors = [];
  for (const record of records) {
    try {
      results.push({ record, ...(await stopHarnessInstance(record, options)) });
    } catch (err) {
      errors.push(err);
    }
  }
  if (errors.length) {
    throw new Error(`failed to clean ${errors.length} stale isolated hub(s): ${errors.map((e) => e.message).join('; ')}`);
  }
  fs.rmSync(file, { force: true });
  return results;
}
