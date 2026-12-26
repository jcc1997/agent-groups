#!/usr/bin/env node
// Runs the full Playwright E2E suite in parallel shards (Playwright splits the
// spec files evenly; each shard runs them serially). Every shard gets its own
// hub port (base+1..base+N) and derived Vite port, so separate hubs, data
// dirs and browsers never share state. Single spec:
//   cd test/e2e && E2E_HUB_PORT=46400 npx playwright test tests/04-notice-inbox.spec.mjs
import { spawn, execFileSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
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

let options;
try {
  options = parseArgs(process.argv.slice(2));
} catch (err) {
  console.error(String(err.message || err));
  usage();
  process.exit(2);
}

const stamp = new Date().toISOString().replace(/[-:.TZ]/g, '').slice(0, 14);
const outDir = path.resolve(options.outDir || path.join(here, '.tmp', `shards-${stamp}-${process.pid}`));
fs.mkdirSync(outDir, { recursive: true });

const cli = path.join(here, 'node_modules', '@playwright', 'test', 'cli.js');
if (!fs.existsSync(cli)) {
  console.error(`Playwright not installed at ${cli}; run "cd test/e2e && npm ci"`);
  process.exit(2);
}

const units = [];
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
  });
}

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

function runShard(unit) {
  return new Promise((resolve) => {
    const env = { ...process.env, E2E_HUB_PORT: String(unit.hubPort), PLAYWRIGHT_JSON_OUTPUT_NAME: unit.json };
    delete env.E2E_WEB_PORT; // each shard derives its own Vite port from E2E_HUB_PORT
    const log = fs.createWriteStream(unit.log, { flags: 'w' });
    const started = Date.now();
    const child = spawn(
      process.execPath,
      [cli, 'test', `--shard=${unit.index}/${unit.shards}`, '--reporter=list,json'],
      { cwd: here, env, stdio: ['ignore', 'pipe', 'pipe'], detached: POSIX },
    );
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

console.log(`E2E: ${units.length} shard(s), hub ports ${units[0].hubPort}-${units[units.length - 1].hubPort}, logs ${outDir}`);
await Promise.all(units.map(runShard));
// onInterrupt owns cleanup and exits 130; never print a misleading summary.
if (interrupted) await new Promise(() => {});

const results = units.map((unit) => ({ unit, result: readShard(unit) }));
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
    ` (${failedShards}/${units.length} shard(s) failed; ${(units.reduce((sum, u) => Math.max(sum, u.elapsed), 0)).toFixed(1)}s)`,
);

const ok = failedShards === 0 && totals.failed === 0 && totals.missing === 0 && failures.length === 0;
process.exit(ok ? 0 : 1);
