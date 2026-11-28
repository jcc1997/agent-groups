import assert from 'node:assert/strict'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import test from 'node:test'
import { createServices, disposeServices } from '../hub/services.ts'
import { parseCuratorOutput, runCurator, textSimilarity } from '../hub/curator/index.ts'
import { openStore } from '../platform/store.ts'
import type { PlatformConfig } from '../platform/config.ts'
import type { Trace } from '../platform/trace.ts'

function setup(t: test.TestContext) {
  const home = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-curator-'))
  const previous = process.env.AG_HOME
  process.env.AG_HOME = home
  const store = openStore(':memory:')
  const services = createServices(store)
  t.after(() => {
    disposeServices()
    store.close()
    if (previous === undefined) delete process.env.AG_HOME
    else process.env.AG_HOME = previous
    fs.rmSync(home, { recursive: true, force: true })
  })
  const trace = { write: () => undefined } as unknown as Trace
  const config = {
    credentialsFile: path.join(home, 'missing.yaml'),
    apiKeyEnvName: 'OPENCODE_GO_API_KEY',
    curatorApiKeyEnv: 'OPENCODE_API_KEY',
    curatorModel: 'opencode-go/deepseek-v4.1-flash',
    curatorMaxInputBytes: 24000,
    model: 'opencode-go/deepseek-v4.1-flash',
  } as unknown as PlatformConfig
  return { home, store, services, trace, config }
}

test('curator：文本相似度能识别同义改写', () => {
  assert.equal(textSimilarity('老板要求先简单点', '老板要求先简单点'), 1)
  assert.ok(textSimilarity('三个人各自用名字进入，记一笔只填金额、分类、日期', '三个人各自用名字进入，记一笔填金额、分类、日期') >= 0.85)
  assert.ok(textSimilarity('老板喜欢红色', '预算按月设置') < 0.55)
})

test('curator：解析结构化输出并校验操作', () => {
  const parsed = parseCuratorOutput('```json\n{"profile":"# Profile\\n目标","operations":[{"op":"add","category":"期望","text":"第一屏看到结余","evidence":["m1"],"importance":5},{"op":"noop"}]}\n```')
  assert.equal(parsed.profile?.includes('目标'), true)
  assert.equal(parsed.operations.length, 1)
  assert.equal(parsed.operations[0]?.op, 'add')
  assert.throws(() => parseCuratorOutput('not json'), /JSON/)
  const badAdd = parseCuratorOutput('{"operations":[{"op":"add","category":"x"}]}')
  assert.equal(badAdd.operations.length, 0)
  assert.equal(badAdd.warnings?.[0]?.includes('缺 category 或 text'), true)
  const unknown = parseCuratorOutput('{"operations":[{"op":"oops"}]}')
  assert.equal(unknown.operations.length, 0)
  assert.equal(unknown.warnings?.[0]?.includes('未知操作'), true)
})

test('curator：一次运行写 boss memory、profile 和 job', async (t) => {
  const { services, trace, config } = setup(t)
  const leader = services.agent.createAgent(services.store, { name: 'ada', role: 'leader' })
  const project = services.work.createProject({ name: 'curator-project' })
  services.work.createRequirement({ projectId: project.id, ownerAgentId: leader.id, title: '需求', goal: '目标', acceptance: '验收' })
  const room = services.rooms.createRoom({ kind: 'direct', title: 'boss ↔ ada' })
  assert.ok(room.ok)
  const boss = services.rooms.addMember(room.room.id, { role: 'boss', displayName: 'boss' })
  const leaderMember = services.rooms.addMember(room.room.id, { role: 'leader', displayName: 'ada', agentId: leader.id })
  assert.ok(boss.ok && leaderMember.ok)
  const message = services.rooms.say({ roomId: room.room.id, authorId: boss.member.id, text: '我希望打开就能看到本月结余' })
  assert.ok(message.ok)

  const result = await runCurator(
    {
      services,
      trace,
      config,
      complete: async () =>
        JSON.stringify({
          profile: '# Profile\n目标：家庭记账；第一屏看结余',
          operations: [
            { op: 'add', category: '期望', text: '打开就能看到本月结余', evidence: [message.message.id], importance: 5 },
            { op: 'add', category: '期望', text: '打开就能看到本月结余', evidence: [message.message.id], importance: 5 },
          ],
        }),
    },
    { projectId: project.id, trigger: 'test', force: true },
  )
  assert.equal(result.status, 'ok')
  assert.equal(result.applied, 2)
  const memories = services.store.db.prepare('SELECT * FROM boss_memories WHERE project_id = ?').all(project.id) as Array<{ category: string; updated_by: string }>
  assert.equal(memories.length, 1)
  assert.equal(memories[0]?.updated_by, 'curator')
  const profile = services.knowledge.readProjectProfile(project.id)
  assert.equal(profile?.text.includes('第一屏看结余'), true)
  const job = services.store.db.prepare('SELECT status FROM curator_jobs WHERE id = ?').get(result.id) as { status: string } | undefined
  assert.equal(job?.status, 'ok')

  // 同游标没有新消息时自动跳过（force=false）
  const again = await runCurator({ services, trace, config, complete: async () => '{"operations":[]}' }, { projectId: project.id, trigger: 'test' })
  assert.equal(again.status, 'skipped')
})

test('curator：add 遇到已有相似记忆时转为 supersede', async (t) => {
  const { services, trace, config } = setup(t)
  const leader = services.agent.createAgent(services.store, { name: 'cara', role: 'leader' })
  const project = services.work.createProject({ name: 'p3' })
  services.work.createRequirement({ projectId: project.id, ownerAgentId: leader.id, title: '需求', goal: '目标', acceptance: '验收' })
  const room = services.rooms.createRoom({ kind: 'direct', title: 'boss ↔ cara' })
  assert.ok(room.ok)
  const boss = services.rooms.addMember(room.room.id, { role: 'boss', displayName: 'boss' })
  const leaderMember = services.rooms.addMember(room.room.id, { role: 'leader', displayName: 'cara', agentId: leader.id })
  assert.ok(boss.ok && leaderMember.ok)
  services.rooms.say({ roomId: room.room.id, authorId: boss.member.id, text: '三个人各自用名字进入，记一笔只填金额、分类、日期，首页显示双汇总' })
  const old = services.store.db
    .prepare("INSERT INTO boss_memories (id, project_id, category, text, status, evidence, importance, created_at, updated_at) VALUES ('bm_old', ?, '已确认口径', ?, 'active', '[]', 0, '2026-01-01', '2026-01-01')")
    .run(project.id, '三个人各自用名字进入，记一笔只填金额、分类、日期，首页显示双汇总')
  assert.equal(Number(old.changes), 1)
  const result = await runCurator(
    {
      services,
      trace,
      config,
      complete: async () =>
        JSON.stringify({ operations: [{ op: 'add', category: '已确认口径', text: '三个人各自用名字进入，记一笔填金额、分类、日期，首页显示我这个月和全家这个月' }] }),
    },
    { projectId: project.id, trigger: 'test', force: true },
  )
  assert.equal(result.status, 'ok')
  assert.equal(result.applied, 1, '相似 add 应转为 supersede')
  const rows = services.store.db.prepare('SELECT id, status FROM boss_memories WHERE project_id = ? ORDER BY rowid').all(project.id) as Array<{ id: string; status: string }>
  assert.equal(rows.length, 2)
  assert.equal(rows[0]?.status, 'superseded')
  assert.equal(rows[1]?.status, 'active')
})

test('curator：consolidation 合并语义重复的 boss memory', async (t) => {
  const { services, trace, config } = setup(t)
  const leader = services.agent.createAgent(services.store, { name: 'dora', role: 'leader' })
  const project = services.work.createProject({ name: 'p4' })
  services.work.createRequirement({ projectId: project.id, ownerAgentId: leader.id, title: '需求', goal: '目标', acceptance: '验收' })
  const room = services.rooms.createRoom({ kind: 'direct', title: 'boss ↔ dora' })
  assert.ok(room.ok)
  const boss = services.rooms.addMember(room.room.id, { role: 'boss', displayName: 'boss' })
  const leaderMember = services.rooms.addMember(room.room.id, { role: 'leader', displayName: 'dora', agentId: leader.id })
  assert.ok(boss.ok && leaderMember.ok)
  services.rooms.say({ roomId: room.room.id, authorId: boss.member.id, text: '确认一下' })
  const insert = services.store.db.prepare(
    "INSERT INTO boss_memories (id, project_id, category, text, status, evidence, importance, created_at, updated_at) VALUES (?, ?, '已确认口径', ?, 'active', '[]', 0, '2026-01-01', '2026-01-01')",
  )
  insert.run('bm_keep', project.id, '第一版三个人各自用名字进入，不做预算和图表')
  insert.run('bm_dup', project.id, '第一版三个人用名字进入即可，预算图表不做')
  let calls = 0
  const result = await runCurator(
    {
      services,
      trace,
      config,
      complete: async (input) => {
        calls += 1
        if (input.systemPrompt.includes('记忆整理器')) {
          return JSON.stringify({ groups: [{ keepId: 'bm_keep', supersededIds: ['bm_dup'], mergedText: '第一版三个人各自用名字进入；不做预算、图表。' }] })
        }
        return JSON.stringify({ operations: [] })
      },
    },
    { projectId: project.id, trigger: 'requirement-close', force: true, consolidate: true },
  )
  assert.equal(result.status, 'ok')
  assert.equal(calls, 2)
  const rows = services.store.db.prepare('SELECT id, status, text FROM boss_memories WHERE project_id = ? ORDER BY rowid').all(project.id) as Array<{ id: string; status: string; text: string }>
  assert.equal(rows.find((row) => row.id === 'bm_dup')?.status, 'superseded')
  assert.equal(rows.find((row) => row.id === 'bm_keep')?.text.includes('不做预算、图表'), true)
})

test('curator：模型输出非法时记 error 但不抛出', async (t) => {
  const { services, trace, config } = setup(t)
  const leader = services.agent.createAgent(services.store, { name: 'bob', role: 'leader' })
  const project = services.work.createProject({ name: 'p2' })
  services.work.createRequirement({ projectId: project.id, ownerAgentId: leader.id, title: '需求', goal: '目标', acceptance: '验收' })
  const room = services.rooms.createRoom({ kind: 'direct', title: 'boss ↔ bob' })
  assert.ok(room.ok)
  const boss = services.rooms.addMember(room.room.id, { role: 'boss', displayName: 'boss' })
  const leaderMember = services.rooms.addMember(room.room.id, { role: 'leader', displayName: 'bob', agentId: leader.id })
  assert.ok(boss.ok && leaderMember.ok)
  services.rooms.say({ roomId: room.room.id, authorId: boss.member.id, text: '新想法' })
  const result = await runCurator(
    { services, trace, config, complete: async () => '这不是 JSON' },
    { projectId: project.id, trigger: 'test', force: true },
  )
  assert.equal(result.status, 'error')
  assert.equal(result.applied, 0)
  assert.ok(result.errors[0]?.includes('JSON'))
})
