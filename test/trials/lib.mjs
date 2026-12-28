// Shared safety/redaction/archival helpers for repository trial harnesses
// (test/trials/run-trial.mjs and the historical test/eval/frame-v0 scripts).
//
// Design rules (ENG-10 / A-5):
//   - Temp roots (Hub DB, workspace, agent home) live under /tmp or an
//     explicitly supplied scratch root, are created 0700, and are removed on
//     success, failure and interruption.
//   - Formal data directories (~/.agent-groups, ~/.agent-groups-node) are
//     never accepted as temp/output targets, by name or by path overlap.
//   - Credentials are passed only through the process environment
//     (OPENCODE_API_KEY etc). They are never accepted as CLI flags, printed,
//     written to manifests, or copied into archives.
//   - Archives copy only small allowlisted logs and result summaries (after
//     redaction); DBs, workspaces and agent homes are never copied.
import crypto from 'node:crypto';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

export const FORMAL_DATA_DIR_NAMES = ['.agent-groups', '.agent-groups-node'];
export const DEFAULT_MAX_LOG_BYTES = 64 * 1024;
export const DEFAULT_MAX_RESULT_BYTES = 256 * 1024;
const KEEP_REDACT_MAX_BYTES = 4 * 1024 * 1024;

const SECRET_ENV_NAME_RE = /(?:API_?KEY|TOKEN|SECRET|PASSWORD|PASSWD|CREDENTIAL|AUTHORIZATION|COOKIE)/i;
const SECRET_KEY_ASSIGN_RE = /\b([A-Za-z0-9_]*(?:API_?KEY|TOKEN|SECRET|PASSWORD|PASSWD|CREDENTIAL)[A-Za-z0-9_]*)\s*[:=]\s*("[^"]*"|'[^']*'|[^\s"',;]+)/gi;
const SECRET_FIELD_ASSIGN_RE = /(["']?(?:api[_-]?key|access[_-]?token|refresh[_-]?token|token|secret|password|passwd|credential|credentials|authorization)["']?\s*[:=]\s*)("[^"]*"|'[^']*'|[^\s,;\]}]+)/gi;
const BEARER_HEADER_RE = /(\b(?:Authorization|Proxy-Authorization)\s*[:=]\s*(?:Bearer|Token|Basic)\s+)[^\s"',;]+/gi;
const BEARER_VALUE_RE = /\b(Bearer\s+)[A-Za-z0-9._~+/=-]{6,}/g;
const URL_QUERY_SECRET_RE = /([?&](?:access_token|refresh_token|id_token|token|api_key|apikey|key|secret|password|passwd|signature|sig|auth)=)[^&#\s"'<>]+/gi;

const TOKEN_PREFIX_PATTERNS = [
  /\b(?:sk|pk|rk)-[A-Za-z0-9_-]{8,}\b/g,
  /\b(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{10,}\b/g,
  /\bxox[abprs]-[A-Za-z0-9-]{10,}\b/g,
  /\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\b/g,
];

export function sha256(data) {
  return crypto.createHash('sha256').update(data).digest('hex');
}

export function sha256File(p) {
  return sha256(fs.readFileSync(p));
}

export function optionValue(argv, flag) {
  for (let i = 0; i < argv.length; i += 1) {
    const a = argv[i];
    if (a === flag) return argv[i + 1] ?? '';
    if (a.startsWith(`${flag}=`)) return a.slice(flag.length + 1);
  }
  return '';
}

export function isWithin(child, parent) {
  const rel = path.relative(parent, child);
  return rel === '' || (!rel.startsWith(`..${path.sep}`) && rel !== '..' && !path.isAbsolute(rel));
}

export function canonicalPath(p) {
  const abs = path.resolve(p);
  let cur = abs;
  const tail = [];
  for (;;) {
    try {
      const real = fs.realpathSync(cur);
      return tail.length ? path.join(real, ...tail.reverse()) : real;
    } catch (err) {
      if (err?.code !== 'ENOENT' && err?.code !== 'ENOTDIR') throw err;
      const parent = path.dirname(cur);
      if (parent === cur) return abs;
      tail.push(path.basename(cur));
      cur = parent;
    }
  }
}

function configuredHomes(home) {
  const homes = new Set();
  if (home) homes.add(path.resolve(home));
  if (process.env.HOME) homes.add(path.resolve(process.env.HOME));
  try {
    homes.add(path.resolve(os.homedir()));
  } catch {}
  try {
    const info = os.userInfo();
    if (info?.homedir) homes.add(path.resolve(info.homedir));
  } catch {}
  return [...homes];
}

function checkFormalPath(p, what, homes) {
  const segs = p.split(path.sep);
  for (const name of FORMAL_DATA_DIR_NAMES) {
    if (segs.includes(name)) {
      throw new Error(`${what} ${p} is not allowed: formal data directory name ${name}`);
    }
  }
  for (const h of homes) {
    for (const name of FORMAL_DATA_DIR_NAMES) {
      const formal = path.join(h, name);
      if (isWithin(p, formal) || isWithin(formal, p)) {
        throw new Error(`${what} ${p} is not allowed: it overlaps formal data directory ${formal}`);
      }
    }
    if (p === h) throw new Error(`${what} ${p} is not allowed: it is the home directory`);
  }
  if (p === path.parse(p).root) {
    throw new Error(`${what} ${p} is not allowed: it is the filesystem root`);
  }
}

// Validates a path that must never point into formal data directories. Returns
// the canonical path.
export function assertNotFormalTarget(target, { home, what = 'path' } = {}) {
  if (!target || typeof target !== 'string') throw new Error(`${what} is required`);
  const homes = configuredHomes(home);
  const abs = path.resolve(target);
  checkFormalPath(abs, what, homes);
  const canon = canonicalPath(abs);
  checkFormalPath(canon, what, homes);
  return canon;
}

export function safeHomeDir(home) {
  return home ? path.resolve(home) : path.resolve(process.env.HOME || os.homedir());
}

function allowedTempRoots({ scratchRoot, home } = {}) {
  const roots = new Set();
  for (const base of ['/tmp', '/private/tmp']) {
    try {
      if (!fs.existsSync(base)) continue;
      roots.add(canonicalPath(base));
    } catch {}
  }
  if (!roots.size) {
    roots.add(canonicalPath(os.tmpdir()));
  }
  if (scratchRoot) {
    const scratch = assertNotFormalTarget(scratchRoot, { home, what: 'scratch root' });
    if (fs.existsSync(scratch) && !fs.statSync(scratch).isDirectory()) {
      throw new Error(`scratch root ${scratch} is not a directory`);
    }
    roots.add(scratch);
  }
  return [...roots];
}

// Validates that tmpRoot is a strict descendant of /tmp or the explicit
// scratch root, is not a formal data directory, and is not a filesystem/home
// root. Returns the canonical path.
export function assertSafeTempRoot(tmpRoot, { scratchRoot, home, what = 'temp root' } = {}) {
  if (!tmpRoot || typeof tmpRoot !== 'string') throw new Error(`${what} is required`);
  const canon = assertNotFormalTarget(tmpRoot, { home, what });
  const roots = allowedTempRoots({ scratchRoot, home });
  if (roots.some((r) => canon === r)) {
    throw new Error(`${what} ${canon} is not allowed: it is a temp base, not a per-run temp root (must be under /tmp or the scratch root)`);
  }
  if (!roots.some((r) => isWithin(canon, r))) {
    throw new Error(`${what} ${canon} is not allowed: it must be under /tmp or the specified scratch root (${roots.join(', ')})`);
  }
  return canon;
}

export function ensurePrivateDir(p, mode = 0o700) {
  fs.mkdirSync(p, { recursive: true, mode });
  fs.chmodSync(p, mode);
  return p;
}

export function writeFilePrivate(p, data, mode = 0o600) {
  ensurePrivateDir(path.dirname(p), 0o700);
  fs.writeFileSync(p, data, { mode });
  fs.chmodSync(p, mode);
  return p;
}

export function writeJsonPrivate(p, obj, mode = 0o600) {
  return writeFilePrivate(p, `${JSON.stringify(obj, null, 2)}\n`, mode);
}

export function createTempRoot({ tmpRoot, scratchRoot, prefix = 'ag-trial-', home } = {}) {
  if (tmpRoot) {
    const canon = assertSafeTempRoot(tmpRoot, { scratchRoot, home });
    if (fs.existsSync(canon)) {
      throw new Error(`temp root ${canon} already exists; refusing to reuse or delete an existing directory`);
    }
    const parent = path.dirname(canon);
    if (!fs.existsSync(parent) || !fs.statSync(parent).isDirectory()) {
      throw new Error(`temp root parent directory does not exist: ${parent}`);
    }
    fs.mkdirSync(canon, { mode: 0o700 });
    fs.chmodSync(canon, 0o700);
    const mode = fs.statSync(canon).mode & 0o777;
    if (mode !== 0o700) throw new Error(`temp root ${canon} created with mode ${mode.toString(8)}, want 700`);
    return canon;
  }
  let base;
  if (scratchRoot) {
    base = assertNotFormalTarget(scratchRoot, { home, what: 'scratch root' });
    if (!fs.existsSync(base)) fs.mkdirSync(base, { recursive: true, mode: 0o700 });
    if (!fs.statSync(base).isDirectory()) throw new Error(`scratch root ${base} is not a directory`);
  } else {
    base = fs.existsSync('/tmp') ? '/tmp' : os.tmpdir();
  }
  const dir = fs.mkdtempSync(path.join(base, prefix));
  fs.chmodSync(dir, 0o700);
  const canon = canonicalPath(dir);
  const mode = fs.statSync(canon).mode & 0o777;
  if (mode !== 0o700) throw new Error(`temp root ${canon} created with mode ${mode.toString(8)}, want 700`);
  return canon;
}

export function removeSafeTempRoot(tmpRoot, { scratchRoot, home } = {}) {
  const canon = assertSafeTempRoot(tmpRoot, { scratchRoot, home });
  fs.rmSync(canon, { recursive: true, force: true });
}

export function collectSecretEnv(env = process.env) {
  const names = [];
  const values = [];
  for (const [k, v] of Object.entries(env || {})) {
    if (typeof v !== 'string' || v.length < 6) continue;
    if (!SECRET_ENV_NAME_RE.test(k)) continue;
    if (/^AG_(?:TRIAL|FRAME)_/.test(k) && !/(?:KEY|TOKEN|SECRET|PASSWORD|CREDENTIAL)/i.test(k)) continue;
    names.push(k);
    values.push(v);
  }
  return {
    names: [...new Set(names)].sort(),
    values: [...new Set(values)].sort((a, b) => b.length - a.length),
  };
}

export function redactText(input, { env = process.env, secrets = [] } = {}) {
  let out = String(input ?? '');
  let hits = 0;
  const envSecrets = collectSecretEnv(env).values;
  const extra = (secrets || []).filter((s) => typeof s === 'string' && s.length >= 6);
  const all = [...new Set([...envSecrets, ...extra])].sort((a, b) => b.length - a.length);
  for (const sec of all) {
    if (!sec) continue;
    const parts = out.split(sec);
    if (parts.length > 1) {
      hits += parts.length - 1;
      out = parts.join('[REDACTED]');
    }
  }
  const apply = (re, repl) => {
    out = out.replace(re, (...args) => {
      hits += 1;
      return typeof repl === 'function' ? repl(...args) : repl;
    });
  };
  apply(BEARER_HEADER_RE, (m, p1) => `${p1}[REDACTED]`);
  apply(BEARER_VALUE_RE, (m, p1) => `${p1}[REDACTED]`);
  apply(URL_QUERY_SECRET_RE, (m, p1) => `${p1}[REDACTED]`);
  apply(SECRET_KEY_ASSIGN_RE, (m, p1) => `${p1}=[REDACTED]`);
  apply(SECRET_FIELD_ASSIGN_RE, (m, p1) => `${p1}[REDACTED]`);
  for (const re of TOKEN_PREFIX_PATTERNS) apply(re, '[REDACTED]');
  return { text: out, hits };
}

function isSensitiveFieldName(k) {
  const key = String(k);
  if (/^(?:secret_?env_?names|token_?usage|token_?summary|usage|tokens|input_?tokens|output_?tokens|reasoning_?tokens|cache_?read_?tokens|total_?tokens|token_?count)$/i.test(key)) {
    return false;
  }
  return /(api[_-]?key|secret|password|passwd|credential|auth(?:orization)?|cookie|access[_-]?token|refresh[_-]?token|(?:^|[_-])token(?:$|[_-]))/i.test(key);
}

export function redactValue(value, opts = {}) {
  if (typeof value === 'string') return redactText(value, opts).text;
  if (Array.isArray(value)) return value.map((v) => redactValue(v, opts));
  if (value && typeof value === 'object') {
    const out = {};
    for (const [k, v] of Object.entries(value)) {
      out[k] = isSensitiveFieldName(k) ? '[REDACTED]' : redactValue(v, opts);
    }
    return out;
  }
  return value;
}

export function isSensitiveFileName(name) {
  const base = path.basename(String(name)).toLowerCase();
  if (!base) return false;
  if (base.startsWith('.credentials')) return true;
  if (base.startsWith('.env') || ['.netrc', '.npmrc', '.pypirc', '.git-credentials'].includes(base)) return true;
  if (/^id_(?:rsa|dsa|ecdsa|ed25519)(?:\.pub)?$/.test(base)) return true;
  if (/\.(?:db|sqlite|sqlite3)(?:-wal|-shm|-journal)?$/.test(base)) return true;
  if (/^(?:token|tokens)[._-](?:usage|summary|count|report)(?:\.|$)/.test(base)) return false;
  return /(^|[._-])(credentials?|auth|secret|secrets|token|tokens|cookie|cookies|password|passwd)([._-]|$)/.test(base);
}

function looksBinary(buf) {
  const n = Math.min(buf.length, 8192);
  for (let i = 0; i < n; i += 1) if (buf[i] === 0) return true;
  return false;
}

function listTree(dir, baseRel) {
  const out = [];
  if (!fs.existsSync(dir)) return out;
  const walk = (cur, rel) => {
    for (const ent of fs.readdirSync(cur, { withFileTypes: true }).sort((a, b) => a.name.localeCompare(b.name))) {
      const full = path.join(cur, ent.name);
      const nextRel = rel ? `${rel}/${ent.name}` : ent.name;
      if (ent.isSymbolicLink()) {
        out.push({ full, rel: nextRel, symlink: true, isDir: false });
      } else if (ent.isDirectory()) {
        walk(full, nextRel);
      } else if (ent.isFile()) {
        out.push({ full, rel: nextRel, symlink: false, isDir: false });
      }
    }
  };
  walk(dir, baseRel);
  return out;
}

function readPrefix(p, limit) {
  const fd = fs.openSync(p, 'r');
  try {
    const size = fs.fstatSync(fd).size;
    // Read some extra beyond the limit so secrets straddling the boundary are
    // still matched and redacted before the output is truncated.
    const readLen = Math.min(size, limit + 64 * 1024);
    const buf = Buffer.alloc(readLen);
    let off = 0;
    while (off < readLen) {
      const n = fs.readSync(fd, buf, off, readLen - off, off);
      if (n <= 0) break;
      off += n;
    }
    return { buf: buf.subarray(0, off), truncated: size > limit };
  } finally {
    fs.closeSync(fd);
  }
}

function truncateUtf8(text, maxBytes) {
  const buf = Buffer.from(text, 'utf8');
  if (buf.length <= maxBytes) return text;
  let end = maxBytes;
  while (end > 0 && (buf[end] & 0xc0) === 0x80) end -= 1;
  return buf.subarray(0, end).toString('utf8');
}

// Copies only allowlisted small logs and result summaries from tempRoot into
// outDir/archive after redaction. Never copies DBs, workspaces or agent homes;
// sensitive filenames are skipped. Returns a compact summary.
export function archiveTrial({
  tempRoot,
  outDir,
  env = process.env,
  secrets = [],
  scratchRoot,
  home,
  maxLogBytes = DEFAULT_MAX_LOG_BYTES,
  maxResultBytes = DEFAULT_MAX_RESULT_BYTES,
} = {}) {
  if (!tempRoot) throw new Error('archiveTrial: tempRoot is required');
  if (!outDir) throw new Error('archiveTrial: outDir is required');
  const tmpCanon = assertSafeTempRoot(tempRoot, { scratchRoot, home });
  const outCanon = assertNotFormalTarget(outDir, { home, what: 'output directory' });
  if (isWithin(outCanon, tmpCanon) || isWithin(tmpCanon, outCanon)) {
    throw new Error(`output directory ${outCanon} must not overlap temp root ${tmpCanon}`);
  }
  ensurePrivateDir(outCanon, 0o700);

  const candidates = [];
  for (const sub of ['result', 'logs']) {
    for (const ent of listTree(path.join(tmpCanon, sub), sub)) {
      candidates.push({ ...ent, destRel: ent.rel, limit: sub === 'result' ? maxResultBytes : maxLogBytes });
    }
  }
  for (const ent of fs.readdirSync(tmpCanon, { withFileTypes: true }).sort((a, b) => a.name.localeCompare(b.name))) {
    if (ent.isFile() && ent.name.endsWith('.log')) {
      candidates.push({
        full: path.join(tmpCanon, ent.name),
        rel: ent.name,
        symlink: false,
        isDir: false,
        destRel: `logs/${ent.name}`,
        limit: maxLogBytes,
      });
    }
  }

  const files = [];
  const skipped = [];
  const usedDest = new Set();
  for (const c of candidates) {
    if (c.symlink) {
      skipped.push({ source_path: c.rel, reason: 'symlink' });
      continue;
    }
    if (isSensitiveFileName(c.rel)) {
      skipped.push({ source_path: c.rel, reason: 'sensitive-name' });
      continue;
    }
    if (usedDest.has(c.destRel)) {
      skipped.push({ source_path: c.rel, reason: 'duplicate-destination' });
      continue;
    }
    let prefix;
    try {
      prefix = readPrefix(c.full, c.limit);
    } catch (err) {
      skipped.push({ source_path: c.rel, reason: `read-error: ${err?.code || err?.message || err}` });
      continue;
    }
    if (looksBinary(prefix.buf)) {
      skipped.push({ source_path: c.rel, reason: 'binary' });
      continue;
    }
    const decoded = prefix.buf.toString('utf8');
    const redacted = redactText(decoded, { env, secrets });
    const outputText = truncateUtf8(redacted.text, c.limit);
    const truncated = prefix.truncated || outputText.length < redacted.text.length;
    const archivedRel = path.posix.join('archive', c.destRel);
    const destPath = path.join(outCanon, 'archive', ...c.destRel.split('/'));
    writeFilePrivate(destPath, outputText, 0o600);
    usedDest.add(c.destRel);
    files.push({
      archived_path: archivedRel,
      source_path: c.rel,
      bytes: Buffer.byteLength(outputText),
      sha256: sha256(outputText),
      redactions: redacted.hits,
      truncated,
    });
  }

  const archiveManifest = {
    schema_version: 1,
    generated_at: new Date().toISOString(),
    max_log_bytes: maxLogBytes,
    max_result_bytes: maxResultBytes,
    files,
    skipped,
  };
  writeJsonPrivate(path.join(outCanon, 'archive-manifest.json'), archiveManifest, 0o600);
  return {
    manifest_path: 'archive-manifest.json',
    file_count: files.length,
    skipped_count: skipped.length,
    redactions: files.reduce((n, f) => n + f.redactions, 0),
    files: files.map((f) => f.archived_path),
    skipped,
  };
}

function detectLeaks(text, env, secrets) {
  const leaks = [];
  const envSecrets = collectSecretEnv(env).values;
  const extra = (secrets || []).filter((s) => typeof s === 'string' && s.length >= 6);
  for (const sec of [...new Set([...envSecrets, ...extra])]) {
    if (text.includes(sec)) leaks.push('literal secret value');
  }
  const patterns = [
    /\bBearer\s+(?!\[REDACTED\])[A-Za-z0-9._~+/=-]{6,}/,
    /[?&](?:access_token|refresh_token|id_token|token|api_key|apikey|key|secret|password|passwd|signature|sig|auth)=(?!\[REDACTED\])[^&#\s"'<>]+/i,
    /\b[A-Za-z0-9_]*(?:API_?KEY|TOKEN|SECRET|PASSWORD|PASSWD|CREDENTIAL)[A-Za-z0-9_]*\s*[:=]\s*(?!\[REDACTED\])(?:"[^"]*"|'[^']*'|[^\s"',;]+)/i,
    /(["']?(?:api[_-]?key|access[_-]?token|refresh[_-]?token|token|secret|password|passwd|credential|credentials|authorization)["']?\s*[:=]\s*)(?!\[REDACTED\])/i,
    ...TOKEN_PREFIX_PATTERNS,
  ];
  for (const re of patterns) {
    if (re.test(text)) leaks.push(String(re));
  }
  return [...new Set(leaks)];
}

// Asserts that a directory (an archive or a retained temp root) contains no
// sensitive filenames and no unredacted secret values/patterns.
export function assertArchiveClean(dir, { env = process.env, secrets = [], home } = {}) {
  const root = assertNotFormalTarget(dir, { home, what: 'archive directory' });
  if (!fs.existsSync(root)) return { files: 0 };
  const files = [];
  const walk = (cur) => {
    for (const ent of fs.readdirSync(cur, { withFileTypes: true })) {
      const full = path.join(cur, ent.name);
      if (ent.isSymbolicLink()) throw new Error(`archive contains symlink: ${path.relative(root, full)}`);
      if (ent.isDirectory()) {
        walk(full);
      } else if (ent.isFile()) {
        files.push(full);
      }
    }
  };
  walk(root);
  for (const p of files) {
    const rel = path.relative(root, p);
    if (isSensitiveFileName(rel)) {
      throw new Error(`archive contains sensitive file name: ${rel}`);
    }
    const text = fs.readFileSync(p, 'utf8');
    const leaks = detectLeaks(text, env, secrets);
    if (leaks.length) {
      throw new Error(`archive file ${rel} contains unredacted secret (${leaks.join('; ')})`);
    }
  }
  return { files: files.length };
}

// Sanitizes a retained temp root (--keep-temp): deletes sensitive filenames
// and databases, redacts text files, drops oversized/undecodable files, and
// sets private permissions. Never follows symlinks.
export function sanitizeRetainedTemp(tempRoot, {
  env = process.env,
  secrets = [],
  scratchRoot,
  home,
  maxBytes = KEEP_REDACT_MAX_BYTES,
} = {}) {
  const canon = assertSafeTempRoot(tempRoot, { scratchRoot, home });
  const summary = { removed_files: 0, redacted_files: 0, dropped_large_files: 0 };
  const walk = (cur) => {
    fs.chmodSync(cur, 0o700);
    for (const ent of fs.readdirSync(cur, { withFileTypes: true })) {
      const full = path.join(cur, ent.name);
      const rel = path.relative(canon, full);
      if (ent.isSymbolicLink()) {
        fs.unlinkSync(full);
        summary.removed_files += 1;
        continue;
      }
      if (ent.isDirectory()) {
        walk(full);
        continue;
      }
      if (!ent.isFile()) continue;
      if (isSensitiveFileName(rel)) {
        fs.unlinkSync(full);
        summary.removed_files += 1;
        continue;
      }
      const st = fs.statSync(full);
      if (st.size > maxBytes) {
        fs.unlinkSync(full);
        summary.dropped_large_files += 1;
        continue;
      }
      const buf = fs.readFileSync(full);
      if (looksBinary(buf)) {
        fs.chmodSync(full, 0o600);
        continue;
      }
      const text = buf.toString('utf8');
      const redacted = redactText(text, { env, secrets });
      if (redacted.hits > 0) {
        fs.writeFileSync(full, redacted.text, { mode: 0o600 });
        summary.redacted_files += 1;
      }
      fs.chmodSync(full, 0o600);
    }
  };
  walk(canon);
  return summary;
}
