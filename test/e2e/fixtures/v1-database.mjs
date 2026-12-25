// Legacy (old-format) data-dir fixture for 11-migration-upgrade (F21).
// Builds a small old-format SQLite database with user_version 1 or 12 using
// the real sqlite3 CLI; no new-format schema file is referenced. The dir is a
// harness temp dir (ag-e2e-*) removed by the caller/cleanup on success and
// failure.
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { isHarnessTempDir, removeHarnessTempDirs } from './harness-lifecycle.mjs';

export const LEGACY_PROJECT = {
  id: 'proj_e2e_legacy_fixture',
  name: '旧版本项目',
  description: '旧版数据',
};

export function sqliteQuery(dbPath, sql) {
  return execFileSync('sqlite3', [dbPath, sql], { encoding: 'utf8' }).trim();
}

export function createLegacyDatabaseFixture(version = 1) {
  if (!Number.isInteger(version) || version < 1 || version > 99) {
    throw new Error(`legacy fixture version must be 1..99 (got ${JSON.stringify(version)})`);
  }
  const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-e2e-legacy-'));
  const dbPath = path.join(dataDir, 'hub.db');
  const nodeDataDir = `${dataDir}-node`;
  const now = new Date().toISOString();
  try {
    const script = `
CREATE TABLE projects (
  id          TEXT PRIMARY KEY,
  name        TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  status      TEXT NOT NULL DEFAULT 'active',
  created_at  TEXT NOT NULL,
  updated_at  TEXT NOT NULL
);
INSERT INTO projects (id, name, description, status, created_at, updated_at)
  VALUES ('${LEGACY_PROJECT.id}', '${LEGACY_PROJECT.name}', '${LEGACY_PROJECT.description}', 'active', '${now}', '${now}');
CREATE TABLE deliveries (
  id         TEXT PRIMARY KEY,
  agent_id   TEXT NOT NULL,
  status     TEXT NOT NULL,
  created_at TEXT NOT NULL
);
INSERT INTO deliveries (id, agent_id, status, created_at)
  VALUES ('dlv_e2e_legacy', 'agent-legacy', 'pending', '${now}');
PRAGMA user_version = ${version};
`;
    execFileSync('sqlite3', [dbPath], { input: script });
    if (sqliteQuery(dbPath, 'PRAGMA user_version;') !== String(version)) {
      throw new Error(`legacy fixture did not materialize with user_version=${version}`);
    }
    if (sqliteQuery(dbPath, `SELECT name FROM projects WHERE id='${LEGACY_PROJECT.id}';`) !== LEGACY_PROJECT.name) {
      throw new Error('legacy fixture project row missing');
    }
    return {
      dataDir,
      dbPath,
      nodeDataDir,
      version,
      projectName: LEGACY_PROJECT.name,
      cleanup() {
        if (isHarnessTempDir(dataDir)) removeHarnessTempDirs({ dataDir, nodeDataDir });
      },
    };
  } catch (err) {
    if (isHarnessTempDir(dataDir)) {
      try {
        removeHarnessTempDirs({ dataDir, nodeDataDir });
      } catch {
        // Preserve the original fixture error.
      }
    }
    throw err;
  }
}

export function createV1DatabaseFixture() {
  return createLegacyDatabaseFixture(1);
}
