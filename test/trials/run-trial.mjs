#!/usr/bin/env node
// Repository trial harness runner (test/trials/, ENG-10 / A-5).
//
// Runs a trial command inside an isolated 0700 temp root (Hub DB, node data,
// workspace, agent home, result dir), writes manifest.json + redacted small
// logs/result summary into the --out archive directory, and removes the temp
// root on success, failure and interruption. `--keep-temp` retains the temp
// root for debugging but still sanitizes it (credentials/DB removed, text
// redacted).
//
// Usage:
//   node test/trials/run-trial.mjs --id t3 --out docs/project/trials/evidence/t3 \
//     --binary bin/agent-groups --model opencode-go/deepseek-v4.1-flash \
//     --runtime opencode -- node test/trials/your-driver.mjs
//
// Secrets (e.g. OPENCODE_API_KEY) are injected only through the process
// environment; they are never accepted as CLI flags and never printed,
// written to manifests, or archived.
import { execFileSync, spawn } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import {
  archiveTrial,
  assertNotFormalTarget,
  assertSafeTempRoot,
  collectSecretEnv,
  createTempRoot,
  ensurePrivateDir,
  redactText,
  redactValue,
  removeSafeTempRoot,
  safeHomeDir,
  sanitizeRetainedTemp,
  sha256File,
  writeJsonPrivate,
} from './lib.mjs';

const HERE = path.dirname(fileURLToPath(import.meta.url));
const REPO = path.resolve(HERE, '../..');

function usage() {
  return [
    'Usage: node test/trials/run-trial.mjs --out <archive-dir> [options] -- <command> [args...]',
    '',
    'Options:',
    '  --id <id>             trial id (default: trial-<timestamp>-<rand>)',
    '  --out <dir>           REQUIRED archive/output dir (manifest.json + sanitized archive/)',
    '  --binary <path>       binary under test (sha256 recorded in manifest)',
    '  --model <name>        model (default: AG_TRIAL_MODEL or result.json)',
    '  --runtime <name>      runtime (default: AG_TRIAL_RUNTIME or result.json)',
    '  --input <path>        repeatable input path (exported as AG_TRIAL_INPUT_DIRS)',
    '  --cwd <dir>           child working directory (default: current directory)',
    '  --tmp-root <path>     exact temp root to create (must not exist; under /tmp or scratch)',
    '  --scratch-root <dir>  alternate scratch base for the temp root (default: /tmp)',
    '  --keep-temp           keep sanitized temp root for debugging',
    '  --timeout-ms <ms>     kill the child after this timeout (status=failed)',
    '  --help',
    '',
    'Child environment: AG_TRIAL_ID, AG_TRIAL_TMP_ROOT, AG_TRIAL_HUB_DATA,',
    'AG_TRIAL_NODE_DATA, AG_TRIAL_WORKSPACE, AG_TRIAL_AGENT_HOME,',
    'AG_TRIAL_RESULT_DIR, AG_TRIAL_LOG_DIR, AG_TRIAL_INPUT_DIRS.',
    'The child may write result/result.json (summary, token_usage, model, runtime).',
    '',
    'Secrets: pass OPENCODE_API_KEY via the environment only (never as args);',
    'the manifest records secret env NAMES, never values.',
  ].join('\n');
}

function fail(msg, code = 2) {
  console.error(`run-trial: ${msg}`);
  process.exit(code);
}

function parseArgs(argv) {
  const opts = {
    id: '',
    out: '',
    binary: '',
    model: '',
    runtime: '',
    inputs: [],
    cwd: process.cwd(),
    tmpRoot: '',
    scratchRoot: '',
    keepTemp: false,
    timeoutMs: 0,
    command: [],
    help: false,
  };
  let i = 0;
  for (; i < argv.length; i += 1) {
    const a = argv[i];
    if (a === '--') {
      opts.command = argv.slice(i + 1);
      break;
    }
    const need = (flag) => {
      if (i + 1 >= argv.length) fail(`${flag} requires a value`);
      i += 1;
      return argv[i];
    };
    if (a === '--help' || a === '-h') opts.help = true;
    else if (a === '--id') opts.id = need(a);
    else if (a.startsWith('--id=')) opts.id = a.slice('--id='.length);
    else if (a === '--out') opts.out = need(a);
    else if (a.startsWith('--out=')) opts.out = a.slice('--out='.length);
    else if (a === '--binary') opts.binary = need(a);
    else if (a.startsWith('--binary=')) opts.binary = a.slice('--binary='.length);
    else if (a === '--model') opts.model = need(a);
    else if (a.startsWith('--model=')) opts.model = a.slice('--model='.length);
    else if (a === '--runtime') opts.runtime = need(a);
    else if (a.startsWith('--runtime=')) opts.runtime = a.slice('--runtime='.length);
    else if (a === '--input') opts.inputs.push(need(a));
    else if (a.startsWith('--input=')) opts.inputs.push(a.slice('--input='.length));
    else if (a === '--cwd') opts.cwd = need(a);
    else if (a.startsWith('--cwd=')) opts.cwd = a.slice('--cwd='.length);
    else if (a === '--tmp-root') opts.tmpRoot = need(a);
    else if (a.startsWith('--tmp-root=')) opts.tmpRoot = a.slice('--tmp-root='.length);
    else if (a === '--scratch-root') opts.scratchRoot = need(a);
    else if (a.startsWith('--scratch-root=')) opts.scratchRoot = a.slice('--scratch-root='.length);
    else if (a === '--keep-temp') opts.keepTemp = true;
    else if (a === '--timeout-ms') opts.timeoutMs = Number(need(a));
    else if (a.startsWith('--timeout-ms=')) opts.timeoutMs = Number(a.slice('--timeout-ms='.length));
    else if (a === '--api-key' || a.startsWith('--api-key=')) {
      fail('--api-key is not supported: inject secrets through the environment (e.g. OPENCODE_API_KEY), never via argv');
    } else {
      fail(`unknown option: ${a}\n\n${usage()}`);
    }
  }
  if (opts.help) {
    console.log(usage());
    process.exit(0);
  }
  if (!opts.out) fail('--out <archive-dir> is required (no implicit output path)');
  if (!opts.command.length) fail('missing trial command; pass it after -- <command> [args...]');
  if (!opts.model) opts.model = process.env.AG_TRIAL_MODEL || '';
  if (!opts.runtime) opts.runtime = process.env.AG_TRIAL_RUNTIME || '';
  if (!opts.id) {
    const stamp = new Date().toISOString().replace(/[-:.TZ]/g, '').slice(0, 15);
    opts.id = `trial-${stamp}-${Math.random().toString(36).slice(2, 7)}`;
  }
  if (!/^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$/.test(opts.id) || opts.id.includes('..')) {
    fail('--id must match [A-Za-z0-9][A-Za-z0-9._-]{0,127} and must not contain ".."');
  }
  if (!Number.isFinite(opts.timeoutMs) || opts.timeoutMs < 0) fail('--timeout-ms must be a non-negative number');
  return opts;
}

function gitInfo() {
  let commitSha = null;
  let commitDirty = null;
  try {
    commitSha = execFileSync('git', ['-C', REPO, 'rev-parse', 'HEAD'], {
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'ignore'],
    }).trim() || null;
  } catch {}
  try {
    const st = execFileSync('git', ['-C', REPO, 'status', '--porcelain', '--untracked-files=no'], {
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'ignore'],
    });
    commitDirty = st.trim().length > 0;
  } catch {}
  return { commitSha, commitDirty };
}

function binaryInfo(binPath, home) {
  if (!binPath) return { path: null, sha256: null, bytes: null };
  const canon = assertNotFormalTarget(binPath, { home, what: '--binary' });
  if (!fs.existsSync(canon) || !fs.statSync(canon).isFile()) {
    throw new Error(`--binary is not a file: ${binPath}`);
  }
  const st = fs.statSync(canon);
  return { path: canon, sha256: sha256File(canon), bytes: st.size };
}

function readResultJson(resultFile) {
  if (!fs.existsSync(resultFile)) return { result: null, error: null };
  try {
    const st = fs.statSync(resultFile);
    if (st.size > 2 * 1024 * 1024) return { result: null, error: 'result.json exceeds 2 MiB; not embedded in manifest' };
    const data = JSON.parse(fs.readFileSync(resultFile, 'utf8'));
    if (!data || typeof data !== 'object' || Array.isArray(data)) {
      return { result: null, error: 'result.json must be a JSON object' };
    }
    return { result: data, error: null };
  } catch (err) {
    return { result: null, error: `invalid result.json: ${err?.message || err}` };
  }
}

function signalExitCode(sig) {
  const n = os.constants.signals?.[sig] || 1;
  return 128 + n;
}

async function main() {
  const rawArgv = process.argv.slice(2);
  // Reject unknown --flag before touching the filesystem (except help/--).
  const opts = parseArgs(rawArgv);
  const home = safeHomeDir();
  const { commitSha, commitDirty } = gitInfo();

  let outDir;
  let bin;
  try {
    outDir = assertNotFormalTarget(opts.out, { home, what: '--out' });
    if (opts.scratchRoot) assertNotFormalTarget(opts.scratchRoot, { home, what: '--scratch-root' });
    if (opts.tmpRoot) assertSafeTempRoot(opts.tmpRoot, { scratchRoot: opts.scratchRoot || undefined, home, what: '--tmp-root' });
    opts.inputs = opts.inputs.map((p) => {
      const canon = assertNotFormalTarget(p, { home, what: '--input' });
      if (!fs.existsSync(canon)) throw new Error(`--input path does not exist: ${p}`);
      return canon;
    });
    opts.cwd = path.resolve(opts.cwd);
    if (!fs.existsSync(opts.cwd) || !fs.statSync(opts.cwd).isDirectory()) {
      throw new Error(`--cwd is not a directory: ${opts.cwd}`);
    }
    bin = binaryInfo(opts.binary, home);
  } catch (err) {
    fail(err?.message || String(err));
  }

  const startedAt = new Date().toISOString();
  const startedMs = Date.now();
  let tempRoot;
  try {
    tempRoot = createTempRoot({
      tmpRoot: opts.tmpRoot || undefined,
      scratchRoot: opts.scratchRoot || undefined,
      prefix: 'ag-trial-',
      home,
    });
  } catch (err) {
    fail(`cannot create temp root: ${err?.message || err}`);
  }

  const dirs = {
    hubData: ensurePrivateDir(path.join(tempRoot, 'hub-data')),
    nodeData: ensurePrivateDir(path.join(tempRoot, 'hub-data-node')),
    workspace: ensurePrivateDir(path.join(tempRoot, 'workspace')),
    agentHome: ensurePrivateDir(path.join(tempRoot, 'agent-home')),
    result: ensurePrivateDir(path.join(tempRoot, 'result')),
    logs: ensurePrivateDir(path.join(tempRoot, 'logs')),
  };
  const commandLog = path.join(dirs.logs, 'command.log');
  fs.writeFileSync(commandLog, '', { mode: 0o600 });
  fs.chmodSync(commandLog, 0o600);

  const childEnv = {
    ...process.env,
    AG_TRIAL_ID: opts.id,
    AG_TRIAL_TMP_ROOT: tempRoot,
    AG_TRIAL_HUB_DATA: dirs.hubData,
    AG_TRIAL_NODE_DATA: dirs.nodeData,
    AG_TRIAL_WORKSPACE: dirs.workspace,
    AG_TRIAL_AGENT_HOME: dirs.agentHome,
    AG_TRIAL_RESULT_DIR: dirs.result,
    AG_TRIAL_LOG_DIR: dirs.logs,
    AG_TRIAL_INPUT_DIRS: opts.inputs.join(path.delimiter),
  };

  let child = null;
  let childResult = null;
  let childExited = false;
  let interruptedSignal = null;
  let timedOut = false;
  let spawnError = null;
  let finalized = false;
  let killTimer = null;
  let timeoutTimer = null;
  let resolveChild;
  const childDone = new Promise((resolve) => { resolveChild = resolve; });
  const settleChild = (r) => {
    if (childExited) return;
    childExited = true;
    childResult = r;
    resolveChild(r);
  };

  const killChild = (sig) => {
    if (!child || childExited || !child.pid) return;
    try {
      if (process.platform !== 'win32') process.kill(-child.pid, sig);
      else child.kill(sig);
    } catch {
      try { child.kill(sig); } catch {}
    }
    if (!killTimer) {
      killTimer = setTimeout(() => {
        if (!child || childExited || !child.pid) return;
        try {
          if (process.platform !== 'win32') process.kill(-child.pid, 'SIGKILL');
          else child.kill('SIGKILL');
        } catch {}
      }, 2000);
      if (typeof killTimer.unref === 'function') killTimer.unref();
    }
  };

  const onSignal = (sig) => {
    if (finalized || interruptedSignal) return;
    interruptedSignal = sig;
    killChild(sig);
  };
  const signalHandlers = {};
  for (const sig of ['SIGINT', 'SIGTERM', 'SIGHUP']) {
    signalHandlers[sig] = () => onSignal(sig);
    process.on(sig, signalHandlers[sig]);
  }

  const logFd = fs.openSync(commandLog, 'a', 0o600);
  try {
    child = spawn(opts.command[0], opts.command.slice(1), {
      cwd: opts.cwd,
      env: childEnv,
      stdio: ['ignore', logFd, logFd],
      detached: process.platform !== 'win32',
    });
  } catch (err) {
    spawnError = err;
    settleChild({ error: err });
  } finally {
    fs.closeSync(logFd);
  }
  if (child) {
    if (interruptedSignal) killChild(interruptedSignal);
    child.once('error', (err) => {
      spawnError = err;
      settleChild({ error: err });
    });
    child.once('exit', (code, signal) => settleChild({ code, signal }));
    if (opts.timeoutMs > 0) {
      timeoutTimer = setTimeout(() => {
        timedOut = true;
        killChild('SIGTERM');
      }, opts.timeoutMs);
    }
  }

  const done = await childDone;
  if (timeoutTimer) clearTimeout(timeoutTimer);
  if (killTimer) clearTimeout(killTimer);
  if (done?.error) spawnError = done.error;
  const exitCode = typeof done?.code === 'number' ? done.code : null;
  const exitSignal = done?.signal || null;

  let status;
  let errorMsg = null;
  if (spawnError) {
    status = 'failed';
    errorMsg = `spawn error: ${spawnError.message}`;
  } else if (timedOut) {
    status = 'failed';
    errorMsg = `timeout after ${opts.timeoutMs}ms`;
  } else if (interruptedSignal) {
    status = 'interrupted';
  } else if (exitCode === 0) {
    status = 'completed';
  } else {
    status = 'failed';
    errorMsg = exitSignal ? `terminated by ${exitSignal}` : `exited with code ${exitCode}`;
  }

  const { result: rawResult, error: resultError } = readResultJson(path.join(dirs.result, 'result.json'));
  const resultModel = typeof rawResult?.model === 'string' ? rawResult.model : null;
  const resultRuntime = typeof rawResult?.runtime === 'string' ? rawResult.runtime : null;
  const rawTokenUsage = rawResult?.token_usage ?? rawResult?.tokenUsage ?? rawResult?.usage ?? rawResult?.tokens ?? null;
  const tokenUsage = rawTokenUsage === null ? null : redactValue(rawTokenUsage, { env: process.env });
  const resultForManifest = rawResult === null ? null : redactValue(rawResult, { env: process.env });
  const finalModel = redactText(opts.model || resultModel || '', { env: process.env }).text || null;
  const finalRuntime = redactText(opts.runtime || resultRuntime || '', { env: process.env }).text || null;

  let archiveSummary = null;
  let cleanup = { retained: false, removed: false, sanitized_on_keep: false, retained_temp_root: null };
  try {
    archiveSummary = archiveTrial({
      tempRoot,
      outDir,
      env: process.env,
      scratchRoot: opts.scratchRoot || undefined,
      home,
    });
    if (opts.keepTemp) {
      const sanitized = sanitizeRetainedTemp(tempRoot, {
        env: process.env,
        scratchRoot: opts.scratchRoot || undefined,
        home,
      });
      cleanup = {
        retained: true,
        removed: false,
        sanitized_on_keep: true,
        retained_temp_root: tempRoot,
        sanitize_summary: sanitized,
      };
    } else {
      removeSafeTempRoot(tempRoot, { scratchRoot: opts.scratchRoot || undefined, home });
      cleanup = { retained: false, removed: true, sanitized_on_keep: false, retained_temp_root: null };
    }
  } catch (err) {
    // Never leave an unsafely-cleaned temp root behind.
    try {
      if (!opts.keepTemp) removeSafeTempRoot(tempRoot, { scratchRoot: opts.scratchRoot || undefined, home });
    } catch {}
    fail(`archive/cleanup failed: ${err?.message || err}`);
  }

  const secretInfo = collectSecretEnv(process.env);
  const manifest = {
    schema_version: 1,
    trial_id: opts.id,
    status,
    exit_code: exitCode,
    signal: interruptedSignal || exitSignal || null,
    error: errorMsg,
    started_at: startedAt,
    finished_at: new Date().toISOString(),
    duration_ms: Date.now() - startedMs,
    commit_sha: commitSha,
    commit_dirty: commitDirty,
    binary: bin || (rawResult?.binary_sha256 ? {
      path: rawResult.binary_path || null,
      sha256: rawResult.binary_sha256,
      bytes: rawResult.binary_bytes ?? null,
    } : { path: null, sha256: null, bytes: null }),
    model: finalModel,
    runtime: finalRuntime,
    command: { cwd: opts.cwd, argv: opts.command },
    inputs: opts.inputs,
    params: {
      keep_temp: opts.keepTemp,
      timeout_ms: opts.timeoutMs || null,
      scratch_root: opts.scratchRoot || null,
    },
    result: resultForManifest,
    result_error: resultError,
    token_usage: tokenUsage,
    archive: archiveSummary,
    cleanup,
    secret_env_names: secretInfo.names,
  };
  const safeManifest = redactValue(manifest, { env: process.env });
  try {
    writeJsonPrivate(path.join(outDir, 'manifest.json'), safeManifest, 0o600);
    fs.chmodSync(outDir, 0o700);
  } catch (err) {
    fail(`cannot write manifest: ${err?.message || err}`);
  }

  finalized = true;
  for (const sig of Object.keys(signalHandlers)) process.removeListener(sig, signalHandlers[sig]);
  const summaryLine = `[trial] id=${opts.id} status=${status} exit=${exitCode ?? 'none'} manifest=${path.join(outDir, 'manifest.json')} temp=${cleanup.retained ? 'kept-sanitized' : 'removed'}`;
  console.log(redactText(summaryLine, { env: process.env }).text);
  if (interruptedSignal) process.exit(signalExitCode(interruptedSignal));
  process.exit(0);
}

main().catch((err) => {
  console.error(`run-trial: unexpected failure: ${redactText(String(err?.stack || err), { env: process.env }).text}`);
  process.exit(2);
});
