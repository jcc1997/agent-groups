#!/usr/bin/env node
// 握手测试（M1 链路 + M2 工具面）：真 unix socket 的假 hub + 假 DSH Host ctx + 真插件。
//
// 验证：
//   - 插件连上 hub，发 hello，等 hello_result；
//   - 拿到 agent（create / resume），发 ready，收到 ready_result 后写 ready.json；
//   - 注册 echo / room_say 与 M2 的房间、需求、任务、worker 工具，M4 的
//     repo_* / image_* / container_* 工具，M5 的 meeting_* /
//     acceptance_submit / notice_to_boss / approval_* 工具，知识库
//     kb_* / memory_capture 工具，任务指派 task_assign，以及方向变更后
//     改需求口径的 requirement_update / 改任务标题描述的 task_update，
//     项目级boss意图记忆 boss_memory_read / boss_memory_add /
//     boss_memory_update（leader 专用），以及通知 notice_list / notice_read；
//     工具调用经 hub 往返，结果原样回到模型；
//   - 注册平台底稿 + 角色职责两个系统提示词 section；
//   - deliver（followup / steer）与 turn/status 事件；
//   - 卸载时清理 socket / 工具 / section / agent / ready 标记。
//
// 运行：bash scripts/run-node.sh driver/test/handshake.test.mjs
import assert from 'node:assert/strict'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { FakeHub } from './fake-hub.mjs'
import { apply, inject, internals, readSettings, TOOL_NAMES } from '../plugin/index.js'

/** 插件应向模型暴露的完整工具面，顺序与注册顺序一致。 */
const EXPECTED_TOOLS = [
  'echo',
  'room_say',
  'room_read',
  'thread_say',
  'whoami',
  'room_enter',
  'requirement_read',
  'requirement_create',
  'task_create',
  'task_read',
  'task_status',
  'task_note',
  'worker_spawn',
  'worker_list',
  'repo_tree',
  'repo_read',
  'repo_search',
  'repo_diff',
  'repo_log',
  'repo_merge',
  'image_build',
  'image_list',
  'container_create',
  'container_exec',
  'container_logs',
  'container_list',
  'container_start',
  'container_stop',
  'container_remove',
  'meeting_request',
  'meeting_close',
  'acceptance_submit',
  'notice_to_boss',
  'approval_request',
  'approval_decide',
  'kb_index',
  'kb_read',
  'kb_search',
  'kb_context',
  'memory_capture',
  'task_assign',
  'requirement_update',
  'task_update',
  'boss_memory_read',
  'boss_memory_add',
  'boss_memory_update',
  'notice_list',
  'notice_read',
]

/** M2 新增工具的参数与描述契约（描述原样给模型看）。 */
const EXPECTED_TOOL_SCHEMA = {
  room_read: {
    description: '读房间或线程消息；不传 threadRootId 读房间层，传了读该线程；limit 默认 10，最多 10',
    required: ['roomId'],
    properties: ['roomId', 'afterSeq', 'limit', 'threadRootId'],
  },
  thread_say: {
    description: '在线程里发言；适合 leader 与 niuma 的派活、设计评审和进度跟进。rootMessageId 用投递信封给的，或先用 room_say 发根消息再取 messageId。',
    required: ['rootMessageId', 'text'],
    properties: ['rootMessageId', 'text', 'mentions'],
  },
  whoami: {
    description: '我是谁：agentId、角色、所在房间',
    required: [],
    properties: [],
  },
  room_enter: {
    description: '进入/切换到某个房间',
    required: ['roomId'],
    properties: ['roomId'],
  },
  requirement_read: {
    description: '读需求；不传 id 时返回我负责的需求',
    required: [],
    properties: ['id'],
  },
  requirement_create: {
    description: '创建需求（leader 用）',
    required: ['projectId', 'title'],
    properties: ['projectId', 'title', 'description', 'goal', 'acceptance', 'constraints'],
  },
  task_create: {
    description: '在需求下创建任务（leader 用）',
    required: ['requirementId', 'title'],
    properties: ['requirementId', 'title', 'description', 'assignee'],
  },
  task_read: {
    description: '列出需求下的任务',
    required: ['requirementId'],
    properties: ['requirementId'],
  },
  task_status: {
    description: '更新任务状态（niuma 只能改自己的）',
    required: ['id', 'status'],
    properties: ['id', 'status'],
  },
  task_note: {
    description: '给任务追加进度备注',
    required: ['id', 'text'],
    properties: ['id', 'text'],
  },
  worker_spawn: {
    description: '创建一个下属 niuma（leader 用）。name 可省略，平台会给英文代号。',
    required: [],
    properties: ['name', 'taskId'],
  },
  worker_list: {
    description: '列出我的下属',
    required: [],
    properties: [],
  },
  repo_tree: {
    description: '看仓库目录树（leader）',
    required: ['projectId'],
    properties: ['projectId', 'path', 'depth'],
  },
  repo_read: {
    description: '读仓库文件（leader）',
    required: ['projectId', 'path'],
    properties: ['projectId', 'path', 'startLine', 'endLine'],
  },
  repo_search: {
    description: '在仓库里搜索（leader）',
    required: ['projectId', 'query'],
    properties: ['projectId', 'query', 'glob', 'limit'],
  },
  repo_diff: {
    description: '看两个 ref 的 diff（leader）',
    required: ['projectId', 'base', 'head'],
    properties: ['projectId', 'base', 'head'],
  },
  repo_log: {
    description: '看提交历史（leader）',
    required: ['projectId'],
    properties: ['projectId', 'branch', 'limit'],
  },
  repo_merge: {
    description: '合并分支（leader）',
    required: ['projectId', 'from', 'into'],
    properties: ['projectId', 'from', 'into', 'message'],
  },
  image_build: {
    description: '构建项目镜像',
    required: ['projectId', 'tag'],
    properties: ['projectId', 'tag', 'dockerfile', 'context', 'ref'],
  },
  image_list: {
    description: '列出项目镜像',
    required: ['projectId'],
    properties: ['projectId'],
  },
  container_create: {
    description: '创建并启动容器',
    required: ['projectId', 'mode'],
    properties: [
      'projectId',
      'image',
      'mode',
      'mounts',
      'ref',
      'env',
      'ports',
      'cpus',
      'memory',
      'workdir',
      'start',
    ],
  },
  container_exec: {
    description: '在容器里执行命令',
    required: ['containerId', 'command'],
    properties: ['containerId', 'command', 'timeoutMs'],
  },
  container_logs: {
    description: '看容器日志',
    required: ['containerId'],
    properties: ['containerId', 'tail'],
  },
  container_list: {
    description: '列出容器',
    required: [],
    properties: ['projectId'],
  },
  container_start: {
    description: '启动容器',
    required: ['containerId'],
    properties: ['containerId'],
  },
  container_stop: {
    description: '停止容器',
    required: ['containerId'],
    properties: ['containerId'],
  },
  container_remove: {
    description: '删除容器',
    required: ['containerId'],
    properties: ['containerId'],
  },
  meeting_request: {
    description: '发起会议，邀请boss与指定下属',
    required: ['title'],
    properties: ['title', 'inviteAgentIds'],
  },
  meeting_close: {
    description: '收尾并关闭当前会议',
    required: [],
    properties: ['meetingId'],
  },
  acceptance_submit: {
    description: '提交验收，创建验收房间与验收卡',
    required: ['requirementId', 'summary', 'branch'],
    properties: ['requirementId', 'summary', 'branch', 'evidence'],
  },
  notice_to_boss: {
    description: '给boss发知会，直接发到与boss的直聊房间，不占待办',
    required: ['title'],
    properties: ['title', 'text'],
  },
  approval_request: {
    description: '发起审批请求：niuma 发给 leader，leader 发给boss',
    required: ['kind'],
    properties: ['kind', 'payload'],
  },
  approval_decide: {
    description: '处理下属的审批请求',
    required: ['approvalId', 'decision'],
    properties: ['approvalId', 'decision'],
  },
  kb_index: {
    description: '列出项目知识库条目',
    required: ['projectId'],
    properties: ['projectId'],
  },
  kb_read: {
    description: '读一条知识（range 形如 "24-60"）',
    required: ['projectId', 'id'],
    properties: ['projectId', 'id', 'range'],
  },
  kb_search: {
    description: '搜索项目知识库',
    required: ['projectId', 'query'],
    properties: ['projectId', 'query', 'limit', 'kind'],
  },
  kb_context: {
    description: '取当前任务的注入包',
    required: ['projectId'],
    properties: ['projectId', 'requirementId'],
  },
  memory_capture: {
    description: '写一条项目记忆（leader 专用）',
    required: ['projectId', 'text', 'kind', 'scope'],
    properties: ['projectId', 'text', 'kind', 'scope', 'refs', 'supersedes'],
  },
  task_assign: {
    description: '把任务指派给下属；agentId 为空表示取消指派',
    required: ['taskId'],
    properties: ['taskId', 'agentId'],
  },
  requirement_update: {
    description:
      '改需求口径（leader 用）：boss中途改方向时更新目标与验收标准，再按新口径重排任务；同一目标的变化不要另开需求',
    required: ['id'],
    properties: ['id', 'title', 'description', 'goal', 'acceptance', 'constraints'],
  },
  task_update: {
    description: '改任务标题或描述（leader 用）：需求方向变更后用它重排已有任务，不必删了重建',
    required: ['taskId'],
    properties: ['taskId', 'title', 'description'],
  },
  boss_memory_read: {
    description: '读boss意图记忆（leader 专用）：boss的偏好、目标、确认与否决；说话前先读一遍',
    required: [],
    properties: ['projectId'],
  },
  boss_memory_add: {
    description:
      '写一条boss意图记忆（leader 专用）：记下boss新表达的偏好、目标、确认与否决；category 是自由字符串，不是枚举，按语义自取',
    required: ['category', 'text'],
    properties: ['projectId', 'category', 'text', 'source'],
  },
  boss_memory_update: {
    description:
      '改或删一条boss意图记忆（leader 专用）：boss改口、纠正或作废旧意图时用；category 是自由字符串，不是枚举',
    required: ['id'],
    properties: ['id', 'category', 'text', 'delete'],
  },
  notice_list: {
    description: '列平台发给我的通知：默认全部，可用 status 只看未投递或已投递的',
    required: [],
    properties: ['status', 'limit'],
  },
  notice_read: {
    description: '读一条通知；读后平台会把它从 pending 标成 delivered',
    required: ['id'],
    properties: ['id'],
  },
}

const checks = []
async function check(name, fn) {
  try {
    await fn()
    checks.push({ name, ok: true })
    console.log(`[check] PASS ${name}`)
  } catch (error) {
    checks.push({ name, ok: false })
    console.log(`[check] FAIL ${name} :: ${error instanceof Error ? (error.stack || error.message) : String(error)}`)
  }
}

const ENV_KEYS = [
  'AG_HUB_SOCKET',
  'AG_AGENT_ID',
  'AG_AGENT_NAME',
  'AG_AGENT_ROLE',
  'AG_AGENT_TOKEN',
  'AG_AGENT_DIR',
  'AG_CWD',
  'AG_SESSION_ID',
  'AG_PROVIDER',
  'AG_MODEL',
  'AG_PLUGIN_LOG',
  'AG_READY_FILE',
  'AG_PLUGIN_QUIET',
]

function setEnv(values) {
  const previous = new Map()
  for (const key of ENV_KEYS) {
    previous.set(key, process.env[key])
    delete process.env[key]
  }
  for (const [key, value] of Object.entries(values)) {
    if (value !== undefined && value !== null) process.env[key] = String(value)
  }
  return () => {
    for (const [key, value] of previous) {
      if (value === undefined) delete process.env[key]
      else process.env[key] = value
    }
  }
}

/** 假 DSH Host ctx：只实现插件实际用到的公开 API。 */
function makeFakeHost(options = {}) {
  const state = {
    created: [],
    resumed: [],
    disposed: [],
    delivered: [],
    tools: new Map(),
    sections: [],
    effects: [],
    listeners: new Map(),
  }

  const makeHandle = (sessionId) => {
    const agent = {
      id: sessionId,
      status: 'idle',
      followup: async (message) => {
        state.delivered.push({ mode: 'followup', message })
      },
      steer: async (message) => {
        state.delivered.push({ mode: 'steer', message })
      },
    }
    const handle = {
      agent,
      dispose: async () => {
        state.disposed.push(sessionId)
      },
    }
    return handle
  }

  const ctx = {
    agents: {
      async create(createOptions) {
        state.created.push(createOptions)
        if (options.createError) throw options.createError
        return makeHandle(createOptions.sessionId)
      },
      async resume(resumeOptions) {
        state.resumed.push(resumeOptions)
        if (options.resumeError) throw options.resumeError
        return makeHandle(resumeOptions.resumeSessionId)
      },
    },
    tools: {
      register(definition) {
        state.tools.set(definition.name, definition)
        return () => state.tools.delete(definition.name)
      },
    },
    systemPrompt: {
      section(section) {
        state.sections.push(section)
        return () => {
          const index = state.sections.indexOf(section)
          if (index >= 0) state.sections.splice(index, 1)
        }
      },
    },
    on(event, listener) {
      if (!state.listeners.has(event)) state.listeners.set(event, [])
      state.listeners.get(event).push(listener)
      return () => {
        const list = state.listeners.get(event) || []
        const index = list.indexOf(listener)
        if (index >= 0) list.splice(index, 1)
      }
    },
    effect(callback) {
      const dispose = callback()
      state.effects.push(dispose)
      return dispose
    },
  }

  const emit = (event, ...args) => {
    for (const listener of state.listeners.get(event) || []) listener(...args)
  }

  return { ctx, state, emit }
}

function readJson(file) {
  try {
    return JSON.parse(fs.readFileSync(file, 'utf8'))
  } catch {
    return null
  }
}

async function waitFor(predicate, timeoutMs = 3000) {
  const deadline = Date.now() + timeoutMs
  while (Date.now() < deadline) {
    if (predicate()) return true
    await new Promise((resolve) => setTimeout(resolve, 20))
  }
  return false
}

const tmpRoot = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-handshake-'))
let scenario = 0

function newDirs(label) {
  scenario += 1
  const dir = path.join(tmpRoot, `${label}-${scenario}`)
  fs.mkdirSync(dir, { recursive: true })
  return {
    dir,
    agentDir: path.join(dir, 'agent'),
    socketPath: path.join(dir, 'hub.sock'),
  }
}

try {
  await check('插件声明 agents / tools / systemPrompt 注入', () => {
    for (const service of ['agents', 'tools', 'systemPrompt']) assert.ok(inject.includes(service), `缺少 inject ${service}`)
    assert.deepEqual(TOOL_NAMES, EXPECTED_TOOLS)
  })

  await check('工具表（M2 + M4 + M5 + 知识库）：名字、参数与模型描述与平台约定一致', () => {
    assert.deepEqual(TOOL_NAMES, EXPECTED_TOOLS)
    assert.deepEqual(
      internals.PLATFORM_TOOLS.map((tool) => tool.name),
      EXPECTED_TOOLS,
      '注册表顺序应与 TOOL_NAMES 一致',
    )
    for (const [name, expected] of Object.entries(EXPECTED_TOOL_SCHEMA)) {
      const definition = internals.PLATFORM_TOOLS.find((tool) => tool.name === name)
      assert.ok(definition, `缺少工具定义 ${name}`)
      assert.equal(definition.description, expected.description, `${name} 描述`)
      assert.equal(definition.parameters.type, 'object')
      assert.equal(definition.parameters.additionalProperties, false, `${name} 应拒绝未声明的参数`)
      assert.deepEqual(Object.keys(definition.parameters.properties), expected.properties, `${name} 参数`)
      assert.deepEqual(definition.parameters.required, expected.required, `${name} required`)
    }
    const roomRead = internals.PLATFORM_TOOLS.find((tool) => tool.name === 'room_read').parameters.properties
    assert.equal(roomRead.limit.default, 10)
    assert.equal(roomRead.limit.maximum, 10)
    const taskStatus = internals.PLATFORM_TOOLS.find((tool) => tool.name === 'task_status').parameters.properties
    assert.deepEqual(taskStatus.status.enum, ['todo', 'in_progress', 'done', 'parked'])
    const containerCreate = internals.PLATFORM_TOOLS.find((tool) => tool.name === 'container_create').parameters
    assert.deepEqual(containerCreate.properties.mode.enum, ['mount', 'clone'])
    assert.equal(containerCreate.properties.start.default, true)
    assert.deepEqual(containerCreate.properties.mounts.items.required, ['source', 'target'])
    assert.equal(containerCreate.properties.env.additionalProperties.type, 'string')
    const meetingRequest = internals.PLATFORM_TOOLS.find((tool) => tool.name === 'meeting_request').parameters
    assert.equal(meetingRequest.properties.inviteAgentIds.type, 'array')
    assert.equal(meetingRequest.properties.inviteAgentIds.items.type, 'string')
    const acceptanceSubmit = internals.PLATFORM_TOOLS.find((tool) => tool.name === 'acceptance_submit').parameters
    assert.equal(acceptanceSubmit.properties.evidence.type, 'array')
    assert.equal(acceptanceSubmit.properties.evidence.items.type, 'string')
    const approvalRequest = internals.PLATFORM_TOOLS.find((tool) => tool.name === 'approval_request').parameters
    assert.equal(approvalRequest.properties.payload.type, 'object')
    assert.equal(approvalRequest.properties.payload.additionalProperties, true)
    const approvalDecide = internals.PLATFORM_TOOLS.find((tool) => tool.name === 'approval_decide').parameters
    assert.deepEqual(approvalDecide.properties.decision.enum, ['approved', 'rejected'])
    const kbIndex = internals.PLATFORM_TOOLS.find((tool) => tool.name === 'kb_index').parameters
    assert.deepEqual(kbIndex.required, ['projectId'])
    const kbRead = internals.PLATFORM_TOOLS.find((tool) => tool.name === 'kb_read').parameters
    assert.match(kbRead.properties.range.description, /24-60/)
    const kbSearch = internals.PLATFORM_TOOLS.find((tool) => tool.name === 'kb_search').parameters
    assert.equal(kbSearch.properties.limit.minimum, 1)
    assert.equal(kbSearch.properties.limit.maximum, 20)
    assert.equal(kbSearch.properties.kind.type, 'string')
    const kbContext = internals.PLATFORM_TOOLS.find((tool) => tool.name === 'kb_context').parameters
    assert.equal(kbContext.properties.requirementId.type, 'string')
    assert.deepEqual(kbContext.required, ['projectId'])
    const memoryCapture = internals.PLATFORM_TOOLS.find((tool) => tool.name === 'memory_capture').parameters
    assert.deepEqual(memoryCapture.properties.kind.enum, [
      'decision',
      'fact',
      'constraint',
      'preference',
      'question',
      'handoff',
    ])
    assert.equal(memoryCapture.properties.refs.type, 'array')
    assert.equal(memoryCapture.properties.refs.items.type, 'string')
    assert.equal(memoryCapture.properties.supersedes.type, 'string')
    const taskAssign = internals.PLATFORM_TOOLS.find((tool) => tool.name === 'task_assign').parameters
    assert.equal(taskAssign.properties.taskId.type, 'string')
    assert.equal(taskAssign.properties.agentId.type, 'string')
    assert.deepEqual(taskAssign.required, ['taskId'])
    const requirementUpdate = internals.PLATFORM_TOOLS.find((tool) => tool.name === 'requirement_update').parameters
    assert.equal(requirementUpdate.properties.id.type, 'string')
    assert.equal(requirementUpdate.properties.acceptance.type, 'string')
    assert.match(requirementUpdate.properties.acceptance.description, /验收口径/)
    assert.deepEqual(requirementUpdate.required, ['id'])
    const taskUpdate = internals.PLATFORM_TOOLS.find((tool) => tool.name === 'task_update').parameters
    assert.equal(taskUpdate.properties.taskId.type, 'string')
    assert.equal(taskUpdate.properties.title.type, 'string')
    assert.equal(taskUpdate.properties.description.type, 'string')
    assert.deepEqual(taskUpdate.required, ['taskId'])
    const bossMemoryRead = internals.PLATFORM_TOOLS.find((tool) => tool.name === 'boss_memory_read').parameters
    assert.deepEqual(bossMemoryRead.required, [], 'projectId 可选，留给 hub 推断')
    assert.equal(bossMemoryRead.properties.projectId.type, 'string')
    const bossMemoryAdd = internals.PLATFORM_TOOLS.find((tool) => tool.name === 'boss_memory_add').parameters
    assert.deepEqual(bossMemoryAdd.required, ['category', 'text'])
    assert.equal(bossMemoryAdd.properties.category.type, 'string')
    assert.equal(bossMemoryAdd.properties.category.enum, undefined, 'category 是自由字符串，不是枚举')
    assert.match(bossMemoryAdd.properties.category.description, /自由字符串/)
    assert.equal(bossMemoryAdd.properties.source.type, 'string')
    const bossMemoryUpdate = internals.PLATFORM_TOOLS.find((tool) => tool.name === 'boss_memory_update').parameters
    assert.deepEqual(bossMemoryUpdate.required, ['id'])
    assert.equal(bossMemoryUpdate.properties.id.type, 'string')
    assert.equal(bossMemoryUpdate.properties.category.enum, undefined, 'category 是自由字符串，不是枚举')
    assert.equal(bossMemoryUpdate.properties.delete.type, 'boolean')
  })

  await check('hello → create → ready → echo 工具往返', async () => {
    const dirs = newDirs('main')
    const hub = new FakeHub({
      socketPath: dirs.socketPath,
      agentId: 'a_test',
      token: 'token-test',
    })
    await hub.start()
    const host = makeFakeHost()
    const restore = setEnv({
      AG_HUB_SOCKET: dirs.socketPath,
      AG_AGENT_ID: 'a_test',
      AG_AGENT_NAME: 'Ada',
      AG_AGENT_ROLE: 'leader',
      AG_AGENT_TOKEN: 'token-test',
      AG_AGENT_DIR: dirs.agentDir,
      AG_PLUGIN_QUIET: '1',
    })
    try {
      apply(host.ctx, {})

      const hello = await hub.waitForType('hello')
      assert.equal(hello.protocol, 1)
      assert.equal(hello.agentId, 'a_test')
      assert.equal(hello.token, 'token-test')
      assert.equal(hello.role, 'leader')

      const ready = await hub.waitForType('ready')
      assert.equal(ready.protocol, 1)
      assert.equal(ready.agentId, 'a_test')
      assert.equal(ready.resumed, false)
      assert.equal(host.state.created.length, 1, '应调用一次 ctx.agents.create')
      assert.equal(host.state.created[0].sessionId, ready.sessionId)
      assert.equal(host.state.created[0].meta.cwd, path.join(dirs.agentDir, 'work'))

      const markerFile = path.join(dirs.agentDir, 'ready.json')
      assert.ok(await waitFor(() => fs.existsSync(markerFile)), 'ready.json 应在 ready_result 之后写出')
      const marker = readJson(markerFile)
      assert.equal(marker.agentId, 'a_test')
      assert.equal(marker.sessionId, ready.sessionId)
      assert.equal(marker.pid, process.pid)
      assert.equal(marker.protocol, 1)

      assert.deepEqual([...host.state.tools.keys()], EXPECTED_TOOLS)
      const tool = host.state.tools.get('echo')
      assert.deepEqual(tool.parameters.required, ['text'])
      assert.equal(tool.output.schema.type, 'object')

      const controller = new AbortController()
      const result = await tool.execute(
        { text: 'ping', meta: { n: 1 } },
        { signal: controller.signal, callId: 'call-1' },
      )
      assert.equal(result.ok, true)
      assert.equal(result.tool, 'echo')
      assert.deepEqual(result.echo, { text: 'ping', meta: { n: 1 } })
      assert.equal(result.agentId, 'a_test')
      assert.equal(result.sessionId, ready.sessionId)
      const call = hub.ofType('tool_call').at(-1)
      assert.equal(call.tool, 'echo')
      assert.equal(call.requestId, result.requestId ?? call.requestId)
      assert.equal(call.sessionId, ready.sessionId)

      // 两个系统提示词 section：底稿 order 0、角色职责 order 1。
      assert.equal(host.state.sections.length, 2)
      const byName = Object.fromEntries(host.state.sections.map((section) => [section.name, section]))
      assert.ok(byName['ag:platform'], '缺少平台底稿 section')
      assert.ok(byName['ag:role'], '缺少角色职责 section')
      assert.equal(byName['ag:platform'].order, 0)
      assert.equal(byName['ag:role'].order, 1)
      assert.match(byName['ag:platform'].text, /Agent Groups/)
      assert.match(byName['ag:role'].text, /leader/)
      assert.equal(byName['ag:platform'].interpolate, false)

      // deliver followup：插件应调用 handle.agent.followup。
      hub.broadcast({ type: 'deliver', requestId: 'req-deliver-1', inputId: 'in-1', text: '你好', mode: 'followup' })
      const applied = await hub.waitFor(
        (frame) => frame.type === 'deliver_result' && frame.inputId === 'in-1',
      )
      assert.equal(applied.ok, true)
      assert.equal(applied.applied, 'followup')
      assert.equal(applied.requestId, 'req-deliver-1', 'hub 用 requestId 关联 deliver Promise')
      assert.equal(host.state.delivered.length, 1)
      assert.equal(host.state.delivered[0].message.content[0].text, '你好')

      // turn / status 事件上报。
      host.emit('session/event', { id: ready.sessionId }, { type: 'turn/start', data: { turn: 1 }, time: Date.now() })
      host.emit('session/event', { id: ready.sessionId }, { type: 'turn/end', data: { turn: 1, reason: 'completed' }, time: Date.now() })
      await hub.waitFor((frame) => frame.type === 'event' && frame.event === 'turn.started')
      const finished = await hub.waitFor((frame) => frame.type === 'event' && frame.event === 'turn.finished')
      assert.equal(finished.reason, 'completed')
      host.emit('agent/status', { agent: { id: ready.sessionId }, status: 'running' })
      const statusEvent = await hub.waitFor(
        (frame) => frame.type === 'event' && frame.event === 'status' && frame.status === 'running',
      )
      assert.equal(statusEvent.sessionId, ready.sessionId)

      // 卸载清理。
      const dispose = host.state.effects[0]
      assert.equal(typeof dispose, 'function')
      await dispose()
      assert.equal(host.state.tools.size, 0, '工具应被注销')
      assert.equal(host.state.sections.length, 0, '提示词 section 应被注销')
      assert.ok(host.state.disposed.includes(ready.sessionId), 'agent handle 应被 dispose')
      assert.equal(fs.existsSync(markerFile), false, 'ready.json 应被删除')
      await waitFor(() => hub.sockets.size === 0, 1000)
      assert.equal(hub.sockets.size, 0, 'hub 连接应被关闭')
    } finally {
      restore()
      await hub.stop()
    }
  })

  await check('room_say：tool_call 转给 hub，tool_result / 错误 message 交回模型', async () => {
    const dirs = newDirs('room-say')
    const toolCalls = []
    const hub = new FakeHub({
      socketPath: dirs.socketPath,
      agentId: 'a_room',
      token: 't-room',
      onToolCall: (frame, _hub, socket) => {
        toolCalls.push(frame)
        const result =
          frame.args?.text === '空房间'
            ? {
                type: 'tool_result',
                requestId: frame.requestId,
                ok: false,
                error: { code: 'NOT_MEMBER', message: '你不在这个房间', hint: '先 room_enter', retryable: false },
              }
            : {
                type: 'tool_result',
                requestId: frame.requestId,
                ok: true,
                result: { ok: true, messageId: 'm-7', seq: 7 },
              }
        socket.write(`${JSON.stringify(result)}\n`)
      },
    })
    await hub.start()
    const host = makeFakeHost()
    const restore = setEnv({
      AG_HUB_SOCKET: dirs.socketPath,
      AG_AGENT_ID: 'a_room',
      AG_AGENT_ROLE: 'niuma',
      AG_AGENT_TOKEN: 't-room',
      AG_AGENT_DIR: dirs.agentDir,
      AG_PLUGIN_QUIET: '1',
    })
    try {
      apply(host.ctx, {})
      const ready = await hub.waitForType('ready')
      assert.deepEqual([...host.state.tools.keys()], EXPECTED_TOOLS)

      const tool = host.state.tools.get('room_say')
      assert.match(tool.description, /投递信封/)
      assert.deepEqual(tool.parameters.required, ['roomId', 'text'])
      assert.equal(tool.parameters.properties.roomId.type, 'string')
      assert.equal(tool.parameters.properties.mentions.type, 'array')
      assert.equal(tool.parameters.properties.mentions.items.type, 'string')
      assert.equal(tool.output.schema.type, 'object')

      // 成功：hub 的 result 原样交回模型（hub 路由返回 {ok:true, messageId, seq}）。
      const success = await tool.execute(
        { roomId: 'r-1', text: '收到，我去做', mentions: ['m-lead'] },
        { signal: new AbortController().signal, callId: 'call-room-1' },
      )
      assert.deepEqual(success, { ok: true, messageId: 'm-7', seq: 7 })
      const call = toolCalls.at(-1)
      assert.equal(call.type, 'tool_call')
      assert.equal(call.tool, 'room_say')
      assert.equal(call.agentId, 'a_room')
      assert.equal(call.sessionId, ready.sessionId)
      assert.deepEqual(call.args, { roomId: 'r-1', text: '收到，我去做', mentions: ['m-lead'] })

      // 失败：hub 的 error.message 必须作为工具错误抛给模型。
      await assert.rejects(
        () =>
          tool.execute(
            { roomId: 'r-2', text: '空房间' },
            { signal: new AbortController().signal, callId: 'call-room-2' },
          ),
        (error) => {
          assert.match(error.message, /\[NOT_MEMBER\]/)
          assert.match(error.message, /你不在这个房间/)
          assert.match(error.message, /先 room_enter/)
          return true
        },
      )
      assert.equal(toolCalls.at(-1).args.text, '空房间')
      await host.state.effects[0]()
    } finally {
      restore()
      await hub.stop()
    }
  })

  await check('task_create：tool_call 转发 requirementId/title 等参数，tool_result 回传', async () => {
    const dirs = newDirs('task-create')
    const toolCalls = []
    const hub = new FakeHub({
      socketPath: dirs.socketPath,
      agentId: 'a_task_leader',
      token: 't-task',
      onToolCall: (frame, _hub, socket) => {
        toolCalls.push(frame)
        const result =
          frame.args?.title === '越权任务'
            ? {
                type: 'tool_result',
                requestId: frame.requestId,
                ok: false,
                error: {
                  code: 'NOT_LEADER',
                  message: '只有 leader 能在需求下建任务',
                  hint: '找 leader 建',
                  retryable: false,
                },
              }
            : {
                type: 'tool_result',
                requestId: frame.requestId,
                ok: true,
                result: {
                  ok: true,
                  task: {
                    id: 't-9',
                    requirementId: frame.args?.requirementId ?? null,
                    title: frame.args?.title ?? null,
                    description: frame.args?.description ?? null,
                    assignee: frame.args?.assignee ?? null,
                  },
                },
              }
        socket.write(`${JSON.stringify(result)}\n`)
      },
    })
    await hub.start()
    const host = makeFakeHost()
    const restore = setEnv({
      AG_HUB_SOCKET: dirs.socketPath,
      AG_AGENT_ID: 'a_task_leader',
      AG_AGENT_ROLE: 'leader',
      AG_AGENT_TOKEN: 't-task',
      AG_AGENT_DIR: dirs.agentDir,
      AG_PLUGIN_QUIET: '1',
    })
    try {
      apply(host.ctx, {})
      const ready = await hub.waitForType('ready')
      const tool = host.state.tools.get('task_create')
      assert.ok(tool, 'task_create 应已注册')
      assert.match(tool.description, /leader/)
      assert.deepEqual(tool.parameters.required, ['requirementId', 'title'])
      assert.equal(tool.parameters.properties.assignee.type, 'string')

      const args = {
        requirementId: 'req-1',
        title: '实现 room_read',
        description: '读消息并推进水位',
        assignee: 'a_niuma',
      }
      const created = await tool.execute(args, { signal: new AbortController().signal, callId: 'call-task-1' })
      assert.deepEqual(created, {
        ok: true,
        task: {
          id: 't-9',
          requirementId: 'req-1',
          title: '实现 room_read',
          description: '读消息并推进水位',
          assignee: 'a_niuma',
        },
      })
      const call = toolCalls.at(-1)
      assert.equal(call.type, 'tool_call')
      assert.equal(call.tool, 'task_create')
      assert.equal(call.agentId, 'a_task_leader')
      assert.equal(call.sessionId, ready.sessionId)
      assert.deepEqual(call.args, args)

      // 失败：hub 的 ok:false 也走与 room_say 相同的工具错误格式。
      await assert.rejects(
        () =>
          tool.execute(
            { requirementId: 'req-1', title: '越权任务' },
            { signal: new AbortController().signal, callId: 'call-task-2' },
          ),
        (error) => {
          assert.match(error.message, /\[NOT_LEADER\]/)
          assert.match(error.message, /只有 leader 能在需求下建任务/)
          assert.match(error.message, /找 leader 建/)
          return true
        },
      )
      assert.equal(toolCalls.at(-1).args.title, '越权任务')
      await host.state.effects[0]()
    } finally {
      restore()
      await hub.stop()
    }
  })

  await check('task_assign：tool_call 转发 taskId/agentId，FORBIDDEN 错误回传模型', async () => {
    const dirs = newDirs('task-assign')
    const toolCalls = []
    const hub = new FakeHub({
      socketPath: dirs.socketPath,
      agentId: 'a_task_assign_leader',
      token: 't-task-assign',
      onToolCall: (frame, _hub, socket) => {
        toolCalls.push(frame)
        const result =
          frame.args?.agentId === 'a_outsider'
            ? {
                type: 'tool_result',
                requestId: frame.requestId,
                ok: false,
                error: {
                  code: 'FORBIDDEN',
                  message: '只能指派给自己的下属',
                  hint: '先用 worker_list 看自己的下属',
                  retryable: false,
                },
              }
            : {
                type: 'tool_result',
                requestId: frame.requestId,
                ok: true,
                result: {
                  ok: true,
                  task: {
                    id: frame.args?.taskId ?? null,
                    assigneeAgentId: frame.args?.agentId || null,
                  },
                },
              }
        socket.write(`${JSON.stringify(result)}\n`)
      },
    })
    await hub.start()
    const host = makeFakeHost()
    const restore = setEnv({
      AG_HUB_SOCKET: dirs.socketPath,
      AG_AGENT_ID: 'a_task_assign_leader',
      AG_AGENT_ROLE: 'leader',
      AG_AGENT_TOKEN: 't-task-assign',
      AG_AGENT_DIR: dirs.agentDir,
      AG_PLUGIN_QUIET: '1',
    })
    try {
      apply(host.ctx, {})
      const ready = await hub.waitForType('ready')
      const tool = host.state.tools.get('task_assign')
      assert.ok(tool, 'task_assign 应已注册')
      assert.match(tool.description, /指派给下属/)
      assert.deepEqual(tool.parameters.required, ['taskId'])
      assert.deepEqual(Object.keys(tool.parameters.properties), ['taskId', 'agentId'])

      const args = { taskId: 't-1', agentId: 'a_niuma_1' }
      const assigned = await tool.execute(args, { signal: new AbortController().signal, callId: 'call-assign-1' })
      assert.deepEqual(assigned, { ok: true, task: { id: 't-1', assigneeAgentId: 'a_niuma_1' } })
      const call = toolCalls.at(-1)
      assert.equal(call.type, 'tool_call')
      assert.equal(call.tool, 'task_assign')
      assert.equal(call.agentId, 'a_task_assign_leader')
      assert.equal(call.sessionId, ready.sessionId)
      assert.deepEqual(call.args, args, 'taskId/agentId 应原样转发')

      // agentId 为空表示取消指派：只传 taskId 时不应凭空补 agentId。
      const cleared = await tool.execute(
        { taskId: 't-1' },
        { signal: new AbortController().signal, callId: 'call-assign-2' },
      )
      assert.deepEqual(cleared, { ok: true, task: { id: 't-1', assigneeAgentId: null } })
      assert.deepEqual(toolCalls.at(-1).args, { taskId: 't-1' })

      // 失败：hub 的 FORBIDDEN 也变成 [CODE] message（提示：hint）交回模型。
      await assert.rejects(
        () =>
          tool.execute(
            { taskId: 't-2', agentId: 'a_outsider' },
            { signal: new AbortController().signal, callId: 'call-assign-3' },
          ),
        (error) => {
          assert.match(error.message, /\[FORBIDDEN\]/)
          assert.match(error.message, /只能指派给自己的下属/)
          assert.match(error.message, /先用 worker_list 看自己的下属/)
          return true
        },
      )
      assert.equal(toolCalls.at(-1).args.agentId, 'a_outsider')
      await host.state.effects[0]()
    } finally {
      restore()
      await hub.stop()
    }
  })

  await check('requirement_update：tool_call 转发 id/acceptance，FORBIDDEN 错误回传模型', async () => {
    const dirs = newDirs('requirement-update')
    const toolCalls = []
    const hub = new FakeHub({
      socketPath: dirs.socketPath,
      agentId: 'a_req_update_leader',
      token: 't-req-update',
      onToolCall: (frame, _hub, socket) => {
        toolCalls.push(frame)
        const result =
          frame.args?.id === 'req-not-mine'
            ? {
                type: 'tool_result',
                requestId: frame.requestId,
                ok: false,
                error: {
                  code: 'FORBIDDEN',
                  message: '只能改自己负责的需求',
                  hint: '先用 requirement_read 确认负责人',
                  retryable: false,
                },
              }
            : {
                type: 'tool_result',
                requestId: frame.requestId,
                ok: true,
                result: {
                  ok: true,
                  requirement: {
                    id: frame.args?.id ?? null,
                    title: frame.args?.title ?? null,
                    acceptance: frame.args?.acceptance ?? null,
                  },
                },
              }
        socket.write(`${JSON.stringify(result)}\n`)
      },
    })
    await hub.start()
    const host = makeFakeHost()
    const restore = setEnv({
      AG_HUB_SOCKET: dirs.socketPath,
      AG_AGENT_ID: 'a_req_update_leader',
      AG_AGENT_ROLE: 'leader',
      AG_AGENT_TOKEN: 't-req-update',
      AG_AGENT_DIR: dirs.agentDir,
      AG_PLUGIN_QUIET: '1',
    })
    try {
      apply(host.ctx, {})
      const ready = await hub.waitForType('ready')
      const tool = host.state.tools.get('requirement_update')
      assert.ok(tool, 'requirement_update 应已注册')
      assert.match(tool.description, /leader/)
      assert.deepEqual(tool.parameters.required, ['id'])
      assert.deepEqual(Object.keys(tool.parameters.properties), [
        'id',
        'title',
        'description',
        'goal',
        'acceptance',
        'constraints',
      ])
      assert.equal(tool.parameters.additionalProperties, false, '应拒绝未声明的参数')

      // 成功：只传 id + acceptance 时原样转发，不凭空补其他字段。
      const args = { id: 'req-1', acceptance: '刷新令牌轮换后旧 token 立即失效' }
      const updated = await tool.execute(args, { signal: new AbortController().signal, callId: 'call-req-update-1' })
      assert.deepEqual(updated, {
        ok: true,
        requirement: { id: 'req-1', title: null, acceptance: '刷新令牌轮换后旧 token 立即失效' },
      })
      const call = toolCalls.at(-1)
      assert.equal(call.type, 'tool_call')
      assert.equal(call.tool, 'requirement_update')
      assert.equal(call.agentId, 'a_req_update_leader')
      assert.equal(call.sessionId, ready.sessionId)
      assert.deepEqual(call.args, args, 'id/acceptance 应原样转发')

      // 失败：hub 的 FORBIDDEN 也变成 [CODE] message（提示：hint）交回模型。
      await assert.rejects(
        () =>
          tool.execute(
            { id: 'req-not-mine', acceptance: '改成别人的验收口径' },
            { signal: new AbortController().signal, callId: 'call-req-update-2' },
          ),
        (error) => {
          assert.match(error.message, /\[FORBIDDEN\]/)
          assert.match(error.message, /只能改自己负责的需求/)
          assert.match(error.message, /先用 requirement_read 确认负责人/)
          return true
        },
      )
      assert.equal(toolCalls.at(-1).args.id, 'req-not-mine')
      await host.state.effects[0]()
    } finally {
      restore()
      await hub.stop()
    }
  })

  await check('worker_spawn：tool_call 转发 name/taskId，tool_result 回传下属信息', async () => {
    const dirs = newDirs('worker-spawn')
    const toolCalls = []
    const hub = new FakeHub({
      socketPath: dirs.socketPath,
      agentId: 'a_worker_leader',
      token: 't-worker',
      onToolCall: (frame, _hub, socket) => {
        toolCalls.push(frame)
        const result =
          frame.args?.name === '重名'
            ? {
                type: 'tool_result',
                requestId: frame.requestId,
                ok: false,
                error: { code: 'NAME_TAKEN', message: '已经有同名下属', hint: '换个名字', retryable: false },
              }
            : {
                type: 'tool_result',
                requestId: frame.requestId,
                ok: true,
                result: {
                  ok: true,
                  agent: {
                    id: 'a_w1',
                    name: frame.args?.name ?? null,
                    role: 'niuma',
                    leaderId: 'a_worker_leader',
                  },
                  worktreePath: '',
                },
              }
        socket.write(`${JSON.stringify(result)}\n`)
      },
    })
    await hub.start()
    const host = makeFakeHost()
    const restore = setEnv({
      AG_HUB_SOCKET: dirs.socketPath,
      AG_AGENT_ID: 'a_worker_leader',
      AG_AGENT_ROLE: 'leader',
      AG_AGENT_TOKEN: 't-worker',
      AG_AGENT_DIR: dirs.agentDir,
      AG_PLUGIN_QUIET: '1',
    })
    try {
      apply(host.ctx, {})
      const ready = await hub.waitForType('ready')
      const tool = host.state.tools.get('worker_spawn')
      assert.ok(tool, 'worker_spawn 应已注册')
      assert.match(tool.description, /leader/)
      assert.deepEqual(tool.parameters.required, [])
      assert.deepEqual(Object.keys(tool.parameters.properties), ['name', 'taskId'])

      const spawned = await tool.execute(
        { name: '小牛' },
        { signal: new AbortController().signal, callId: 'call-worker-1' },
      )
      assert.deepEqual(spawned, {
        ok: true,
        agent: { id: 'a_w1', name: '小牛', role: 'niuma', leaderId: 'a_worker_leader' },
        worktreePath: '',
      })
      const firstCall = toolCalls.at(-1)
      assert.equal(firstCall.type, 'tool_call')
      assert.equal(firstCall.tool, 'worker_spawn')
      assert.equal(firstCall.agentId, 'a_worker_leader')
      assert.equal(firstCall.sessionId, ready.sessionId)
      assert.deepEqual(firstCall.args, { name: '小牛' }, '未传可选项时不应凭空补参数')

      const assigned = await tool.execute(
        { name: '小牛2', taskId: 't-1' },
        { signal: new AbortController().signal, callId: 'call-worker-2' },
      )
      assert.equal(assigned.agent.name, '小牛2')
      assert.deepEqual(toolCalls.at(-1).args, { name: '小牛2', taskId: 't-1' })

      // 失败：hub 的 error 同样变成 [CODE] message（提示：hint）。
      await assert.rejects(
        () =>
          tool.execute({ name: '重名' }, { signal: new AbortController().signal, callId: 'call-worker-3' }),
        (error) => {
          assert.match(error.message, /\[NAME_TAKEN\]/)
          assert.match(error.message, /已经有同名下属/)
          assert.match(error.message, /换个名字/)
          return true
        },
      )
      await host.state.effects[0]()
    } finally {
      restore()
      await hub.stop()
    }
  })

  await check('repo_read：tool_call 转发 projectId/path/行范围，tool_result 回传', async () => {
    const dirs = newDirs('repo-read')
    const toolCalls = []
    const hub = new FakeHub({
      socketPath: dirs.socketPath,
      agentId: 'a_repo_leader',
      token: 't-repo',
      onToolCall: (frame, _hub, socket) => {
        toolCalls.push(frame)
        const result =
          frame.args?.path === 'missing.ts'
            ? {
                type: 'tool_result',
                requestId: frame.requestId,
                ok: false,
                error: {
                  code: 'PATH_NOT_FOUND',
                  message: '仓库里没有这个文件',
                  hint: '先用 repo_tree 看目录',
                  retryable: false,
                },
              }
            : {
                type: 'tool_result',
                requestId: frame.requestId,
                ok: true,
                result: {
                  ok: true,
                  file: {
                    path: frame.args?.path ?? null,
                    startLine: frame.args?.startLine ?? 1,
                    endLine: frame.args?.endLine ?? null,
                    content: 'export const answer = 42\n',
                  },
                },
              }
        socket.write(`${JSON.stringify(result)}\n`)
      },
    })
    await hub.start()
    const host = makeFakeHost()
    const restore = setEnv({
      AG_HUB_SOCKET: dirs.socketPath,
      AG_AGENT_ID: 'a_repo_leader',
      AG_AGENT_ROLE: 'leader',
      AG_AGENT_TOKEN: 't-repo',
      AG_AGENT_DIR: dirs.agentDir,
      AG_PLUGIN_QUIET: '1',
    })
    try {
      apply(host.ctx, {})
      const ready = await hub.waitForType('ready')
      assert.deepEqual([...host.state.tools.keys()], EXPECTED_TOOLS)
      const tool = host.state.tools.get('repo_read')
      assert.ok(tool, 'repo_read 应已注册')
      assert.match(tool.description, /leader/)
      assert.deepEqual(tool.parameters.required, ['projectId', 'path'])
      assert.equal(tool.parameters.properties.startLine.type, 'number')

      const args = { projectId: 'p-1', path: 'src/app.ts', startLine: 10, endLine: 20 }
      const read = await tool.execute(args, { signal: new AbortController().signal, callId: 'call-repo-1' })
      assert.deepEqual(read, {
        ok: true,
        file: {
          path: 'src/app.ts',
          startLine: 10,
          endLine: 20,
          content: 'export const answer = 42\n',
        },
      })
      const call = toolCalls.at(-1)
      assert.equal(call.type, 'tool_call')
      assert.equal(call.tool, 'repo_read')
      assert.equal(call.agentId, 'a_repo_leader')
      assert.equal(call.sessionId, ready.sessionId)
      assert.deepEqual(call.args, args)

      // 只传必填时不应凭空补行范围。
      await tool.execute(
        { projectId: 'p-1', path: 'README.md' },
        { signal: new AbortController().signal, callId: 'call-repo-2' },
      )
      assert.deepEqual(toolCalls.at(-1).args, { projectId: 'p-1', path: 'README.md' })

      // 失败：hub 的 error 变成 [CODE] message（提示：hint）交回模型。
      await assert.rejects(
        () =>
          tool.execute(
            { projectId: 'p-1', path: 'missing.ts' },
            { signal: new AbortController().signal, callId: 'call-repo-3' },
          ),
        (error) => {
          assert.match(error.message, /\[PATH_NOT_FOUND\]/)
          assert.match(error.message, /仓库里没有这个文件/)
          assert.match(error.message, /先用 repo_tree 看目录/)
          return true
        },
      )
      await host.state.effects[0]()
    } finally {
      restore()
      await hub.stop()
    }
  })

  await check('container_exec：tool_call 转发 containerId/command/timeoutMs，tool_result 回传', async () => {
    const dirs = newDirs('container-exec')
    const toolCalls = []
    const hub = new FakeHub({
      socketPath: dirs.socketPath,
      agentId: 'a_container',
      token: 't-container',
      onToolCall: (frame, _hub, socket) => {
        toolCalls.push(frame)
        const result =
          frame.args?.command === 'sleep 999'
            ? {
                type: 'tool_result',
                requestId: frame.requestId,
                ok: false,
                error: {
                  code: 'EXEC_TIMEOUT',
                  message: '容器内命令执行超时',
                  hint: '缩小命令范围或加大 timeoutMs',
                  retryable: true,
                },
              }
            : {
                type: 'tool_result',
                requestId: frame.requestId,
                ok: true,
                result: {
                  ok: true,
                  containerId: frame.args?.containerId ?? null,
                  exitCode: 0,
                  stdout: 'ok\n',
                  stderr: '',
                },
              }
        socket.write(`${JSON.stringify(result)}\n`)
      },
    })
    await hub.start()
    const host = makeFakeHost()
    const restore = setEnv({
      AG_HUB_SOCKET: dirs.socketPath,
      AG_AGENT_ID: 'a_container',
      AG_AGENT_ROLE: 'niuma',
      AG_AGENT_TOKEN: 't-container',
      AG_AGENT_DIR: dirs.agentDir,
      AG_PLUGIN_QUIET: '1',
    })
    try {
      apply(host.ctx, {})
      const ready = await hub.waitForType('ready')
      const tool = host.state.tools.get('container_exec')
      assert.ok(tool, 'container_exec 应已注册')
      assert.deepEqual(tool.parameters.required, ['containerId', 'command'])
      assert.equal(tool.parameters.properties.timeoutMs.type, 'number')

      const args = { containerId: 'c-1', command: 'npm test', timeoutMs: 90000 }
      const executed = await tool.execute(args, { signal: new AbortController().signal, callId: 'call-exec-1' })
      assert.deepEqual(executed, { ok: true, containerId: 'c-1', exitCode: 0, stdout: 'ok\n', stderr: '' })
      const call = toolCalls.at(-1)
      assert.equal(call.type, 'tool_call')
      assert.equal(call.tool, 'container_exec')
      assert.equal(call.agentId, 'a_container')
      assert.equal(call.sessionId, ready.sessionId)
      assert.deepEqual(call.args, args)

      // 只传必填时应原样转发，不补 timeoutMs。
      await tool.execute(
        { containerId: 'c-1', command: 'uname -a' },
        { signal: new AbortController().signal, callId: 'call-exec-2' },
      )
      assert.deepEqual(toolCalls.at(-1).args, { containerId: 'c-1', command: 'uname -a' })

      await assert.rejects(
        () =>
          tool.execute(
            { containerId: 'c-1', command: 'sleep 999' },
            { signal: new AbortController().signal, callId: 'call-exec-3' },
          ),
        (error) => {
          assert.match(error.message, /\[EXEC_TIMEOUT\]/)
          assert.match(error.message, /容器内命令执行超时/)
          assert.match(error.message, /缩小命令范围或加大 timeoutMs/)
          return true
        },
      )
      await host.state.effects[0]()
    } finally {
      restore()
      await hub.stop()
    }
  })

  await check('container_create：mount/env/ports 等复杂参数原样转发，tool_result 回传', async () => {
    const dirs = newDirs('container-create')
    const toolCalls = []
    const hub = new FakeHub({
      socketPath: dirs.socketPath,
      agentId: 'a_container_leader',
      token: 't-container-create',
      onToolCall: (frame, _hub, socket) => {
        toolCalls.push(frame)
        socket.write(
          `${JSON.stringify({
            type: 'tool_result',
            requestId: frame.requestId,
            ok: true,
            result: {
              ok: true,
              container: {
                id: 'c-9',
                projectId: frame.args?.projectId ?? null,
                mode: frame.args?.mode ?? null,
                image: frame.args?.image ?? null,
                status: 'running',
              },
            },
          })}\n`,
        )
      },
    })
    await hub.start()
    const host = makeFakeHost()
    const restore = setEnv({
      AG_HUB_SOCKET: dirs.socketPath,
      AG_AGENT_ID: 'a_container_leader',
      AG_AGENT_ROLE: 'leader',
      AG_AGENT_TOKEN: 't-container-create',
      AG_AGENT_DIR: dirs.agentDir,
      AG_PLUGIN_QUIET: '1',
    })
    try {
      apply(host.ctx, {})
      const ready = await hub.waitForType('ready')
      const tool = host.state.tools.get('container_create')
      assert.ok(tool, 'container_create 应已注册')
      assert.deepEqual(tool.parameters.required, ['projectId', 'mode'])
      assert.deepEqual(tool.parameters.properties.mode.enum, ['mount', 'clone'])

      const args = {
        projectId: 'p-1',
        image: 'ag/sandbox:1',
        mode: 'mount',
        mounts: [{ source: '/tmp/workspaces/p-1/repo', target: '/work' }],
        env: { NODE_ENV: 'test', CI: '1' },
        ports: [{ containerPort: 3000, hostPort: 13000 }],
        cpus: 2,
        memory: '2g',
        workdir: '/work',
        start: true,
      }
      const created = await tool.execute(args, { signal: new AbortController().signal, callId: 'call-create-1' })
      assert.deepEqual(created, {
        ok: true,
        container: { id: 'c-9', projectId: 'p-1', mode: 'mount', image: 'ag/sandbox:1', status: 'running' },
      })
      const call = toolCalls.at(-1)
      assert.equal(call.type, 'tool_call')
      assert.equal(call.tool, 'container_create')
      assert.equal(call.sessionId, ready.sessionId)
      assert.deepEqual(call.args, args, 'mount/env/ports 等复杂参数应原样转发')

      // 只传必填 + ref 时不应凭空补其它参数。
      await tool.execute(
        { projectId: 'p-1', mode: 'clone', ref: 'main' },
        { signal: new AbortController().signal, callId: 'call-create-2' },
      )
      assert.deepEqual(toolCalls.at(-1).args, { projectId: 'p-1', mode: 'clone', ref: 'main' })
      await host.state.effects[0]()
    } finally {
      restore()
      await hub.stop()
    }
  })

  await check('meeting_request：tool_call 转发 title/inviteAgentIds，tool_result 回传会议与房间', async () => {
    const dirs = newDirs('meeting-request')
    const toolCalls = []
    const hub = new FakeHub({
      socketPath: dirs.socketPath,
      agentId: 'a_meeting_leader',
      token: 't-meeting',
      onToolCall: (frame, _hub, socket) => {
        toolCalls.push(frame)
        const result =
          frame.args?.title === '重复会议'
            ? {
                type: 'tool_result',
                requestId: frame.requestId,
                ok: false,
                error: {
                  code: 'LEADER_HAS_PENDING',
                  message: '你还有未完成的待办',
                  hint: '先用 meeting_close 收尾当前会议',
                  retryable: false,
                },
              }
            : {
                type: 'tool_result',
                requestId: frame.requestId,
                ok: true,
                result: {
                  ok: true,
                  meeting: {
                    id: 'mt_1',
                    roomId: 'room_mt_1',
                    leaderId: 'a_meeting_leader',
                    title: frame.args?.title ?? null,
                    status: 'open',
                    createdAt: 1700000000000,
                  },
                  room: { id: 'room_mt_1', name: frame.args?.title ?? null, kind: 'meeting' },
                  todo: {
                    id: 'td_1',
                    kind: 'meeting',
                    leaderId: 'a_meeting_leader',
                    title: frame.args?.title ?? null,
                    status: 'pending',
                    refId: 'mt_1',
                    createdAt: 1700000000000,
                  },
                },
              }
        socket.write(`${JSON.stringify(result)}\n`)
      },
    })
    await hub.start()
    const host = makeFakeHost()
    const restore = setEnv({
      AG_HUB_SOCKET: dirs.socketPath,
      AG_AGENT_ID: 'a_meeting_leader',
      AG_AGENT_ROLE: 'leader',
      AG_AGENT_TOKEN: 't-meeting',
      AG_AGENT_DIR: dirs.agentDir,
      AG_PLUGIN_QUIET: '1',
    })
    try {
      apply(host.ctx, {})
      const ready = await hub.waitForType('ready')
      const tool = host.state.tools.get('meeting_request')
      assert.ok(tool, 'meeting_request 应已注册')
      assert.deepEqual(tool.parameters.required, ['title'])
      assert.deepEqual(Object.keys(tool.parameters.properties), ['title', 'inviteAgentIds'])

      const args = { title: '需求对齐会', inviteAgentIds: ['a_niuma_1', 'a_niuma_2'] }
      const created = await tool.execute(args, { signal: new AbortController().signal, callId: 'call-meeting-1' })
      assert.deepEqual(created.meeting, {
        id: 'mt_1',
        roomId: 'room_mt_1',
        leaderId: 'a_meeting_leader',
        title: '需求对齐会',
        status: 'open',
        createdAt: 1700000000000,
      })
      assert.equal(created.room.id, 'room_mt_1')
      assert.equal(created.todo.kind, 'meeting')
      assert.equal(created.todo.status, 'pending')
      const call = toolCalls.at(-1)
      assert.equal(call.type, 'tool_call')
      assert.equal(call.tool, 'meeting_request')
      assert.equal(call.agentId, 'a_meeting_leader')
      assert.equal(call.sessionId, ready.sessionId)
      assert.deepEqual(call.args, args, 'title/inviteAgentIds 应原样转发')

      // 只传必填时不应凭空补 inviteAgentIds。
      await tool.execute({ title: '临时碰头' }, { signal: new AbortController().signal, callId: 'call-meeting-2' })
      assert.deepEqual(toolCalls.at(-1).args, { title: '临时碰头' })

      // 失败：hub 的 error 变成 [CODE] message（提示：hint）。
      await assert.rejects(
        () =>
          tool.execute({ title: '重复会议' }, { signal: new AbortController().signal, callId: 'call-meeting-3' }),
        (error) => {
          assert.match(error.message, /\[LEADER_HAS_PENDING\]/)
          assert.match(error.message, /你还有未完成的待办/)
          assert.match(error.message, /先用 meeting_close 收尾当前会议/)
          return true
        },
      )
      await host.state.effects[0]()
    } finally {
      restore()
      await hub.stop()
    }
  })

  await check('approval_decide：tool_call 转发 approvalId/decision，tool_result 回传审批结果', async () => {
    const dirs = newDirs('approval-decide')
    const toolCalls = []
    const hub = new FakeHub({
      socketPath: dirs.socketPath,
      agentId: 'a_approval_leader',
      token: 't-approval',
      onToolCall: (frame, _hub, socket) => {
        toolCalls.push(frame)
        const result =
          frame.args?.approvalId === 'ap_missing'
            ? {
                type: 'tool_result',
                requestId: frame.requestId,
                ok: false,
                error: {
                  code: 'APPROVAL_NOT_FOUND',
                  message: '没有这条审批',
                  hint: '核对 approvalId，或等下属重新发起',
                  retryable: false,
                },
              }
            : {
                type: 'tool_result',
                requestId: frame.requestId,
                ok: true,
                result: {
                  ok: true,
                  approval: {
                    id: 'ap_9',
                    requesterAgentId: 'a_niuma_1',
                    deciderAgentId: 'a_approval_leader',
                    kind: 'merge',
                    status: frame.args?.decision ?? null,
                    createdAt: 1700000000000,
                    resolvedAt: 1700000001000,
                  },
                  todo: {
                    id: 'td_9',
                    kind: 'approval',
                    leaderId: 'a_approval_leader',
                    title: '审批 merge',
                    status: 'done',
                    refId: 'ap_9',
                    createdAt: 1700000000000,
                    resolvedAt: 1700000001000,
                  },
                },
              }
        socket.write(`${JSON.stringify(result)}\n`)
      },
    })
    await hub.start()
    const host = makeFakeHost()
    const restore = setEnv({
      AG_HUB_SOCKET: dirs.socketPath,
      AG_AGENT_ID: 'a_approval_leader',
      AG_AGENT_ROLE: 'leader',
      AG_AGENT_TOKEN: 't-approval',
      AG_AGENT_DIR: dirs.agentDir,
      AG_PLUGIN_QUIET: '1',
    })
    try {
      apply(host.ctx, {})
      const ready = await hub.waitForType('ready')
      const tool = host.state.tools.get('approval_decide')
      assert.ok(tool, 'approval_decide 应已注册')
      assert.deepEqual(tool.parameters.required, ['approvalId', 'decision'])
      assert.deepEqual(tool.parameters.properties.decision.enum, ['approved', 'rejected'])

      const args = { approvalId: 'ap_9', decision: 'approved' }
      const decided = await tool.execute(args, { signal: new AbortController().signal, callId: 'call-approval-1' })
      assert.equal(decided.ok, true)
      assert.equal(decided.approval.id, 'ap_9')
      assert.equal(decided.approval.status, 'approved')
      assert.equal(decided.todo.status, 'done')
      const call = toolCalls.at(-1)
      assert.equal(call.type, 'tool_call')
      assert.equal(call.tool, 'approval_decide')
      assert.equal(call.agentId, 'a_approval_leader')
      assert.equal(call.sessionId, ready.sessionId)
      assert.deepEqual(call.args, args)

      // 驳回同样是 approved / rejected 二元决定，原样转发。
      await tool.execute(
        { approvalId: 'ap_9', decision: 'rejected' },
        { signal: new AbortController().signal, callId: 'call-approval-2' },
      )
      assert.deepEqual(toolCalls.at(-1).args, { approvalId: 'ap_9', decision: 'rejected' })

      // 失败：hub 的 error 变成 [CODE] message（提示：hint）。
      await assert.rejects(
        () =>
          tool.execute(
            { approvalId: 'ap_missing', decision: 'approved' },
            { signal: new AbortController().signal, callId: 'call-approval-3' },
          ),
        (error) => {
          assert.match(error.message, /\[APPROVAL_NOT_FOUND\]/)
          assert.match(error.message, /没有这条审批/)
          assert.match(error.message, /核对 approvalId/)
          return true
        },
      )
      await host.state.effects[0]()
    } finally {
      restore()
      await hub.stop()
    }
  })

  await check('memory_capture：kind 六类枚举，tool_call 转发项目/scope/refs，tool_result 回传', async () => {
    const dirs = newDirs('memory-capture')
    const toolCalls = []
    const hub = new FakeHub({
      socketPath: dirs.socketPath,
      agentId: 'a_mem_leader',
      token: 't-mem',
      onToolCall: (frame, _hub, socket) => {
        toolCalls.push(frame)
        socket.write(
          `${JSON.stringify({
            type: 'tool_result',
            requestId: frame.requestId,
            ok: true,
            result: {
              ok: true,
              id: 'm-7f2a',
              path: 'memory/2026-11/m-7f2a.md',
            },
          })}\n`,
        )
      },
    })
    await hub.start()
    const host = makeFakeHost()
    const restore = setEnv({
      AG_HUB_SOCKET: dirs.socketPath,
      AG_AGENT_ID: 'a_mem_leader',
      AG_AGENT_ROLE: 'leader',
      AG_AGENT_TOKEN: 't-mem',
      AG_AGENT_DIR: dirs.agentDir,
      AG_PLUGIN_QUIET: '1',
    })
    try {
      apply(host.ctx, {})
      const ready = await hub.waitForType('ready')
      const tool = host.state.tools.get('memory_capture')
      assert.ok(tool, 'memory_capture 应已注册')
      assert.match(tool.description, /leader/)
      assert.deepEqual(tool.parameters.required, ['projectId', 'text', 'kind', 'scope'])
      assert.deepEqual(Object.keys(tool.parameters.properties), [
        'projectId',
        'text',
        'kind',
        'scope',
        'refs',
        'supersedes',
      ])
      assert.deepEqual(tool.parameters.properties.kind.enum, [
        'decision',
        'fact',
        'constraint',
        'preference',
        'question',
        'handoff',
      ])

      const args = {
        projectId: 'p-1',
        text: '限流按用户维度算，不按 IP',
        kind: 'decision',
        scope: 'req-21',
        refs: ['mtg-20261124-限流方案'],
        supersedes: 'm-old',
      }
      const captured = await tool.execute(args, { signal: new AbortController().signal, callId: 'call-mem-1' })
      assert.deepEqual(captured, { ok: true, id: 'm-7f2a', path: 'memory/2026-11/m-7f2a.md' })
      const call = toolCalls.at(-1)
      assert.equal(call.type, 'tool_call')
      assert.equal(call.tool, 'memory_capture')
      assert.equal(call.agentId, 'a_mem_leader')
      assert.equal(call.sessionId, ready.sessionId)
      assert.deepEqual(call.args, args, 'kind/scope/refs/supersedes 应原样转发')

      // 只传必填时不应凭空补 refs / supersedes。
      await tool.execute(
        { projectId: 'p-1', text: 'Redis TTL 与窗口不一致', kind: 'fact', scope: 'project' },
        { signal: new AbortController().signal, callId: 'call-mem-2' },
      )
      assert.deepEqual(toolCalls.at(-1).args, {
        projectId: 'p-1',
        text: 'Redis TTL 与窗口不一致',
        kind: 'fact',
        scope: 'project',
      })
      await host.state.effects[0]()
    } finally {
      restore()
      await hub.stop()
    }
  })

  await check('kb_search：tool_call 转发 projectId/query/limit/kind，错误 message 交回模型', async () => {
    const dirs = newDirs('kb-search')
    const toolCalls = []
    const hub = new FakeHub({
      socketPath: dirs.socketPath,
      agentId: 'a_kb_niuma',
      token: 't-kb',
      onToolCall: (frame, _hub, socket) => {
        toolCalls.push(frame)
        const result =
          frame.args?.query === '离线'
            ? {
                type: 'tool_result',
                requestId: frame.requestId,
                ok: false,
                error: {
                  code: 'KB_NOT_INITIALIZED',
                  message: '知识库尚未初始化',
                  hint: '等 hub 完成 initKnowledge 后重试',
                  retryable: true,
                },
              }
            : {
                type: 'tool_result',
                requestId: frame.requestId,
                ok: true,
                result: {
                  ok: true,
                  total: 1,
                  results: [
                    {
                      id: 'm-7f2a',
                      type: 'memory',
                      kind: frame.args?.kind ?? null,
                      title: '限流按用户维度',
                      snippet: '限流按用户维度算，不按 IP',
                      path: 'memory/2026-11/m-7f2a.md',
                    },
                  ],
                },
              }
        socket.write(`${JSON.stringify(result)}\n`)
      },
    })
    await hub.start()
    const host = makeFakeHost()
    const restore = setEnv({
      AG_HUB_SOCKET: dirs.socketPath,
      AG_AGENT_ID: 'a_kb_niuma',
      AG_AGENT_ROLE: 'niuma',
      AG_AGENT_TOKEN: 't-kb',
      AG_AGENT_DIR: dirs.agentDir,
      AG_PLUGIN_QUIET: '1',
    })
    try {
      apply(host.ctx, {})
      const ready = await hub.waitForType('ready')
      const tool = host.state.tools.get('kb_search')
      assert.ok(tool, 'kb_search 应已注册')
      assert.deepEqual(tool.parameters.required, ['projectId', 'query'])
      assert.deepEqual(Object.keys(tool.parameters.properties), ['projectId', 'query', 'limit', 'kind'])
      assert.equal(tool.parameters.properties.limit.maximum, 20)

      const args = { projectId: 'p-1', query: '限流', limit: 5, kind: 'decision' }
      const found = await tool.execute(args, { signal: new AbortController().signal, callId: 'call-kb-1' })
      assert.equal(found.ok, true)
      assert.equal(found.total, 1)
      assert.equal(found.results[0].id, 'm-7f2a')
      assert.equal(found.results[0].kind, 'decision')
      const call = toolCalls.at(-1)
      assert.equal(call.type, 'tool_call')
      assert.equal(call.tool, 'kb_search')
      assert.equal(call.agentId, 'a_kb_niuma')
      assert.equal(call.sessionId, ready.sessionId)
      assert.deepEqual(call.args, args, 'projectId/query/limit/kind 应原样转发')

      // 只传必填时不应凭空补 limit / kind。
      await tool.execute(
        { projectId: 'p-1', query: '限流' },
        { signal: new AbortController().signal, callId: 'call-kb-2' },
      )
      assert.deepEqual(toolCalls.at(-1).args, { projectId: 'p-1', query: '限流' })

      // 失败：hub 的 error 变成 [CODE] message（提示：hint）（可重试）。
      await assert.rejects(
        () =>
          tool.execute(
            { projectId: 'p-1', query: '离线' },
            { signal: new AbortController().signal, callId: 'call-kb-3' },
          ),
        (error) => {
          assert.match(error.message, /\[KB_NOT_INITIALIZED\]/)
          assert.match(error.message, /知识库尚未初始化/)
          assert.match(error.message, /等 hub 完成 initKnowledge 后重试/)
          assert.match(error.message, /可重试/)
          return true
        },
      )
      await host.state.effects[0]()
    } finally {
      restore()
      await hub.stop()
    }
  })

  await check('boss_memory_add：tool_call 转发 projectId/category/text，错误 message 交回模型', async () => {
    const dirs = newDirs('boss-memory-add')
    const toolCalls = []
    const hub = new FakeHub({
      socketPath: dirs.socketPath,
      agentId: 'a_boss_mem_leader',
      token: 't-boss-mem',
      onToolCall: (frame, _hub, socket) => {
        toolCalls.push(frame)
        const result = frame.args?.projectId
          ? {
              type: 'tool_result',
              requestId: frame.requestId,
              ok: true,
              result: {
                ok: true,
                memory: {
                  id: 'bm_7f2a',
                  projectId: frame.args.projectId,
                  category: frame.args.category,
                  text: frame.args.text,
                  source: frame.args.source ?? null,
                  createdAt: '2026-11-26T08:00:00.000Z',
                  updatedAt: '2026-11-26T08:00:00.000Z',
                },
              },
            }
          : {
              type: 'tool_result',
              requestId: frame.requestId,
              ok: false,
              error: {
                code: 'NO_PROJECT',
                message: '无法确定项目',
                hint: '请传 projectId，或先建需求',
                retryable: false,
              },
            }
        socket.write(`${JSON.stringify(result)}\n`)
      },
    })
    await hub.start()
    const host = makeFakeHost()
    const restore = setEnv({
      AG_HUB_SOCKET: dirs.socketPath,
      AG_AGENT_ID: 'a_boss_mem_leader',
      AG_AGENT_ROLE: 'leader',
      AG_AGENT_TOKEN: 't-boss-mem',
      AG_AGENT_DIR: dirs.agentDir,
      AG_PLUGIN_QUIET: '1',
    })
    try {
      apply(host.ctx, {})
      const ready = await hub.waitForType('ready')
      const tool = host.state.tools.get('boss_memory_add')
      assert.ok(tool, 'boss_memory_add 应已注册')
      assert.match(tool.description, /leader 专用/)
      assert.match(tool.description, /自由字符串/)
      assert.deepEqual(tool.parameters.required, ['category', 'text'])
      assert.deepEqual(Object.keys(tool.parameters.properties), ['projectId', 'category', 'text', 'source'])

      const args = {
        projectId: 'p-1',
        category: '目标',
        text: '先把我最在意的时延降下来，功能可以后置',
        source: 'msg-88',
      }
      const added = await tool.execute(args, { signal: new AbortController().signal, callId: 'call-boss-mem-1' })
      assert.equal(added.ok, true)
      assert.equal(added.memory.id, 'bm_7f2a')
      assert.equal(added.memory.category, '目标')
      assert.equal(added.memory.text, args.text)
      const call = toolCalls.at(-1)
      assert.equal(call.type, 'tool_call')
      assert.equal(call.tool, 'boss_memory_add')
      assert.equal(call.agentId, 'a_boss_mem_leader')
      assert.equal(call.sessionId, ready.sessionId)
      assert.deepEqual(call.args, args, 'projectId/category/text/source 应原样转发')

      // 不传 projectId 时不凭空补：hub 推不出项目就回 NO_PROJECT，错误交回模型。
      await assert.rejects(
        () =>
          tool.execute(
            { category: '否决', text: '不做多租户' },
            { signal: new AbortController().signal, callId: 'call-boss-mem-2' },
          ),
        (error) => {
          assert.match(error.message, /\[NO_PROJECT\]/)
          assert.match(error.message, /无法确定项目/)
          assert.match(error.message, /请传 projectId/)
          assert.match(error.message, /不可重试/)
          return true
        },
      )
      assert.deepEqual(toolCalls.at(-1).args, { category: '否决', text: '不做多租户' })
      await host.state.effects[0]()
    } finally {
      restore()
      await hub.stop()
    }
  })

  await check('notice_list：tool_call 转发 status/limit，tool_result 回传通知列表', async () => {
    const dirs = newDirs('notice-list')
    const toolCalls = []
    const hub = new FakeHub({
      socketPath: dirs.socketPath,
      agentId: 'a_notice_niuma',
      token: 't-notice',
      onToolCall: (frame, _hub, socket) => {
        toolCalls.push(frame)
        const notices = [
          {
            id: 'nt_7f2a',
            agentId: frame.agentId,
            kind: 'task.assigned',
            payload: '{"taskId":"t-3"}',
            priority: 5,
            status: frame.args?.status ?? 'pending',
            createdAt: '2026-11-26T08:00:00.000Z',
            deliveredAt: null,
          },
        ]
        socket.write(
          `${JSON.stringify({
            type: 'tool_result',
            requestId: frame.requestId,
            ok: true,
            result: { ok: true, notices },
          })}\n`,
        )
      },
    })
    await hub.start()
    const host = makeFakeHost()
    const restore = setEnv({
      AG_HUB_SOCKET: dirs.socketPath,
      AG_AGENT_ID: 'a_notice_niuma',
      AG_AGENT_ROLE: 'niuma',
      AG_AGENT_TOKEN: 't-notice',
      AG_AGENT_DIR: dirs.agentDir,
      AG_PLUGIN_QUIET: '1',
    })
    try {
      apply(host.ctx, {})
      const ready = await hub.waitForType('ready')
      const tool = host.state.tools.get('notice_list')
      assert.ok(tool, 'notice_list 应已注册')
      assert.deepEqual(tool.parameters.required, [], 'status / limit 都是可选')
      assert.deepEqual(Object.keys(tool.parameters.properties), ['status', 'limit'])
      assert.deepEqual(tool.parameters.properties.status.enum, ['pending', 'delivered'])
      assert.equal(tool.parameters.properties.limit.minimum, 1)
      assert.equal(tool.parameters.properties.limit.maximum, 500)

      const args = { status: 'pending', limit: 5 }
      const listed = await tool.execute(args, { signal: new AbortController().signal, callId: 'call-notice-1' })
      assert.equal(listed.ok, true)
      assert.equal(listed.notices.length, 1)
      assert.equal(listed.notices[0].id, 'nt_7f2a')
      assert.equal(listed.notices[0].status, 'pending')
      const call = toolCalls.at(-1)
      assert.equal(call.type, 'tool_call')
      assert.equal(call.tool, 'notice_list')
      assert.equal(call.agentId, 'a_notice_niuma')
      assert.equal(call.sessionId, ready.sessionId)
      assert.deepEqual(call.args, args, 'status/limit 应原样转发')

      // 不传参数时不要凭空补 status / limit，默认口径交给 hub。
      await tool.execute({}, { signal: new AbortController().signal, callId: 'call-notice-2' })
      assert.deepEqual(toolCalls.at(-1).args, {})

      await host.state.effects[0]()
    } finally {
      restore()
      await hub.stop()
    }
  })

  await check('已有 sessionId 时走 resume，ready 带 resumed:true', async () => {
    const dirs = newDirs('resume')
    const hub = new FakeHub({ socketPath: dirs.socketPath, agentId: 'a_resume', token: 't-resume' })
    await hub.start()
    const host = makeFakeHost()
    const restore = setEnv({
      AG_HUB_SOCKET: dirs.socketPath,
      AG_AGENT_ID: 'a_resume',
      AG_AGENT_ROLE: 'niuma',
      AG_AGENT_TOKEN: 't-resume',
      AG_AGENT_DIR: dirs.agentDir,
      AG_SESSION_ID: 'sess-old-42',
      AG_PLUGIN_QUIET: '1',
    })
    try {
      apply(host.ctx, {})
      const ready = await hub.waitForType('ready')
      assert.equal(host.state.resumed.length, 1, '应调用 ctx.agents.resume')
      assert.equal(host.state.resumed[0].resumeSessionId, 'sess-old-42')
      assert.equal(host.state.created.length, 0, 'resume 成功不应 create 新会话')
      assert.equal(ready.sessionId, 'sess-old-42')
      assert.equal(ready.resumed, true)
      assert.equal(ready.recovery, null)
      const markerFile = path.join(dirs.agentDir, 'ready.json')
      assert.ok(await waitFor(() => fs.existsSync(markerFile)), 'ready.json 应写出')
      const marker = readJson(markerFile)
      assert.equal(marker.resumed, true)
      assert.equal(marker.sessionId, 'sess-old-42')
      assert.equal(marker.role, 'niuma')
      await host.state.effects[0]()
    } finally {
      restore()
      await hub.stop()
    }
  })

  await check('resume 失败按配置降级 create，并在 ready.recovery 里留证据', async () => {
    const dirs = newDirs('resume-fallback')
    const hub = new FakeHub({ socketPath: dirs.socketPath, agentId: 'a_fallback', token: 't-fallback' })
    await hub.start()
    const resumeError = Object.assign(new Error('session not found'), {
      name: 'SessionPersistenceNotFoundError',
      code: 'SessionPersistenceNotFoundError',
    })
    const host = makeFakeHost({ resumeError })
    const restore = setEnv({
      AG_HUB_SOCKET: dirs.socketPath,
      AG_AGENT_ID: 'a_fallback',
      AG_AGENT_ROLE: 'niuma',
      AG_AGENT_TOKEN: 't-fallback',
      AG_AGENT_DIR: dirs.agentDir,
      AG_SESSION_ID: 'sess-gone',
      AG_PLUGIN_QUIET: '1',
    })
    try {
      apply(host.ctx, {})
      const ready = await hub.waitForType('ready')
      assert.equal(host.state.resumed.length, 1)
      assert.equal(host.state.created.length, 1, '降级时应 create 新会话')
      assert.equal(ready.resumed, false)
      assert.equal(ready.recovery.mode, 'created-after-resume-error')
      assert.equal(ready.recovery.sessionId, 'sess-gone')
      assert.equal(ready.recovery.error.code, 'SessionPersistenceNotFoundError')
      const markerFile = path.join(dirs.agentDir, 'ready.json')
      assert.ok(await waitFor(() => fs.existsSync(markerFile)), 'ready.json 应写出')
      const marker = readJson(markerFile)
      assert.equal(marker.recovery.mode, 'created-after-resume-error')
      await host.state.effects[0]()
    } finally {
      restore()
      await hub.stop()
    }
  })

  await check('ready 被暂时拒绝时会重发 ready，而不是重建会话', async () => {
    const dirs = newDirs('ready-retry')
    let attempts = 0
    const hub = new FakeHub({
      socketPath: dirs.socketPath,
      agentId: 'a_ready_retry',
      token: 't-ready-retry',
      readyResult: () => {
        attempts += 1
        return attempts === 1
          ? { ok: false, error: { code: 'NOT_HYDRATED', message: 'hub 还没准备好', retryable: true } }
          : { ok: true }
      },
    })
    await hub.start()
    const host = makeFakeHost()
    const restore = setEnv({
      AG_HUB_SOCKET: dirs.socketPath,
      AG_AGENT_ID: 'a_ready_retry',
      AG_AGENT_ROLE: 'leader',
      AG_AGENT_TOKEN: 't-ready-retry',
      AG_AGENT_DIR: dirs.agentDir,
      AG_READY_RETRY_MS: '100',
      AG_PLUGIN_QUIET: '1',
    })
    try {
      apply(host.ctx, {})
      assert.ok(await waitFor(() => hub.ofType('ready').length >= 2, 3000), '应重发 ready')
      const markerFile = path.join(dirs.agentDir, 'ready.json')
      assert.ok(await waitFor(() => fs.existsSync(markerFile), 3000), '第二次 ready 成功后应写 ready.json')
      assert.equal(host.state.created.length, 1, '重发 ready 不应重建会话')
      await host.state.effects[0]()
    } finally {
      restore()
      await hub.stop()
    }
  })

  await check('hello 被拒时不创建 agent，连接会重试', async () => {
    const dirs = newDirs('reject')
    const hub = new FakeHub({
      socketPath: dirs.socketPath,
      agentId: 'a_reject',
      token: 'expected-token',
      helloResult: { ok: false, error: { code: 'UNAUTHORIZED', message: 'bad token', retryable: true } },
    })
    await hub.start()
    const host = makeFakeHost()
    const restore = setEnv({
      AG_HUB_SOCKET: dirs.socketPath,
      AG_AGENT_ID: 'a_reject',
      AG_AGENT_ROLE: 'leader',
      AG_AGENT_TOKEN: 'wrong-token',
      AG_AGENT_DIR: dirs.agentDir,
      AG_PLUGIN_QUIET: '1',
    })
    try {
      apply(host.ctx, {})
      await hub.waitForType('hello')
      await new Promise((resolve) => setTimeout(resolve, 350))
      assert.equal(host.state.created.length, 0, 'hello 被拒时不应创建 agent')
      assert.equal(host.state.resumed.length, 0)
      assert.equal(fs.existsSync(path.join(dirs.agentDir, 'ready.json')), false)
      assert.ok(await waitFor(() => hub.connections >= 2, 2000), '应重连并重发 hello')
      await host.state.effects[0]()
    } finally {
      restore()
      await hub.stop()
    }
  })

  await check('配置缺 AG_HUB_SOCKET 时插件保持 inactive', async () => {
    const dirs = newDirs('inactive')
    const restore = setEnv({ AG_AGENT_ID: 'a_inactive', AG_AGENT_TOKEN: 't', AG_AGENT_DIR: dirs.agentDir, AG_PLUGIN_QUIET: '1' })
    try {
      const settings = readSettings()
      assert.equal(settings.hubSocket, '')
      apply(makeFakeHost().ctx, {})
    } finally {
      restore()
    }
  })
} finally {
  fs.rmSync(tmpRoot, { recursive: true, force: true })
}

const failed = checks.filter((item) => !item.ok)
console.log(`\nRESULT: ${failed.length === 0 ? 'PASS' : 'FAIL'} (${checks.length - failed.length}/${checks.length})`)
process.exit(failed.length === 0 ? 0 : 1)
