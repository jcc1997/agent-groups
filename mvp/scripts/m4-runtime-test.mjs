// M4 运行与验证验收（无模型）：仓库只读/合并 + 容器构建/执行/日志/清理。
import { spawn, execFileSync } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'

const root = path.resolve(import.meta.dirname, '..')
const home = fs.mkdtempSync(path.join(os.homedir(), '.ag-m4-'))
const port = 5600 + Math.floor(Math.random() * 100)
const base = `http://127.0.0.1:${port}`
const env = { ...process.env, AG_HOME: home, AG_PORT: String(port), AG_NO_SPAWN: '1' }
const checks = []
function check(name, ok, detail = '') {
  checks.push({ name, ok, detail })
  console.log(`[check] ${ok ? 'PASS' : 'FAIL'} ${name}${detail ? ' :: ' + detail : ''}`)
}
const child = spawn(process.execPath, ['hub/main.ts'], { cwd: root, env, stdio: ['ignore', 'ignore', 'pipe'] })
child.stderr.on('data', (c) => process.stderr.write(c))

async function waitHealth(timeoutMs = 10000) {
  const deadline = Date.now() + timeoutMs
  while (Date.now() < deadline) {
    try { const r = await fetch(base + '/api/health'); if (r.ok) return true } catch {}
    await new Promise((r) => setTimeout(r, 150))
  }
  return false
}
async function api(method, p, body) {
  const res = await fetch(base + p, { method, headers: { 'content-type': 'application/json' }, body: body ? JSON.stringify(body) : undefined })
  return { status: res.status, json: await res.json() }
}
async function tool(agentId, name, args = {}) {
  return api('POST', '/api/debug/tool', { agentId, tool: name, args })
}

let exitCode = 0
let containerId = null
try {
  check('hub 启动', await waitHealth())
  const project = await api('POST', '/api/projects', { name: '运行验证' })
  check('建项目', project.status === 201)
  const projectId = project.json.project.id
  const repoPath = project.json.repoPath
  check('仓库初始化', !!repoPath && fs.existsSync(path.join(repoPath, '.git')))

  fs.writeFileSync(path.join(repoPath, 'README.md'), '# 运行验证\nhello from m4\n')
  fs.writeFileSync(path.join(repoPath, 'Dockerfile'), 'FROM alpine:latest\nWORKDIR /workspace\nCMD ["sleep", "3600"]\n')
  execFileSync('git', ['add', '.'], { cwd: repoPath })
  execFileSync('git', ['-c', 'user.email=ag@test', '-c', 'user.name=ag', 'commit', '-m', 'm4 test files'], { cwd: repoPath })

  const leader = await api('POST', '/api/agents', { name: 'ada', role: 'leader' })
  check('建 leader 记录', leader.status === 201)
  const leaderId = leader.json.agent.id

  const tree = await tool(leaderId, 'repo_tree', { projectId, path: '.', depth: 2 })
  check('repo_tree 能看目录', tree.status === 200 && JSON.stringify(tree.json).includes('README.md'), JSON.stringify(tree.json).slice(0, 100))
  const read = await tool(leaderId, 'repo_read', { projectId, path: 'README.md' })
  check('repo_read 能读文件', read.status === 200 && JSON.stringify(read.json).includes('hello from m4'))
  const search = await tool(leaderId, 'repo_search', { projectId, query: 'hello from m4' })
  check('repo_search 能搜到内容', search.status === 200 && JSON.stringify(search.json).includes('README.md'))
  const log = await tool(leaderId, 'repo_log', { projectId, limit: 5 })
  check('repo_log 能看历史', log.status === 200 && JSON.stringify(log.json).includes('m4 test files'))

  // 分支 + 合并
  execFileSync('git', ['checkout', '-b', 'feature/test'], { cwd: repoPath })
  fs.writeFileSync(path.join(repoPath, 'CHANGELOG.md'), '- m4 change\n')
  execFileSync('git', ['add', '.'], { cwd: repoPath })
  execFileSync('git', ['-c', 'user.email=ag@test', '-c', 'user.name=ag', 'commit', '-m', 'feature change'], { cwd: repoPath })
  execFileSync('git', ['checkout', 'main'], { cwd: repoPath })
  const diff = await tool(leaderId, 'repo_diff', { projectId, base: 'main', head: 'feature/test' })
  check('repo_diff 能看分支差异', diff.status === 200 && JSON.stringify(diff.json).includes('CHANGELOG.md'))
  const merge = await tool(leaderId, 'repo_merge', { projectId, from: 'feature/test', into: 'main', message: 'merge feature' })
  check('repo_merge 合并成功', merge.status === 200 && (merge.json.result?.ok !== false), JSON.stringify(merge.json).slice(0, 120))
  check('合并后文件在 main 上', fs.existsSync(path.join(repoPath, 'CHANGELOG.md')))

  // 容器
  const image = await tool(leaderId, 'image_build', { projectId, tag: 'm4-test' })
  check('image_build 构建成功', image.status === 200 && !!image.json.result?.id, JSON.stringify(image.json).slice(0, 120))
  if (image.status !== 200) throw new Error('镜像构建失败，后续容器用例跳过')
  const container = await tool(leaderId, 'container_create', {
    projectId,
    image: image.json.result.id,
    mode: 'mount',
    mounts: [{ source: repoPath, target: '/workspace' }],
    command: ['sleep', '3600'],
  })
  containerId = container.json.result?.id ?? container.json.result?.containerId
  check('container_create 成功', container.status === 200 && !!containerId, JSON.stringify(container.json).slice(0, 160))
  if (containerId) {
    const exec = await tool(leaderId, 'container_exec', { containerId, command: 'cat /workspace/README.md' })
    check('container_exec 能读挂载文件', exec.status === 200 && JSON.stringify(exec.json).includes('hello from m4'), JSON.stringify(exec.json).slice(0, 120))
    const logs = await tool(leaderId, 'container_logs', { containerId, tail: 20 })
    check('container_logs 可用', logs.status === 200)
    const list = await tool(leaderId, 'container_list', { projectId })
    check('container_list 能看到容器', list.status === 200 && JSON.stringify(list.json).includes(containerId))
    const stop = await tool(leaderId, 'container_stop', { containerId })
    check('container_stop 成功', stop.status === 200)
    const remove = await tool(leaderId, 'container_remove', { containerId })
    check('container_remove 成功', remove.status === 200)
    containerId = null
  }

  // niuma 也能用容器
  const spawnRes = await tool(leaderId, 'worker_spawn', { name: '小周' })
  const niumaId = spawnRes.json.result?.agent?.id
  check('niuma 创建成功', !!niumaId)
  if (niumaId) {
    const niumaExec = await tool(niumaId, 'container_create', {
      projectId,
      image: image.json.result.id,
      mode: 'mount',
      mounts: [{ source: repoPath, target: '/workspace' }],
      command: ['sleep', '3600'],
    })
    check('niuma 能创建容器', niumaExec.status === 200, JSON.stringify(niumaExec.json).slice(0, 120))
    const niumaContainer = niumaExec.json.result?.id ?? niumaExec.json.result?.containerId
    if (niumaContainer) {
      await tool(niumaId, 'container_remove', { containerId: niumaContainer })
    }
  }
} catch (e) {
  console.error(e)
  exitCode = 1
} finally {
  child.kill('SIGTERM')
  await new Promise((r) => child.once('exit', r))
  if (containerId) { try { execFileSync('docker', ['rm', '-f', containerId], { stdio: 'ignore' }) } catch {} }
  fs.rmSync(home, { recursive: true, force: true })
}
const failed = checks.filter((c) => !c.ok)
console.log(`\nRESULT: ${failed.length === 0 ? 'PASS' : 'FAIL'} (${checks.length - failed.length}/${checks.length})`)
process.exit(failed.length === 0 ? exitCode : 1)
