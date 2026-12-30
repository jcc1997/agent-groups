#!/usr/bin/env node
// Runs the full Playwright E2E suite in parallel shards. By default Playwright
// splits the spec files evenly; when test/e2e/shard-weights.json exists the
// specs are balanced across the N shards by measured weight (greedy LPT) and
// each shard runs an explicit spec list instead of `--shard=i/N`. Every shard
// gets its own hub port (base+1..base+N) and derived Vite port, so separate
// hubs, data dirs and browsers never share state. Single spec:
//   cd test/e2e && E2E_HUB_PORT=46400 npx playwright test tests/04-notice-inbox.spec.mjs
import { spawn, execFileSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { stopHarnessInstance } from './fixtures/harness-lifecycle.mjs';
import { cleanupIsolatedRegistry } from './fixtures/harness-registry.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const POSIX = process.platform !== 'win32';
const DEFAULT_HUB_PORT = 45995;
const DEV_HUB_PORT = 4517;
// Four parallel shards fit a 12-core Mac while other work shares the machine;
// six shards saturated the local Node/Hub RPCs (10s tool-output acks timed out).
const DEFAULT_SHARDS = 4;
const DEFAULT_BASE_PORT = 46400;

// Weighted sharding (issue #4 T1). shard-weights.json shape:
//   {"source": "...", "defaultSeconds": 30, "specs": {"<spec file name>": <sec>}}
// Specs missing from `specs` (or the whole file) use defaultSeconds (30).
export const SHARD_WEIGHTS_NAME = 'shard-weights.json';
export const DEFAULT_SPEC_WEIGHT_SECONDS = 30;
const SPEC_FILE_PATTERN = /\.spec\.(?:mjs|cjs|js|mts|cts|ts)$/;

function usage() {
  console.error('usage: node test/e2e/run-shards.mjs [--shards N] [--base-port P] [--out DIR]');
  console.error('       (or E2E_SHARDS=N E2E_PORT_BASE=P)');
}

function parseArgs(argv) {
  const out = {
    shards: Number(process.env.E2E_SHARDS || DEFAULT_SHARDS),
    basePort: Number(process.env.E2E_PORT_BASE || DEFAULT_BASE_PORT),
    outDir: '',
  };
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i];
    const value = () => {
      const v = argv[++i];
      if (v === undefined) throw new Error(`missing value for ${arg}`);
      return v;
    };
    if (arg === '--shards') out.shards = Number(value());
    else if (arg === '--base-port') out.basePort = Number(value());
    else if (arg === '--out') out.outDir = value();
    else if (arg === '-h' || arg === '--help') {
      usage();
      process.exit(0);
    } else throw new Error(`unknown argument ${arg}`);
  }
  if (!Number.isInteger(out.shards) || out.shards < 1 || out.shards > 32) {
    throw new Error(`--shards must be an integer from 1 to 32 (got ${out.shards})`);
  }
  if (!Number.isInteger(out.basePort) || out.basePort < 1024 || out.basePort + out.shards >= 65536) {
    throw new Error(`--base-port must leave room for ${out.shards} hub ports (got ${out.basePort})`);
  }
  if (out.basePort + 1 <= DEV_HUB_PORT && DEV_HUB_PORT <= out.basePort + out.shards) {
    throw new Error(`shard hub ports must not include make dev port ${DEV_HUB_PORT}`);
  }
  return out;
}

function webPortFor(hubPort) {
  // Same derivation as playwright.config.ts / fixtures/harness-config.mjs.
  return 5273 + (hubPort - DEFAULT_HUB_PORT);
}

// loadShardWeights returns null when the weights file is absent (caller then
// falls back to Playwright's --shard=i/N), and throws on a malformed file so a
// broken weights table never silently changes sharding.
export function loadShardWeights(file) {
  if (!fs.existsSync(file)) return null;
  let doc;
  try {
    doc = JSON.parse(fs.readFileSync(file, 'utf8'));
  } catch (err) {
    throw new Error(`invalid shard weights ${file}: ${err.message || err}`);
  }
  if (!doc || typeof doc !== 'object' || Array.isArray(doc)) {
    throw new Error(`invalid shard weights ${file}: expected a JSON object`);
  }
  const rawDefault = Number(doc.defaultSeconds);
  const defaultSeconds = Number.isFinite(rawDefault) && rawDefault > 0 ? rawDefault : DEFAULT_SPEC_WEIGHT_SECONDS;
  const specs = {};
  if (doc.specs !== undefined) {
    if (!doc.specs || typeof doc.specs !== 'object' || Array.isArray(doc.specs)) {
      throw new Error(`invalid shard weights ${file}: "specs" must be an object`);
    }
    for (const [name, raw] of Object.entries(doc.specs)) {
      const seconds = Number(raw);
      if (!Number.isFinite(seconds) || seconds < 0) {
        throw new Error(`invalid shard weight for ${name} in ${file}: ${JSON.stringify(raw)}`);
      }
      specs[name] = seconds;
    }
  }
  return {
    source: typeof doc.source === 'string' ? doc.source : '',
    defaultSeconds,
    specs,
  };
}

// discoverSpecFiles returns the spec files under testsDir (relative to
// test/e2e, which is Playwright's cwd) in deterministic name order.
export function discoverSpecFiles(testsDir) {
  return fs
    .readdirSync(testsDir)
    .filter((name) => SPEC_FILE_PATTERN.test(name))
    .sort()
    .map((name) => ({ name, file: `tests/${name}` }));
}

// planShards balances specFiles across shardCount shards with greedy LPT:
// heaviest spec first, each placed on the currently lightest shard (ties keep
// the lower shard index). Ties on weight break by spec name so the plan is
// deterministic for the same inputs. Unlisted specs use defaultSeconds.
export function planShards(specFiles, weights, shardCount) {
  if (!Number.isInteger(shardCount) || shardCount < 1) {
    throw new Error(`shardCount must be a positive integer (got ${shardCount})`);
  }
  if (!weights || typeof weights !== 'object') {
    throw new Error('planShards requires a parsed weights object');
  }
  const defaultSeconds = Number.isFinite(weights.defaultSeconds) && weights.defaultSeconds > 0
    ? weights.defaultSeconds
    : DEFAULT_SPEC_WEIGHT_SECONDS;
  const listed = weights.specs && typeof weights.specs === 'object' ? weights.specs : {};
  const items = specFiles.map((spec) => {
    const hasWeight = Object.prototype.hasOwnProperty.call(listed, spec.name);
    return {
      name: spec.name,
      file: spec.file,
      seconds: hasWeight ? Number(listed[spec.name]) : defaultSeconds,
      weighted: hasWeight,
    };
  });
  items.sort((a, b) => b.seconds - a.seconds || (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
  const shards = Array.from({ length: shardCount }, (_, i) => ({
    index: i + 1,
    specs: [],
    weight: 0,
    defaultCount: 0,
  }));
  for (const item of items) {
    let lightest = shards[0];
    for (const shard of shards) {
      if (shard.weight < lightest.weight) lightest = shard;
    }
    lightest.specs.push(item);
    lightest.weight += item.seconds;
    if (!item.weighted) lightest.defaultCount += 1;
  }
  for (const shard of shards) {
    shard.specs.sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
  }
  return shards;
}

// shardTestArgs builds Playwright argv: an explicit spec list when weighted
// planning is active, otherwise the legacy file-count --shard=i/N split.
export function shardTestArgs({ cli, shardIndex, shardCount, specFiles }) {
  const args = [cli, 'test'];
  if (Array.isArray(specFiles)) args.push(...specFiles);
  else args.push(`--shard=${shardIndex}/${shardCount}`);
  args.push('--reporter=list,json');
  return args;
}

let options;
let units = [];
let outDir = '';

function alive(child) {
  return Boolean(child) && child.exitCode === null && child.signalCode === null;
}

function killChild(child, signal) {
  if (!alive(child)) return;
  try {
    // Shards are spawned detached (own process group), so signal the whole
    // group: Playwright, its browser, hub and Vite must not outlive a Ctrl-C.
    if (POSIX) process.kill(-child.pid, signal);
    else child.kill(signal);
  } catch {
    try {
      child.kill(signal);
    } catch {
      // already gone
    }
  }
}

function psLines() {
  if (!POSIX) return [];
  try {
    return execFileSync('ps', ['-axww', '-o', 'pid=,command='], { encoding: 'utf8' })
      .split('\n')
      .map((line) => line.trim())
      .filter(Boolean);
  } catch {
    return [];
  }
}

async function sweepLeftovers() {
  const tmpDir = path.join(here, '.tmp');
  for (const unit of units) {
    const hubState = path.join(tmpDir, `hub-${unit.hubPort}.json`);
    if (fs.existsSync(hubState)) {
      try {
        const state = JSON.parse(fs.readFileSync(hubState, 'utf8'));
        await stopHarnessInstance(state, { verifyOwnership: true });
      } catch (err) {
        console.error(`[cleanup] hub ${unit.hubPort}: ${err.message || err}`);
      }
      fs.rmSync(hubState, { force: true });
    }
    const registry = path.join(tmpDir, `isolated-${unit.hubPort}.json`);
    try {
      await cleanupIsolatedRegistry(registry, { verifyOwnership: true });
    } catch (err) {
      console.error(`[cleanup] isolated hub on port ${unit.hubPort}: ${err.message || err}`);
    }
    fs.rmSync(path.join(tmpDir, `shared-${unit.hubPort}.json`), { force: true });
  }
  // Fallback for Vite / a hub whose state file was never written: match only
  // the ports this run owns.
  if (POSIX) {
    const portArgs = units.flatMap((unit) => [
      { port: unit.webPort, kind: 'vite' },
      { port: unit.hubPort, kind: 'hub' },
    ]);
    for (const row of psLines()) {
      const match = row.match(/^(\d+)\s+(.*)$/);
      if (!match) continue;
      const pid = Number(match[1]);
      const command = match[2];
      if (pid === process.pid) continue;
      for (const entry of portArgs) {
        if (!command.includes(`--port ${entry.port}`)) continue;
        const isVite = entry.kind === 'vite' && /vite|pnpm/i.test(command);
        const isHub = entry.kind === 'hub' && command.includes('agent-groups hub');
        if (!isVite && !isHub) continue;
        try {
          process.kill(pid, 'SIGTERM');
          setTimeout(() => {
            try {
              process.kill(pid, 'SIGKILL');
            } catch {
              // already gone
            }
          }, 1000).unref();
        } catch {
          // already gone
        }
      }
    }
  }
}

let interrupted = false;
async function onInterrupt(signal) {
  if (interrupted) return;
  interrupted = true;
  console.error(`\nInterrupted (${signal}); stopping ${units.length} shard(s)…`);
  for (const unit of units) killChild(unit.child, signal);
  const deadline = Date.now() + 15_000;
  while (Date.now() < deadline && units.some((unit) => alive(unit.child))) await sleep(100);
  for (const unit of units) killChild(unit.child, 'SIGKILL');
  await sleep(300);
  await sweepLeftovers();
  await sleep(500);
  process.exit(130);
}
process.on('SIGINT', () => void onInterrupt('SIGINT'));
process.on('SIGTERM', () => void onInterrupt('SIGTERM'));

function runShard(unit, cli, specFiles) {
  return new Promise((resolve) => {
    if (Array.isArray(specFiles) && specFiles.length === 0) {
      unit.empty = true;
      unit.exitCode = 0;
      unit.elapsed = 0;
      console.log(`[shard ${unit.index}/${unit.shards}] empty (0 specs)`);
      resolve();
      return;
    }
    const env = { ...process.env, E2E_HUB_PORT: String(unit.hubPort), PLAYWRIGHT_JSON_OUTPUT_NAME: unit.json };
    delete env.E2E_WEB_PORT; // each shard derives its own Vite port from E2E_HUB_PORT
    const log = fs.createWriteStream(unit.log, { flags: 'w' });
    const started = Date.now();
    const args = shardTestArgs({ cli, shardIndex: unit.index, shardCount: unit.shards, specFiles });
    const child = spawn(process.execPath, args, {
      cwd: here,
      env,
      stdio: ['ignore', 'pipe', 'pipe'],
      detached: POSIX,
    });
    unit.child = child;
    child.stdout.on('data', (chunk) => log.write(chunk));
    child.stderr.on('data', (chunk) => log.write(chunk));
    const finish = (code, signal) => {
      unit.exitCode = code;
      unit.signal = signal;
      unit.elapsed = (Date.now() - started) / 1000;
      log.end(() => {
        const how = signal ? `signal ${signal}` : `exit ${code}`;
        const status = code === 0 && !signal ? 'ok' : 'FAILED';
        console.log(`[shard ${unit.index}/${unit.shards}] ${status} (${how}) in ${unit.elapsed.toFixed(1)}s`);
        resolve();
      });
    };
    child.on('error', (err) => {
      log.write(`spawn error: ${err.message}\n`);
      finish(1, null);
    });
    child.on('close', (code, signal) => finish(code ?? 1, signal));
  });
}

function collectSpecs(suite, specs) {
  const file = suite.file || '';
  for (const spec of suite.specs || []) specs.push({ ...spec, file: spec.file || file });
  for (const child of suite.suites || []) collectSpecs(child, specs);
}

function stripAnsi(text) {
  return String(text || '').replace(/\u001b\[[0-9;]*m/g, '');
}

function firstError(test) {
  for (const result of test.results || []) {
    for (const error of result.errors || []) {
      if (error?.message) return stripAnsi(error.message).trim();
    }
  }
  return '';
}

function readShard(unit) {
  let doc;
  try {
    doc = JSON.parse(fs.readFileSync(unit.json, 'utf8'));
  } catch {
    return null;
  }
  const specs = [];
  for (const suite of doc.suites || []) collectSpecs(suite, specs);
  const failures = [];
  for (const spec of specs) {
    if (spec.ok !== false) continue;
    const failedTests = (spec.tests || []).filter((test) => test.status && test.status !== 'expected' && test.status !== 'skipped');
    const message = failedTests.map(firstError).find(Boolean) || 'failed (no error message in JSON report)';
    failures.push({
      file: spec.file || '',
      line: spec.line || 0,
      title: spec.title || '',
      message,
    });
  }
  const stats = doc.stats || {};
  return {
    expected: stats.expected || 0,
    unexpected: stats.unexpected || 0,
    flaky: stats.flaky || 0,
    skipped: stats.skipped || 0,
    failures,
    specs: specs.length,
  };
}

async function main() {
  try {
    options = parseArgs(process.argv.slice(2));
  } catch (err) {
    console.error(String(err.message || err));
    usage();
    process.exit(2);
  }

  const stamp = new Date().toISOString().replace(/[-:.TZ]/g, '').slice(0, 14);
  outDir = path.resolve(options.outDir || path.join(here, '.tmp', `shards-${stamp}-${process.pid}`));
  fs.mkdirSync(outDir, { recursive: true });

  const cli = path.join(here, 'node_modules', '@playwright', 'test', 'cli.js');
  if (!fs.existsSync(cli)) {
    console.error(`Playwright not installed at ${cli}; run "cd test/e2e && npm ci"`);
    process.exit(2);
  }

  units = [];
  for (let i = 1; i <= options.shards; i += 1) {
    const hubPort = options.basePort + i;
    const webPort = webPortFor(hubPort);
    if (webPort < 1024 || webPort > 65535 || webPort === hubPort) {
      console.error(`invalid derived web port ${webPort} for hub port ${hubPort}`);
      process.exit(2);
    }
    units.push({
      index: i,
      shards: options.shards,
      hubPort,
      webPort,
      log: path.join(outDir, `shard-${i}.log`),
      json: path.join(outDir, `shard-${i}.json`),
      child: null,
      exitCode: null,
      signal: null,
      elapsed: 0,
      empty: false,
    });
  }

  // Weighted sharding: with a weights file, plan explicit per-shard spec lists
  // (LPT) instead of Playwright's file-count --shard=i/N.
  const weightsFile = path.join(here, SHARD_WEIGHTS_NAME);
  let weights = null;
  let plan = null;
  try {
    weights = loadShardWeights(weightsFile);
    if (weights) plan = planShards(discoverSpecFiles(path.join(here, 'tests')), weights, options.shards);
  } catch (err) {
    console.error(String(err.message || err));
    process.exit(2);
  }

  console.log(`E2E: ${units.length} shard(s), hub ports ${units[0].hubPort}-${units[units.length - 1].hubPort}, logs ${outDir}`);
  if (plan) {
    console.log(
      `E2E: weighted plan from ${SHARD_WEIGHTS_NAME} (source: ${weights.source || 'unspecified'}, default ${weights.defaultSeconds}s)`,
    );
    for (const shard of plan) {
      console.log(
        `[shard ${shard.index}/${options.shards}] ${shard.specs.length} specs, weight ${shard.weight}s` +
          (shard.defaultCount ? ` (${shard.defaultCount} default-weighted)` : ''),
      );
    }
  } else {
    console.log(`E2E: no ${SHARD_WEIGHTS_NAME}; falling back to Playwright --shard=i/N (file-count split)`);
  }

  await Promise.all(
    units.map((unit) =>
      runShard(unit, cli, plan ? plan[unit.index - 1].specs.map((spec) => spec.file) : null),
    ),
  );
  // onInterrupt owns cleanup and exits 130; never print a misleading summary.
  if (interrupted) await new Promise(() => {});

  const results = units.map((unit) => ({
    unit,
    result: unit.empty
      ? { expected: 0, unexpected: 0, flaky: 0, skipped: 0, failures: [], specs: 0 }
      : readShard(unit),
  }));
  const totals = { passed: 0, failed: 0, flaky: 0, skipped: 0, specs: 0, missing: 0 };
  const failures = [];
  let failedShards = 0;
  for (const { unit, result } of results) {
    if (!result) {
      totals.missing += 1;
      failedShards += 1;
      failures.push({
        file: `shard ${unit.index}/${unit.shards}`,
        line: 0,
        title: `no JSON report (exit ${unit.exitCode}${unit.signal ? `, signal ${unit.signal}` : ''})`,
        message: `see ${unit.log}`,
      });
      continue;
    }
    totals.passed += result.expected;
    totals.failed += result.unexpected;
    totals.flaky += result.flaky;
    totals.skipped += result.skipped;
    totals.specs += result.specs;
    if (unit.exitCode !== 0 || unit.signal || result.unexpected > 0) failedShards += 1;
    for (const failure of result.failures) failures.push({ ...failure, shard: unit.index, log: unit.log });
  }

  for (const failure of failures) {
    console.log('');
    console.log(`FAIL ${failure.shard ? `[shard ${failure.shard}] ` : ''}${failure.file}:${failure.line} › ${failure.title}`);
    const lines = failure.message.split('\n').slice(0, 24);
    for (const line of lines) console.log(`  ${line}`);
    if (failure.log) console.log(`  full log: ${failure.log}`);
  }

  const total = totals.passed + totals.failed + totals.flaky + totals.skipped;
  console.log('');
  console.log(
    `E2E result: ${total} tests, ${totals.passed} passed, ${totals.failed} failed` +
      (totals.flaky ? `, ${totals.flaky} flaky` : '') +
      (totals.skipped ? `, ${totals.skipped} skipped` : '') +
      (totals.missing ? `, ${totals.missing} shard(s) without report` : '') +
      ` (${failedShards}/${units.length} shard(s) failed; ${units.reduce((sum, u) => Math.max(sum, u.elapsed), 0).toFixed(1)}s)`,
  );

  const ok = failedShards === 0 && totals.failed === 0 && totals.missing === 0 && failures.length === 0;
  process.exit(ok ? 0 : 1);
}

// Only run the harness when executed directly; importing this module (e.g. from
// scripts/test-e2e-shards.mjs) just exposes the pure planning helpers.
function invokedDirectly() {
  const entry = process.argv[1];
  if (!entry) return false;
  try {
    return pathToFileURL(path.resolve(entry)).href === import.meta.url;
  } catch {
    return false;
  }
}

if (invokedDirectly()) {
  main().catch((err) => {
    console.error(err?.stack || String(err));
    process.exit(1);
  });
}
