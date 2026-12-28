import { spawn } from 'node:child_process';
import crypto from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';
import { EXPECTED_SCHEMA_VERSION } from '../fixtures/schema-version.mjs';
import { test, expect } from '../fixtures/isolated-hub.mjs';
import { apiFetch, freePort, openApp, repoRoot } from '../helpers.mjs';
import { createLegacyDatabaseFixture } from '../fixtures/v1-database.mjs';

// Recursive listing: relative path -> type, size, mtime (ns) and sha256.
function snapshotDir(dir) {
  const out = {};
  const walk = (abs, rel) => {
    const st = fs.lstatSync(abs, { bigint: true });
    out[rel] = {
      isDir: st.isDirectory(),
      isFile: st.isFile(),
      isSymlink: st.isSymbolicLink(),
      size: st.size.toString(),
      mtimeNs: st.mtimeNs.toString(),
      sha256: st.isFile() ? crypto.createHash('sha256').update(fs.readFileSync(abs)).digest('hex') : null,
    };
    if (st.isDirectory()) {
      for (const name of fs.readdirSync(abs).sort()) {
        walk(path.join(abs, name), rel === '' ? name : `${rel}/${name}`);
      }
    }
  };
  walk(dir, '');
  return out;
}

// Starts the real hub binary on an old data dir and waits for it to stop.
function runHubOnLegacyDir(dataDir) {
  const bin = process.env.E2E_HUB_BIN || path.join(repoRoot, 'bin', 'agent-groups');
  if (!fs.existsSync(bin)) {
    return Promise.reject(new Error(`hub binary not found at ${bin}; run "make build" first`));
  }
  return freePort().then((port) => new Promise((resolve, reject) => {
    const child = spawn(bin, ['hub', '--data-dir', dataDir, '--port', String(port)], {
      cwd: repoRoot,
      stdio: ['ignore', 'pipe', 'pipe'],
      env: { ...process.env, AG_E2E_FAKE_RUNTIME: '1' },
    });
    let stdout = '';
    let stderr = '';
    child.stdout.on('data', (c) => { stdout += c.toString(); });
    child.stderr.on('data', (c) => { stderr += c.toString(); });
    const timer = setTimeout(() => {
      child.kill('SIGKILL');
      reject(new Error(`hub did not exit on old data; stdout=${stdout} stderr=${stderr}`));
    }, 20_000);
    child.on('error', (err) => { clearTimeout(timer); reject(err); });
    // Resolve on 'close' (after stdout/stderr streams end), not 'exit': the
    // exit event can fire before the final stderr chunk is delivered.
    child.on('close', (code, signal) => {
      clearTimeout(timer);
      resolve({ code, signal, stdout, stderr });
    });
  }));
}

// F21: pointing the new binary at an old-format data dir (v1–99) must stop
// with a non-zero exit and a clear Chinese message, leaving every file in the
// directory (and the sibling -node dir) untouched. A new dir then enters
// first-time setup normally.
test('F21 old data dir is refused untouched, then a new dir enters first-time setup', async ({ page, isolatedHubs }) => {
  const pageErrors = [];
  page.on('pageerror', (err) => pageErrors.push(err.message));

  for (const version of [1, 12]) {
    const fixture = createLegacyDatabaseFixture(version);
    try {
      const before = snapshotDir(fixture.dataDir);
      const res = await runHubOnLegacyDir(fixture.dataDir);
      const detail = `v${version} code=${res.code} signal=${res.signal} stdout=${JSON.stringify(res.stdout)} stderr=${JSON.stringify(res.stderr)}`;
      expect(res.code, `exit code for ${detail}`).not.toBe(0);
      expect(res.stderr, detail).toContain('这是旧版数据，新版不能用');
      expect(res.stderr, detail).toContain('请先备份');
      expect(res.stderr, detail).toContain('--data-dir');
      expect(res.stderr, detail).toContain(fixture.dataDir);
      expect(res.stderr, detail).toContain('未改动');
      expect(snapshotDir(fixture.dataDir)).toEqual(before);
      expect(fs.existsSync(fixture.nodeDataDir)).toBe(false);
    } finally {
      fixture.cleanup();
    }
  }

  const iso = await isolatedHubs.start();
  try {
    const hub = iso.hub;
    const meta = await apiFetch(hub, '/api/v1/meta');
    expect(meta.status).toBe(200);
    expect(meta.body.data.db_schema_version).toBe(EXPECTED_SCHEMA_VERSION);
    await openApp(page, { hub });
    await expect(page.getByTestId('setup-page')).toBeVisible({ timeout: 25_000 });
    await expect(page.getByTestId('setup-page')).toHaveAttribute('data-step', '1');
    await expect(page.getByTestId('setup-step-label')).toHaveText('1 / 2');
    await expect(page.getByTestId('setup-step-label')).not.toContainText('/ 8');
    await expect(page.getByTestId('setup-node-step')).toBeVisible();
    expect(pageErrors).toEqual([]);
  } finally {
    await iso.stop();
  }
});
