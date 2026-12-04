// 自检：用真实 hub（隔离 AG_HOME、AG_NO_SPAWN=1、随机端口）+ headless Chrome
// 验证待办页、行点击、直聊房间列表 / 发送 / 持久化 / SSE / 轮询回退 / 空态，
// 以及验收房间的验收卡片（待裁决 → 通过 / 打回 → 只读结果），并更新截图。
// 待办接口现在可用了：真实待办用 /api/debug/tool 造；另外用 501 桩服务器验证 mock 回退。
// 运行：bash scripts/run-node.sh web/scripts/capture.mjs
// 依赖：本机 Chrome（可用 CHROME_BIN 覆盖路径）。不需要 playwright。
import { spawn } from 'node:child_process'
import fs from 'node:fs'
import http from 'node:http'
import net from 'node:net'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const WEB_ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
const ROOT = path.resolve(WEB_ROOT, '..')
const DIST = path.join(WEB_ROOT, 'dist')
const SHOTS = process.env.AG_SHOTS_DIR ? path.resolve(process.env.AG_SHOTS_DIR) : path.join(WEB_ROOT, 'screenshots')
const CHROME_CANDIDATES = [
  process.env.CHROME_BIN,
  '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
  '/usr/bin/google-chrome',
  '/usr/bin/chromium',
  '/usr/bin/chromium-browser',
].filter(Boolean)

// 旧版截图（本地回显）已不在当前行为里，跑之前删掉，避免目录里留着过期证据。
const OBSOLETE_SHOTS = ['chat-local-echo.png']

const MIME = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.json': 'application/json; charset=utf-8',
}

function sleep(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms))
}

function assert(condition, message) {
  if (!condition) throw new Error(`断言失败：${message}`)
}

function findChrome() {
  for (const candidate of CHROME_CANDIDATES) {
    if (fs.existsSync(candidate)) return candidate
  }
  throw new Error('找不到 Chrome；设置 CHROME_BIN 后重试。')
}

function freePort() {
  return new Promise((resolve, reject) => {
    const server = net.createServer()
    server.unref()
    server.on('error', reject)
    server.listen(0, '127.0.0.1', () => {
      const address = server.address()
      const port = typeof address === 'object' && address ? address.port : 0
      server.close(() => resolve(port))
    })
  })
}

// ---------------------------------------------------------------------------
// 隔离 hub
// ---------------------------------------------------------------------------

async function startHub() {
  const home = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-web-hub-'))
  const port = await freePort()
  const env = {
    ...process.env,
    AG_HOME: home,
    AG_PORT: String(port),
    AG_NO_SPAWN: '1',
  }
  const child = spawn(process.execPath, ['hub/main.ts'], {
    cwd: ROOT,
    env,
    stdio: ['ignore', 'ignore', 'pipe'],
  })
  let stderr = ''
  child.stderr.on('data', (chunk) => {
    stderr += String(chunk)
  })
  const base = `http://127.0.0.1:${port}`
  const deadline = Date.now() + 15000
  let healthy = false
  while (Date.now() < deadline) {
    if (child.exitCode !== null) throw new Error(`hub 提前退出（code=${child.exitCode}）：${stderr}`)
    try {
      const response = await fetch(`${base}/api/health`)
      if (response.ok) {
        healthy = true
        break
      }
    } catch {
      // 还没起来
    }
    await sleep(120)
  }
  if (!healthy) throw new Error(`hub 启动超时：${stderr}`)

  return {
    base,
    home,
    child,
    stderr: () => stderr,
    async stop() {
      if (child.exitCode === null) {
        child.kill('SIGTERM')
        await Promise.race([
          new Promise((resolve) => child.once('exit', resolve)),
          sleep(4000),
        ])
        if (child.exitCode === null) child.kill('SIGKILL')
      }
      try {
        fs.rmSync(home, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
      } catch {
        // 临时目录交给系统清理
      }
    },
  }
}

/**
 * 只给「待办 mock 回退」用的静态服务器：
 * /api/todos 固定 501，rooms / agents 返回空列表，让 mock 待办的行点击还能落到房间缺失占位。
 */
function startMockTodosServer() {
  const server = http.createServer((req, res) => {
    const url = new URL(req.url ?? '/', 'http://127.0.0.1')
    const sendJson = (status, body) => {
      res.writeHead(status, { 'content-type': 'application/json; charset=utf-8' })
      res.end(JSON.stringify(body))
    }

    if (url.pathname === '/api/todos') {
      sendJson(501, { ok: false, error: { code: 'NOT_IMPLEMENTED', message: '待办 还没实现' } })
      return
    }
    if (url.pathname === '/api/rooms') {
      sendJson(200, { ok: true, rooms: [] })
      return
    }
    if (url.pathname === '/api/agents') {
      sendJson(200, { ok: true, agents: [] })
      return
    }
    if (url.pathname === '/api/health') {
      sendJson(200, { ok: true })
      return
    }
    if (url.pathname.startsWith('/api/')) {
      sendJson(404, { ok: false, error: { code: 'NOT_FOUND', message: '桩服务器没有这个接口' } })
      return
    }

    let pathname
    try {
      pathname = decodeURIComponent(url.pathname)
    } catch {
      res.writeHead(400).end('bad request')
      return
    }
    if (pathname === '/' || pathname === '') pathname = '/index.html'
    const filePath = path.resolve(DIST, `.${pathname}`)
    if (!filePath.startsWith(DIST + path.sep) || !fs.existsSync(filePath) || !fs.statSync(filePath).isFile()) {
      res.writeHead(404).end('not found')
      return
    }
    res.writeHead(200, { 'content-type': MIME[path.extname(filePath)] ?? 'application/octet-stream' })
    fs.createReadStream(filePath).pipe(res)
  })

  return new Promise((resolve) => {
    server.listen(0, '127.0.0.1', () => {
      resolve({ server, base: `http://127.0.0.1:${server.address().port}` })
    })
  })
}

async function api(base, method, route, body) {
  const response = await fetch(`${base}${route}`, {
    method,
    headers: body === undefined ? undefined : { 'content-type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  const text = await response.text()
  let json = null
  if (text) {
    try {
      json = JSON.parse(text)
    } catch {
      json = null
    }
  }
  return { status: response.status, json }
}

async function apiOk(base, method, route, body, expected) {
  const result = await api(base, method, route, body)
  assert(
    result.status === expected,
    `${method} ${route} 期望 HTTP ${expected}，实际 ${result.status}：${JSON.stringify(result.json)?.slice(0, 240)}`,
  )
  return result.json
}

async function toolOk(base, agentId, tool, args = {}, expected = 200) {
  return apiOk(base, 'POST', '/api/debug/tool', { agentId, tool, args }, expected)
}

async function say(base, roomId, text, authorId) {
  const body = authorId ? { text, authorId } : { text }
  const json = await apiOk(base, 'POST', `/api/rooms/${roomId}/messages`, body, 201)
  assert(json.message?.text === text, `hub 返回的消息正文不符：${JSON.stringify(json)?.slice(0, 200)}`)
  return json.message
}

async function membersOf(base, roomId) {
  const json = await apiOk(base, 'GET', `/api/rooms/${roomId}/members`, undefined, 200)
  return json.members
}

function pickMember(members, role) {
  const member = members.find((entry) => entry.role === role)
  assert(member, `房间里没有 ${role} 成员`)
  return member
}

/** 主场景：4 个 leader（4 个直聊）+ 3 类真实待办 + 3 条已完成 + 会议 / 验收房间。 */
async function seedMainHub(base) {
  const names = ['阿达', '林曦', '木白', '青禾']
  const leaders = {}
  for (const name of names) {
    const created = await apiOk(base, 'POST', '/api/agents', { name }, 201)
    assert(created.agent?.role === 'leader' && created.roomId, `${name} 没有自动开直聊房间`)
    leaders[name] = { agentId: created.agent.id, roomId: created.roomId }
  }

  const ada = leaders['阿达']
  const lin = leaders['林曦']
  const mu = leaders['木白']
  const qing = leaders['青禾']
  if (!ada || !lin || !mu || !qing) throw new Error('leader 建号失败')

  // 直聊消息：agent 先发言追平水位，老板再说话。
  const adaLeader = pickMember(await membersOf(base, ada.roomId), 'leader')
  const adaBoss = pickMember(await membersOf(base, ada.roomId), 'boss')
  await say(base, ada.roomId, '早上好，直聊房间已经接上真实 rooms 接口。', adaLeader.id)
  await say(base, ada.roomId, '收到。先验一遍房间列表、发送和刷新。', adaBoss.id)

  const linLeader = pickMember(await membersOf(base, lin.roomId), 'leader')
  await say(base, lin.roomId, '待办页的验收口径我下午同步给你。', linLeader.id)

  // 待办 1：阿达的审批（pending）。
  await toolOk(base, ada.agentId, 'approval_request', {
    kind: 'exec',
    payload: { command: 'npm test' },
  })

  // 待办 2：林曦发起会议（同时生成会议房间）。
  const meeting = await toolOk(base, lin.agentId, 'meeting_request', {
    title: '需求澄清：待办应用的验收口径',
  })
  const meetingRoomId = meeting.result.room.id
  const meetingLeader = pickMember(await membersOf(base, meetingRoomId), 'leader')
  await say(base, meetingRoomId, '会议房间消息：先对齐验收口径。', meetingLeader.id)

  // 待办 3：木白提交验收（需要真实需求）。
  const project = await apiOk(base, 'POST', '/api/projects', { name: 'Agent Groups 演示' }, 201)
  const requirement = await apiOk(
    base,
    'POST',
    '/api/requirements',
    {
      projectId: project.project.id,
      ownerAgentId: mu.agentId,
      title: '待办应用 M1',
    },
    201,
  )
  const acceptance = await toolOk(base, mu.agentId, 'acceptance_submit', {
    requirementId: requirement.requirement.id,
    summary: '验收：待办应用 M1（3 个任务已完成）',
    branch: 'feat/m1',
    evidence: '3/3 tests pass',
  })
  const acceptanceRoomId = acceptance.result.room.id
  const acceptanceLeader = pickMember(await membersOf(base, acceptanceRoomId), 'leader')
  await say(base, acceptanceRoomId, '验收材料已提交，请查看分支。', acceptanceLeader.id)

  // 已完成：青禾依次把会议 / 审批 / 验收各跑完一条，确认「已完成」里也没有知会。
  const qingMeeting = await toolOk(base, qing.agentId, 'meeting_request', {
    title: '周会：复盘验收模板',
  })
  await apiOk(base, 'POST', `/api/meetings/${qingMeeting.result.meeting.id}/close`, undefined, 200)

  const qingApproval = await toolOk(base, qing.agentId, 'approval_request', {
    kind: 'write',
    payload: { path: 'web/src/api/mock.ts' },
  })
  await apiOk(
    base,
    'POST',
    `/api/approvals/${qingApproval.result.approval.id}/decide`,
    { decision: 'approved' },
    200,
  )

  const qingProject = await apiOk(base, 'POST', '/api/projects', { name: 'Agent Groups 复盘' }, 201)
  const qingRequirement = await apiOk(
    base,
    'POST',
    '/api/requirements',
    {
      projectId: qingProject.project.id,
      ownerAgentId: qing.agentId,
      title: '复盘验收模板',
    },
    201,
  )
  const qingAcceptance = await toolOk(base, qing.agentId, 'acceptance_submit', {
    requirementId: qingRequirement.requirement.id,
    summary: '验收：复盘模板（2 个任务已完成）',
    branch: 'feat/retro',
    evidence: '2/2 tests pass',
  })
  const qingAcceptanceRoomId = qingAcceptance.result.room.id
  await apiOk(
    base,
    'POST',
    `/api/acceptances/${qingAcceptance.result.acceptance.id}/decide`,
    { decision: 'accepted' },
    200,
  )

  return {
    ada,
    lin,
    mu,
    qing,
    meetingRoomId,
    meetingId: meeting.result.meeting.id,
    acceptanceRoomId,
    acceptanceId: acceptance.result.acceptance.id,
    qingMeetingRoomId: qingMeeting.result.room.id,
    qingAcceptanceRoomId,
    qingAcceptanceId: qingAcceptance.result.acceptance.id,
  }
}

// ---------------------------------------------------------------------------
// Chrome / CDP
// ---------------------------------------------------------------------------

async function launchChrome() {
  const chrome = findChrome()
  const profile = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-web-shot-'))
  const child = spawn(
    chrome,
    [
      '--headless=new',
      '--disable-gpu',
      '--hide-scrollbars',
      '--no-first-run',
      '--no-default-browser-check',
      '--disable-background-networking',
      '--disable-component-update',
      '--remote-debugging-port=0',
      `--user-data-dir=${profile}`,
      'about:blank',
    ],
    { stdio: ['ignore', 'ignore', 'pipe'] },
  )

  const browserWs = await new Promise((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error('等 Chrome DevTools 超时')), 15000)
    child.stderr.on('data', (chunk) => {
      const match = String(chunk).match(/DevTools listening on (ws:\/\/[^\s]+)/)
      if (match) {
        clearTimeout(timer)
        resolve(match[1])
      }
    })
    child.once('exit', (code) => {
      clearTimeout(timer)
      reject(new Error(`Chrome 提前退出（code=${code}）`))
    })
  })

  return { child, profile, browserPort: new URL(browserWs).port }
}

class Cdp {
  constructor(wsUrl) {
    this.ws = new WebSocket(wsUrl)
    this.nextId = 0
    this.pending = new Map()
    this.exceptions = []
    this.consoleErrors = []
    this.ws.onmessage = (event) => {
      const message = JSON.parse(event.data)
      if (message.id && this.pending.has(message.id)) {
        const { resolve, reject } = this.pending.get(message.id)
        this.pending.delete(message.id)
        if (message.error) reject(new Error(JSON.stringify(message.error)))
        else resolve(message.result)
        return
      }
      if (message.method === 'Runtime.exceptionThrown') {
        this.exceptions.push(message.params.exceptionDetails.text ?? 'unknown exception')
      }
      if (message.method === 'Runtime.consoleAPICalled' && message.params.type === 'error') {
        this.consoleErrors.push(
          message.params.args.map((arg) => arg.value ?? arg.description ?? '').join(' '),
        )
      }
    }
  }

  async open() {
    await new Promise((resolve, reject) => {
      this.ws.onopen = resolve
      this.ws.onerror = reject
    })
  }

  send(method, params = {}) {
    return new Promise((resolve, reject) => {
      const id = ++this.nextId
      this.pending.set(id, { resolve, reject })
      this.ws.send(JSON.stringify({ id, method, params }))
    })
  }

  async evaluate(expression) {
    const result = await this.send('Runtime.evaluate', {
      expression,
      returnByValue: true,
      awaitPromise: true,
      userGesture: true,
    })
    if (result.exceptionDetails) {
      throw new Error(result.exceptionDetails.text ?? '页面脚本异常')
    }
    return result.result.value
  }

  close() {
    this.ws.close()
  }
}

async function newPage(browserPort, url) {
  const target = await fetch(`http://127.0.0.1:${browserPort}/json/new?${encodeURIComponent(url)}`, {
    method: 'PUT',
  }).then((response) => response.json())
  const cdp = new Cdp(target.webSocketDebuggerUrl)
  await cdp.open()
  await cdp.send('Page.enable')
  await cdp.send('Runtime.enable')
  await cdp.send('Emulation.setDeviceMetricsOverride', {
    width: 1440,
    height: 960,
    deviceScaleFactor: 1,
    mobile: false,
  })
  await waitForPage(cdp)
  return cdp
}

async function waitForPage(cdp) {
  for (let attempt = 0; attempt < 80; attempt += 1) {
    try {
      const ready = await cdp.evaluate('document.readyState')
      if (ready === 'complete') {
        await sleep(250)
        return
      }
    } catch {
      // 页面正在导航
    }
    await sleep(100)
  }
  throw new Error('页面加载超时')
}

async function navigate(cdp, url) {
  await cdp.send('Page.navigate', { url })
  await waitForPage(cdp)
}

async function waitFor(cdp, expression, label, timeoutMs = 6000) {
  const deadline = Date.now() + timeoutMs
  let lastError = ''
  while (Date.now() < deadline) {
    try {
      const value = await cdp.evaluate(expression)
      if (value) return value
    } catch (error) {
      lastError = error instanceof Error ? error.message : String(error)
    }
    await sleep(100)
  }
  throw new Error(`等待超时：${label}${lastError ? `（${lastError}）` : ''}`)
}

async function waitForText(cdp, selector, text, label, timeoutMs = 6000) {
  return waitFor(
    cdp,
    `(() => { const node = document.querySelector(${JSON.stringify(selector)}); return !!node && node.innerText.includes(${JSON.stringify(text)}) })()`,
    label ?? `${selector} 包含「${text}」`,
    timeoutMs,
  )
}

async function screenshot(cdp, name) {
  fs.mkdirSync(SHOTS, { recursive: true })
  const result = await cdp.send('Page.captureScreenshot', {
    format: 'png',
    fromSurface: true,
    captureBeyondViewport: false,
  })
  const filePath = path.join(SHOTS, name)
  fs.writeFileSync(filePath, Buffer.from(result.data, 'base64'))
  console.log(`screenshot: ${filePath}`)
}

async function click(cdp, selector) {
  const clicked = await cdp.evaluate(`(() => {
    const node = document.querySelector(${JSON.stringify(selector)})
    if (!node) return false
    node.click()
    return true
  })()`)
  assert(clicked, `找不到可点击元素：${selector}`)
}

async function typeDraft(cdp, text) {
  const value = await cdp.evaluate(`(() => {
    const textarea = document.querySelector('[data-composer]')
    if (!textarea) return null
    const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value').set
    setter.call(textarea, ${JSON.stringify(text)})
    textarea.dispatchEvent(new Event('input', { bubbles: true }))
    return textarea.value
  })()`)
  assert(value === text, `输入框没有写入草稿（${value}）`)
}

/** 给任意 textarea 写值（模拟输入，触发 input 事件）。 */
async function typeInto(cdp, selector, text) {
  const value = await cdp.evaluate(`(() => {
    const textarea = document.querySelector(${JSON.stringify(selector)})
    if (!textarea) return null
    const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value').set
    setter.call(textarea, ${JSON.stringify(text)})
    textarea.dispatchEvent(new Event('input', { bubbles: true }))
    return textarea.value
  })()`)
  assert(value === text, `${selector} 没有写入内容（${value}）`)
}

async function bodyText(cdp) {
  return cdp.evaluate('document.body.innerText')
}

/** 包一层 window.fetch，记录 SPA 导航过程中页面发出的请求，用来证明没走旧解析接口。 */
async function trackPageRequests(cdp) {
  const installed = await cdp.evaluate(`(() => {
    if (window.__agRequests) return true
    window.__agRequests = []
    const original = window.fetch
    window.fetch = function (input, init) {
      try {
        window.__agRequests.push(typeof input === 'string' ? input : input && input.url ? input.url : String(input))
      } catch {
        // 记录失败不影响页面请求
      }
      return original(input, init)
    }
    return true
  })()`)
  assert(installed, '没有装上请求记录器')
}

async function pageRequests(cdp) {
  return cdp.evaluate('window.__agRequests ?? []')
}

function assertNoRequest(urls, fragment, label) {
  const hit = urls.find((url) => String(url).includes(fragment))
  assert(!hit, `${label}：不应再请求旧解析接口 ${fragment}，实际出现 ${hit}`)
}

function assertNoPageErrors(cdp, label) {
  if (cdp.exceptions.length > 0) {
    throw new Error(`${label} 页面异常：${cdp.exceptions.join(' | ')}`)
  }
}

// ---------------------------------------------------------------------------
// 场景
// ---------------------------------------------------------------------------

async function testTodosAndTodoClicks(browserPort, hub, seeded) {
  console.log('\n[scenario] 待办页 + 行点击')
  const cdp = await newPage(browserPort, `${hub.base}/index.html#todos`)
  try {
    await waitFor(cdp, "document.querySelectorAll('.todo-row').length === 3", '3 条真实待办')
    await waitFor(cdp, "document.querySelectorAll('.completed-row').length === 3", '3 条已完成')

    const pendingKinds = await cdp.evaluate(
      "Array.from(document.querySelectorAll('.todo-row')).map((node) => node.dataset.todoKind)",
    )
    assert(
      JSON.stringify(pendingKinds) === JSON.stringify(['meeting', 'approval', 'acceptance']),
      `待办应按 会议 → 审批 → 验收 排序，实际 ${JSON.stringify(pendingKinds)}`,
    )
    const completedKinds = await cdp.evaluate(
      "Array.from(document.querySelectorAll('.completed-row')).map((node) => node.dataset.todoKind)",
    )
    assert(
      completedKinds.length === 3 && new Set(completedKinds).size === 3,
      `已完成应覆盖三类，实际 ${JSON.stringify(completedKinds)}`,
    )

    const text = await bodyText(cdp)
    assert(text.includes('待处理') && text.includes('已完成'), '待办页缺少分栏')
    for (const name of ['阿达', '林曦', '木白', '青禾']) {
      assert(text.includes(name), `待办列表缺少 leader：${name}`)
    }
    assert(text.includes('会议') && text.includes('审批') && text.includes('验收'), '待办类型没有渲染全')
    assert(!text.includes('知会'), '待办页不应再出现知会')
    const noticeNodes = await cdp.evaluate(
      "document.querySelectorAll('[data-todo-kind=\"notice\"], .kind.notice').length",
    )
    assert(noticeNodes === 0, '待办页残留 notice 节点')
    const mockTags = await cdp.evaluate("document.querySelectorAll('.note-tag').length")
    assert(mockTags === 0, '真实待办接口可用时不应出现 MOCK')
    await screenshot(cdp, 'todos.png')

    // 审批行 → 详情占位（文案里不再提知会）
    await click(cdp, '.todo-row[data-todo-kind="approval"]')
    await waitFor(cdp, "!!document.querySelector('[data-todo-detail]')", '审批详情占位')
    const detailText = await cdp.evaluate("document.querySelector('[data-todo-detail]').innerText")
    assert(detailText.includes('审批') && detailText.includes('审批 · exec'), '审批详情内容不对')
    assert(!detailText.includes('知会'), `审批详情占位不应再提知会：${detailText}`)
    await screenshot(cdp, 'todo-detail.png')
    await click(cdp, '.ghost-button')
    await waitFor(cdp, "!document.querySelector('[data-todo-detail]')", '详情关闭')

    // 会议行：context.roomId 直达，不再请求 /api/meetings/:id
    await trackPageRequests(cdp)
    await click(cdp, '.todo-row[data-todo-kind="meeting"]')
    await waitFor(
      cdp,
      `location.hash.includes(${JSON.stringify(seeded.meetingRoomId)})`,
      '会议行跳到会议房间',
    )
    await waitForText(cdp, '[data-chat-title]', '需求澄清', '会议房间标题')
    const meetingKind = await cdp.evaluate("document.querySelector('.room-kind')?.innerText ?? ''")
    assert(meetingKind.includes('会议'), `会议房间类型标记不对：${meetingKind}`)
    await waitForText(cdp, '[data-message-list]', '先对齐验收口径', '会议房间消息')
    const meetingRequests = await pageRequests(cdp)
    assert(meetingRequests.length > 0, '没有记录到会议房间的页面请求')
    assertNoRequest(meetingRequests, '/api/meetings/', '会议行跳房间')
    assertNoPageErrors(cdp, '会议房间')
    await screenshot(cdp, 'chat-room-meeting.png')

    // 验收行：同样用 context.roomId；刷新后仍能通过 #chat?room=<roomId> 直达
    await navigate(cdp, `${hub.base}/index.html#todos`)
    await waitFor(cdp, "document.querySelectorAll('.todo-row').length === 3", '回到待办列表')
    await trackPageRequests(cdp)
    await click(cdp, '.todo-row[data-todo-kind="acceptance"]')
    await waitFor(
      cdp,
      `location.hash.includes(${JSON.stringify(seeded.acceptanceRoomId)})`,
      '验收行跳到验收房间',
    )
    await waitForText(cdp, '[data-chat-title]', '验收', '验收房间标题')
    const acceptanceKind = await cdp.evaluate("document.querySelector('.room-kind')?.innerText ?? ''")
    assert(acceptanceKind.includes('验收'), `验收房间类型标记不对：${acceptanceKind}`)
    await waitForText(cdp, '[data-message-list]', '验收材料已提交', '验收房间消息')
    // 验收卡片：用待办 context.acceptanceId 拉 GET /api/acceptances/:id，展示待裁决与两个裁决按钮
    await waitFor(cdp, "!!document.querySelector('[data-acceptance-card]')", '验收卡片')
    await waitForText(cdp, '[data-acceptance-summary]', '验收：待办应用 M1', '验收卡片摘要')
    await waitForText(cdp, '[data-acceptance-status]', '待裁决', '验收卡片待裁决状态')
    const cardText = await cdp.evaluate("document.querySelector('[data-acceptance-card]').innerText")
    for (const piece of ['feat/m1', '3/3 tests pass', '提交时间']) {
      assert(cardText.includes(piece), `验收卡片缺少「${piece}」：${cardText}`)
    }
    await waitFor(
      cdp,
      "!!document.querySelector('[data-acceptance-approve]') && !!document.querySelector('[data-acceptance-reject]')",
      '验收卡片的通过 / 打回按钮',
    )
    const acceptanceRequests = await pageRequests(cdp)
    assert(acceptanceRequests.length > 0, '没有记录到验收房间的页面请求')
    assert(
      acceptanceRequests.some((url) => String(url).includes(`/api/acceptances/${seeded.acceptanceId}`)),
      `验收房间应通过 GET /api/acceptances/:id 加载卡片，实际请求 ${JSON.stringify(acceptanceRequests)}`,
    )
    assertNoRequest(acceptanceRequests, '/api/meetings/', '验收行跳房间')
    await cdp.send('Page.reload')
    await waitForPage(cdp)
    await waitForText(cdp, '[data-chat-title]', '验收', '刷新后仍是验收房间')
    await waitForText(cdp, '[data-acceptance-status]', '待裁决', '刷新后验收卡片仍在')
    await screenshot(cdp, 'chat-room-acceptance.png')

    // 已完成：会议 / 验收行同样优先用 context.roomId 直达
    await navigate(cdp, `${hub.base}/index.html#todos`)
    await waitFor(cdp, "document.querySelectorAll('.completed-row').length === 3", '回到已完成列表')
    await trackPageRequests(cdp)
    await click(cdp, '.completed-row[data-todo-kind="acceptance"]')
    await waitFor(
      cdp,
      `location.hash.includes(${JSON.stringify(seeded.qingAcceptanceRoomId)})`,
      '已完成验收行跳到验收房间',
    )
    await waitForText(cdp, '[data-chat-title]', '验收', '已完成的验收房间标题')
    const completedRequests = await pageRequests(cdp)
    assert(completedRequests.length > 0, '没有记录到已完成验收房间的页面请求')
    assert(
      completedRequests.some((url) => String(url).includes(`/api/acceptances/${seeded.qingAcceptanceId}`)),
      `已完成的验收待办也要按 context.acceptanceId 拉详情，实际请求 ${JSON.stringify(completedRequests)}`,
    )
    // 已完成（todo done）的验收同样展示结果，且不再出现裁决按钮
    await waitForText(cdp, '[data-acceptance-status]', '已通过', '已完成验收的只读状态')
    await waitForText(cdp, '[data-acceptance-result]', '老板已通过', '已完成验收的只读结果')
    const decidedButtons = await cdp.evaluate(
      "document.querySelectorAll('[data-acceptance-approve], [data-acceptance-reject]').length",
    )
    assert(decidedButtons === 0, '已裁决的验收卡片不应出现裁决按钮')

    // 已完成的会议房间已经关闭，仍能进去回看
    await navigate(cdp, `${hub.base}/index.html#todos`)
    await waitFor(cdp, "document.querySelectorAll('.completed-row').length === 3", '回到已完成列表（会议）')
    await click(cdp, '.completed-row[data-todo-kind="meeting"]')
    await waitFor(
      cdp,
      `location.hash.includes(${JSON.stringify(seeded.qingMeetingRoomId)})`,
      '已完成会议行跳到会议房间',
    )
    await waitForText(cdp, '[data-chat-title]', '周会', '已完成的会议房间标题')
    await waitForText(cdp, '.room-closed', '已结束', '已完成的会议房间状态')

    // 已完成审批 → 详情占位
    await navigate(cdp, `${hub.base}/index.html#todos`)
    await waitFor(cdp, "document.querySelectorAll('.completed-row').length === 3", '再次回到已完成列表')
    await click(cdp, '.completed-row[data-todo-kind="approval"]')
    await waitFor(cdp, "!!document.querySelector('[data-todo-detail]')", '已完成审批详情')
    const completedDetail = await cdp.evaluate("document.querySelector('[data-todo-detail]').innerText")
    assert(completedDetail.includes('审批') && completedDetail.includes('已完成'), '已完成审批详情不对')
    assert(!completedDetail.includes('知会'), `已完成详情不应再提知会：${completedDetail}`)
    await click(cdp, '.ghost-button')

    assertNoPageErrors(cdp, '待办 / 房间深链')
  } finally {
    cdp.close()
  }
}

async function testAcceptanceDecision(browserPort, hub, seeded) {
  console.log('\n[scenario] 验收卡片：打回原因 / 通过 / 只读回看')
  const cdp = await newPage(browserPort, `${hub.base}/index.html#chat?room=${seeded.acceptanceRoomId}`)
  try {
    await waitFor(cdp, "!!document.querySelector('[data-acceptance-card]')", '验收卡片')
    await waitForText(cdp, '[data-acceptance-summary]', '验收：待办应用 M1', '验收摘要')
    await waitForText(cdp, '[data-acceptance-status]', '待裁决', '待裁决状态')
    await waitFor(
      cdp,
      "!!document.querySelector('[data-acceptance-approve]') && !!document.querySelector('[data-acceptance-reject]')",
      '通过 / 打回按钮',
    )
    await screenshot(cdp, 'chat-acceptance-card.png')

    // 打回：先验证必填，再验证请求失败时的结构化错误，最后成功打回
    await click(cdp, '[data-acceptance-reject]')
    await waitFor(cdp, "!!document.querySelector('[data-acceptance-reject-modal]')", '打回输入弹窗')
    const confirmDisabled = await cdp.evaluate(
      "document.querySelector('[data-acceptance-reject-confirm]').disabled",
    )
    assert(confirmDisabled, '没有填写打回原因时「确认打回」应禁用')
    await cdp.send('Network.enable')
    await cdp.send('Network.setBlockedURLs', { urls: ['*/api/acceptances/*/decide'] })
    const reason = '缺少回归测试，补完后重新提交'
    await typeInto(cdp, '[data-acceptance-reason]', reason)
    await waitFor(cdp, "!document.querySelector('[data-acceptance-reject-confirm]').disabled", '填写原因后可提交')
    await click(cdp, '[data-acceptance-reject-confirm]')
    await waitFor(cdp, "!!document.querySelector('[data-acceptance-reject-error]')", '打回失败的结构化错误')
    const rejectErrorText = await cdp.evaluate(
      "document.querySelector('[data-acceptance-reject-error]').innerText",
    )
    assert(
      rejectErrorText.includes('打回失败') && rejectErrorText.includes('NETWORK'),
      `打回错误面板缺少结构化信息：${rejectErrorText}`,
    )
    await cdp.send('Network.setBlockedURLs', { urls: [] })

    await click(cdp, '[data-acceptance-reject-confirm]')
    await waitForText(cdp, '[data-acceptance-status]', '已打回', '打回后状态')
    await waitFor(
      cdp,
      "!document.querySelector('[data-acceptance-approve]') && !document.querySelector('[data-acceptance-reject]')",
      '打回后按钮消失',
    )
    await waitForText(cdp, '[data-acceptance-result]', '老板已打回', '打回结果的只读文案')
    await waitFor(cdp, "!document.querySelector('[data-acceptance-reject-modal]')", '打回输入弹窗关闭')
    await waitForText(cdp, '[data-message-list]', `打回：${reason}`, '打回原因写进房间消息并刷新')
    await waitForText(cdp, '.room-closed', '已结束', '打回后验收房间关闭')
    const rejected = await api(hub.base, 'GET', `/api/acceptances/${seeded.acceptanceId}`)
    assert(
      rejected.json?.acceptance?.status === 'rejected',
      `验收没有落库为 rejected：${JSON.stringify(rejected.json)?.slice(0, 200)}`,
    )
    await screenshot(cdp, 'chat-acceptance-rejected.png')

    // 通过：另开一条验收（青禾没有 pending 待办），验证通过后只读结果
    const project = await apiOk(hub.base, 'POST', '/api/projects', { name: '验收卡片通过演示' }, 201)
    const requirement = await apiOk(
      hub.base,
      'POST',
      '/api/requirements',
      {
        projectId: project.project.id,
        ownerAgentId: seeded.qing.agentId,
        title: '验收卡片通过流程',
      },
      201,
    )
    const submitted = await toolOk(hub.base, seeded.qing.agentId, 'acceptance_submit', {
      requirementId: requirement.requirement.id,
      summary: '验收：验收卡片通过流程（4 个任务已完成）',
      branch: 'feat/accept-card',
      evidence: '4/4 tests pass · web smoke 通过',
    })
    const approveRoomId = submitted.result.room.id
    const approveAcceptanceId = submitted.result.acceptance.id

    await navigate(cdp, `${hub.base}/index.html#chat?room=${approveRoomId}`)
    // 房间是在页面 bootstrap 之后才建的，刷新一次让 GET /api/rooms 带上它（和真实深链一致）。
    await cdp.send('Page.reload')
    await waitForPage(cdp)
    await waitForText(cdp, '[data-acceptance-status]', '待裁决', '第二条验收待裁决')
    await waitForText(cdp, '[data-acceptance-branch]', 'feat/accept-card', '第二条验收分支')
    await click(cdp, '[data-acceptance-approve]')
    await waitForText(cdp, '[data-acceptance-status]', '已通过', '通过后状态')
    await waitFor(
      cdp,
      "!document.querySelector('[data-acceptance-approve]') && !document.querySelector('[data-acceptance-reject]')",
      '通过后按钮消失',
    )
    await waitForText(cdp, '[data-acceptance-result]', '老板已通过', '通过结果的只读文案')
    await waitForText(cdp, '[data-message-list]', '验收通过', '通过反馈写进房间消息')
    await waitForText(cdp, '.room-closed', '已结束', '通过后验收房间关闭')
    const accepted = await api(hub.base, 'GET', `/api/acceptances/${approveAcceptanceId}`)
    assert(
      accepted.json?.acceptance?.status === 'accepted',
      `验收没有落库为 accepted：${JSON.stringify(accepted.json)?.slice(0, 200)}`,
    )
    await screenshot(cdp, 'chat-acceptance-decided.png')

    // 空态：kind=acceptance 但没有任何验收待办 → 卡片只显示空态，不报错
    const emptyRoom = await apiOk(
      hub.base,
      'POST',
      '/api/rooms',
      { kind: 'acceptance', title: '验收 · 空态演示' },
      201,
    )
    await navigate(cdp, `${hub.base}/index.html#chat?room=${emptyRoom.room.id}`)
    await cdp.send('Page.reload')
    await waitForPage(cdp)
    await waitFor(cdp, "!!document.querySelector('[data-acceptance-empty]')", '验收卡片空态')
    const emptyText = await cdp.evaluate("document.querySelector('[data-acceptance-empty]').innerText")
    assert(emptyText.includes('还没有可展示的验收记录'), `验收卡片空态文案不对：${emptyText}`)
    const loadErrors = await cdp.evaluate(
      "document.querySelectorAll('[data-acceptance-load-error]').length",
    )
    assert(loadErrors === 0, '找不到验收时不应展示加载错误面板')
    await screenshot(cdp, 'chat-acceptance-empty.png')
    assertNoPageErrors(cdp, '验收卡片')
  } finally {
    cdp.close()
  }
}

async function testDirectChat(browserPort, hub, seeded) {
  console.log('\n[scenario] 直聊：列表 / 发送 / 持久化 / SSE / 失败')
  const cdp = await newPage(browserPort, `${hub.base}/index.html#chat`)
  try {
    await waitFor(cdp, "document.querySelectorAll('.room-item').length === 4", '4 个直聊房间')
    await waitForText(cdp, '[data-chat-title]', '阿达', '默认选中第一个直聊')
    const roomText = await cdp.evaluate(
      "Array.from(document.querySelectorAll('.room-item')).map((node) => node.innerText).join('\\n')",
    )
    for (const name of ['阿达', '林曦', '木白', '青禾']) {
      assert(roomText.includes(name), `房间列表缺 leader 名字：${name}`)
    }

    const placeholder = await cdp.evaluate("document.querySelector('[data-composer]')?.getAttribute('placeholder') ?? ''")
    assert(placeholder.includes('给阿达发消息'), `输入框 placeholder 不对：${placeholder}`)
    await waitForText(cdp, '.chat-aside', '审批 · exec', '浮窗显示该 leader 的待办')

    const roleCounts = await cdp.evaluate(`(() => ({
      leader: document.querySelectorAll('.message.leader').length,
      boss: document.querySelectorAll('.message.boss').length,
    }))()`)
    assert(roleCounts.leader >= 1 && roleCounts.boss >= 1, `消息没有区分双方：${JSON.stringify(roleCounts)}`)
    const seqs = await cdp.evaluate(
      "Array.from(document.querySelectorAll('[data-message-list] [data-seq]')).map((node) => Number(node.dataset.seq))",
    )
    const sortedSeqs = [...seqs].sort((a, b) => a - b)
    assert(JSON.stringify(seqs) === JSON.stringify(sortedSeqs), `消息不是按 seq 升序：${JSON.stringify(seqs)}`)
    assert(JSON.stringify(seqs) === JSON.stringify([1, 2]), `种子消息 seq 不对：${JSON.stringify(seqs)}`)

    const mockTags = await cdp.evaluate("document.querySelectorAll('.note-tag').length")
    assert(mockTags === 0, '直聊页出现 MOCK 标记')
    await waitFor(
      cdp,
      "document.querySelector('[data-source-pill]')?.dataset.transport === 'sse'",
      'SSE 通道就绪',
    )
    await screenshot(cdp, 'chat.png')

    // 发送：真实 POST，成功后追加到消息流
    const sentText = '这是一条真实发送测试'
    await typeDraft(cdp, sentText)
    await waitFor(cdp, "!document.querySelector('[data-send]').disabled", '发送按钮可用')
    await click(cdp, '[data-send]')
    await waitFor(
      cdp,
      `Array.from(document.querySelectorAll('.message.boss .bubble')).some((node) => node.innerText.includes(${JSON.stringify(sentText)}))`,
      '发送后消息出现',
    )
    const draftAfterSend = await cdp.evaluate("document.querySelector('[data-composer]').value")
    assert(draftAfterSend === '', `发送后输入框没有清空（${draftAfterSend}）`)

    const persisted = await api(hub.base, 'GET', `/api/rooms/${seeded.ada.roomId}/messages`)
    assert(
      persisted.json?.messages?.some((message) => message.text === sentText),
      '发送的消息没有写进 hub',
    )
    await screenshot(cdp, 'chat-sent.png')

    // 刷新后仍在（真正落库，不是本地回显）
    await cdp.send('Page.reload')
    await waitForPage(cdp)
    await waitForText(cdp, '[data-message-list]', sentText, '刷新后消息仍在')
    await waitFor(
      cdp,
      "document.querySelector('[data-source-pill]')?.dataset.transport === 'sse'",
      '刷新后 SSE 重新就绪',
    )

    // SSE：外部写入后无需刷新自动出现
    const sseText = '外部写入：这条应该通过 SSE 自动出现'
    const countBefore = await cdp.evaluate("document.querySelectorAll('.message').length")
    await say(hub.base, seeded.ada.roomId, sseText)
    await waitFor(
      cdp,
      `Array.from(document.querySelectorAll('.message .bubble')).some((node) => node.innerText.includes(${JSON.stringify(sseText)}))`,
      'SSE 消息自动出现',
    )
    const countAfter = await cdp.evaluate("document.querySelectorAll('.message').length")
    assert(countAfter > countBefore, 'SSE 后消息数量没有增加')
    await screenshot(cdp, 'chat-sse.png')

    // 切到第二个直聊
    await click(cdp, `.room-item[data-room-id="${seeded.lin.roomId}"]`)
    await waitForText(cdp, '[data-chat-title]', '林曦', '选中第二个直聊')
    await waitForText(cdp, '[data-message-list]', '待办页的验收口径', '第二个房间的消息')
    await screenshot(cdp, 'chat-room-2.png')

    // 发送失败：结构化错误 + 保留草稿
    await cdp.send('Network.enable')
    await cdp.send('Network.setBlockedURLs', { urls: ['*/api/rooms/*/messages*'] })
    const failText = '这条应该发送失败'
    await typeDraft(cdp, failText)
    await click(cdp, '[data-send]')
    await waitFor(cdp, "!!document.querySelector('[data-send-error]')", '发送失败面板')
    const errorText = await cdp.evaluate("document.querySelector('[data-send-error]').innerText")
    assert(errorText.includes('发送失败') && errorText.includes('NETWORK'), `失败面板缺少结构化信息：${errorText}`)
    const draftAfterFail = await cdp.evaluate("document.querySelector('[data-composer]').value")
    assert(draftAfterFail === failText, '发送失败后草稿被清空')
    await screenshot(cdp, 'chat-send-error.png')
    await cdp.send('Network.setBlockedURLs', { urls: [] })
    assertNoPageErrors(cdp, '直聊')
  } finally {
    cdp.close()
  }
}

async function testPollingFallback(browserPort, hub, seeded) {
  console.log('\n[scenario] SSE 不可用时降级轮询')
  const cdp = await newPage(browserPort, `${hub.base}/index.html#chat?room=${seeded.ada.roomId}`)
  try {
    await waitFor(cdp, "document.querySelectorAll('.room-item').length === 4", '房间列表')
    const injected = await cdp.send('Page.addScriptToEvaluateOnNewDocument', {
      source: 'window.EventSource = undefined;',
    })
    await cdp.send('Page.reload')
    await waitForPage(cdp)
    await waitForText(cdp, '[data-chat-title]', '阿达', '轮询场景默认房间')
    await waitFor(
      cdp,
      "document.querySelector('[data-source-pill]')?.dataset.transport === 'polling'",
      '降级到轮询',
    )
    const pillText = await cdp.evaluate("document.querySelector('[data-source-pill]').innerText")
    assert(pillText.includes('轮询'), `轮询标记不对：${pillText}`)

    const pollText = '轮询回退：关闭 SSE 后这条仍会出现'
    await say(hub.base, seeded.ada.roomId, pollText)
    await waitFor(
      cdp,
      `Array.from(document.querySelectorAll('.message .bubble')).some((node) => node.innerText.includes(${JSON.stringify(pollText)}))`,
      '轮询拉到新消息',
      12000,
    )
    assertNoPageErrors(cdp, '轮询回退')
    await screenshot(cdp, 'chat-polling.png')
    await cdp.send('Page.removeScriptToEvaluateOnNewDocument', { identifier: injected.identifier })
  } finally {
    cdp.close()
  }
}

async function testEmptyChat(browserPort, base) {
  console.log('\n[scenario] 空态：没有 leader 直聊')
  const cdp = await newPage(browserPort, `${base}/index.html#chat`)
  try {
    await waitFor(cdp, "!!document.querySelector('[data-chat-empty]')", '直聊空态')
    const text = await cdp.evaluate("document.querySelector('[data-chat-empty]').innerText")
    assert(text.includes('还没有 leader 直聊'), `空态文案不对：${text}`)
    const listEmpty = await cdp.evaluate("document.querySelector('[data-room-list-empty]')?.innerText ?? ''")
    assert(listEmpty.includes('暂无直聊'), `房间列表空态不对：${listEmpty}`)

    const mockCount = await cdp.evaluate(
      "document.querySelectorAll('.note-tag').length + (document.body.innerText.includes('MOCK') ? 1 : 0)",
    )
    assert(mockCount === 0, '空态下不应出现 MOCK')
    const composer = await cdp.evaluate("!!document.querySelector('[data-composer]')")
    assert(!composer, '没有房间时不应出现输入框')
    await screenshot(cdp, 'chat-empty.png')
    assertNoPageErrors(cdp, '直聊空态')
  } finally {
    cdp.close()
  }
}

async function testMockTodosFallback(browserPort, base) {
  console.log('\n[scenario] 待办 mock 回退（501）+ 房间缺失占位')
  const cdp = await newPage(browserPort, `${base}/index.html#todos`)
  try {
    await waitFor(cdp, "document.querySelectorAll('.todo-row').length === 2", 'mock 待办列表')
    await waitFor(cdp, "document.querySelectorAll('.completed-row').length === 2", 'mock 已完成列表')
    const note = await cdp.evaluate("document.querySelector('.source-note')?.innerText ?? ''")
    assert(note.includes('MOCK') && note.includes('/api/todos') && note.includes('501'), `mock 提示不对：${note}`)
    const text = await bodyText(cdp)
    assert(text.includes('林曦') && text.includes('阿达') && text.includes('木白'), 'mock 待办没有渲染')
    assert(!text.includes('知会'), 'mock 待办不应再出现知会')
    const noticeNodes = await cdp.evaluate(
      "document.querySelectorAll('[data-todo-kind=\"notice\"], .kind.notice').length",
    )
    assert(noticeNodes === 0, 'mock 待办残留 notice 节点')
    await screenshot(cdp, 'todos-mock.png')

    await click(cdp, '.todo-row[data-todo-kind="meeting"]')
    await waitFor(cdp, 'location.hash.includes("room=room-meeting-1")', 'mock 会议行写入房间深链')
    await waitFor(cdp, "!!document.querySelector('[data-room-missing]')", '房间缺失占位')
    const missingText = await cdp.evaluate("document.querySelector('[data-room-missing]').innerText")
    assert(missingText.includes('room-meeting-1'), `缺失占位没有带房间 id：${missingText}`)
    assert(missingText.includes('需求澄清'), '缺失占位没有保留待办标题')
    const mockTags = await cdp.evaluate("document.querySelectorAll('.note-tag').length")
    assert(mockTags === 0, '直聊页不应出现 MOCK 标记')
    await screenshot(cdp, 'chat-room-missing.png')
    assertNoPageErrors(cdp, '待办 mock 回退')
  } finally {
    cdp.close()
  }
}

async function testEmptyTodos(browserPort, base) {
  console.log('\n[scenario] 待办空态')
  const cdp = await newPage(browserPort, `${base}/index.html?empty=1#todos`)
  try {
    await waitForText(cdp, '.pending-panel', '暂无待办', '待办空态')
    await waitForText(cdp, '.completed-panel', '暂无已完成', '已完成空态')
    await screenshot(cdp, 'todos-empty.png')
    assertNoPageErrors(cdp, '待办空态')
  } finally {
    cdp.close()
  }
}

// ---------------------------------------------------------------------------
// main
// ---------------------------------------------------------------------------

async function main() {
  if (!fs.existsSync(path.join(DIST, 'index.html'))) {
    throw new Error('web/dist 不存在，先运行 npm run build:web')
  }
  fs.mkdirSync(SHOTS, { recursive: true })
  for (const name of OBSOLETE_SHOTS) {
    const filePath = path.join(SHOTS, name)
    if (fs.existsSync(filePath)) fs.rmSync(filePath)
  }

  const hub = await startHub()
  const emptyHub = await startHub()
  const mockTodos = await startMockTodosServer()
  const { child: chrome, profile, browserPort } = await launchChrome()

  try {
    const seeded = await seedMainHub(hub.base)
    console.log(`[hub] ${hub.base}（隔离 AG_HOME）`)

    await testTodosAndTodoClicks(browserPort, hub, seeded)
    await testAcceptanceDecision(browserPort, hub, seeded)
    await testDirectChat(browserPort, hub, seeded)
    await testPollingFallback(browserPort, hub, seeded)
    await testEmptyChat(browserPort, emptyHub.base)
    await testMockTodosFallback(browserPort, mockTodos.base)
    await testEmptyTodos(browserPort, hub.base)

    if (chrome.exitCode !== null) throw new Error('Chrome 提前退出')

    console.log(
      '\nOK：待办、行点击、验收卡片（待裁决 / 通过 / 打回 / 只读）、直聊列表、发送、持久化、SSE、轮询回退、mock 回退、空态全部通过',
    )
  } finally {
    chrome.kill('SIGKILL')
    await Promise.all([hub.stop(), emptyHub.stop()])
    await new Promise((resolve) => mockTodos.server.close(resolve))
    try {
      fs.rmSync(profile, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
    } catch {
      // Chrome 子进程可能还在收尾；临时 profile 留给系统清理即可。
    }
  }
}

main().catch((error) => {
  console.error(`FAIL：${error.message}`)
  process.exit(1)
})
