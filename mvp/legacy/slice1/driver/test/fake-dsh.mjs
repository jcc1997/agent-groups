#!/usr/bin/env node
/**
 * fake-dsh.mjs — a minimal stand-in for the real `dsh` CLI used by
 * driver/test/run.mjs to test `driver/launch.mjs` web mode without booting a
 * real DSH Host (that path is covered by driver/test/e2e-host.mjs).
 *
 * It imitates exactly the CLI surface launch.mjs touches:
 *   - `plugin --profile <name> list`                     → create a base profile
 *   - `plugin --profile <name> add <dir>`                → link a bundle into it
 *   - `<profile> --from-default-profile web --dump-config` → materialize the
 *     shipped `web` template (base + dsh-web-app)
 *   - `--profile <name> [--no-open --host H --port N]`   → "boot": in web mode
 *     start a tiny HTTP server, print the real `dsh web: …?token=…` line, and
 *     write the plugin-equivalent `<agentDir>/ready.json`; in headless mode
 *     just write ready.json. Both stay alive until SIGTERM.
 *
 * Everything it writes lives under `DSH_HOME` / `AG_AGENT_DIR` from the
 * environment, so it never touches real state. Invocations are recorded in
 * `<agentDir>/fake-dsh-invocations.jsonl` for assertions.
 */
import fs from 'node:fs'
import path from 'node:path'
import http from 'node:http'
import crypto from 'node:crypto'

const args = process.argv.slice(2)
const env = process.env

function readJson(file) {
  try {
    return JSON.parse(fs.readFileSync(file, 'utf8'))
  } catch {
    return null
  }
}

function writeJson(file, value) {
  fs.mkdirSync(path.dirname(file), { recursive: true })
  fs.writeFileSync(file, `${JSON.stringify(value, null, 2)}\n`, { mode: 0o600 })
}

function profileDirOf(name) {
  if (!env.DSH_HOME) throw new Error('fake-dsh: DSH_HOME is required')
  return path.join(env.DSH_HOME, 'profiles', name)
}

/** Create/repair a profile manifest with a fixed bundle list. */
function writeProfile(name, bundles, dependencies = {}) {
  const dir = profileDirOf(name)
  fs.mkdirSync(dir, { recursive: true })
  writeJson(path.join(dir, 'package.json'), {
    name: `dsh-profile-${name}`,
    private: true,
    dependencies,
    dsh: { profile: { bundles } },
  })
  return dir
}

function readProfile(name) {
  return readJson(path.join(profileDirOf(name), 'package.json'))
}

function bundlesOf(manifest) {
  return manifest && manifest.dsh && manifest.dsh.profile && Array.isArray(manifest.dsh.profile.bundles)
    ? manifest.dsh.profile.bundles
    : []
}

function recordInvocation(record) {
  try {
    if (!env.AG_AGENT_DIR) return
    fs.mkdirSync(env.AG_AGENT_DIR, { recursive: true })
    fs.appendFileSync(path.join(env.AG_AGENT_DIR, 'fake-dsh-invocations.jsonl'), `${JSON.stringify(record)}\n`)
  } catch {
    /* ignore */
  }
}

// ---------------------------------------------------------------------------
// profile management commands
// ---------------------------------------------------------------------------
if (args[0] === 'plugin') {
  const profileIndex = args.indexOf('--profile')
  const name = profileIndex >= 0 ? args[profileIndex + 1] : 'ag'
  const command = args[profileIndex + 2]
  if (command === 'list') {
    if (!readProfile(name)) writeProfile(name, ['@deepseek-ai/dsh-base'])
    recordInvocation({ kind: 'plugin.list', profile: name })
    process.stdout.write(`dsh: initialized profile ${name} at ${profileDirOf(name)}\n`)
    process.exit(0)
  }
  if (command === 'add') {
    const dir = args[profileIndex + 3]
    const manifest = readJson(path.join(dir, 'package.json'))
    if (!manifest || !manifest.name) {
      process.stderr.write(`fake-dsh: ${dir} has no package.json name\n`)
      process.exit(1)
    }
    const current = readProfile(name) || { dsh: { profile: { bundles: ['@deepseek-ai/dsh-base'] } }, dependencies: {} }
    const bundles = bundlesOf(current)
    if (!bundles.includes(manifest.name)) bundles.push(manifest.name)
    const dependencies = { ...(current.dependencies || {}), [manifest.name]: `link:${dir}` }
    writeProfile(name, bundles, dependencies)
    recordInvocation({ kind: 'plugin.add', profile: name, bundle: manifest.name, dir })
    process.stdout.write(`dependencies:\n+ ${manifest.name} link:${dir}\n`)
    process.exit(0)
  }
  process.stderr.write(`fake-dsh: unsupported plugin args ${JSON.stringify(args)}\n`)
  process.exit(2)
}

if (args.includes('--from-default-profile')) {
  // `dsh <profile> --from-default-profile <template> --dump-config`
  const name = args[0]
  const template = args[args.indexOf('--from-default-profile') + 1]
  const bundles = ['@deepseek-ai/dsh-base']
  if (template === 'web') bundles.push('@deepseek-ai/dsh-web-app')
  fs.rmSync(profileDirOf(name), { recursive: true, force: true })
  writeProfile(name, bundles)
  recordInvocation({ kind: 'dump-config', profile: name, template })
  process.stdout.write(`# fake composed config for ${name} (template=${template})\n`)
  process.exit(0)
}

// ---------------------------------------------------------------------------
// boot mode
// ---------------------------------------------------------------------------
const profileIndex = args.indexOf('--profile')
if (profileIndex < 0) {
  process.stderr.write(`fake-dsh: unsupported args ${JSON.stringify(args)}\n`)
  process.exit(2)
}
const profile = args[profileIndex + 1]
const portIndex = args.indexOf('--port')
const web = portIndex >= 0
const wantedPort = web ? Number(args[portIndex + 1]) : null
const readyFile = env.AG_READY_FILE || (env.AG_AGENT_DIR ? path.join(env.AG_AGENT_DIR, 'ready.json') : null)
const sessionId = env.AG_SESSION_ID || `ag-fake-${process.pid}`

recordInvocation({ kind: 'boot', profile, web, port: wantedPort, pid: process.pid, args })

function writeReady() {
  if (!readyFile) return
  const record = {
    protocol: 1,
    plugin: 'fake-plugin',
    agentId: env.AG_AGENT_ID || 'a_fake',
    sessionId,
    resumed: Boolean(env.AG_SESSION_ID),
    pid: process.pid,
    ts: Date.now(),
  }
  try {
    fs.mkdirSync(path.dirname(readyFile), { recursive: true })
    const tmp = `${readyFile}.tmp-${process.pid}`
    fs.writeFileSync(tmp, `${JSON.stringify(record)}\n`, { mode: 0o600 })
    fs.renameSync(tmp, readyFile)
  } catch {
    /* ignore */
  }
}

let server = null
const shutdown = () => {
  try {
    fs.rmSync(readyFile, { force: true })
  } catch {
    /* ignore */
  }
  if (server) {
    server.close(() => process.exit(0))
    setTimeout(() => process.exit(0), 500)
  } else {
    process.exit(0)
  }
}
process.on('SIGTERM', shutdown)
process.on('SIGINT', shutdown)

if (web) {
  const token = crypto.randomBytes(32).toString('base64url') // 43 chars, like dsh web
  server = http.createServer((request, response) => {
    const url = new URL(request.url || '/', `http://${request.headers.host || '127.0.0.1'}`)
    if (url.pathname === '/' && url.searchParams.get('token')) {
      response.writeHead(303, {
        location: '/',
        'set-cookie': `dsh-auth-fake=${token}; Max-Age=2592000; Path=/; HttpOnly; SameSite=Strict`,
      })
      response.end()
      return
    }
    if (url.pathname === '/' && String(request.headers.cookie || '').includes('dsh-auth-fake=')) {
      response.writeHead(200, { 'content-type': 'text/html; charset=utf-8' })
      response.end('<!doctype html><html><body>fake dsh web</body></html>')
      return
    }
    response.writeHead(401, { 'content-type': 'text/plain' })
    response.end('unauthorized')
  })
  server.listen(wantedPort === 0 ? 0 : wantedPort, '127.0.0.1', () => {
    const actualPort = server.address().port
    process.stdout.write(`dsh web: http://127.0.0.1:${actualPort}/?token=${token}\n`)
    setTimeout(writeReady, 120)
  })
} else {
  setTimeout(writeReady, 120)
  setInterval(() => {}, 1000) // keep the fake Host alive like a real one
}
