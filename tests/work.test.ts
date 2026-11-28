import assert from 'node:assert/strict'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { afterEach, beforeEach, describe, it } from 'node:test'
import type { Project, Requirement, RequirementStatus, TaskStatus } from '../platform/contracts.ts'
import { openStore, type Store } from '../platform/store.ts'
import {
  WorkError,
  addTaskNote,
  claimRequirement,
  closeRequirement,
  createProject,
  createRequirement,
  createTask,
  deleteTask,
  disposeWork,
  getProject,
  getRequirement,
  getTask,
  initWork,
  kbContext,
  listProjects,
  listRequirements,
  listTasks,
  transferRequirement,
  updateTaskAssignee,
  updateTaskStatus,
  type WorkErrorCode,
} from '../modules/work/index.ts'

let store: Store

beforeEach(() => {
  store = openStore(':memory:')
  initWork(store)
})

afterEach(() => {
  disposeWork()
  try {
    store.close()
  } catch {
    // 持久化测试会自行关闭并重开库
  }
})

function expectWorkError(fn: () => unknown, code: WorkErrorCode): WorkError {
  try {
    fn()
  } catch (error) {
    assert.ok(error instanceof WorkError, `期望 WorkError，实际：${String(error)}`)
    assert.equal(error.code, code)
    return error
  }
  assert.fail(`期望抛出 ${code}，但没有抛错`)
}

function seedRequirement(): { project: Project; requirement: Requirement } {
  const project = createProject({ name: '待办应用', description: '单用户 Todo' })
  const requirement = createRequirement({
    projectId: project.id,
    ownerAgentId: 'ag_ada',
    title: '待办清单 CRUD',
    description: '左侧清单、右侧任务',
    goal: '能启动、能自测',
    acceptance: 'e2e 覆盖 A1–A10',
    constraints: '单文件 ≤300 行；不引入原生依赖',
  })
  return { project, requirement }
}

describe('work 模块', () => {
  it('项目：创建、单查、列表', () => {
    const first = createProject({ name: '待办应用', description: '单用户 Todo' })
    const second = createProject({ name: '画坊' })

    assert.match(first.id, /^p_/)
    assert.equal(first.name, '待办应用')
    assert.equal(first.description, '单用户 Todo')
    assert.equal(second.description, '')

    assert.deepEqual(
      listProjects().map((project) => project.id),
      [first.id, second.id],
    )
    assert.deepEqual(getProject(first.id), first)

    const error = expectWorkError(() => createProject({ name: '   ' }), 'VALIDATION_ERROR')
    assert.equal(error.retryable, false)
    assert.ok(error.hint.length > 0)
  })

  it('需求：创建、查询、按项目列表、认领返回注入包', () => {
    const project = createProject({ name: '待办应用' })
    const input = {
      projectId: project.id,
      ownerAgentId: 'ag_ada',
      title: '清单与任务 CRUD',
      description: '左侧清单、右侧任务',
      goal: '能启动、能自测',
      acceptance: 'e2e 覆盖 A1–A10',
      constraints: '单文件 ≤300 行；不引入原生依赖',
    }
    const requirement = createRequirement(input)

    assert.match(requirement.id, /^req_/)
    assert.equal(requirement.status, 'open')
    assert.equal(requirement.projectId, project.id)
    assert.equal(requirement.ownerAgentId, 'ag_ada')
    assert.equal(requirement.description, input.description)
    assert.equal(requirement.goal, input.goal)
    assert.equal(requirement.acceptance, input.acceptance)
    assert.equal(requirement.constraints, input.constraints)

    assert.deepEqual(getRequirement(requirement.id), requirement)
    assert.deepEqual(listRequirements(project.id), [requirement])
    assert.deepEqual(listRequirements(project.id, { status: 'open' }), [requirement])
    assert.deepEqual(listRequirements(project.id, { status: 'closed' }), [])

    // 认领：需求 + 注入包（知识库为空时是空包）
    const claimed = claimRequirement(requirement.id, 'ag_ada')
    assert.deepEqual(claimed.requirement, requirement)
    assert.equal(claimed.injectionPackage.status, 'ready')
    assert.equal(claimed.injectionPackage.version, 1)
    assert.equal(claimed.injectionPackage.budgetBytes, 8 * 1024)
    assert.equal(claimed.injectionPackage.sizeBytes, 0)
    assert.equal(claimed.injectionPackage.truncated, false)
    assert.equal(claimed.injectionPackage.requirementReadme, null)
    assert.deepEqual(claimed.injectionPackage.openTasks, [])
    assert.deepEqual(claimed.injectionPackage.scope, {
      projectId: project.id,
      requirementId: requirement.id,
    })

    // 非负责人不能认领
    expectWorkError(() => claimRequirement(requirement.id, 'ag_bob'), 'REQUIREMENT_OWNED_BY_OTHER')

    // 项目不存在
    expectWorkError(() => createRequirement({ ...input, projectId: 'p_missing' }), 'PROJECT_NOT_FOUND')

    // 转交：owner 变更，旧负责人失去认领资格，新负责人可以认领
    const transferred = transferRequirement(requirement.id, 'ag_bob')
    assert.equal(transferred.ownerAgentId, 'ag_bob')
    assert.equal(getRequirement(requirement.id).ownerAgentId, 'ag_bob')
    expectWorkError(() => claimRequirement(requirement.id, 'ag_ada'), 'REQUIREMENT_OWNED_BY_OTHER')
    assert.equal(claimRequirement(requirement.id, 'ag_bob').requirement.ownerAgentId, 'ag_bob')
  })

  it('任务：创建、按需求列表、状态、负责人、备注、删除', () => {
    const { requirement } = seedRequirement()
    const skeleton = createTask({
      requirementId: requirement.id,
      title: '搭前端骨架',
      description: 'Vue 3 + Vite',
      assigneeAgentId: 'ag_niuma1',
    })
    const tests = createTask({ requirementId: requirement.id, title: '补 e2e' })

    assert.match(skeleton.id, /^task_/)
    assert.equal(skeleton.status, 'todo')
    assert.equal(skeleton.assigneeAgentId, 'ag_niuma1')
    assert.deepEqual(skeleton.notes, [])
    assert.equal(tests.assigneeAgentId, undefined)
    assert.deepEqual(
      listTasks(requirement.id).map((task) => task.id),
      [skeleton.id, tests.id],
    )
    assert.deepEqual(getTask(skeleton.id), skeleton)

    // 状态：todo → in_progress → done，parked 也合法
    assert.equal(updateTaskStatus(skeleton.id, 'in_progress').status, 'in_progress')
    assert.equal(updateTaskStatus(skeleton.id, 'parked').status, 'parked')
    assert.equal(updateTaskStatus(skeleton.id, 'done').status, 'done')
    assert.equal(getTask(skeleton.id).status, 'done')

    // 负责人：指派与清空
    assert.equal(updateTaskAssignee(tests.id, 'ag_niuma2').assigneeAgentId, 'ag_niuma2')
    assert.equal(updateTaskAssignee(tests.id, null).assigneeAgentId, undefined)

    // 进度备注：追加、持久化、保留历史
    const noted = addTaskNote(tests.id, 'ag_niuma2', '接口已通，待补筛选测试')
    assert.equal(noted.notes.length, 1)
    assert.equal(noted.notes[0]?.authorId, 'ag_niuma2')
    assert.equal(noted.notes[0]?.text, '接口已通，待补筛选测试')
    assert.ok(noted.notes[0]?.ts)
    assert.equal(getTask(tests.id).notes.length, 1)
    const notedAgain = addTaskNote(tests.id, 'ag_ada', '再补一条')
    assert.deepEqual(
      notedAgain.notes.map((note) => note.text),
      ['接口已通，待补筛选测试', '再补一条'],
    )

    // 删除：返回快照，列表与单查都查不到
    const deleted = deleteTask(tests.id)
    assert.equal(deleted.id, tests.id)
    assert.deepEqual(
      listTasks(requirement.id).map((task) => task.id),
      [skeleton.id],
    )
    expectWorkError(() => getTask(tests.id), 'TASK_NOT_FOUND')
    expectWorkError(() => deleteTask(tests.id), 'TASK_NOT_FOUND')
  })

  it('需求关闭后状态：closed + closedAt，重复关闭幂等，禁止再认领/建任务/转交', () => {
    const { project, requirement } = seedRequirement()
    createTask({ requirementId: requirement.id, title: '已完成的任务' })

    const closed = closeRequirement(requirement.id)
    assert.equal(closed.status, 'closed')
    assert.ok(closed.closedAt)
    assert.equal(Number.isNaN(Date.parse(closed.closedAt ?? '')), false)

    const stored = getRequirement(requirement.id)
    assert.equal(stored.status, 'closed')
    assert.equal(stored.closedAt, closed.closedAt)

    // 重复关闭不刷新 closedAt
    const again = closeRequirement(requirement.id)
    assert.equal(again.status, 'closed')
    assert.equal(again.closedAt, closed.closedAt)

    assert.deepEqual(listRequirements(project.id, { status: 'closed' }), [stored])
    assert.deepEqual(listRequirements(project.id, { status: 'open' }), [])

    expectWorkError(
      () => claimRequirement(requirement.id, requirement.ownerAgentId),
      'REQUIREMENT_CLOSED',
    )
    expectWorkError(() => transferRequirement(requirement.id, 'ag_bob'), 'REQUIREMENT_CLOSED')
    expectWorkError(
      () => createTask({ requirementId: requirement.id, title: '新任务' }),
      'REQUIREMENT_CLOSED',
    )

    // 关闭后任务仍可读
    assert.equal(listTasks(requirement.id).length, 1)
  })

  it('任务按需求列表：不同需求互不串', () => {
    const project = createProject({ name: '多需求' })
    const reqA = createRequirement({ projectId: project.id, ownerAgentId: 'ag_ada', title: '需求 A' })
    const reqB = createRequirement({ projectId: project.id, ownerAgentId: 'ag_ada', title: '需求 B' })
    const a1 = createTask({ requirementId: reqA.id, title: 'A1' })
    const a2 = createTask({ requirementId: reqA.id, title: 'A2' })
    const b1 = createTask({ requirementId: reqB.id, title: 'B1' })

    assert.deepEqual(
      listTasks(reqA.id).map((task) => task.id),
      [a1.id, a2.id],
    )
    assert.deepEqual(
      listTasks(reqB.id).map((task) => task.id),
      [b1.id],
    )
    expectWorkError(() => listTasks('req_missing'), 'REQUIREMENT_NOT_FOUND')
  })

  it('非法任务状态拒绝，且不落库', () => {
    const { requirement } = seedRequirement()
    const task = createTask({ requirementId: requirement.id, title: '写测试' })

    const error = expectWorkError(
      () => updateTaskStatus(task.id, 'blocked' as TaskStatus),
      'INVALID_TASK_STATUS',
    )
    assert.equal(error.retryable, false)
    assert.match(error.hint, /todo/)
    const payload = error.toPayload()
    assert.equal(payload.ok, false)
    assert.equal(payload.error.code, 'INVALID_TASK_STATUS')
    assert.equal(payload.error.retryable, false)
    assert.match(payload.error.hint, /todo/)

    // 状态没有被写脏
    assert.equal(getTask(task.id).status, 'todo')

    expectWorkError(
      () => updateTaskStatus(task.id, undefined as unknown as TaskStatus),
      'INVALID_TASK_STATUS',
    )
    expectWorkError(
      () => listRequirements(requirement.projectId, { status: 'archived' as RequirementStatus }),
      'INVALID_REQUIREMENT_STATUS',
    )
  })

  it('非法输入与不存在的对象返回结构化错误', () => {
    const { project, requirement } = seedRequirement()
    const task = createTask({ requirementId: requirement.id, title: '任务' })

    expectWorkError(() => createProject({ name: '' }), 'VALIDATION_ERROR')
    expectWorkError(() => getProject('p_missing'), 'PROJECT_NOT_FOUND')
    expectWorkError(() => getRequirement('req_missing'), 'REQUIREMENT_NOT_FOUND')
    expectWorkError(
      () => createTask({ requirementId: 'req_missing', title: 'x' }),
      'REQUIREMENT_NOT_FOUND',
    )
    expectWorkError(() => createTask({ requirementId: requirement.id, title: ' ' }), 'VALIDATION_ERROR')
    expectWorkError(() => addTaskNote(task.id, 'ag_ada', '  '), 'VALIDATION_ERROR')
    expectWorkError(() => addTaskNote('task_missing', 'ag_ada', '备注'), 'TASK_NOT_FOUND')
    expectWorkError(() => claimRequirement(requirement.id, ''), 'VALIDATION_ERROR')
    expectWorkError(() => transferRequirement(requirement.id, ' '), 'VALIDATION_ERROR')
    expectWorkError(() => updateTaskAssignee(task.id, ''), 'VALIDATION_ERROR')
    expectWorkError(() => kbContext('', requirement.id), 'VALIDATION_ERROR')
    assert.equal(kbContext(project.id, requirement.id).status, 'ready')
  })

  it('数据落 SQLite：重开库后仍在', () => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-work-'))
    const dbPath = path.join(dir, 'work.db')

    store.close()
    store = openStore(dbPath)
    initWork(store)
    try {
      const project = createProject({ name: '持久化项目' })
      const requirement = createRequirement({
        projectId: project.id,
        ownerAgentId: 'ag_ada',
        title: '重启不丢',
      })
      const task = createTask({
        requirementId: requirement.id,
        title: '写一条备注',
        assigneeAgentId: 'ag_niuma1',
      })
      addTaskNote(task.id, 'ag_niuma1', '落库后重开应该还能看到')
      store.close()

      store = openStore(dbPath)
      initWork(store)
      assert.deepEqual(getProject(project.id), project)
      assert.deepEqual(getRequirement(requirement.id), requirement)
      assert.equal(getTask(task.id).notes.length, 1)
      assert.equal(getTask(task.id).assigneeAgentId, 'ag_niuma1')
    } finally {
      try {
        store.close()
      } catch {
        // 已关闭
      }
      fs.rmSync(dir, { recursive: true, force: true })
    }
  })
})
