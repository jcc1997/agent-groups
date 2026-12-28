#!/usr/bin/env node
// Self-tests for the repository trial harness (test/trials/, ENG-10).
// Uses only fake local commands and /tmp scratch data; never starts a Hub,
// a model, or touches ~/.agent-groups / ~/.agent-groups-node.
import assert from 'node:assert/strict';
import crypto from 'node:crypto';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { spawn, spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';

const HERE = path.dirname(fileURLToPath(import.meta.url));
const REPO = path.resolve(HERE, '../..');
const RUN_TRIAL = path.join(HERE, 'run-trial.mjs');
const FRAME_DIR = path.join(REPO, 'test/eval/frame-v0');
const TEST_BASE = fs.mkdtempSync(path.join('/tmp', 'ag-trial-tests-'));
fs.chmodSync(TEST_BASE, 0o700);
const FAKE_HOME = path.join(TEST_BASE, 'home');
fs.mkdirSync(FAKE_HOME, { recursive: true, mode: 0o700 });

const FAKE_SECRET = 'FAKE_OPENCODE_KEY_for_tests_only_1234567890';
const FAKE_BEARER = 'faketoken_should_redact_123456';
const FAKE_QUERY = 'querytoken_should_redact_999';
const FAKE_JSON = 'jsonkey_should_redact_777';
const FAKE_YAML = 'yamlsecret_should_redact_555';

const results = [];
let current = '';

async function test(name, fn) {
  current = name;
  try {
    await fn();
    results.push({ name, ok: true });
    console.log(`PASS ${name}`);
  } catch (err) {
    results.push({ name, ok: false, err });
    console.log(`FAIL ${name}`);
    console.log(String(err?.stack || err).split('\n').map((l) => `  ${l}`).join('\n'));
  }
}

function sha256File(p) {
  return crypto.createHash('sha256').update(fs.readFileSync(p)).digest('hex');
}

function cleanEnv(extra = {}) {
  const env = { ...process.env, HOME: FAKE_HOME, ...extra };
  if (!('OPENCODE_API_KEY' in extra)) delete env.OPENCODE_API_KEY;
  return env;
}

function runTrial(args, envExtra = {}) {
  return spawnSync(process.execPath, [RUN_TRIAL, ...args], {
    cwd: REPO,
    env: cleanEnv(envExtra),
    encoding: 'utf8',
    timeout: 30000,
  });
}

function runFrame(script, args, envExtra = {}) {
  return spawnSync(process.execPath, [path.join(FRAME_DIR, script), ...args], {
    cwd: REPO,
    env: cleanEnv(envExtra),
    encoding: 'utf8',
    timeout: 30000,
  });
}

function listFiles(dir) {
  const out = [];
  if (!fs.existsSync(dir)) return out;
  for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
    const p = path.join(dir, ent.name);
    if (ent.isSymbolicLink()) continue;
    if (ent.isDirectory()) out.push(...listFiles(p));
    else if (ent.isFile()) out.push(p);
  }
  return out;
}

function readAllText(dir) {
  return listFiles(dir).map((p) => fs.readFileSync(p, 'utf8')).join('\n');
}

function assertNoLeak(dir, label) {
  const text = readAllText(dir);
  for (const needle of [FAKE_SECRET, FAKE_SECRET.slice(0, 16), FAKE_BEARER, FAKE_QUERY, FAKE_JSON, FAKE_YAML]) {
    assert.ok(!text.includes(needle), `${label} must not contain secret literal ${needle}`);
  }
  const names = listFiles(dir).map((p) => path.basename(p));
  for (const p of listFiles(dir)) {
    const base = path.basename(p).toLowerCase();
    assert.ok(!base.includes('credential'), `${label} must not contain credential file ${p}`);
    assert.ok(base !== 'auth.json', `${label} must not contain auth.json (${p})`);
    assert.ok(!/\.(db|sqlite|sqlite3)$/.test(base), `${label} must not contain database file ${p}`);
  }
  assert.ok(names.length >= 0);
}

function walkDirs(dir) {
  const out = [];
  const visit = (p) => {
    out.push(p);
    for (const ent of fs.readdirSync(p, { withFileTypes: true })) {
      if (ent.isDirectory() && !ent.isSymbolicLink()) visit(path.join(p, ent.name));
    }
  };
  if (fs.existsSync(dir)) visit(dir);
  return out;
}

function writeFakeTrial(name) {
  const p = path.join(TEST_BASE, name);
  fs.writeFileSync(p, `import fs from 'node:fs';
import path from 'node:path';
const tmp = process.env.AG_TRIAL_TMP_ROOT;
const mode = (p) => (fs.statSync(p).mode & 0o777).toString(8);
const dirs = ['', 'hub-data', 'hub-data-node', 'workspace', 'agent-home', 'result', 'logs'];
const modes = Object.fromEntries(dirs.map((d) => [d || '.', mode(d ? path.join(tmp, d) : tmp)]));
const secret = process.env.OPENCODE_API_KEY || '';
fs.writeFileSync(path.join(tmp, 'agent-home', '.credentials.yaml'), 'key: ' + secret + '\\n');
fs.writeFileSync(path.join(tmp, 'agent-home', 'auth.json'), JSON.stringify({ api_key: secret }));
fs.writeFileSync(path.join(tmp, 'result', '.credentials.yaml'), 'nested: ' + secret + '\\n');
fs.writeFileSync(path.join(tmp, 'hub-data', 'hub.db'), 'SQLite format 3\\0' + secret);
fs.writeFileSync(path.join(tmp, 'workspace', 'big.bin'), Buffer.alloc(1024 * 1024, 1));
fs.writeFileSync(path.join(tmp, 'workspace', 'notes.txt'), 'workspace notes\\n');
const lines = [
  'OPENCODE_API_KEY=' + secret,
  'Authorization: Bearer ${FAKE_BEARER}',
  'GET https://example.invalid/cb?token=${FAKE_QUERY}&x=1',
  '{"api_key":"${FAKE_JSON}","note":"ok"}',
  'credentials: ${FAKE_YAML}',
].join('\\n') + '\\n';
fs.writeFileSync(path.join(tmp, 'logs', 'hub.log'), lines);
fs.writeFileSync(path.join(tmp, 'top.log'), lines);
fs.writeFileSync(path.join(tmp, 'logs', 'large.log'), 'start\\n' + 'x'.repeat(65530) + secret + '\\n' + 'y'.repeat(300000) + '\\n');
fs.writeFileSync(path.join(tmp, 'result', 'result.json'), JSON.stringify({
  status: 'ok',
  outcome: 'completed',
  summary: '4 issues accepted',
  model: 'fake/model-from-result',
  runtime: 'fake-runtime-from-result',
  token_usage: { input: 123, output: 45, reasoning: 6, cache_read: 7 },
  api_key: secret,
  note: 'Bearer ${FAKE_BEARER} ?token=${FAKE_QUERY}',
  trial_id: process.env.AG_TRIAL_ID,
  input_dirs: process.env.AG_TRIAL_INPUT_DIRS,
  modes,
}, null, 2));
console.log('trial stdout OPENCODE_API_KEY=' + secret);
process.exit(Number(process.env.FAKE_TRIAL_EXIT || 0));
`);
  return p;
}

function writeSleepingTrial(name) {
  const p = path.join(TEST_BASE, name);
  fs.writeFileSync(p, `import fs from 'node:fs';
import path from 'node:path';
const tmp = process.env.AG_TRIAL_TMP_ROOT;
fs.writeFileSync(process.env.FAKE_PID_FILE, String(process.pid));
fs.writeFileSync(path.join(tmp, 'result', 'result.json'), JSON.stringify({ status: 'running', token_usage: { input: 1 } }));
fs.writeFileSync(path.join(tmp, 'logs', 'hub.log'), 'OPENCODE_API_KEY=' + (process.env.OPENCODE_API_KEY || '') + '\\n');
fs.writeFileSync(path.join(tmp, 'result', 'ready'), 'ready\\n');
setInterval(() => {}, 1000);
`);
  return p;
}

function waitForFile(p, timeoutMs = 5000) {
  const start = Date.now();
  return new Promise((resolve, reject) => {
    const tick = () => {
      if (fs.existsSync(p)) return resolve();
      if (Date.now() - start > timeoutMs) return reject(new Error(`timeout waiting for ${p}`));
      setTimeout(tick, 25);
    };
    tick();
  });
}

function waitForExit(child, timeoutMs = 8000) {
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error('timeout waiting for harness exit')), timeoutMs);
    child.once('exit', (code, signal) => {
      clearTimeout(timer);
      resolve({ code, signal });
    });
  });
}

function processAlive(pid) {
  try {
    process.kill(pid, 0);
    return true;
  } catch {
    return false;
  }
}

async function main() {
  const fakeBin = path.join(TEST_BASE, 'fake-agent-groups');
  fs.writeFileSync(fakeBin, '#!/bin/sh\necho fake binary\n');
  fs.chmodSync(fakeBin, 0o755);
  const fakeBinSha = sha256File(fakeBin);
  const fakeTrial = writeFakeTrial('fake-trial.mjs');

  await test('temp root is created 0700 under /tmp and removed on success', () => {
    const out = path.join(TEST_BASE, 'out-success');
    const tmpRoot = path.join(TEST_BASE, 'tmp-success');
    const inputDir = path.join(TEST_BASE, 'input-fixtures');
    fs.mkdirSync(inputDir, { recursive: true, mode: 0o700 });
    fs.writeFileSync(path.join(inputDir, 'order.txt'), 'fake input\n');
    const r = runTrial([
      '--id', 'test-success',
      '--out', out,
      '--binary', fakeBin,
      '--model', 'fake/model-x',
      '--runtime', 'fake-runtime',
      '--input', inputDir,
      '--tmp-root', tmpRoot,
      '--', process.execPath, fakeTrial,
    ], { OPENCODE_API_KEY: FAKE_SECRET });
    assert.equal(r.status, 0, `run-trial failed: ${r.stderr}\n${r.stdout}`);
    assert.ok(!fs.existsSync(tmpRoot), 'temp root must be removed after success');

    const manifestPath = path.join(out, 'manifest.json');
    assert.ok(fs.existsSync(manifestPath), `manifest.json missing under ${out}`);
    assert.equal((fs.statSync(out).mode & 0o777), 0o700, 'archive dir must be 0700');
    assert.equal((fs.statSync(manifestPath).mode & 0o777), 0o600, 'manifest.json must be 0600');
    const manifest = JSON.parse(fs.readFileSync(manifestPath, 'utf8'));
    assert.match(manifest.commit_sha, /^[0-9a-f]{40}$/, 'commit_sha must be a git SHA');
    assert.equal(manifest.binary.sha256, fakeBinSha);
    assert.equal(manifest.model, 'fake/model-x');
    assert.equal(manifest.runtime, 'fake-runtime');
    assert.equal(manifest.status, 'completed');
    assert.equal(manifest.exit_code, 0);
    assert.equal(manifest.duration_ms >= 0, true);
    assert.ok(!Number.isNaN(Date.parse(manifest.started_at)));
    assert.ok(!Number.isNaN(Date.parse(manifest.finished_at)));
    assert.equal(manifest.result.summary, '4 issues accepted');
    assert.equal(manifest.result.trial_id, 'test-success');
    assert.equal(manifest.inputs.length, 1);
    assert.equal(manifest.inputs[0], fs.realpathSync(inputDir));
    assert.ok(String(manifest.result.input_dirs).includes(manifest.inputs[0]), 'child must receive AG_TRIAL_INPUT_DIRS');
    assert.equal(manifest.result.modes['.'], '700', 'temp root mode must be 0700');
    for (const d of ['hub-data', 'hub-data-node', 'workspace', 'agent-home', 'result', 'logs']) {
      assert.equal(manifest.result.modes[d], '700', `${d} must be 0700`);
    }
    assert.equal(manifest.token_usage.input, 123);
    assert.equal(manifest.token_usage.output, 45);
    assert.equal(manifest.token_usage.reasoning, 6);
    assert.equal(manifest.token_usage.cache_read, 7);
    assert.equal(manifest.cleanup.removed, true);
    assert.equal(manifest.cleanup.retained, false);
    assert.ok(manifest.secret_env_names.includes('OPENCODE_API_KEY'));
    assert.ok(!JSON.stringify(manifest).includes(FAKE_SECRET), 'manifest must not contain secret values');

    assert.ok(fs.existsSync(path.join(out, 'archive', 'logs', 'command.log')), 'command log must be archived');
    assert.ok(fs.existsSync(path.join(out, 'archive', 'result', 'result.json')), 'result.json must be archived');
    assert.ok(fs.existsSync(path.join(out, 'archive', 'logs', 'hub.log')), 'hub.log must be archived');
    assert.ok(fs.existsSync(path.join(out, 'archive', 'logs', 'top.log')), 'top-level log must be archived');
    assertNoLeak(out, 'archive');

    const archiveManifest = JSON.parse(fs.readFileSync(path.join(out, 'archive-manifest.json'), 'utf8'));
    const large = archiveManifest.files.find((f) => f.source_path === 'logs/large.log');
    assert.ok(large, 'large.log must be listed');
    assert.equal(large.truncated, true, 'large.log must be truncated');
    assert.ok(large.bytes <= 65536, `large.log archived bytes ${large.bytes} exceed 65536`);
    assert.ok(archiveManifest.skipped.some((s) => s.source_path === 'result/.credentials.yaml' && s.reason === 'sensitive-name'), 'sensitive file must be skipped and recorded');
  });

  await test('failure exit still writes manifest and cleans temp root', () => {
    const out = path.join(TEST_BASE, 'out-failure');
    const tmpRoot = path.join(TEST_BASE, 'tmp-failure');
    const r = runTrial([
      '--id', 'test-failure',
      '--out', out,
      '--binary', fakeBin,
      '--tmp-root', tmpRoot,
      '--', process.execPath, fakeTrial,
    ], { OPENCODE_API_KEY: FAKE_SECRET, FAKE_TRIAL_EXIT: '3' });
    assert.equal(r.status, 0, `run-trial itself must archive failed trials and exit 0: ${r.stderr}`);
    assert.ok(!fs.existsSync(tmpRoot), 'temp root must be removed after failure');
    const manifest = JSON.parse(fs.readFileSync(path.join(out, 'manifest.json'), 'utf8'));
    assert.equal(manifest.status, 'failed');
    assert.equal(manifest.exit_code, 3);
    assert.equal(manifest.cleanup.removed, true);
    assertNoLeak(out, 'failed archive');
  });

  for (const sig of ['SIGINT', 'SIGTERM']) {
    await test(`interrupt (${sig}) cleans temp root, child and writes interrupted manifest`, async () => {
      const out = path.join(TEST_BASE, `out-${sig.toLowerCase()}`);
      const tmpRoot = path.join(TEST_BASE, `tmp-${sig.toLowerCase()}`);
      const pidFile = path.join(TEST_BASE, `child-${sig}.pid`);
      const sleepTrial = writeSleepingTrial(`sleeping-${sig}.mjs`);
      const child = spawn(process.execPath, [
        RUN_TRIAL,
        '--id', `test-${sig.toLowerCase()}`,
        '--out', out,
        '--binary', fakeBin,
        '--tmp-root', tmpRoot,
        '--', process.execPath, sleepTrial,
      ], {
        cwd: REPO,
        env: cleanEnv({ OPENCODE_API_KEY: FAKE_SECRET, FAKE_PID_FILE: pidFile }),
        stdio: ['ignore', 'pipe', 'pipe'],
      });
      let stdout = '';
      let stderr = '';
      child.stdout.on('data', (d) => { stdout += d; });
      child.stderr.on('data', (d) => { stderr += d; });
      await waitForFile(path.join(tmpRoot, 'result', 'ready'));
      child.kill(sig);
      const { code } = await waitForExit(child);
      assert.notEqual(code, 0, `harness should exit non-zero after ${sig}, got ${code}; stderr=${stderr}`);
      assert.ok(!fs.existsSync(tmpRoot), `temp root must be removed after ${sig}`);
      if (fs.existsSync(pidFile)) {
        const pid = Number(fs.readFileSync(pidFile, 'utf8'));
        const deadline = Date.now() + 3000;
        while (processAlive(pid) && Date.now() < deadline) await new Promise((res) => setTimeout(res, 50));
        assert.equal(processAlive(pid), false, `child process ${pid} must be killed after ${sig}`);
      }
      const manifest = JSON.parse(fs.readFileSync(path.join(out, 'manifest.json'), 'utf8'));
      assert.equal(manifest.status, 'interrupted');
      assert.equal(manifest.signal, sig);
      assert.equal(manifest.cleanup.removed, true);
      assertNoLeak(out, `interrupted archive (${sig})`);
      assert.ok(stdout.length >= 0);
    });
  }

  await test('--keep-temp retains temp root but removes credentials and redacts text', () => {
    const out = path.join(TEST_BASE, 'out-keep');
    const tmpRoot = path.join(TEST_BASE, 'tmp-keep');
    const r = runTrial([
      '--id', 'test-keep',
      '--out', out,
      '--binary', fakeBin,
      '--tmp-root', tmpRoot,
      '--keep-temp',
      '--', process.execPath, fakeTrial,
    ], { OPENCODE_API_KEY: FAKE_SECRET });
    assert.equal(r.status, 0, `run-trial failed: ${r.stderr}`);
    try {
      assert.ok(fs.existsSync(tmpRoot), 'temp root must be retained with --keep-temp');
      assert.equal((fs.statSync(tmpRoot).mode & 0o777), 0o700, 'retained temp root must be 0700');
      assertNoLeak(tmpRoot, 'retained temp root');
      assert.ok(!fs.existsSync(path.join(tmpRoot, 'hub-data', 'hub.db')), 'DB must be removed from retained temp root');
      assert.ok(!fs.existsSync(path.join(tmpRoot, 'agent-home', '.credentials.yaml')), '.credentials.yaml must be removed from retained temp root');
      assert.ok(fs.existsSync(path.join(tmpRoot, 'workspace', 'notes.txt')), 'non-sensitive workspace notes may remain');
      const manifest = JSON.parse(fs.readFileSync(path.join(out, 'manifest.json'), 'utf8'));
      assert.equal(manifest.cleanup.retained, true);
      assert.equal(manifest.cleanup.removed, false);
      assert.equal(manifest.cleanup.sanitized_on_keep, true);
      assertNoLeak(out, 'kept archive');
    } finally {
      fs.rmSync(tmpRoot, { recursive: true, force: true });
    }
  });

  await test('rejects missing/invalid paths and formal data directory names', () => {
    const goodOut = path.join(TEST_BASE, 'out-reject');

    let r = runTrial(['--', process.execPath, fakeTrial]);
    assert.notEqual(r.status, 0, 'missing --out must fail');
    assert.match(r.stderr, /--out/, 'error must mention --out');

    r = runTrial(['--out', goodOut]);
    assert.notEqual(r.status, 0, 'missing command after -- must fail');
    assert.match(r.stderr, /command|usage|--/i);

    const formalTmp = path.join(TEST_BASE, '.agent-groups', 'trial');
    r = runTrial(['--out', goodOut, '--tmp-root', formalTmp, '--', process.execPath, fakeTrial]);
    assert.notEqual(r.status, 0, 'formal-ish (.agent-groups) temp root must fail');
    assert.match(r.stderr, /not allowed|formal/i);
    assert.ok(!fs.existsSync(formalTmp), 'rejected temp path must not be created');

    const formalOut = path.join(TEST_BASE, '.agent-groups-node', 'out');
    r = runTrial(['--out', formalOut, '--tmp-root', path.join(TEST_BASE, 'tmp-should-not-exist'), '--', process.execPath, fakeTrial]);
    assert.notEqual(r.status, 0, 'formal-ish output path must fail');
    assert.match(r.stderr, /not allowed|formal/i);
    assert.ok(!fs.existsSync(formalOut), 'rejected out path must not be created');

    const nonTmp = path.join(REPO, '.dev', `ag-trial-should-not-exist-${process.pid}`);
    r = runTrial(['--out', goodOut, '--tmp-root', nonTmp, '--', process.execPath, fakeTrial]);
    assert.notEqual(r.status, 0, 'non-/tmp temp root outside scratch must fail');
    assert.match(r.stderr, /\/tmp|scratch|allowed/i);
    assert.ok(!fs.existsSync(nonTmp), 'non-temp path must not be created');

    r = runTrial(['--out', goodOut, '--tmp-root', '/tmp', '--', process.execPath, fakeTrial]);
    assert.notEqual(r.status, 0, 'bare /tmp as temp root must be rejected');
    assert.match(r.stderr, /\/tmp|allowed|scratch/i);

    const existing = path.join(TEST_BASE, 'already-exists');
    fs.mkdirSync(existing, { mode: 0o700 });
    r = runTrial(['--out', goodOut, '--tmp-root', existing, '--', process.execPath, fakeTrial]);
    assert.notEqual(r.status, 0, 'existing temp root must be rejected instead of deleted');
    assert.ok(fs.existsSync(existing), 'existing dir must be left untouched');
  });

  await test('accepts explicit --scratch-root and defaults temp root under scratch', () => {
    const scratch = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-trial-scratch-'));
    fs.chmodSync(scratch, 0o700);
    try {
      const out = path.join(TEST_BASE, 'out-scratch');
      const r = runTrial([
        '--id', 'test-scratch',
        '--out', out,
        '--scratch-root', scratch,
        '--', process.execPath, fakeTrial,
      ], { OPENCODE_API_KEY: FAKE_SECRET });
      assert.equal(r.status, 0, `scratch run failed: ${r.stderr}`);
      const manifest = JSON.parse(fs.readFileSync(path.join(out, 'manifest.json'), 'utf8'));
      assert.equal(manifest.status, 'completed');
      assert.equal(manifest.cleanup.removed, true);
      assert.equal(fs.readdirSync(scratch).filter((n) => n.startsWith('ag-trial-')).length, 0, 'temp root under scratch must be removed');
      assertNoLeak(out, 'scratch archive');
    } finally {
      fs.rmSync(scratch, { recursive: true, force: true });
    }
  });

  await test('lib expose archive safety check and it catches a legacy leaked archive', async () => {
    const lib = await import(path.join(HERE, 'lib.mjs'));
    assert.equal(typeof lib.assertArchiveClean, 'function', 'lib.assertArchiveClean must exist');
    const leaky = path.join(TEST_BASE, 'legacy-leaky-archive');
    fs.mkdirSync(leaky, { recursive: true, mode: 0o700 });
    fs.writeFileSync(path.join(leaky, '.credentials.yaml'), 'key: leaked\n');
    fs.writeFileSync(path.join(leaky, 'hub.log'), `OPENCODE_API_KEY=${FAKE_SECRET}\n`);
    assert.throws(() => lib.assertArchiveClean(leaky, { env: { OPENCODE_API_KEY: FAKE_SECRET } }), /credential|secret|sensitive/i);
  });

  await test('frame-v0 scripts require explicit AG_FRAME_EVAL_DIR / AG_FRAME_TMP (no /tmp defaults)', () => {
    const r = runFrame('run-pilot.mjs', ['--dry-run']);
    assert.notEqual(r.status, 0, 'run-pilot must fail without AG_FRAME_EVAL_DIR');
    assert.match(r.stderr, /AG_FRAME_EVAL_DIR/, 'error must mention AG_FRAME_EVAL_DIR');

    for (const script of ['hard-checks.mjs', 'reprocess-artifacts.mjs', 'run-judge.mjs']) {
      const rr = runFrame(script, []);
      assert.notEqual(rr.status, 0, `${script} must fail without AG_FRAME_EVAL_DIR`);
      assert.match(rr.stderr, /AG_FRAME_EVAL_DIR/, `${script} error must mention AG_FRAME_EVAL_DIR`);
    }

    // Minimal fake eval dir for a dry-run: verify required TMP handling and 0700 creation.
    const evalDir = path.join(TEST_BASE, 'frame-eval');
    fs.mkdirSync(evalDir, { recursive: true, mode: 0o700 });
    fs.writeFileSync(path.join(evalDir, 'manifest.json'), JSON.stringify({
      runtime_config: { model: 'fake/model', provider: 'fake', runtime: 'opencode' },
      binary: { path: fakeBin, sha256: fakeBinSha },
      sampling: { execution_order: [] },
      tasks: [],
      arms: {},
    }));

    const missingTmp = runFrame('run-pilot.mjs', ['--dry-run'], { AG_FRAME_EVAL_DIR: evalDir });
    assert.notEqual(missingTmp.status, 0, 'run-pilot must fail without AG_FRAME_TMP');
    assert.match(missingTmp.stderr, /AG_FRAME_TMP|--tmp-root/, 'error must mention AG_FRAME_TMP/--tmp-root');

    const safeTmp = path.join(TEST_BASE, 'frame-tmp');
    try {
      const ok = runFrame('run-pilot.mjs', ['--dry-run'], { AG_FRAME_EVAL_DIR: evalDir, AG_FRAME_TMP: safeTmp });
      assert.equal(ok.status, 0, `dry-run failed: ${ok.stderr}\n${ok.stdout}`);
      assert.equal((fs.statSync(safeTmp).mode & 0o777), 0o700, 'frame-v0 temp root must be created 0700');
    } finally {
      fs.rmSync(safeTmp, { recursive: true, force: true });
    }

    const unsafeTmp = path.join(FAKE_HOME, '.agent-groups');
    const bad = runFrame('run-pilot.mjs', ['--dry-run'], { AG_FRAME_EVAL_DIR: evalDir, AG_FRAME_TMP: unsafeTmp });
    assert.notEqual(bad.status, 0, 'run-pilot must reject formal data directory as temp root');
    assert.match(bad.stderr, /not allowed|formal/i);
    assert.ok(!fs.existsSync(unsafeTmp), 'rejected frame tmp path must not be created');
  });

  const failed = results.filter((r) => !r.ok);
  console.log(`\n${results.length - failed.length}/${results.length} tests passed`);
  if (failed.length) {
    console.log(failed.map((f) => `FAILED: ${f.name}`).join('\n'));
    process.exitCode = 1;
  }
}

try {
  await main();
} finally {
  fs.rmSync(TEST_BASE, { recursive: true, force: true });
}
