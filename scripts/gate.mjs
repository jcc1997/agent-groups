#!/usr/bin/env node
// Unified verification entry point for `make gate` (issue #67 Phase 1, plan B).
// Local runs and CI share this entry:
//   1. Build the check plan from changed paths: `scripts/changed-checks.mjs --json`.
//   2. `--dry-run` / GATE_DRY=1 prints the plan and exits 0 (nothing executed).
//   3. Otherwise run every planned command in order through the machine-wide
//      heavy-gate (`scripts/heavy-gate.sh run`), fail-fast, capturing timing,
//      a per-check log and one TSV record under `.dev/evidence/gates/`.
//   4. `plan.skipped=true` prints `skipReason` and exits 0.
//   5. Print a summary table (check / result / duration_s) + total.
//
// Usage:
//   node scripts/gate.mjs [--base <ref>] [--dry-run]
//   GATE_BASE=<ref> GATE_DRY=1 node scripts/gate.mjs
//
// changed-checks `--json` contract:
//   {"base","changedFiles","modules","fallback","skipped","skipReason",
//    "plan":[{"id","command","reason"}]}
import { spawnSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const RECORDS_DIR = path.join(ROOT, '.dev', 'evidence', 'gates');
const RECORDS_FILE = path.join(RECORDS_DIR, 'records.tsv');
const RECORD_COLUMNS = [
  'time', 'sha', 'layer', 'gate', 'command', 'result',
  'duration_s', 'owner', 'load', 'classify', 'evidence',
];

// classifyCheckResult maps a heavy-gate / check exit code to the records.tsv
// `classify` column. 124 is heavy-gate's max-wait timeout (waited in the queue
// too long — gate/infra, not a product failure); 75 is `--no-wait` rejected
// while busy. Every other non-zero code is a real check/product failure.
// `result` keeps the plain passed/failed spelling for the reuse rules.
export function classifyCheckResult(code) {
  if (code === 0) return 'clean';
  if (code === 124) return 'gate-timeout';
  if (code === 75) return 'gate-busy';
  return 'product-fail';
}

function usage() {
  console.error('usage: node scripts/gate.mjs [--base <ref>] [--dry-run]');
  console.error('       (env: GATE_BASE=<ref> GATE_DRY=1)');
}

function parseArgs(argv) {
  const dryEnv = process.env.GATE_DRY === '1' || process.env.GATE_DRY === 'true';
  const out = { base: process.env.GATE_BASE || '', dryRun: dryEnv };
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i];
    if (arg === '--dry-run' || arg === '-n') {
      out.dryRun = true;
    } else if (arg === '--base') {
      const value = argv[i + 1];
      if (!value) {
        console.error('--base needs a value');
        process.exit(2);
      }
      out.base = value;
      i += 1;
    } else if (arg.startsWith('--base=')) {
      out.base = arg.slice('--base='.length);
    } else if (arg === '-h' || arg === '--help') {
      usage();
      process.exit(0);
    } else {
      console.error(`unknown argument: ${arg}`);
      usage();
      process.exit(2);
    }
  }
  return out;
}

function loadPlan(base) {
  const script = path.join(ROOT, 'scripts', 'changed-checks.mjs');
  if (!fs.existsSync(script)) {
    throw new Error('scripts/changed-checks.mjs not found; cannot build a gate plan (T67e provides it)');
  }
  const args = [script, '--json'];
  if (base) args.push('--base', base);
  const res = spawnSync(process.execPath, args, {
    cwd: ROOT,
    encoding: 'utf8',
    maxBuffer: 16 * 1024 * 1024,
  });
  if (res.error) throw new Error(`failed to run changed-checks: ${res.error.message}`);
  const stdout = (res.stdout || '').trim();
  if (res.status !== 0) {
    const detail = (res.stderr || stdout || '').trim().slice(0, 500);
    throw new Error(`changed-checks exited ${res.status}${detail ? `: ${detail}` : ''}`);
  }
  let plan;
  try {
    plan = JSON.parse(stdout);
  } catch {
    throw new Error(`changed-checks --json did not print valid JSON: ${stdout.slice(0, 300)}`);
  }
  if (!plan || typeof plan !== 'object' || !Array.isArray(plan.plan)) {
    throw new Error('changed-checks --json must return {base, changedFiles, modules, fallback, skipped, skipReason, plan:[{id,command,reason}]}');
  }
  return plan;
}

function isoUtc(date) {
  return date.toISOString().replace(/\.\d{3}Z$/, 'Z');
}

function compactUtc(date) {
  return isoUtc(date).replace(/[-:]/g, '');
}

function sanitize(value) {
  return String(value ?? '').replace(/[\t\r\n]+/g, ' ').trim();
}

function loadAvg1() {
  const avg = os.loadavg()[0];
  return Number.isFinite(avg) ? avg.toFixed(1) : '0.0';
}

function appendRecord(row) {
  fs.mkdirSync(RECORDS_DIR, { recursive: true });
  if (!fs.existsSync(RECORDS_FILE)) {
    fs.writeFileSync(RECORDS_FILE, `${RECORD_COLUMNS.join('\t')}\n`);
  }
  fs.appendFileSync(RECORDS_FILE, `${RECORD_COLUMNS.map((key) => sanitize(row[key])).join('\t')}\n`);
}

function printSummary(rows, total) {
  console.log('\ngate summary');
  console.log('  check                 result   duration_s');
  for (const row of rows) {
    console.log(`  ${row.id.padEnd(20)}  ${row.result.padEnd(7)}  ${String(row.duration_s).padStart(10)}`);
  }
  console.log(`\n  total: ${total}s`);
}

export function main(argv = process.argv.slice(2)) {
  const opts = parseArgs(argv);
  let plan;
  try {
    plan = loadPlan(opts.base);
  } catch (err) {
    console.error(`gate: ${err.message}`);
    return 2;
  }

  const items = plan.plan;
  const base = plan.base || opts.base || '(auto)';
  const changed = Array.isArray(plan.changedFiles) ? plan.changedFiles.length : 0;
  const modules = Array.isArray(plan.modules) && plan.modules.length > 0 ? plan.modules.join(',') : '-';
  console.log(`gate: base=${base} changedFiles=${changed} modules=${modules}${plan.fallback ? ' fallback' : ''}`);

  if (plan.skipped) {
    console.log(`gate: skipped — ${plan.skipReason || 'no checks required'}`);
    return 0;
  }
  if (items.length === 0) {
    console.log('gate: no checks planned');
    return 0;
  }
  if (opts.dryRun) {
    console.log('gate plan (dry-run; nothing executed):');
    items.forEach((item, index) => {
      const reason = item.reason ? ` — ${item.reason}` : '';
      console.log(`  ${index + 1}. [${item.id}]${reason}`);
      console.log(`     $ ${item.command}`);
    });
    return 0;
  }

  const head = spawnSync('git', ['rev-parse', 'HEAD'], { cwd: ROOT, encoding: 'utf8' });
  const sha = (head.stdout || '').trim();
  if (head.status !== 0 || sha.length !== 40) {
    console.error(`gate: cannot resolve HEAD sha: ${(head.stderr || '').trim()}`);
    return 2;
  }
  const sha12 = sha.slice(0, 12);
  const owner = process.env.AG_AGENT_ID || 'gate';
  const rows = [];
  let total = 0;

  for (const item of items) {
    const startedAt = new Date();
    const startMs = Date.now();
    const load = loadAvg1();
    const gateName = sanitize(item.id).replace(/[^A-Za-z0-9._-]/g, '_') || 'check';
    const logRel = `.dev/evidence/gates/${compactUtc(startedAt)}-${sha12}-${gateName}.log`;
    const logAbs = path.join(ROOT, logRel);
    fs.mkdirSync(path.dirname(logAbs), { recursive: true });
    fs.appendFileSync(
      logAbs,
      `# gate check: ${item.id}\n# sha: ${sha}\n# command: ${item.command}\n# started: ${isoUtc(startedAt)}\n# owner: ${owner}\n\n`,
    );
    const fd = fs.openSync(logAbs, 'a');
    console.log(`gate: run [${item.id}] ${item.command}`);
    const res = spawnSync(
      'bash',
      ['scripts/heavy-gate.sh', 'run', '--owner', owner, '--label', 'gate', '--', 'bash', '-c', item.command],
      { cwd: ROOT, stdio: ['ignore', fd, fd], env: process.env },
    );
    fs.closeSync(fd);
    const durationS = Math.max(0, Math.round((Date.now() - startMs) / 1000));
    total += durationS;
    const code = res.status === null ? 1 : res.status;
    const ok = code === 0;
    const result = ok ? 'passed' : 'failed';
    const classify = classifyCheckResult(code);
    appendRecord({
      time: isoUtc(new Date()),
      sha,
      layer: 'pr',
      gate: item.id,
      command: item.command,
      result,
      duration_s: durationS,
      owner,
      load,
      classify,
      evidence: logRel,
    });
    rows.push({ id: item.id, result, duration_s: durationS, evidence: logRel });
    console.log(`gate: ${result} [${item.id}] in ${durationS}s (log ${logRel})`);
    if (!ok) {
      printSummary(rows, total);
      console.error(`gate: FAILED [${item.id}] exit=${code} classify=${classify} log=${logRel}`);
      return code;
    }
  }

  printSummary(rows, total);
  console.log('gate: OK');
  return 0;
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  process.exit(main());
}
