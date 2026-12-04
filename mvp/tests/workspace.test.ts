// workspace 模块测试：临时 git 仓库上的 worktree / 读 / diff / 合并 / 删除。
// 不依赖网络，也不依赖全局 git 身份（initRepo 会补仓库级身份）。

import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { after, before, test } from 'node:test'
import { openStore, type Store } from '../platform/store.ts'
import {
  bindRepo,
  createWorktree,
  deleteWorktree,
  diff,
  disposeWorkspace,
  getRepo,
  getWorktree,
  initRepo,
  initWorkspace,
  isWorkspaceError,
  listRepos,
  listWorktrees,
  log,
  merge,
  readFile,
  readTree,
  search,
  type WorkspaceError,
  type WorkspaceRepo,
} from '../modules/workspace/index.ts'

let tmpRoot = ''
let workspaceRoot = ''
let store: Store

before(() => {
  tmpRoot = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-workspace-test-'))
  workspaceRoot = path.join(tmpRoot, 'workspaces')
  store = openStore(':memory:')
  initWorkspace(store, { rootDir: workspaceRoot })
})

after(() => {
  disposeWorkspace()
  store.close()
  fs.rmSync(tmpRoot, { recursive: true, force: true })
})

function runGit(cwd: string, args: string[]): string {
  return execFileSync('git', args, {
    cwd,
    encoding: 'utf8',
    stdio: ['ignore', 'pipe', 'pipe'],
  })
}

function writeFiles(root: string, files: Record<string, string>): void {
  for (const [relative, content] of Object.entries(files)) {
    const absolute = path.join(root, relative)
    fs.mkdirSync(path.dirname(absolute), { recursive: true })
    fs.writeFileSync(absolute, content)
  }
}

async function seedRepo(projectId: string, files: Record<string, string>): Promise<WorkspaceRepo> {
  const repo = await initRepo({ projectId })
  writeFiles(repo.path, files)
  runGit(repo.path, ['add', '-A'])
  runGit(repo.path, ['commit', '-qm', 'chore: seed'])
  return repo
}

async function expectCode(promise: Promise<unknown>, code: WorkspaceError['code']): Promise<WorkspaceError> {
  try {
    await promise
  } catch (error) {
    assert.ok(isWorkspaceError(error), `期望 WorkspaceError，实际：${String(error)}`)
    assert.equal(error.code, code, `期望错误码 ${code}，实际 ${error.code}：${error.message}`)
    return error
  }
  assert.fail(`期望抛出 ${code}，但调用成功了`)
}

test('initRepo / bindRepo：初始化、重复绑定与错误分支', async () => {
  const repo = await initRepo({ projectId: 'p1' })
  assert.ok(fs.existsSync(path.join(repo.path, '.git')))
  assert.equal(repo.projectId, 'p1')
  assert.equal(runGit(repo.path, ['rev-parse', '--abbrev-ref', 'HEAD']).trim(), 'main')

  assert.ok(getRepo('p1'))
  assert.equal(getRepo('p1')?.path, repo.path)
  assert.ok(listRepos().some((item) => item.projectId === 'p1'))

  // 重复绑定同一个仓库是幂等的。
  const rebound = await bindRepo({ projectId: 'p1', repoPath: repo.path })
  assert.equal(rebound.path, repo.path)
  assert.equal(rebound.createdAt, repo.createdAt)

  // 同一个仓库不能再绑到第二个项目。
  await expectCode(bindRepo({ projectId: 'p2', repoPath: repo.path }), 'REPO_ALREADY_BOUND')

  // 普通目录不是 git 仓库。
  const plain = path.join(tmpRoot, 'plain')
  fs.mkdirSync(plain, { recursive: true })
  await expectCode(bindRepo({ projectId: 'p3', repoPath: plain }), 'NOT_A_GIT_REPO')
  await expectCode(bindRepo({ projectId: 'p3', repoPath: path.join(tmpRoot, 'missing') }), 'VALIDATION_ERROR')

  // 不允许没有提交的仓库（建 worktree 需要 HEAD）。
  await expectCode(initRepo({ projectId: 'p4', initialCommit: false }), 'NO_COMMITS')
  const withCommit = await initRepo({ projectId: 'p4', initialCommit: true })
  assert.ok(runGit(withCommit.path, ['rev-parse', 'HEAD']).trim())
})

test('createWorktree：分支、目录隔离与列列表', async () => {
  const repo = await seedRepo('p5', {
    'README.md': '# p5\n',
    'src/a.ts': 'export const a = 1\n',
  })

  const worktree = await createWorktree({ projectId: 'p5', agentId: 'agent-1', branch: 'feat/alpha' })
  assert.ok(fs.existsSync(path.join(worktree.path, '.git')))
  assert.equal(worktree.branch, 'feat/alpha')
  assert.equal(worktree.agentId, 'agent-1')
  assert.equal(worktree.exists, true)
  assert.equal(runGit(worktree.path, ['rev-parse', '--abbrev-ref', 'HEAD']).trim(), 'feat/alpha')
  assert.equal(runGit(worktree.path, ['rev-parse', '--short', 'HEAD']).trim(), worktree.head)
  assert.equal(fs.readFileSync(path.join(worktree.path, 'src/a.ts'), 'utf8'), 'export const a = 1\n')

  // 在 worktree 里改并提交，主工作副本不受影响。
  fs.writeFileSync(path.join(worktree.path, 'src/a.ts'), 'export const a = 2\n')
  runGit(worktree.path, ['commit', '-qam', 'feat: a = 2'])
  assert.equal(fs.readFileSync(path.join(repo.path, 'src/a.ts'), 'utf8'), 'export const a = 1\n')

  const listed = await listWorktrees({ projectId: 'p5' })
  assert.equal(listed.length, 1)
  assert.equal(listed[0]?.id, worktree.id)
  assert.equal((await listWorktrees({ agentId: 'agent-1' })).length, 1)
  assert.equal((await listWorktrees({ projectId: 'p5', agentId: 'agent-2' })).length, 0)
  assert.equal((await listWorktrees({ projectId: 'unknown' })).length, 0)
  assert.equal((await getWorktree(worktree.id))?.branch, 'feat/alpha')
  assert.equal(await getWorktree('wt_missing'), undefined)

  // 同一分支不能再检出到第二个 worktree（这里显式给一个不同路径）。
  await expectCode(
    createWorktree({
      projectId: 'p5',
      agentId: 'agent-2',
      branch: 'feat/alpha',
      path: path.join(path.dirname(worktree.path), 'alpha-second'),
    }),
    'BRANCH_IN_USE',
  )

  await expectCode(
    createWorktree({ projectId: 'p5', agentId: 'agent-3', branch: 'bad branch name' }),
    'VALIDATION_ERROR',
  )
  await expectCode(
    createWorktree({ projectId: 'p5', agentId: 'agent-3', branch: 'feat/beta', base: 'no-such-ref' }),
    'INVALID_REF',
  )
  await expectCode(
    createWorktree({
      projectId: 'p5',
      agentId: 'agent-3',
      branch: 'feat/beta',
      path: path.join(tmpRoot, 'outside-worktree'),
    }),
    'VALIDATION_ERROR',
  )
  await expectCode(
    createWorktree({ projectId: 'not-bound', agentId: 'agent-3', branch: 'feat/beta' }),
    'REPO_NOT_BOUND',
  )
})

test('readTree / readFile / search / log：只读浏览', async () => {
  const repo = await seedRepo('p6', {
    'README.md': '# project six\nhello world\n',
    'src/a.ts': 'export const answer = 42\n',
    'src/util/b.ts': 'export function twice(n: number) { return n * 2 }\n',
    'data.bin': 'a\0b',
  })

  const rootTree = await readTree({ projectId: 'p6', depth: 1 })
  assert.equal(rootTree.ref, 'HEAD')
  assert.deepEqual(rootTree.entries.map((entry) => entry.name), ['src', 'README.md', 'data.bin'])
  assert.equal(rootTree.entries[0]?.type, 'dir')
  assert.equal(rootTree.entries[0]?.children, undefined)

  const fullTree = await readTree({ projectId: 'p6', depth: 3 })
  const src = fullTree.entries.find((entry) => entry.name === 'src')
  assert.ok(src?.children)
  assert.deepEqual(src.children?.map((entry) => entry.name), ['util', 'a.ts'])
  const util = src.children?.find((entry) => entry.name === 'util')
  assert.deepEqual(util?.children?.map((entry) => entry.name), ['b.ts'])

  const srcTree = await readTree({ projectId: 'p6', path: 'src' })
  assert.equal(srcTree.path, 'src')
  assert.deepEqual(srcTree.entries.map((entry) => entry.name), ['util', 'a.ts'])
  const fileEntry = fullTree.entries.find((entry) => entry.name === 'README.md')
  assert.equal(typeof fileEntry?.size, 'number')

  await expectCode(readTree({ projectId: 'p6', path: 'no/such/dir' }), 'PATH_NOT_FOUND')

  const file = await readFile({ projectId: 'p6', path: 'README.md' })
  assert.equal(file.content, '# project six\nhello world\n')
  assert.equal(file.totalLines, 3)
  assert.equal(file.binary, false)

  const ranged = await readFile({ projectId: 'p6', path: 'README.md', startLine: 2, endLine: 2 })
  assert.equal(ranged.content, 'hello world')
  assert.equal(ranged.lineStart, 2)
  assert.equal(ranged.lineEnd, 2)

  const binary = await readFile({ projectId: 'p6', path: 'data.bin' })
  assert.equal(binary.binary, true)
  assert.equal(binary.content, '')

  // workingTree 能看到未提交改动，HEAD 看不到。
  fs.writeFileSync(path.join(repo.path, 'README.md'), 'local edit\n')
  assert.equal((await readFile({ projectId: 'p6', path: 'README.md', workingTree: true })).content, 'local edit\n')
  assert.equal((await readFile({ projectId: 'p6', path: 'README.md' })).content, '# project six\nhello world\n')
  runGit(repo.path, ['checkout', '--', 'README.md'])

  // 符号链接不能把读取带出工作区。
  const outsideSecret = path.join(tmpRoot, 'outside-secret.txt')
  fs.writeFileSync(outsideSecret, 'secret\n')
  fs.symlinkSync(outsideSecret, path.join(repo.path, 'escape.txt'))
  await expectCode(readFile({ projectId: 'p6', path: 'escape.txt', workingTree: true }), 'VALIDATION_ERROR')
  fs.rmSync(path.join(repo.path, 'escape.txt'))

  await expectCode(readFile({ projectId: 'p6', path: '../secret.txt' }), 'VALIDATION_ERROR')
  await expectCode(readFile({ projectId: 'p6', path: '/etc/passwd' }), 'VALIDATION_ERROR')
  await expectCode(readFile({ projectId: 'p6', path: 'src' }), 'NOT_A_FILE')
  await expectCode(readFile({ projectId: 'p6', path: 'missing.txt' }), 'FILE_NOT_FOUND')

  const found = await search({ projectId: 'p6', query: 'hello' })
  assert.equal(found.total, 1)
  assert.deepEqual(found.matches, [{ path: 'README.md', line: 2, text: 'hello world' }])
  assert.equal((await search({ projectId: 'p6', query: 'HELLO' })).total, 1)

  const scoped = await search({ projectId: 'p6', query: 'twice', glob: '*.ts' })
  assert.equal(scoped.total, 1)
  assert.equal(scoped.matches[0]?.path, 'src/util/b.ts')
  assert.equal((await search({ projectId: 'p6', query: 'twenty', glob: '*.ts' })).total, 0)
  // 默认按字面量：`4.` 不会命中 `42`；开正则才会。
  assert.equal((await search({ projectId: 'p6', query: 'answer = 4.' })).total, 0)
  assert.equal((await search({ projectId: 'p6', query: 'answer = 4.', regex: true })).total, 1)
  assert.equal((await search({ projectId: 'p6', query: 'hello', ref: 'HEAD' })).total, 1)

  const history = await log({ projectId: 'p6', limit: 1 })
  assert.equal(history.commits.length, 1)
  assert.equal(history.truncated, true)
  assert.equal(history.commits[0]?.subject, 'chore: seed')
  assert.equal(history.commits[0]?.author, 'Agent Groups')

  const emptyHistory = await log({ projectId: 'p6', branch: 'main', limit: 10 })
  assert.equal(emptyHistory.truncated, false)
  assert.equal(emptyHistory.commits.length, 2)
})

test('diff：文件状态、行数与 patch', async () => {
  const repo = await seedRepo('p7', {
    'a.txt': 'one\ntwo\n',
    'b.txt': 'remove me\n',
  })
  const worktree = await createWorktree({ projectId: 'p7', agentId: 'agent-1', branch: 'feat/diff' })
  fs.writeFileSync(path.join(worktree.path, 'a.txt'), 'one\nTWO\n')
  fs.writeFileSync(path.join(worktree.path, 'new.txt'), 'fresh\n')
  fs.rmSync(path.join(worktree.path, 'b.txt'))
  runGit(worktree.path, ['add', '-A'])
  runGit(worktree.path, ['commit', '-qm', 'feat: diff sample'])

  const result = await diff({ projectId: 'p7', base: 'main', head: 'feat/diff' })
  assert.equal(result.base, 'main')
  assert.equal(result.head, 'feat/diff')
  assert.equal(result.truncated, false)

  const byPath = new Map(result.files.map((file) => [file.path, file]))
  assert.equal(byPath.get('a.txt')?.status, 'modified')
  assert.equal(byPath.get('a.txt')?.additions, 1)
  assert.equal(byPath.get('a.txt')?.deletions, 1)
  assert.equal(byPath.get('new.txt')?.status, 'added')
  assert.equal(byPath.get('new.txt')?.additions, 1)
  assert.equal(byPath.get('b.txt')?.status, 'deleted')
  assert.equal(byPath.get('b.txt')?.deletions, 1)

  assert.match(result.patch, /-two/)
  assert.match(result.patch, /\+TWO/)
  assert.match(result.patch, /\+fresh/)
  assert.match(result.stat, /3 files changed/)

  await expectCode(diff({ projectId: 'p7', base: 'main', head: 'no-such-branch' }), 'INVALID_REF')
  assert.equal((await log({ projectId: 'p7', branch: 'feat/diff', limit: 1 })).commits[0]?.subject, 'feat: diff sample')
})

test('merge：快进到合并成功、up-to-date、脏仓库与目标分支校验', async () => {
  const repo = await seedRepo('p8', { 'base.txt': 'base\n' })
  const worktree = await createWorktree({ projectId: 'p8', agentId: 'agent-1', branch: 'feat/one' })
  fs.writeFileSync(path.join(worktree.path, 'feature.txt'), 'feature\n')
  runGit(worktree.path, ['add', '-A'])
  runGit(worktree.path, ['commit', '-qm', 'feat: add feature'])

  const merged = await merge({ projectId: 'p8', from: 'feat/one', into: 'main' })
  assert.equal(merged.ok, true)
  assert.equal(merged.upToDate, false)
  assert.ok(merged.commit)
  assert.equal(merged.conflictFiles.length, 0)
  assert.equal(runGit(repo.path, ['rev-parse', '--abbrev-ref', 'HEAD']).trim(), 'main')
  assert.equal(fs.readFileSync(path.join(repo.path, 'feature.txt'), 'utf8'), 'feature\n')

  const again = await merge({ projectId: 'p8', from: 'feat/one', into: 'main' })
  assert.equal(again.ok, true)
  assert.equal(again.upToDate, true)

  // 第二个人改另一块，合并也成功。
  const second = await createWorktree({ projectId: 'p8', agentId: 'agent-2', branch: 'feat/two' })
  fs.writeFileSync(path.join(second.path, 'second.txt'), 'second\n')
  runGit(second.path, ['add', '-A'])
  runGit(second.path, ['commit', '-qm', 'feat: add second'])
  assert.equal((await merge({ projectId: 'p8', from: 'feat/two', into: 'main' })).ok, true)

  // 主工作副本脏时拒绝合并，并且不切分支。
  fs.writeFileSync(path.join(repo.path, 'dirty.txt'), 'dirty\n')
  await expectCode(merge({ projectId: 'p8', from: 'feat/one', into: 'main' }), 'REPO_DIRTY')
  fs.rmSync(path.join(repo.path, 'dirty.txt'))

  await expectCode(merge({ projectId: 'p8', from: 'feat/one', into: 'no-such-into' }), 'BRANCH_NOT_FOUND')
  await expectCode(merge({ projectId: 'p8', from: 'main', into: 'main' }), 'VALIDATION_ERROR')
  await expectCode(merge({ projectId: 'p8', from: 'no-such-from', into: 'main' }), 'INVALID_REF')
})

test('merge：冲突返回冲突文件，默认 abort 不自动解', async () => {
  const repo = await seedRepo('p9', { 'conflict.txt': 'base\n' })
  const worktree = await createWorktree({ projectId: 'p9', agentId: 'agent-1', branch: 'feat/conflict' })
  fs.writeFileSync(path.join(worktree.path, 'conflict.txt'), 'branch side\n')
  runGit(worktree.path, ['commit', '-qam', 'feat: branch side'])
  fs.writeFileSync(path.join(repo.path, 'conflict.txt'), 'main side\n')
  runGit(repo.path, ['commit', '-qam', 'chore: main side'])

  const conflicted = await merge({ projectId: 'p9', from: 'feat/conflict', into: 'main' })
  assert.equal(conflicted.ok, false)
  assert.deepEqual(conflicted.conflictFiles, ['conflict.txt'])
  assert.equal(conflicted.aborted, true)
  assert.equal(fs.readFileSync(path.join(repo.path, 'conflict.txt'), 'utf8'), 'main side\n')
  assert.equal(runGit(repo.path, ['status', '--porcelain']), '')
  assert.throws(() => runGit(repo.path, ['rev-parse', '--verify', 'MERGE_HEAD']))

  // 要求留在冲突现场时不 abort：MERGE_HEAD 存在，人工处理后 abort 收尾。
  const kept = await merge({ projectId: 'p9', from: 'feat/conflict', into: 'main', abortOnConflict: false })
  assert.equal(kept.ok, false)
  assert.deepEqual(kept.conflictFiles, ['conflict.txt'])
  assert.equal(kept.aborted, false)
  assert.ok(runGit(repo.path, ['rev-parse', '--verify', 'MERGE_HEAD']).trim())
  runGit(repo.path, ['merge', '--abort'])
  assert.equal(runGit(repo.path, ['status', '--porcelain']), '')
})

test('deleteWorktree：按 id / 项目+路径删除，分支可选保留', async () => {
  const repo = await seedRepo('p10', { 'base.txt': 'base\n' })

  const first = await createWorktree({ projectId: 'p10', agentId: 'agent-1', branch: 'feat/delete-me' })
  const firstDeleted = await deleteWorktree({ worktreeId: first.id })
  assert.equal(firstDeleted.branchDeleted, false)
  assert.equal(fs.existsSync(first.path), false)
  assert.deepEqual(firstDeleted.warnings, [])
  assert.equal((await listWorktrees({ projectId: 'p10' })).length, 0)
  // 默认保留分支，等 leader 合并。
  assert.ok(runGit(repo.path, ['rev-parse', '--verify', 'feat/delete-me']).trim())
  assert.equal(runGit(repo.path, ['worktree', 'list']).includes(first.path), false)

  const second = await createWorktree({ projectId: 'p10', agentId: 'agent-2', branch: 'feat/delete-both' })
  const secondDeleted = await deleteWorktree({ projectId: 'p10', path: second.path, deleteBranch: true })
  assert.equal(secondDeleted.branchDeleted, true)
  assert.equal(fs.existsSync(second.path), false)
  assert.throws(() => runGit(repo.path, ['rev-parse', '--verify', 'feat/delete-both']))

  await expectCode(deleteWorktree({ worktreeId: 'wt_missing' }), 'WORKTREE_NOT_FOUND')
  await expectCode(deleteWorktree({ projectId: 'p10', path: path.join(tmpRoot, 'nowhere') }), 'WORKTREE_NOT_FOUND')
})
