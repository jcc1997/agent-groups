// Deterministic v1 data-dir fixture for 11-migration-upgrade: schema_v1 plus
// `user_version=1`, one boss token and one project. The project rows and IDs
// are fixed; only the one-time boss token is random so no static secret-like
// value is checked into git. The directory is a harness temp dir and is
// removed by startIsolatedHub/fixture cleanup on both success and failure.
import { execFileSync } from 'node:child_process';
import crypto from 'node:crypto';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { repoRoot } from '../helpers.mjs';
import { isHarnessTempDir, removeHarnessTempDirs } from './harness-lifecycle.mjs';

export const V1_PROJECT = {
  id: 'proj_e2e_v1_fixture',
  name: '旧版本项目',
  description: '迁移前数据',
};

export function sqliteQuery(dbPath, sql) {
  return execFileSync('sqlite3', [dbPath, sql], { encoding: 'utf8' }).trim();
}

export function createV1DatabaseFixture() {
  const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-e2e-v1-'));
  const dbPath = path.join(dataDir, 'hub.db');
  const rawToken = `agb_${crypto.randomBytes(24).toString('base64url')}`;
  const tokenHash = crypto.createHash('sha256').update(rawToken).digest('hex');
  const now = new Date().toISOString();
  try {
    const schema = fs.readFileSync(path.join(repoRoot, 'internal/infra/sqlite/schema_v1.sql'), 'utf8');
    const script = `
${schema}
PRAGMA user_version = 1;
INSERT INTO access_tokens (id, token_hash, kind, agent_id, created_at)
  VALUES ('tok_e2e_v1', '${tokenHash}', 'boss', NULL, '${now}');
INSERT INTO projects (id, name, description, status, created_at, updated_at)
  VALUES ('${V1_PROJECT.id}', '${V1_PROJECT.name}', '${V1_PROJECT.description}', 'active', '${now}', '${now}');
`;
    execFileSync('sqlite3', [dbPath], { input: script });
    if (sqliteQuery(dbPath, 'PRAGMA user_version;') !== '1') {
      throw new Error('v1 migration fixture did not materialize with user_version=1');
    }
    if (sqliteQuery(dbPath, `SELECT name FROM projects WHERE id='${V1_PROJECT.id}';`) !== V1_PROJECT.name) {
      throw new Error('v1 migration fixture project row missing');
    }
    return {
      dataDir,
      dbPath,
      rawToken,
      projectId: V1_PROJECT.id,
      projectName: V1_PROJECT.name,
      nodeDataDir: `${dataDir}-node`,
      workspaceDir: path.join(dataDir, 'workspace'),
    };
  } catch (err) {
    if (isHarnessTempDir(dataDir)) {
      try {
        removeHarnessTempDirs({ dataDir, nodeDataDir: `${dataDir}-node` });
      } catch {
        // Preserve the original fixture error.
      }
    }
    throw err;
  }
}
