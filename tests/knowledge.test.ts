// 知识库最小实现测试：一记忆一文件、git 提交、supersede、索引/读取/搜索、注入包预算。
//
// 运行：bash scripts/run-node.sh --test tests/knowledge.test.ts
import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { afterEach, beforeEach, describe, it } from 'node:test'
import { openStore, type Store } from '../platform/store.ts'
import type { Project } from '../platform/contracts.ts'
import {
  KB_INJECTION_BUDGET_BYTES,
  KnowledgeError,
  claimRequirement,
  createProject,
  createRequirement,
  createTask,
  disposeKnowledge,
  disposeWork,
  initKnowledge,
  initWork,
  kbContext,
  kbIndex,
  kbRead,
  kbSearch,
  knowledgeDirFor,
  memoryCapture,
  updateTaskStatus,
  type MemoryKind,
} from '../modules/work/index.ts'

let store: Store
let tmpDir: string
let knowledgeRoot: string
let project: Project

beforeEach(() => {
  store = openStore(':memory:')
  initWork(store)
  tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-kb-'))
  knowledgeRoot = path.join(tmpDir, 'knowledge')
  initKnowledge(store, { rootDir: knowledgeRoot })
  project = createProject({ name: '知识库项目', description: '最小知识库实现测试' })
})

afterEach(() => {
  disposeKnowledge()
  disposeWork()
  try {
    store.close()
  } catch {
    // 已关闭
  }
  fs.rmSync(tmpDir, { recursive: true, force: true })
})

function projectDir(projectId = project.id): string {
  return knowledgeDirFor(projectId)
}

function git(args: string[], cwd = projectDir()): string {
  const result = spawnSync('git', args, { cwd, encoding: 'utf8' })
  assert.equal(result.status, 0, `git ${args.join(' ')} 失败：${result.stderr || result.stdout}`)
  return result.stdout.trim()
}

function expectKnowledgeError(fn: () => unknown, code: KnowledgeError['code']): KnowledgeError {
  try {
    fn()
  } catch (error) {
    assert.ok(error instanceof KnowledgeError, `期望 KnowledgeError，实际：${String(error)}`)
    assert.equal(error.code, code)
    return error
  }
  assert.fail(`期望抛出 ${code}，但没有抛错`)
}

function capture(text: string, extra: { kind?: MemoryKind; scope?: string; supersedes?: string; refs?: string[] } = {}) {
  return memoryCapture({
    projectId: project.id,
    agentId: 'ag_ada',
    text,
    kind: extra.kind ?? 'decision',
    scope: extra.scope ?? project.id,
    refs: extra.refs,
    supersedes: extra.supersedes,
  })
}

describe('knowledge 模块', () => {
  it('initKnowledge 懒初始化；首次 memoryCapture 建目录、git 仓库并提交', () => {
    // 只绑定根目录，不碰磁盘
    assert.equal(fs.existsSync(projectDir()), false, 'initKnowledge 不应提前创建项目目录')

    const text = '搜索先用 grep，不建索引：项目规模下毫秒级够用。'
    const captured = capture(text)

    assert.match(captured.id, /^m-[0-9a-f]{8}$/)
    assert.match(captured.path, /^memory\/.+\.md$/)
    assert.ok(captured.path.includes(captured.id), '文件名应包含可读 id')
    assert.match(captured.commit, /^[0-9a-f]{40}$/)

    // 目录结构
    for (const sub of ['memory', 'notes', 'maps']) {
      assert.ok(fs.statSync(path.join(projectDir(), sub)).isDirectory(), `${sub}/ 应存在`)
    }

    // git：一个 commit、工作区干净、作者是 agent
    assert.equal(git(['rev-list', '--count', 'HEAD']), '1')
    assert.equal(git(['rev-parse', '--is-inside-work-tree']), 'true')
    assert.equal(git(['status', '--porcelain']), '')
    assert.equal(git(['log', '-1', '--format=%an <%ae>']), 'ag_ada <ag_ada@agent-groups.local>')
    assert.match(git(['log', '-1', '--format=%s']), /^write\(memory_capture\):/)
    assert.ok(git(['-c', 'core.quotePath=false', 'ls-files']).split('\n').includes(captured.path))

    // frontmatter 字段齐全
    const raw = fs.readFileSync(path.join(projectDir(), captured.path), 'utf8')
    assert.match(raw, /^---\n/)
    for (const key of ['id', 'title', 'kind', 'scope', 'agent', 'created_at', 'refs', 'supersedes', 'status']) {
      assert.match(raw, new RegExp(`^${key}:`, 'm'), `缺少 frontmatter 字段 ${key}`)
    }
    assert.match(raw, /^status: active$/m)
    assert.match(raw, /^refs: \[\]$/m)
    assert.match(raw, /^supersedes: -$/m)
    assert.match(raw, /^agent: ag_ada$/m)
    assert.ok(raw.includes(text), '正文应保留原文')
  })

  it('再次 capture 产生第二个 commit，且不改旧文件', () => {
    const first = capture('口径一：金额统一用分。', { kind: 'constraint' })
    const firstRaw = fs.readFileSync(path.join(projectDir(), first.path), 'utf8')

    const second = capture('口径二：时间统一用 UTC 存储。', { kind: 'constraint' })
    assert.notEqual(second.id, first.id)
    assert.notEqual(second.path, first.path)
    assert.notEqual(second.commit, first.commit)

    assert.equal(git(['rev-list', '--count', 'HEAD']), '2')
    assert.equal(git(['rev-parse', 'HEAD~1']), first.commit)

    const subjects = git(['log', '--format=%s']).split('\n')
    assert.equal(subjects.length, 2)
    assert.ok(subjects.every((line) => line.startsWith('write(memory_capture):')))

    // 旧文件未被重写
    assert.equal(fs.readFileSync(path.join(projectDir(), first.path), 'utf8'), firstRaw)
    assert.equal(git(['status', '--porcelain']), '')
  })

  it('supersede：旧文件 status=superseded 仍在，新文件引用旧 id，同一个 commit', () => {
    const old = capture('旧结论：搜索必须用向量库。', { kind: 'decision' })
    const oldPath = path.join(projectDir(), old.path)
    assert.ok(fs.existsSync(oldPath))

    const replacement = capture('新结论：搜索先用 grep，不建索引。', {
      kind: 'decision',
      supersedes: old.id,
    })
    assert.notEqual(replacement.id, old.id)

    // 旧文件保留，只改 status
    assert.ok(fs.existsSync(oldPath), 'supersede 不允许删除旧文件')
    const oldRaw = fs.readFileSync(oldPath, 'utf8')
    assert.match(oldRaw, /^status: superseded$/m)
    assert.ok(oldRaw.includes('旧结论：搜索必须用向量库。'), '旧正文不能被改掉')

    // 新文件引用旧 id
    const newRaw = fs.readFileSync(path.join(projectDir(), replacement.path), 'utf8')
    assert.match(newRaw, new RegExp(`^supersedes: ${old.id}$`, 'm'))
    assert.match(newRaw, /^status: active$/m)

    // 索引能看到两条，状态不同
    const entries = kbIndex(project.id)
    assert.equal(entries.find((entry) => entry.id === old.id)?.status, 'superseded')
    assert.equal(entries.find((entry) => entry.id === replacement.id)?.status, 'active')

    // 新旧文件同一个 commit：首次提交 + 取代提交 = 2 个 commit，工作区干净
    assert.equal(git(['rev-list', '--count', 'HEAD']), '2')
    assert.equal(git(['status', '--porcelain']), '')
    const latestFiles = git(['-c', 'core.quotePath=false', 'show', '--name-only', '--pretty=format:', 'HEAD'])
      .split('\n')
      .filter(Boolean)
      .sort()
    assert.deepEqual(latestFiles, [old.path, replacement.path].sort(), '旧文件与新文件应在同一个 commit 里')

    // 旧记忆仍可读（默认读可查）
    const read = kbRead(project.id, old.id)
    assert.equal(read.status, 'superseded')
    assert.ok(read.content.includes('旧结论：搜索必须用向量库。'))
  })

  it('kbIndex / kbRead / kbSearch：列表、按 id 读、按行范围读、文件名+内容搜索', () => {
    const priority = capture('优先级口径："付费加急" 排最前，同档按提交时间。', {
      kind: 'decision',
      refs: ['mtg-20261124-评审会'],
    })
    const closing = capture('e2e 通过之后需求才允许关闭，未通过不得关单。', { kind: 'fact' })

    // kbIndex
    const entries = kbIndex(project.id)
    assert.equal(entries.length, 2)
    for (const entry of entries) {
      assert.ok(entry.id && entry.title && entry.kind && entry.scope && entry.status)
      assert.ok(entry.path.startsWith('memory/'))
      assert.ok(entry.summary.length > 0)
      assert.equal(entry.type, 'memory')
      assert.ok(entry.createdAt)
    }
    const priorityEntry = entries.find((entry) => entry.id === priority.id)
    assert.equal(priorityEntry?.kind, 'decision')
    assert.match(priorityEntry?.title ?? '', /优先级/)

    // kbRead：全文 + 行范围
    const read = kbRead(project.id, priority.id)
    assert.equal(read.id, priority.id)
    assert.equal(read.status, 'active')
    assert.equal(read.frontmatter['id'], priority.id)
    assert.ok(read.totalLines > 10)
    assert.equal(read.truncated, false)
    assert.ok(read.content.includes('"付费加急"'))
    assert.ok(read.content.includes('status: active'))

    const ranged = kbRead(project.id, priority.id, '1-3')
    assert.deepEqual(ranged.range, { start: 1, end: 3 })
    assert.equal(ranged.content.split('\n').length, 3)
    assert.equal(ranged.truncated, false)

    const bodyRange = kbRead(project.id, priority.id, { start: read.totalLines, end: read.totalLines })
    assert.ok(bodyRange.content.includes('付费加急'))

    // kbSearch：内容、id（文件名）、kind 过滤、limit
    const byContent = kbSearch(project.id, '优先级')
    assert.equal(byContent.total, 1)
    assert.equal(byContent.results[0]?.id, priority.id)
    assert.match(byContent.results[0]?.snippet ?? '', /优先级/)

    const byId = kbSearch(project.id, priority.id)
    assert.ok(byId.total >= 1)
    assert.equal(byId.results[0]?.id, priority.id)

    assert.equal(kbSearch(project.id, '关闭', { kind: 'fact' }).results[0]?.id, closing.id)
    assert.equal(kbSearch(project.id, '关闭', { kind: 'decision' }).total, 0)
    assert.equal(kbSearch(project.id, '存在', { kind: 'note' }).total, 0)

    const limited = kbSearch(project.id, '.md', { limit: 1 })
    assert.equal(limited.total, 2)
    assert.equal(limited.results.length, 1)

    assert.equal(kbSearch(project.id, '不存在的关键词').total, 0)

    // 错误：找不到 / 参数非法 / 路径穿越
    expectKnowledgeError(() => kbRead(project.id, 'm-deadbeef'), 'KB_NOT_FOUND')
    expectKnowledgeError(() => kbRead(project.id, priority.id, '0-3'), 'INVALID_ARG')
    expectKnowledgeError(() => kbRead(project.id, priority.id, '3-1'), 'INVALID_ARG')
    expectKnowledgeError(() => kbRead(project.id, '../etc/passwd'), 'INVALID_ARG')
    expectKnowledgeError(() => kbRead(project.id, '..'), 'INVALID_ARG')
    expectKnowledgeError(() => kbRead('../project', priority.id), 'INVALID_ARG')
    expectKnowledgeError(() => kbSearch(project.id, '  '), 'INVALID_ARG')
    expectKnowledgeError(() => kbSearch(project.id, 'x', { limit: 0 }), 'INVALID_ARG')
  })

  it('kbContext：包含 openTasks / 最近记忆；超过 8KB 时裁剪并标 truncated', () => {
    const requirement = createRequirement({
      projectId: project.id,
      ownerAgentId: 'ag_ada',
      title: '加搜索',
      goal: '能按关键词搜知识库',
      acceptance: 'e2e 覆盖搜索与读取',
    })
    const taskA = createTask({ requirementId: requirement.id, title: '写索引' })
    const taskB = createTask({
      requirementId: requirement.id,
      title: '补搜索',
      assigneeAgentId: 'ag_niuma1',
    })
    const taskDone = createTask({ requirementId: requirement.id, title: '已完成任务' })
    updateTaskStatus(taskA.id, 'in_progress')
    updateTaskStatus(taskDone.id, 'done')

    const first = capture('搜索先用 grep，不做索引。', { kind: 'decision', scope: requirement.id })
    const second = capture('金额统一用分。', { kind: 'constraint', scope: requirement.id })

    const pkg = kbContext(project.id, requirement.id)
    assert.equal(pkg.version, 1)
    assert.equal(pkg.status, 'ready')
    assert.deepEqual(pkg.scope, { projectId: project.id, requirementId: requirement.id })
    assert.equal(pkg.budgetBytes, KB_INJECTION_BUDGET_BYTES)
    assert.equal(pkg.truncated, false)
    assert.ok(pkg.sizeBytes > 0 && pkg.sizeBytes <= KB_INJECTION_BUDGET_BYTES)

    // 未完成任务：todo + in_progress，done 不算，最多 10 条
    assert.deepEqual(
      pkg.openTasks.map((task) => task.id),
      [taskA.id, taskB.id],
    )
    assert.equal(pkg.openTasks[1]?.assigneeAgentId, 'ag_niuma1')
    assert.ok(!pkg.openTasks.some((task) => task.id === taskDone.id))

    // 最近记忆与 MEMORY.md 索引
    assert.equal(pkg.recentMemories.length, 2)
    assert.deepEqual(
      new Set(pkg.recentMemories.map((memory) => memory.id)),
      new Set([first.id, second.id]),
    )
    assert.ok(pkg.recentMemories.every((memory) => memory.text.length > 0))
    assert.ok(pkg.memoryIndex.includes(first.id))
    assert.ok(pkg.memoryIndex.includes(second.id))
    assert.ok(Buffer.byteLength(pkg.memoryIndex, 'utf8') <= 2 * 1024)
    assert.equal(pkg.requirementReadme, null)

    // 不传 requirementId：只要项目级内容
    const projectOnly = kbContext(project.id)
    assert.deepEqual(projectOnly.scope, { projectId: project.id })
    assert.deepEqual(projectOnly.openTasks, [])
    assert.equal(projectOnly.requirementReadme, null)

    // 认领需求会带真实注入包
    const claimed = claimRequirement(requirement.id, 'ag_ada')
    assert.equal(claimed.injectionPackage.status, 'ready')
    assert.equal(claimed.injectionPackage.openTasks.length, 2)

    // 需求 README + 大量长记忆把注入包顶到 8KB 以上
    const reqDir = path.join(projectDir(), 'requirements', requirement.id)
    fs.mkdirSync(reqDir, { recursive: true })
    fs.writeFileSync(
      path.join(reqDir, 'README.md'),
      `# ${requirement.title}\n\n验收口径：${'每个搜索入口都要有 e2e。'.repeat(400)}\n`,
      'utf8',
    )
    for (let index = 0; index < 8; index += 1) {
      capture(`长记忆 ${index}：${'决策细节与边界条件。'.repeat(60)}`, {
        kind: 'fact',
        scope: requirement.id,
      })
    }

    const oversized = kbContext(project.id, requirement.id)
    assert.equal(oversized.truncated, true, '总大小超 8KB 应标记 truncated')
    assert.ok(oversized.sizeBytes <= oversized.budgetBytes)
    assert.ok(
      Buffer.byteLength(JSON.stringify(oversized), 'utf8') <= oversized.budgetBytes,
      '序列化后的注入包也不能超过 8KB',
    )
    assert.ok(oversized.memoryIndex.length > 0, '高优先级内容（MEMORY.md）应优先保留')
  })

  it('默认根目录是 <AG_HOME>/knowledge/<projectId>', () => {
    const previous = process.env.AG_HOME
    const home = path.join(tmpDir, 'ag-home')
    process.env.AG_HOME = home
    try {
      initKnowledge(store)
      const other = createProject({ name: '默认根项目' })
      const captured = memoryCapture({
        projectId: other.id,
        agentId: 'ag_ada',
        text: '默认根目录也要落盘。',
        kind: 'fact',
        scope: 'project',
      })
      const expected = path.join(home, 'knowledge', other.id)
      assert.equal(knowledgeDirFor(other.id), expected)
      assert.ok(fs.existsSync(path.join(expected, captured.path)))
      assert.equal(git(['rev-list', '--count', 'HEAD'], expected), '1')
    } finally {
      if (previous === undefined) delete process.env.AG_HOME
      else process.env.AG_HOME = previous
      initKnowledge(store, { rootDir: knowledgeRoot })
    }
  })

  it('结构化错误：INVALID_ARG / KB_NOT_FOUND / GIT_FAILED，且路径穿越被拒绝', () => {
    // 项目 id 穿越：连目录都不该创建
    expectKnowledgeError(
      () =>
        memoryCapture({
          projectId: '../escape',
          agentId: 'ag_ada',
          text: '越界',
          kind: 'fact',
          scope: 'project',
        }),
      'INVALID_ARG',
    )
    assert.equal(fs.existsSync(path.join(tmpDir, 'escape')), false)

    // 输入校验
    expectKnowledgeError(() => capture('   '), 'INVALID_ARG')
    expectKnowledgeError(() => capture('x', { kind: 'nonsense' as MemoryKind }), 'INVALID_ARG')
    expectKnowledgeError(
      () => memoryCapture({ projectId: project.id, agentId: '', text: 'x', kind: 'fact', scope: 'project' }),
      'INVALID_ARG',
    )
    expectKnowledgeError(() => capture('x', { scope: '../etc' }), 'INVALID_ARG')

    // supersedes 指向不存在的记忆：拒绝，且不新建文件
    const before = kbIndex(project.id).length
    expectKnowledgeError(() => capture('新结论', { supersedes: 'm-deadbeef' }), 'KB_NOT_FOUND')
    assert.equal(kbIndex(project.id).length, before)

    // 错误体形状与 toPayload()
    const error = expectKnowledgeError(() => kbRead(project.id, 'm-deadbeef'), 'KB_NOT_FOUND')
    assert.equal(error.retryable, false)
    assert.ok(error.hint.length > 0)
    const payload = error.toPayload()
    assert.equal(payload.ok, false)
    assert.equal(payload.error.code, 'KB_NOT_FOUND')
    assert.equal(payload.error.message, error.message)
    assert.equal(payload.error.hint, error.hint)
    assert.equal(payload.error.retryable, false)

    // git 不可用：GIT_FAILED + retryable
    initKnowledge(store, { rootDir: knowledgeRoot, gitBin: path.join(tmpDir, 'no-such-git') })
    const gitError = expectKnowledgeError(() => capture('git 不可用'), 'GIT_FAILED')
    assert.equal(gitError.retryable, true)
    assert.match(gitError.hint, /git/)

    // 未初始化时拒绝写文件，避免误写默认 ~/.agent-groups
    disposeKnowledge()
    expectKnowledgeError(() => capture('未初始化'), 'KB_NOT_INITIALIZED')
  })
})
