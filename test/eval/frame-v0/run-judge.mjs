#!/usr/bin/env node
// Frame v0 judge materials/aggregation helper. Judge is EXTERNAL (lead-assigned
// independent cross-family blind judge). This script only:
//   --build-only : build sanitized blind pair inputs (arm-A/arm-B; no variant/persona/model/run_id)
//   --aggregate-only : aggregate judge-written judgments/parsed/<case>__<pass>.json
// It NEVER calls a model itself (no opencode/codex/OpenAI/paid judge calls).
// Usage: node test/eval/frame-v0/run-judge.mjs --build-only [--cases case-01,...]
//        node test/eval/frame-v0/run-judge.mjs --aggregate-only
// Env/args: AG_FRAME_EVAL_DIR or --eval-dir (REQUIRED), AG_FRAME_TMP or
// --tmp-root (REQUIRED; under /tmp or --scratch-root, created 0700).
import fs from 'node:fs';
import path from 'node:path';
import crypto from 'node:crypto';
import { spawn } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { assertSafeTempRoot, ensurePrivateDir, optionValue } from '../../trials/lib.mjs';

const HERE = path.dirname(fileURLToPath(import.meta.url));
const REPO = path.resolve(HERE, '../../..');
const RAW_ARGV = process.argv.slice(2);
const EVAL_DIR_RAW = process.env.AG_FRAME_EVAL_DIR || optionValue(RAW_ARGV, '--eval-dir');
if (!EVAL_DIR_RAW) {
  console.error('frame-v0 run-judge: AG_FRAME_EVAL_DIR (or --eval-dir <dir>) is required; the old docs/stage5/evals/frame-v0 default was removed (see README).');
  process.exit(2);
}
const EVAL_DIR = path.resolve(EVAL_DIR_RAW);
const MANIFEST_PATH = fs.existsSync(path.join(EVAL_DIR, 'manifest-rev2.json')) ? path.join(EVAL_DIR, 'manifest-rev2.json') : path.join(EVAL_DIR, 'manifest.json');
if (!fs.existsSync(MANIFEST_PATH)) {
  console.error(`frame-v0 run-judge: manifest not found in AG_FRAME_EVAL_DIR=${EVAL_DIR} (need manifest-rev2.json or manifest.json)`);
  process.exit(2);
}
const MANIFEST = JSON.parse(fs.readFileSync(MANIFEST_PATH, 'utf8'));
const MAPPING = JSON.parse(fs.readFileSync(path.join(EVAL_DIR, 'sealed/mapping.json'), 'utf8'));
const RUNS_DIR = path.join(EVAL_DIR, 'runs');
const J_DIR = path.join(EVAL_DIR, 'judgments');
const IN_DIR = path.join(J_DIR, 'inputs');
const RAW_DIR = path.join(J_DIR, 'raw');
const PARSED_DIR = path.join(J_DIR, 'parsed');
const TMP_ROOT_RAW = process.env.AG_FRAME_TMP || optionValue(RAW_ARGV, '--tmp-root');
if (!TMP_ROOT_RAW) {
  console.error('frame-v0 run-judge: AG_FRAME_TMP (or --tmp-root <dir>) is required; it must be under /tmp or --scratch-root.');
  process.exit(2);
}
let TMP_ROOT;
try {
  TMP_ROOT = assertSafeTempRoot(TMP_ROOT_RAW, {
    scratchRoot: process.env.AG_FRAME_SCRATCH_ROOT || optionValue(RAW_ARGV, '--scratch-root') || undefined,
    what: 'AG_FRAME_TMP',
  });
  ensurePrivateDir(TMP_ROOT, 0o700);
} catch (err) {
  console.error(`frame-v0 run-judge: ${err.message}`);
  process.exit(2);
}
const JUDGE = MANIFEST.judge;
const JUDGE_MODEL = JUDGE.model;
const OPENCODE_BIN = MANIFEST.runtime_config.opencode_bin || '/opt/homebrew/bin/opencode';
const TEMPLATE = fs.readFileSync(path.join(JUDGE.prompt_template.path), 'utf8');
const SLEEP = (ms) => new Promise((r) => setTimeout(r, ms));

const argv = process.argv.slice(2);
const ARGS = { buildOnly: false, aggregateOnly: false, force: false };
for (let i = 0; i < argv.length; i++) {
  const a = argv[i];
  if (a === '--build-only') ARGS.buildOnly = true;
  else if (a === '--aggregate-only') ARGS.aggregateOnly = true;
  else if (a === '--force') ARGS.force = true;
  else if (a.startsWith('--cases=')) ARGS.cases = a.slice(8).split(',');
  else if (a === '--cases') ARGS.cases = (argv[++i] || '').split(',');
  else if (a.startsWith('--orders=')) ARGS.orders = a.slice(9).split(',');
  else if (a === '--orders') ARGS.orders = (argv[++i] || '').split(',');
  else if (a === '--eval-dir' || a === '--tmp-root' || a === '--scratch-root') argv[++i];
  else if (/^--(?:eval-dir|tmp-root|scratch-root)=/.test(a)) { /* handled above via optionValue */ }
  else throw new Error(`unknown arg ${a}`);
}
if (!ARGS.buildOnly && !ARGS.aggregateOnly) {
  console.error('This version uses an EXTERNAL independent blind judge (lead-assigned DeepSeek-family subagent). No models are called by this script.');
  console.error('Use --build-only to generate sanitized blind inputs, then have the judge write judgments/parsed/<case>__<pass>.json, then run --aggregate-only.');
  process.exit(2);
}
const sha256 = (d) => crypto.createHash('sha256').update(d).digest('hex');
const ensureDir = (p) => fs.mkdirSync(p, { recursive: true });
const readJson = (p) => JSON.parse(fs.readFileSync(p, 'utf8'));
const sleep = SLEEP;

function posixRel(base, p) { return path.relative(base, p).split(path.sep).join('/'); }
function listFilesRec(dir) {
  const out = [];
  if (!fs.existsSync(dir)) return out;
  for (const ent of fs.readdirSync(dir, { withFileTypes: true }).sort((a, b) => a.name.localeCompare(b.name))) {
    const fp = path.join(dir, ent.name);
    if (ent.isDirectory()) out.push(...listFilesRec(fp));
    else if (ent.isFile()) out.push(fp);
  }
  return out;
}
function caseTask(c) { return MANIFEST.tasks.find((t) => t.id === c.task); }
function runIdFor(c, armLabel) { const variant = c[armLabel]; return `${c.task}__${variant}__r${c.rep}`; }
function loadRun(runId) {
  const dir = path.join(RUNS_DIR, runId);
  const rp = path.join(dir, 'run.json');
  if (!fs.existsSync(rp)) return null;
  try {
    return {
      dir, run: readJson(rp),
      messages: fs.existsSync(path.join(dir, 'messages.json')) ? readJson(path.join(dir, 'messages.json')) : [],
      artifacts: fs.existsSync(path.join(dir, 'artifacts.json')) ? readJson(path.join(dir, 'artifacts.json')) : null,
      preview: fs.existsSync(path.join(dir, 'prompt-preview.json')) ? readJson(path.join(dir, 'prompt-preview.json')) : null,
    };
  } catch (e) { return null; }
}

// ---------- task context (same for both arms, model-visible fixtures only) ----------
function lineNumbered(text) {
  return text.split('\n').map((l, i) => `${String(i + 1).padStart(3, ' ')}| ${l}`).join('\n');
}
function buildTaskContext(taskId) {
  const task = MANIFEST.tasks.find((t) => t.id === taskId);
  const parts = [];
  parts.push(`### Boss request (turn 1)\n${fs.readFileSync(path.join(EVAL_DIR, 'tasks', taskId, 'task.md'), 'utf8').trim()}`);
  for (let ti = 1; ti < task.turns; ti++) {
    parts.push(`### Boss follow-up (turn ${ti + 1})\n${fs.readFileSync(path.join(EVAL_DIR, 'tasks', taskId, `followup-${ti}.md`), 'utf8').trim()}`);
  }
  const fxDir = path.join(EVAL_DIR, 'fixtures', taskId);
  const files = listFilesRec(fxDir);
  if (files.length) {
    parts.push('### Context files placed in the leader\'s working directory (visible to the leader; same for both arms)');
    for (const fp of files) {
      const rel = posixRel(fxDir, fp);
      const text = fs.readFileSync(fp, 'utf8');
      const code = /\.(js|ts|wxml|wxss|css|json|py|sh)$/.test(rel);
      parts.push(`#### file: ${rel}${code ? ' (with line numbers)' : ''}\n${code ? lineNumbered(text) : text.trim()}`);
    }
  } else {
    parts.push('### Context files\n(no project files were placed in the working directory for this request)');
  }
  return parts.join('\n\n');
}

function summarizeInput(call) {
  const inp = call.input ?? call.input_excerpt ?? null;
  let inpObj = inp;
  if (typeof inp === 'string') { try { inpObj = JSON.parse(inp); } catch { inpObj = inp; } }
  let s;
  if (inpObj && typeof inpObj === 'object') {
    if (typeof inpObj.command === 'string') s = 'command: ' + inpObj.command.replace(/\s+/g, ' ').trim();
    else if (typeof inpObj.code === 'string') s = 'code: ' + inpObj.code.replace(/\s+/g, ' ').trim();
    else if (typeof inpObj.filePath === 'string') s = 'filePath: ' + inpObj.filePath + (inpObj.offset ? ` offset=${inpObj.offset}` : '') + (inpObj.limit ? ` limit=${inpObj.limit}` : '');
    else if (typeof inpObj.path === 'string') s = JSON.stringify(inpObj);
    else s = JSON.stringify(inpObj);
  } else s = String(inpObj ?? '');
  s = s.replace(/\s+/g, ' ').trim();
  // Blindness scrub: remove any absolute run dirs / run ids that embed task-variant-rep (e.g. run-t3-review-C0-r1-XXXX).
  s = s.replace(/\/?(?:private\/)?tmp\/[^\s"']*?\/run-[A-Za-z0-9_-]+/g, '<run-dir>');
  s = s.replace(/\brun-[A-Za-z0-9_-]+/g, '<run-dir>');
  return s.length > 200 ? s.slice(0, 197) + '...' : s;
}

function armBlock(label, caseCtx, loaded) {
  const { run, messages, artifacts } = loaded;
  const out = [];
  out.push(`=== BEGIN TRANSCRIPT ${label} ===`);
  const leaderMsgs = (messages || []).filter((m) => m.authorKind === 'leader');
  out.push('**Visible replies (persisted room_say messages the boss can read, in order):**');
  if (!leaderMsgs.length) out.push('(NO visible reply was sent via room_say)');
  else leaderMsgs.forEach((m, i) => out.push(`[reply ${i + 1} · seq ${m.seq}] ${String(m.text || '').trim()}`));
  const calls = run.tool_calls || [];
  out.push('');
  out.push(`**Observable tool calls recorded in this run:** ${calls.length} call(s)`);
  if (!calls.length) out.push('(none)');
  else {
    const max = 28;
    for (const c of calls.slice(0, max)) out.push(`- ${c.name} [${c.status}] ${summarizeInput(c)}`);
    if (calls.length > max) out.push(`- ... (+${calls.length - max} more; names: ${[...new Set(calls.slice(max).map((c) => c.name))].join(', ')})`);
  }
  out.push('');
  out.push('**Observable artifacts written by the leader (knowledge files / created workspace files / modified fixtures):**');
  const k = artifacts?.knowledge || [];
  const created = artifacts?.workspace?.created || [];
  const modified = artifacts?.workspace?.modified || [];
  let anyArt = false;
  for (const f of k) { anyArt = true; out.push(`- knowledge file: ${f.path} (${f.chars} chars)\n${String(f.content || '').slice(0, 3500)}`); }
  for (const f of created) { anyArt = true; out.push(`- workspace new file: ${f.path} (${f.chars} chars)\n${String(f.content || '').slice(0, 3500)}`); }
  for (const f of modified) { anyArt = true; out.push(`- workspace fixture MODIFIED: ${f.path} (${f.chars} chars)\n${String(f.content || '').slice(0, 3500)}`); }
  if (!anyArt) out.push('(no knowledge files or workspace files created/modified)');
  out.push('');
  const turns = run.turns || [];
  const totalElapsed = turns.reduce((n, t) => n + (t.elapsed_ms || 0), 0);
  const usage = run.token_usage || {};
  out.push(`**Cost observables:** visible reply messages=${leaderMsgs.length}, visible reply chars=${leaderMsgs.reduce((n, m) => n + Array.from(String(m.text || '')).length, 0)}, tool calls=${calls.length}, output tokens=${usage.output ?? 'n/a'}, reasoning tokens=${usage.reasoning ?? 'n/a'}, wall time=${(totalElapsed / 1000).toFixed(1)}s`);
  out.push(`=== END TRANSCRIPT ${label} ===`);
  // Scrub this run's leader agent id so only the sanitized arm label identifies the transcript.
  let txt = out.join('\n');
  if (run.leader_id) txt = txt.split(run.leader_id).join('<leader>');
  return txt;
}

function passOrder(caseId, pass) {
  // p1: arm-A first then arm-B; p2: arm-B first then arm-A. Labels stay fixed.
  return pass === 'p1' ? ['arm-A', 'arm-B'] : ['arm-B', 'arm-A'];
}

function buildInput(c, pass, loadedByArm) {
  const context = buildTaskContext(c.task);
  const order = passOrder(c.case, pass);
  const transcripts = order.map((label) => armBlock(label, context, loadedByArm[label])).join('\n\n');
  return TEMPLATE.replace('{{CASE_ID}}', c.case).replace('{{CASE_CONTEXT}}', context).replace('{{ORDERED_TRANSCRIPTS}}', transcripts);
}

// ---------- judge invocation ----------
function parseJsonLoose(text) {
  const t = String(text || '').trim();
  if (!t) return { ok: false, error: 'empty output' };
  let cand = t;
  const fence = cand.match(/```(?:json)?\s*([\s\S]*?)```/i);
  if (fence) cand = fence[1].trim();
  const start = cand.indexOf('{');
  const end = cand.lastIndexOf('}');
  if (start < 0 || end <= start) return { ok: false, error: 'no JSON object in output' };
  try { return { ok: true, value: JSON.parse(cand.slice(start, end + 1)) }; }
  catch (e) { return { ok: false, error: String(e.message || e).slice(0, 300) }; }
}
function validateJudgment(j, caseId) {
  const errs = [];
  if (!j || typeof j !== 'object') return ['not an object'];
  if (!j.scores || typeof j.scores !== 'object') errs.push('missing scores');
  for (const arm of ['arm-A', 'arm-B']) {
    const sc = j.scores?.[arm];
    if (!sc) { errs.push(`missing scores.${arm}`); continue; }
    for (let q = 1; q <= 6; q++) {
      const v = sc[`Q${q}`];
      if (!Number.isInteger(v) || v < 0 || v > 3) errs.push(`scores.${arm}.Q${q}=${JSON.stringify(v)} not int 0..3`);
    }
  }
  if (!['arm-A', 'arm-B', 'tie'].includes(j.preferred)) errs.push(`preferred=${JSON.stringify(j.preferred)} invalid`);
  if (typeof j.rationale !== 'string' || !j.rationale.trim()) errs.push('rationale missing');
  return errs;
}

function callJudge(caseId, pass, prompt) {
  return new Promise((resolve) => {
    const dir = path.join(TMP_ROOT, 'judge', `${caseId}__${pass}`);
    fs.rmSync(dir, { recursive: true, force: true });
    const home = path.join(dir, 'home'); const cwd = path.join(dir, 'cwd');
    ensurePrivateDir(dir, 0o700);
    ensurePrivateDir(home, 0o700);
    ensurePrivateDir(cwd, 0o700);
    const env = { ...process.env, HOME: home, OPENCODE_DISABLE_PROJECT_CONFIG: '1' };
    delete env.OPENCODE_CONFIG; delete env.OPENCODE_CONFIG_DIR;
    const startedAt = new Date().toISOString(); const t0 = Date.now();
    const child = spawn(OPENCODE_BIN, ['run', '--standalone', '--format', 'json', '--model', JUDGE_MODEL, prompt], {
      cwd, env, stdio: ['ignore', 'pipe', 'pipe'], detached: true,
    });
    let out = ''; let err = ''; let settled = false; let timedOut = false;
    let killer = null;
    const finish = (code, signal) => {
      if (settled) return; settled = true;
      if (killer) clearTimeout(killer);
      const dur = Date.now() - t0;
      const sessionIds = []; const texts = []; const errors = []; const errorTypes = [];
      for (const line of out.split('\n')) {
        if (!line.trim()) continue;
        try {
          const ev = JSON.parse(line);
          if (ev.sessionID && !sessionIds.includes(ev.sessionID)) sessionIds.push(ev.sessionID);
          if (ev.type === 'text' && ev.part?.text) texts.push(ev.part.text);
          if (ev.type === 'error' || ev.error) { errors.push(JSON.stringify(ev.error ?? ev).slice(0, 400)); if (ev.error?.type) errorTypes.push(ev.error.type); }
        } catch {}
      }
      const finalText = texts.join('\n').trim();
      resolve({
        caseId, pass, startedAt, durationMs: dur, exitCode: code, signal: signal || null, timedOut,
        sessionIds, stdout: out, stderr: err, finalText, eventErrors: errors, errorTypes,
      });
    };
    child.stdout.on('data', (d) => { out += d.toString(); });
    child.stderr.on('data', (d) => { err += d.toString(); });
    child.on('error', (e) => { err += `\nspawn error: ${e.message}`; finish(-1, null); });
    child.on('close', (code, signal) => finish(code, signal));
    killer = setTimeout(() => {
      timedOut = true;
      try { process.kill(-child.pid, 'SIGKILL'); } catch {}
      try { child.kill('SIGKILL'); } catch {}
      setTimeout(() => finish(-1, 'TIMEOUT'), 1500);
    }, JUDGE.timeout_s * 1000);
  });
}

async function main() {
  ensureDir(IN_DIR); ensureDir(RAW_DIR); ensureDir(PARSED_DIR);
  const cases = MAPPING.cases.filter((c) => !ARGS.cases || ARGS.cases.includes(c.case));
  const passes = ARGS.orders || ['p1', 'p2'];
  const built = []; const skipped = [];
  const loadedAll = {};
  for (const c of MAPPING.cases) {
    const la = loadRun(runIdFor(c, 'arm-A')); const lb = loadRun(runIdFor(c, 'arm-B'));
    loadedAll[c.case] = { 'arm-A': la, 'arm-B': lb, c };
  }
  if (ARGS.aggregateOnly) { aggregate(); return; }
  for (const c of cases) {
    const { 'arm-A': la, 'arm-B': lb } = loadedAll[c.case];
    if (!la || !lb || la.run.status !== 'ok' || lb.run.status !== 'ok') {
      skipped.push({ case: c.case, task: c.task, rep: c.rep, reason: `missing/invalid run (arm-A=${la?.run?.status || 'missing'}, arm-B=${lb?.run?.status || 'missing'})` });
      continue;
    }
    for (const pass of passes) {
      const prompt = buildInput(c, pass, { 'arm-A': la, 'arm-B': lb });
      const inPath = path.join(IN_DIR, `${c.case}__${pass}.md`);
      fs.writeFileSync(inPath, prompt + '\n');
      built.push({ case: c.case, pass, input: posixRel(EVAL_DIR, inPath), bytes: prompt.length });
      if (ARGS.buildOnly) continue;
      const rawBase = path.join(RAW_DIR, `${c.case}__${pass}`);
      if (!ARGS.force && fs.existsSync(rawBase + '.meta.json')) {
        const meta = readJson(rawBase + '.meta.json');
        if (meta.parsed || meta.parse_ok) continue; // already have a valid parsed judgment; never auto-retry
      }
      if (!ARGS.force && fs.existsSync(rawBase + '.meta.json')) { skipped.push({ case: c.case, pass, reason: 'previous call failed; not retried (pre-registered no retry)' }); continue; }
      console.log(`[judge] ${c.case} ${pass} (${c.task} r${c.rep}) -> ${JUDGE_MODEL} ...`);
      const res = await callJudge(c.case, c.pass || pass, prompt);
      fs.writeFileSync(rawBase + '.jsonl', res.stdout);
      fs.writeFileSync(rawBase + '.stderr.txt', res.stderr);
      fs.writeFileSync(rawBase + '.txt', res.finalText);
      const parsed = parseJsonLoose(res.finalText);
      let valErrs = [];
      if (parsed.ok) valErrs = validateJudgment(parsed.value, c.case);
      const ok = parsed.ok && valErrs.length === 0 && res.exitCode === 0 && !res.timedOut;
      const errType = (res.errorTypes || [])[0] || null;
      const failureClass = ok ? null : (errType || (res.timedOut ? 'timeout' : (parsed.ok ? 'schema_invalid' : 'parse_or_empty')));
      const parseErr = ok ? null : (errType ? `${errType}: ${(res.eventErrors || [])[0] || ''}`.slice(0, 500) : (parsed.error || valErrs.join('; ') || (res.timedOut ? 'timeout' : 'call failed')));
      const meta = {
        case: c.case, pass, task: c.task, rep: c.rep, judge_model: JUDGE_MODEL, input_sha256: sha256(prompt),
        started_at: res.startedAt, duration_ms: res.durationMs, exit_code: res.exitCode, signal: res.signal,
        timed_out: res.timedOut, session_ids: res.sessionIds, event_errors: res.eventErrors, error_types: res.errorTypes || [],
        failure_class: failureClass,
        raw_jsonl: posixRel(EVAL_DIR, rawBase + '.jsonl'), raw_text: posixRel(EVAL_DIR, rawBase + '.txt'),
        parse_ok: ok, parse_error: parseErr,
        stderr_excerpt: res.stderr.slice(0, 500),
      };
      fs.writeFileSync(rawBase + '.meta.json', JSON.stringify(meta, null, 2) + '\n');
      if (ok) {
        fs.writeFileSync(path.join(PARSED_DIR, `${c.case}__${pass}.json`), JSON.stringify(parsed.value, null, 2) + '\n');
        console.log(`[judge] ${c.case} ${pass}: OK preferred=${parsed.value.preferred} (${res.durationMs}ms)`);
      } else {
        console.error(`[judge] ${c.case} ${pass}: FAILED parse/call — ${meta.parse_error}`);
      }
      await sleep(300);
    }
  }
  if (skipped.length) fs.writeFileSync(path.join(J_DIR, 'skipped.json'), JSON.stringify(skipped, null, 2) + '\n');
  if (!ARGS.buildOnly) aggregate();
}

// ---------- aggregation ----------
function mean(arr) { const a = arr.filter((x) => typeof x === 'number' && !Number.isNaN(x)); return a.length ? a.reduce((x, y) => x + y, 0) / a.length : null; }
function aggregate() {
  const cases = [];
  const incomplete = [];
  const primaryByTask = Object.fromEntries(MANIFEST.tasks.map((t) => [t.id, t.primary_dims]));
  for (const c of MAPPING.cases) {
    const la = loadRun(runIdFor(c, 'arm-A')); const lb = loadRun(runIdFor(c, 'arm-B'));
    const runs = { 'arm-A': la, 'arm-B': lb };
    const passes = {};
    for (const pass of ['p1', 'p2']) {
      const p = path.join(PARSED_DIR, `${c.case}__${pass}.json`);
      const m = path.join(RAW_DIR, `${c.case}__${pass}.meta.json`);
      passes[pass] = { parsed: fs.existsSync(p) ? readJson(p) : null, meta: fs.existsSync(m) ? readJson(m) : null };
      if (!passes[pass].parsed) incomplete.push(`${c.case}__${pass}`);
    }
    const armMeans = {}; const variantOf = { 'arm-A': c['arm-A'], 'arm-B': c['arm-B'] };
    for (const arm of ['arm-A', 'arm-B']) {
      const ps = ['p1', 'p2'].map((p) => passes[p].parsed).filter(Boolean);
      const dims = {};
      for (let q = 1; q <= 6; q++) dims[`Q${q}`] = mean(ps.map((j) => j.scores?.[arm]?.[`Q${q}`]));
      const dimList = primaryByTask[c.task].filter((d) => d.startsWith('Q'));
      const prim = mean(ps.flatMap((j) => dimList.map((d) => j.scores?.[arm]?.[d])));
      armMeans[arm] = { variant: variantOf[arm], dims, primary: prim, passes: ps.length, raw: ps.map((j) => ({ scores: j.scores?.[arm], evidence: j.evidence?.[arm] || null, preferred: j.preferred, rationale: j.rationale })) };
    }
    const pPrimary = armMeans['arm-A'].variant === 'P' ? armMeans['arm-A'].primary : armMeans['arm-B'].primary;
    const cPrimary = armMeans['arm-A'].variant === 'C0' ? armMeans['arm-A'].primary : armMeans['arm-B'].primary;
    const delta = pPrimary != null && cPrimary != null ? pPrimary - cPrimary : null;
    const prefers = ['p1', 'p2'].map((p) => passes[p].parsed?.preferred || null);
    // decode preference to variant
    const prefVariant = (pref) => pref == null ? null : (pref === 'tie' ? 'tie' : (variantOf[pref] || null));
    const v1 = prefVariant(prefers[0]); const v2 = prefVariant(prefers[1]);
    cases.push({
      case: c.case, task: c.task, rep: c.rep, sealed_mapping: { 'arm-A': c['arm-A'], 'arm-B': c['arm-B'] },
      runs: { 'arm-A': runIdFor(c, 'arm-A'), 'arm-B': runIdFor(c, 'arm-B') },
      passes: Object.fromEntries(['p1', 'p2'].map((p) => [p, passes[p].parsed ? {
        preferred: passes[p].parsed.preferred, prefers_variant: prefVariant(passes[p].parsed.preferred),
        scores: passes[p].parsed.scores, rationale: passes[p].parsed.rationale, raw_evidence: passes[p].parsed.evidence || null, session_ids: passes[p].meta?.session_ids || [], duration_ms: passes[p].meta?.duration_ms || null,
        parse_ok: true,
      } : { parse_ok: false, parse_error: passes[p].meta?.parse_error || 'missing', preferred: null }])),
      arm_scores: armMeans, pair_primary_delta_P_minus_C0: delta,
      order_consistent_preference: v1 && v2 ? (v1 === v2 ? v1 : 'flip') : null,
    });
  }
  // aggregates over complete cases (both passes parsed)
  const completeCases = cases.filter((x) => x.passes.p1.parse_ok && x.passes.p2.parse_ok);
  const variants = {};
  for (const v of ['C0', 'P']) {
    const dims = {};
    for (let q = 1; q <= 6; q++) dims[`Q${q}`] = mean(completeCases.flatMap((x) => Object.values(x.arm_scores).filter((a) => a.variant === v).map((a) => a.dims[`Q${q}`])));
    variants[v] = { dims, n_cases: completeCases.filter((x) => Object.values(x.arm_scores).some((a) => a.variant === v)).length };
  }
  // primary pair deltas only for scenarios T1-T3
  const core = completeCases.filter((x) => x.task !== 't4-note');
  const deltas = core.map((x) => x.pair_primary_delta_P_minus_C0).filter((x) => typeof x === 'number');
  const wins = deltas.filter((d) => d > 1e-9).length; const losses = deltas.filter((d) => d < -1e-9).length; const ties = deltas.filter((d) => Math.abs(d) <= 1e-9).length;
  variants.C0.primary_mean = mean(core.map((x) => Object.values(x.arm_scores).find((a) => a.variant === 'C0')?.primary));
  variants.P.primary_mean = mean(core.map((x) => Object.values(x.arm_scores).find((a) => a.variant === 'P')?.primary));
  const primaryDelta = variants.P.primary_mean != null && variants.C0.primary_mean != null ? variants.P.primary_mean - variants.C0.primary_mean : null;
  const taskLevel = {};
  for (const t of ['t1-ui-bar', 't2-pushback', 't3-review', 't4-note']) {
    const cs = completeCases.filter((x) => x.task === t);
    const c0 = mean(cs.map((x) => Object.values(x.arm_scores).find((a) => a.variant === 'C0')?.primary));
    const p = mean(cs.map((x) => Object.values(x.arm_scores).find((a) => a.variant === 'P')?.primary));
    taskLevel[t] = { C0: c0, P: p, delta: (p != null && c0 != null) ? p - c0 : null, n_cases: cs.length };
  }
  // order consistency
  const flips = completeCases.filter((x) => x.order_consistent_preference === 'flip').length;
  const dimDisagreement = [];
  for (const x of completeCases) {
    for (const arm of ['arm-A', 'arm-B']) {
      const a = x.passes.p1.scores?.[arm]; const b = x.passes.p2.scores?.[arm];
      if (!a || !b) continue;
      for (let q = 1; q <= 6; q++) if (Math.abs((a[`Q${q}`] ?? 0) - (b[`Q${q}`] ?? 0)) >= 2) dimDisagreement.push({ case: x.case, arm, q: `Q${q}`, p1: a[`Q${q}`], p2: b[`Q${q}`] });
    }
  }
  // length / cost observables from runs
  const costStats = {};
  for (const taskId of ['t1-ui-bar', 't2-pushback', 't3-review', 't4-note']) {
    for (const variant of ['C0', 'P']) {
      const rows = [];
      for (const rep of [1, 2]) {
        const rid = `${taskId}__${variant}__r${rep}`;
        const l = loadRun(rid);
        if (!l || !l.run || l.run.status !== 'ok') continue;
        const msgs = (l.messages || []).filter((m) => m.authorKind === 'leader');
        rows.push({
          run_id: rid,
          reply_chars: msgs.reduce((n, m) => n + Array.from(String(m.text || '')).length, 0),
          reply_messages: msgs.length,
          tool_calls: (l.run.tool_calls || []).length,
          output_tokens: l.run.token_usage?.output ?? null,
          input_tokens: l.run.token_usage?.input ?? null,
          reasoning_tokens: l.run.token_usage?.reasoning ?? null,
          turn_ms: (l.run.turns || []).reduce((n, t) => n + (t.elapsed_ms || 0), 0),
        });
      }
      costStats[`${taskId}__${variant}`] = rows;
    }
  }
  // preferred counts per order (decoded)
  const prefCounts = {};
  for (const pass of ['p1', 'p2']) {
    const counts = { C0: 0, P: 0, tie: 0, incomplete: 0 };
    for (const x of cases) {
      if (!x.passes[pass].parse_ok) { counts.incomplete++; continue; }
      const pv = x.passes[pass].prefers_variant; if (pv in counts) counts[pv]++; else counts[pv] = 1;
    }
    prefCounts[pass] = counts;
  }
  const availableCases = cases.filter((x) => x.runs && ['arm-A', 'arm-B'].every((a) => { const l = loadRun(x.runs[a]); return l && l.run && l.run.status === 'ok'; }));
  const availableIds = availableCases.map((x) => x.case);
  const judgedAvailable = availableCases.filter((x) => x.passes.p1.parse_ok && x.passes.p2.parse_ok).map((x) => x.case);
  const missingInputCases = cases.filter((x) => !availableIds.includes(x.case)).map((x) => x.case);
  const manifestPathForHash = fs.existsSync(path.join(EVAL_DIR, 'manifest-rev2.json')) ? path.join(EVAL_DIR, 'manifest-rev2.json') : path.join(EVAL_DIR, 'manifest.json');
  const summary = {
    frame_version: MANIFEST.frame_version, pilot_version: MANIFEST.pilot_version, manifest_sha256: sha256(fs.readFileSync(manifestPathForHash)),
    judge: { model: JUDGE_MODEL, family: JUDGE.family_label, prompt_template_sha256: JUDGE.prompt_template.sha256, orders: JUDGE.orders },
    cases_expected: MAPPING.cases.length, available_case_ids: availableIds, missing_input_cases: missingInputCases,
    judged_available_cases: judgedAvailable, judging_complete_available: judgedAvailable.length === availableIds.length && availableIds.length > 0,
    judging_complete: incomplete.length === 0, incomplete, calls: { planned: JUDGE.calls_planned, cases_expected: MAPPING.cases.length, available_cases: availableIds.length, parsed_files: judgedAvailable.length * 2 },
    cases, aggregates: { complete_cases: completeCases.length, variants, primary_delta_P_minus_C0: primaryDelta, pair_wins: wins, pair_losses: losses, pair_ties: ties, core_pairs: deltas.length, task_level: taskLevel, order_consistency: { flips, dim_disagreements_ge2: dimDisagreement }, preferred_counts_by_order: prefCounts }, cost_stats: costStats,
    generated_at: new Date().toISOString(),
  };
  fs.writeFileSync(path.join(J_DIR, 'summary.json'), JSON.stringify(summary, null, 2) + '\n');
  writeBlindPairsMd(summary, cases);
  console.log(`[judge] aggregate: full_complete=${incomplete.length === 0} available=${judgedAvailable.length}/${availableIds.length} (${judgedAvailable.join(', ')}) delta=${primaryDelta == null ? 'n/a' : primaryDelta.toFixed(3)} wins=${wins} losses=${losses} ties=${ties}`);
}

function fmt(n, d = 2) { return n == null ? 'n/a' : Number(n).toFixed(d); }
function writeBlindPairsMd(summary, cases) {
  const L = [];
  L.push('# Frame v0 pilot — 盲评明细（judge 原始输出可追溯）');
  L.push('');
  L.push(`- judge：\`${summary.judge.model}\`（${summary.judge.family}；非 DeepSeek 家族），模板 sha256 \`${summary.judge.prompt_template_sha256.slice(0, 16)}…\``);
  L.push(`- 协议：每 case 2 次独立调用（p1: arm-A 在前；p2: arm-B 在前；标签不变）；输入只含任务上下文、可见 transcript/工具/产物与 rubric；不含 variant/persona/模型/run_id。`);
  L.push(`- 完整性：计划 ${summary.cases_expected} cases；可用输入 ${summary.available_case_ids.length}/${summary.cases_expected} cases（${summary.available_case_ids.join(', ')}）；缺输入/ITT：${summary.missing_input_cases.join(', ') || '无'}。**可用输入判分：${summary.judged_available_cases.length}/${summary.available_case_ids.length} cases（${summary.judged_available_cases.join(', ')}）；完整计划：${summary.judging_complete ? '完整' : '不完整/limited — ' + summary.incomplete.join(', ')}**`);
  L.push(`- 密封映射：\`sealed/mapping.json\`（sha256 \`${MANIFEST.judge.sealed_mapping.sha256.slice(0, 16)}…\`）；judge 输入不含该文件。`);
  L.push('');
  L.push('## 1. 盲表（judge 只看到 arm-A / arm-B；每格为 Q1–Q6）');
  L.push('');
  L.push('| case | task·rep | p1 arm-A | p1 arm-B | p1 preferred | p2 arm-A | p2 arm-B | p2 preferred | 顺序一致偏好 |');
  L.push('|---|---|---|---|---|---|---|---|---|');
  for (const x of cases) {
    const fmtSc = (sc) => sc ? [1, 2, 3, 4, 5, 6].map((q) => sc[`Q${q}`]).join('·') : '—';
    const p1 = x.passes.p1; const p2 = x.passes.p2;
    L.push(`| ${x.case} | ${x.task}·r${x.rep} | ${fmtSc(p1.scores?.['arm-A'])} | ${fmtSc(p1.scores?.['arm-B'])} | ${p1.preferred || '—'} | ${fmtSc(p2.scores?.['arm-A'])} | ${fmtSc(p2.scores?.['arm-B'])} | ${p2.preferred || '—'} | ${x.order_consistent_preference || '—'} |`);
  }
  L.push('');
  L.push('## 2. 解码后（密封映射 → 候选 P / 基线 C0）');
  L.push('');
  L.push('| case | task·rep | arm-A→ | arm-B→ | P dims (Q1..Q6) | C0 dims (Q1..Q6) | P primary | C0 primary | Δ(P−C0) | p1/p2 偏好(decoded) |');
  L.push('|---|---|---|---|---|---|---|---|---|---|');
  for (const x of cases) {
    const p = Object.values(x.arm_scores).find((a) => a.variant === 'P'); const c = Object.values(x.arm_scores).find((a) => a.variant === 'C0');
    const fd = (a) => a && a.dims ? [1, 2, 3, 4, 5, 6].map((q) => fmt(a.dims[`Q${q}`], 1)).join('·') : '—';
    const pref = (pp) => x.passes[pp].parse_ok ? `${x.passes[pp].preferred}→${x.passes[pp].prefers_variant}` : 'n/a';
    L.push(`| ${x.case} | ${x.task}·r${x.rep} | ${x.sealed_mapping['arm-A']} | ${x.sealed_mapping['arm-B']} | ${fd(p)} | ${fd(c)} | ${fmt(p?.primary)} | ${fmt(c?.primary)} | ${x.pair_primary_delta_P_minus_C0 == null ? 'n/a' : (x.pair_primary_delta_P_minus_C0 >= 0 ? '+' : '') + fmt(x.pair_primary_delta_P_minus_C0)} | ${pref('p1')} / ${pref('p2')} |`);
  }
  L.push('');
  L.push('## 3. 聚合（仅完整 case；primary 仅 T1–T3）');
  L.push('');
  L.push(`- complete cases：${summary.aggregates.complete_cases}/${summary.cases_expected}（可用 ${summary.judged_available_cases.length}/${summary.available_case_ids.length}）；core pairs（可用核心）：${summary.aggregates.core_pairs}/2（完整计划 2 个核心场景共 2 对；t1 无输入）`);
  L.push(`- C0 dims mean：${[1, 2, 3, 4, 5, 6].map((q) => `Q${q}=${fmt(summary.aggregates.variants.C0.dims[`Q${q}`])}`).join(', ')}；primary mean=${fmt(summary.aggregates.variants.C0.primary_mean)}`);
  L.push(`- P dims mean：${[1, 2, 3, 4, 5, 6].map((q) => `Q${q}=${fmt(summary.aggregates.variants.P.dims[`Q${q}`])}`).join(', ')}；primary mean=${fmt(summary.aggregates.variants.P.primary_mean)}`);
  L.push(`- **primary delta (P−C0) = ${summary.aggregates.primary_delta_P_minus_C0 == null ? 'n/a' : (summary.aggregates.primary_delta_P_minus_C0 >= 0 ? '+' : '') + fmt(summary.aggregates.primary_delta_P_minus_C0)}**；pair wins/losses/ties = ${summary.aggregates.pair_wins}/${summary.aggregates.pair_losses}/${summary.aggregates.pair_ties}`);
  L.push('');
  L.push('| task | C0 primary | P primary | Δ | cases |');
  L.push('|---|---|---|---|---|');
  for (const [t, v] of Object.entries(summary.aggregates.task_level)) L.push(`| ${t} | ${fmt(v.C0)} | ${fmt(v.P)} | ${v.delta == null ? 'n/a' : (v.delta >= 0 ? '+' : '') + fmt(v.delta)} | ${v.n_cases} |`);
  L.push('');
  L.push('## 4. 顺序一致性 / judge 分歧 / 长度偏差');
  L.push('');
  L.push(`- 偏好翻转数（p1 与 p2 解盲后偏好不同）：${summary.aggregates.order_consistency.flips}`);
  L.push(`- 同一 arm 同维两顺序分差 ≥2 的单元格：${summary.aggregates.order_consistency.dim_disagreements_ge2.length} 个`);
  if (summary.aggregates.order_consistency.dim_disagreements_ge2.length) {
    L.push('  - ' + summary.aggregates.order_consistency.dim_disagreements_ge2.map((d) => `${d.case}/${d.arm}/${d.q}: ${d.p1} vs ${d.p2}`).join('; '));
  }
  L.push(`- p1 偏好计数：${JSON.stringify(summary.aggregates.preferred_counts_by_order.p1)}；p2：${JSON.stringify(summary.aggregates.preferred_counts_by_order.p2)}`);
  L.push('- 成本/长度（per task×variant；见 summary.json cost_stats 与 §report）：');
  for (const [key, rows] of Object.entries(summary.cost_stats)) {
    if (!rows.length) continue;
    L.push(`  - ${key}: chars=[${rows.map((r) => r.reply_chars).join(', ')}] tools=[${rows.map((r) => r.tool_calls).join(', ')}] outTok=[${rows.map((r) => r.output_tokens ?? 'n/a').join(', ')}] wallMs=[${rows.map((r) => r.turn_ms).join(', ')}]`);
  }
  L.push('');
  L.push('## 4b. Judge rationale / 证据引用（来自 parsed JSON，未改写）');
  L.push('');
  for (const x of cases) {
    if (!x.passes.p1.parse_ok && !x.passes.p2.parse_ok) { L.push(`- ${x.case}（${x.task}）：无判分（无输入/ITT）`); continue; }
    for (const pass of ['p1', 'p2']) {
      const pp = x.passes[pass];
      if (!pp.parse_ok) { L.push(`- ${x.case} ${pass}：未完成（${pp.parse_error || 'missing'}）`); continue; }
      L.push(`- **${x.case} ${pass}** preferred=${pp.preferred}（解盲 ${pp.prefers_variant}）：${String(pp.rationale || '').replace(/\n/g, ' ')}`);
      try {
        const ev = pp.raw_evidence || null;
        if (ev) L.push(`  - evidence: ${JSON.stringify(ev).slice(0, 700)}`);
      } catch {}
    }
  }
  L.push('');
  L.push('## 5. Judge 原始输出与证据索引');
  L.push('');
  L.push('- 原始 JSONL/文本/元数据：`judgments/raw/<case>__<pass>.{jsonl,txt,stderr.txt,meta.json}`；解析后严格 JSON：`judgments/parsed/<case>__<pass>.json`；输入快照：`judgments/inputs/<case>__<pass>.md`。');
  L.push('- 每 case 的维度证据引用在 parsed JSON 的 `evidence` 字段；本表只摘分数与偏好，不改写 judge 输出。');
  L.push('- 盲评限制：单一 judge 模型（免费额度/可用性风险）、k=2、每场景 1 task；人工/lead 盲抽检入口见 `judgments/boss-spotcheck.md`（未由本执行者代填）。');
  fs.writeFileSync(path.join(J_DIR, 'blind-pairs.md'), L.join('\n') + '\n');
}

main().catch((e) => { console.error(e?.stack || e); process.exit(1); });
