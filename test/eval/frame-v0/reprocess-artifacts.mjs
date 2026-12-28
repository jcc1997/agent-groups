#!/usr/bin/env node
// Rebuild artifacts.json + transcript.md for runs whose evidence collection failed
// (e.g. harness bug before fix) WITHOUT re-running any model. Reads saved run.json,
// messages.json, opencode-session.json and the still-present tmp run dir.
// Usage: AG_FRAME_EVAL_DIR=... node test/eval/frame-v0/reprocess-artifacts.mjs
import fs from 'node:fs';
import path from 'node:path';
import crypto from 'node:crypto';
import { fileURLToPath } from 'node:url';
import { DatabaseSync } from 'node:sqlite';
import { optionValue } from '../../trials/lib.mjs';
const HERE = path.dirname(fileURLToPath(import.meta.url));
const REPO = path.resolve(HERE, '../../..');
const EVAL_DIR_RAW = process.env.AG_FRAME_EVAL_DIR || optionValue(process.argv.slice(2), '--eval-dir');
if (!EVAL_DIR_RAW) {
  console.error('frame-v0 reprocess-artifacts: AG_FRAME_EVAL_DIR (or --eval-dir <dir>) is required; the old docs/stage5/evals/frame-v0 default was removed (see README).');
  process.exit(2);
}
const EVAL_DIR = path.resolve(EVAL_DIR_RAW);
const MANIFEST_PATH = fs.existsSync(path.join(EVAL_DIR, 'manifest-rev2.json')) ? path.join(EVAL_DIR, 'manifest-rev2.json') : path.join(EVAL_DIR, 'manifest.json');
if (!fs.existsSync(MANIFEST_PATH)) {
  console.error(`frame-v0 reprocess-artifacts: manifest not found in AG_FRAME_EVAL_DIR=${EVAL_DIR}`);
  process.exit(2);
}
const MANIFEST = JSON.parse(fs.readFileSync(MANIFEST_PATH, 'utf8'));
const RUNS = path.join(EVAL_DIR, 'runs');
const sha256 = (d) => crypto.createHash('sha256').update(d).digest('hex');
const sha256File = (p) => sha256(fs.readFileSync(p));
const readJson = (p) => JSON.parse(fs.readFileSync(p, 'utf8'));
function listFilesRec(dir) {
  const out = [];
  if (!fs.existsSync(dir)) return out;
  for (const ent of fs.readdirSync(dir, { withFileTypes: true }).sort((a, b) => a.name.localeCompare(b.name))) {
    if (ent.name === '.git' || ent.name === 'node_modules' || ent.name === '.agent-groups') continue;
    const fp = path.join(dir, ent.name);
    if (ent.isDirectory()) out.push(...listFilesRec(fp)); else if (ent.isFile()) out.push(fp);
  }
  return out;
}
const posixRel = (base, p) => path.relative(base, p).split(path.sep).join('/');
for (const runId of MANIFEST.sampling.execution_order) {
  const dir = path.join(RUNS, runId);
  if (!fs.existsSync(path.join(dir, 'run.json'))) continue;
  if (fs.existsSync(path.join(dir, 'artifacts.json')) && fs.existsSync(path.join(dir, 'transcript.md'))) { console.log(`[skip] ${runId} already has artifacts/transcript`); continue; }
  const run = readJson(path.join(dir, 'run.json'));
  const msgs = fs.existsSync(path.join(dir, 'messages.json')) ? readJson(path.join(dir, 'messages.json')) : [];
  const oc = fs.existsSync(path.join(dir, 'opencode-session.json')) ? readJson(path.join(dir, 'opencode-session.json')) : {};
  const root = run.tmp_root; const hubData = path.join(root, 'hub-data'); const nodeData = `${hubData}-node`;
  const taskId = run.task_id; const leaderMsgs0 = msgs.filter((m) => m.authorKind === 'leader');
  // fixture baseline
  const fixtureBaseline = {};
  const fxDir = path.join(EVAL_DIR, 'fixtures', taskId);
  for (const fp of listFilesRec(fxDir)) fixtureBaseline[posixRel(fxDir, fp)] = sha256File(fp);
  // knowledge + workspace diff
  const knowledge = [];
  const kRoot = path.join(hubData, 'knowledge');
  for (const fp of listFilesRec(kRoot)) {
    let content = ''; try { content = fs.readFileSync(fp, 'utf8'); } catch {}
    knowledge.push({ path: 'knowledge/' + posixRel(kRoot, fp), bytes: Buffer.byteLength(content), sha256: sha256(content), chars: Array.from(content).length, content: content.slice(0, 12000) });
  }
  const created = []; const modified = [];
  const cwd = run.workspace_cwd || readJson(path.join(nodeData, 'agents', run.leader_id, 'prompt', 'meta.json'))?.cwd || '';
  for (const fp of listFilesRec(cwd)) {
    const rel = posixRel(cwd, fp); const h = sha256File(fp);
    let content = ''; try { content = fs.readFileSync(fp, 'utf8'); } catch {}
    const rec = { path: rel, bytes: fs.statSync(fp).size, sha256: h, chars: Array.from(content).length, content: content.slice(0, 12000) };
    if (!(rel in fixtureBaseline)) created.push(rec);
    else if (fixtureBaseline[rel] !== h) modified.push(rec);
  }
  // platform snapshot
  let platform = null;
  try {
    const dbPath = path.join(hubData, 'hub.db');
    if (fs.existsSync(dbPath)) {
      const db = new DatabaseSync(dbPath, { readOnly: true });
      const q = (sql) => { try { return db.prepare(sql).all(); } catch (e) { return { error: String(e.message || e).slice(0, 200) }; } };
      platform = {
        agents: q('SELECT id, role, name, runtime, model, status, created_at FROM agents ORDER BY created_at'),
        audit_log: q('SELECT id, actor_id, action, target, created_at FROM audit_log ORDER BY id'),
        tasks: q('SELECT id, title, status, owner_agent_id FROM tasks ORDER BY created_at'),
        acceptances: q('SELECT id, issue_id, leader_id, status FROM acceptances'),
        projects: q('SELECT id, name, status FROM projects'),
        issues: q('SELECT id, title, status FROM issues'),
        counts: { tasks: q('SELECT count(*) AS n FROM tasks')[0]?.n ?? null, issues: q('SELECT count(*) AS n FROM issues')[0]?.n ?? null, projects: q('SELECT count(*) AS n FROM projects')[0]?.n ?? null, acceptances: q('SELECT count(*) AS n FROM acceptances')[0]?.n ?? null },
      };
      db.close();
    }
  } catch {}
  const artifacts = {
    knowledge,
    workspace: { cwd_basename: cwd ? path.basename(cwd) : null, created, modified, new_file_count: created.length, modified_file_count: modified.length, fixture_files: Object.keys(fixtureBaseline) },
    platform,
    leader_messages: leaderMsgs0.map((m) => ({ seq: m.seq, chars: Array.from(String(m.text || '')).length, text: String(m.text || '') })),
    reprocessed: true,
  };
  fs.writeFileSync(path.join(dir, 'artifacts.json'), JSON.stringify(artifacts, null, 2) + '\n');
  // transcript
  const L = [];
  L.push(`# Run transcript — ${runId}`);
  L.push(`task=${taskId} variant=${run.variant} rep=${run.rep} status=${run.status} leader=${run.leader_id} room=${run.room_id}`);
  L.push(`model=${run.model} runtime=${run.runtime}(${run.runtime_version}) served_model=${JSON.stringify(run.session_model)} prompt_version=${run.prompt_version} persona_source=${run.persona_source} skills=${(run.skill_ids || []).join(',')}`);
  L.push('');
  for (const m of msgs) { L.push(`## [seq ${m.seq}] ${m.authorKind === 'boss' ? 'Boss' : `Leader (${m.authorId})`} · ${m.kind || 'text'}${m.createdAt ? ' · ' + m.createdAt : ''}`); L.push(String(m.text || '')); L.push(''); }
  L.push('## Observable tool calls (' + (run.runtime === 'claude' ? 'Claude transcript' : 'opencode session DB') + ')');
  for (const c of run.tool_calls || []) L.push(`- ${c.name} [${c.status}] ${c.input_excerpt}`);
  L.push(''); L.push('## Artifacts');
  L.push(`- knowledge files: ${knowledge.map((k) => k.path + ` (${k.chars} chars)`).join(', ') || '(none)'}`);
  L.push(`- workspace new files: ${created.map((f) => f.path).join(', ') || '(none)'}`);
  L.push(`- workspace modified fixture files: ${modified.map((f) => f.path).join(', ') || '(none)'}`);
  if (run.errors?.length) { L.push(''); L.push('## Errors / notes'); for (const e of run.errors) L.push('- ' + JSON.stringify(e)); }
  fs.writeFileSync(path.join(dir, 'transcript.md'), L.join('\n') + '\n');
  // remove evidence-collect error now that artifacts are rebuilt, keep other errors
  run.errors = (run.errors || []).filter((e) => e.phase !== 'evidence_collect');
  fs.writeFileSync(path.join(dir, 'run.json'), JSON.stringify(run, null, 2) + '\n');
  console.log(`[rebuilt] ${runId}: msgs=${msgs.length} tools=${(run.tool_calls || []).length} knowledge=${knowledge.length} created=${created.length} modified=${modified.length}`);
}
