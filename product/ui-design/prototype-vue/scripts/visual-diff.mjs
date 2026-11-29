#!/usr/bin/env node
/**
 * Visual regression harness: original single-file HTML prototype vs Vue prototype.
 *
 * Usage:
 *   node scripts/visual-diff.mjs
 *   node scripts/visual-diff.mjs --page=settings-access,direct-l2
 *   node scripts/visual-diff.mjs --viewport=1440x1000 --threshold=0.1
 *
 * The harness does not modify src/**. It reads the original prototype read-only,
 * drives an existing (or self-started) Vite dev server on port 5174, and writes
 * all artifacts into visual-diff/.
 */
import fsSync from 'node:fs'
import fs from 'node:fs/promises'
import path from 'node:path'
import { spawn } from 'node:child_process'
import { fileURLToPath, pathToFileURL } from 'node:url'
import { parseArgs } from 'node:util'
import { PNG } from 'pngjs'
import pixelmatch from 'pixelmatch'
import puppeteer from 'puppeteer-core'

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url))
const PROJECT_ROOT = path.resolve(SCRIPT_DIR, '..')
const ORIGINAL_HTML = path.resolve(PROJECT_ROOT, '../prototype/index.html')
const OUT_DIR = path.join(PROJECT_ROOT, 'visual-diff')
const DEV_SERVER_PORT = Number(process.env.VISUAL_DIFF_PORT || 5174)
const TOKEN = 'demo-token'
const ORIGINAL_TOKEN_PARAM = 'token'
const VUE_TITLE_MARKER = 'Agent Groups · Vue Prototype'

const VIEWPORTS = [
  { id: '1440x1000', width: 1440, height: 1000, mobile: false },
  { id: '1024x900', width: 1024, height: 900, mobile: false },
  { id: '390x844', width: 390, height: 844, mobile: true },
]

/**
 * comparability:
 *   comparable  - same screen/IA, ratio can be tracked as a style regression signal
 *   partial     - same route/screen but a material layout or content delta exists
 *   structural  - information architecture changed; pixel equality is not the goal
 * viewportComparability optionally overrides the page-level value per viewport.
 */
const PAGES = [
  {
    id: 'settings-access',
    label: '设置 · 访问分区',
    originalRoute: '#/settings',
    vueRoute: '#/settings/access',
    waitFor: { original: '#set-access', vue: '#set-access' },
    comparability: 'comparable',
    expected:
      '同一套设置 IA：都是单页滚动 + 左侧分区索引，并定位在「01 访问」。原 HTML 侧栏 208px、Vue 196px，导致内容整体左移约 8–12px，这是文字区域成片差异的主因；此外 Vue 组件化后字号、行高、间距、边框有轻微变化，Agents 列表里原 HTML 用中文状态（忙碌/空闲）和等待 meta，Vue 用 busy/idle 且省略等待文案；移动端原 HTML 顶栏保留搜索/主题/设置图标，Vue 移动端只保留品牌与连接状态。',
    verdict: '可比：建议把 ratio 波动当作样式回归信号，不要求像素一致。',
  },
  {
    id: 'leaders-root',
    label: 'Leader 根页面',
    originalRoute: '#/leaders',
    vueRoute: '#/leaders',
    waitFor: { original: '.leader-layout', vue: '.leader-page .leader-index' },
    comparability: 'structural',
    viewportComparability: { '390x844': 'partial' },
    expected:
      '桌面端 IA 不同：原 HTML 的 #/leaders 会自动选中第一个 leader 并展开 master-detail 房间（hash 被改写为 #/leaders/l1/direct），Vue 根页只渲染 leader 列表 +「还没有选择 leader」空占位。移动端两侧都是列表根页，可比性提高，但行内容不同：原 HTML 有等待时长与中文状态，Vue 省略等待并直接显示 busy/idle。',
    verdict: '桌面端不可比（结构性差异）；移动端部分可比。',
  },
  {
    id: 'direct-l2',
    label: '直聊 · 周 leader（l2）',
    originalRoute: '#/leaders/l2/direct',
    vueRoute: '#/leaders/l2/direct',
    waitFor: { original: '.room .timeline', vue: '.room .timeline' },
    comparability: 'comparable',
    expected:
      '同一个 leader（l2）的同一个 direct room，消息与审批卡内容一致。桌面端原 HTML 深链加载时会把 leader 列表折叠（list-collapsed），房间占满内容区（1152px）；Vue 深链仍显示 280px 的 leader 列表，房间只有 860px，这是最明显的布局差异。房间头也不同：原 HTML 带头像和中文状态 meta，Vue 无头像且直接显示 idle；Vue 缺附件按钮与 Enter/Shift 快捷键提示。移动端原 HTML 详情页仍保留底部 tabbar，Vue 详情页改为隐藏 tabbar 的页面栈。',
    verdict: '可比：聊天消息与审批卡内容一致，适合作为聊天页回归基线；桌面房间宽度和移动端导航的差异属于已知差异。',
  },
  {
    id: 'meeting-l1',
    label: '会议 / 白板 · 林 leader（l1）',
    originalRoute: '#/leaders/l1/meeting',
    vueRoute: '#/leaders/l1/meeting',
    waitFor: { original: '.nboard', vue: '.meeting-desktop, .meeting-medium, .meeting-mobile, .board-workspace' },
    comparability: 'structural',
    expected:
      'IA 已变：原 HTML 的会议是内容区里的独立整页白板（保留全局左栏，但没有 leader 列表/房间头，讨论浮层固定在右下，移动端用底部「白板/讨论」tabbar）；Vue 的会议在 workspace 房间内，保留全局左栏、leader 列表、房间头和白板/讨论切换，移动端是详情页栈且隐藏底部 tabbar。布局、容器宽度、讨论区位置均不同。',
    verdict: '不可比（结构性差异）：diff 仅记录内容迁移状态，不作为像素一致性目标。',
  },
]

const HELP = `Visual diff harness — original HTML prototype vs Vue prototype

Usage:
  node scripts/visual-diff.mjs [options]

Options:
  --page=<ids>       Comma-separated page ids (default: all)
                     ${PAGES.map((p) => p.id).join(', ')}
  --viewport=<ids>   Comma-separated viewport ids (default: all)
                     ${VIEWPORTS.map((v) => v.id).join(', ')}
  --threshold=<n>    pixelmatch threshold 0..1 (default: 0.1)
  --settle=<ms>      Extra settle time before screenshots (default: 350)
  --no-stability     Skip the duplicate screenshot stability check
  --no-server        Do not start the Vite server; fail if 5174 is unavailable
  --keep-server      Keep a self-started Vite server after the run
  --help             Show this help

Outputs (always <project>/visual-diff):
  <viewport>/<page>-original.png
  <viewport>/<page>-vue.png
  <viewport>/<page>-diff.png
  report.md, report.json
`

const DETERMINISTIC_CSS = `
  *, *::before, *::after {
    animation-duration: 0s !important;
    animation-delay: 0s !important;
    animation-iteration-count: 1 !important;
    transition-duration: 0s !important;
    transition-delay: 0s !important;
    caret-color: transparent !important;
  }
  html, body { scroll-behavior: auto !important; }
`

const CHROME_CANDIDATES = [
  process.env.CHROME_PATH,
  '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
  '/Applications/Chromium.app/Contents/MacOS/Chromium',
  '/usr/bin/google-chrome',
  '/usr/bin/google-chrome-stable',
  '/usr/bin/chromium',
  '/usr/bin/chromium-browser',
].filter(Boolean)

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms))

function pct(ratio) {
  return `${(ratio * 100).toFixed(2)}%`
}

function num(value) {
  return value.toLocaleString('en-US')
}

function mdEscape(value) {
  return String(value).replace(/\|/g, '\\|').replace(/\n/g, ' ')
}

function rel(filePath) {
  return path.relative(PROJECT_ROOT, filePath).split(path.sep).join('/')
}

function detectChrome() {
  for (const candidate of CHROME_CANDIDATES) {
    try {
      fsSync.accessSync(candidate, fsSync.constants.X_OK)
      return candidate
    } catch {
      /* try next */
    }
  }
  throw new Error(
    'No Chrome/Chromium executable found. Set CHROME_PATH to a Chrome binary, e.g.\n' +
      '  CHROME_PATH="/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" node scripts/visual-diff.mjs',
  )
}

function pageOriginalUrl(page) {
  return `${pathToFileURL(ORIGINAL_HTML).href}?${ORIGINAL_TOKEN_PARAM}=${TOKEN}${page.originalRoute}`
}

function pageVueUrl(page) {
  return `http://127.0.0.1:${DEV_SERVER_PORT}/?token=${TOKEN}&skipOnboarding=1${page.vueRoute}`
}

async function checkDevServer() {
  const url = `http://127.0.0.1:${DEV_SERVER_PORT}/`
  const controller = new AbortController()
  const timer = setTimeout(() => controller.abort(), 2000)
  try {
    const response = await fetch(url, { signal: controller.signal })
    if (!response.ok) return { state: 'down', detail: `HTTP ${response.status}` }
    const html = await response.text()
    if (!html.includes(VUE_TITLE_MARKER)) {
      return { state: 'wrong-app', detail: `port ${DEV_SERVER_PORT} is serving another app` }
    }
    return { state: 'ok' }
  } catch (error) {
    return { state: 'down', detail: error.message }
  } finally {
    clearTimeout(timer)
  }
}

async function ensureDevServer({ noServer }) {
  const initial = await checkDevServer()
  if (initial.state === 'ok') {
    return { mode: 'reused', port: DEV_SERVER_PORT, pid: null, child: null }
  }
  if (initial.state === 'wrong-app') {
    throw new Error(
      `Port ${DEV_SERVER_PORT} is occupied by a different app. Stop it or set VISUAL_DIFF_PORT.`,
    )
  }
  if (noServer) {
    throw new Error(
      `Vite dev server is not reachable on http://127.0.0.1:${DEV_SERVER_PORT}/ (--no-server given).`,
    )
  }

  const logPath = path.join(OUT_DIR, 'dev-server.log')
  const logFd = fsSync.openSync(logPath, 'a')
  const npm = process.platform === 'win32' ? 'npm.cmd' : 'npm'
  const child = spawn(npm, ['run', 'dev', '--', '--port', String(DEV_SERVER_PORT), '--strictPort'], {
    cwd: PROJECT_ROOT,
    env: process.env,
    detached: true,
    stdio: ['ignore', logFd, logFd],
  })
  child.unref()
  fsSync.closeSync(logFd)

  const deadline = Date.now() + 60000
  while (Date.now() < deadline) {
    await sleep(500)
    const status = await checkDevServer()
    if (status.state === 'ok') {
      return {
        mode: 'started',
        port: DEV_SERVER_PORT,
        pid: child.pid,
        child,
        log: rel(logPath),
      }
    }
    if (status.state === 'wrong-app') {
      throw new Error(`Started Vite, but port ${DEV_SERVER_PORT} serves another app.`)
    }
  }
  throw new Error(`Timed out waiting for Vite on http://127.0.0.1:${DEV_SERVER_PORT}/; see ${rel(logPath)}`)
}

async function stopDevServer(server, keepServer) {
  if (!server || server.mode !== 'started' || keepServer) return
  const pid = server.pid
  if (!pid) return
  try {
    process.kill(-pid, 'SIGTERM')
  } catch {
    try {
      process.kill(pid, 'SIGTERM')
    } catch {
      /* already gone */
    }
  }
  await sleep(700)
  try {
    process.kill(-pid, 'SIGKILL')
  } catch {
    /* already gone */
  }
}

function parseCli() {
  const { values } = parseArgs({
    options: {
      page: { type: 'string' },
      viewport: { type: 'string' },
      threshold: { type: 'string' },
      settle: { type: 'string' },
      'no-stability': { type: 'boolean', default: false },
      'no-server': { type: 'boolean', default: false },
      'keep-server': { type: 'boolean', default: false },
      help: { type: 'boolean', default: false },
    },
    allowPositionals: false,
  })

  if (values.help) {
    console.log(HELP)
    process.exit(0)
  }

  const split = (value) =>
    value
      ? value
          .split(',')
          .map((item) => item.trim())
          .filter(Boolean)
      : null

  const pageIds = split(values.page)
  if (pageIds) {
    const unknown = pageIds.filter((id) => !PAGES.some((page) => page.id === id))
    if (unknown.length) {
      throw new Error(`Unknown page id(s): ${unknown.join(', ')}. Available: ${PAGES.map((p) => p.id).join(', ')}`)
    }
  }

  const viewportIds = split(values.viewport)
  if (viewportIds) {
    const unknown = viewportIds.filter((id) => !VIEWPORTS.some((viewport) => viewport.id === id))
    if (unknown.length) {
      throw new Error(
        `Unknown viewport id(s): ${unknown.join(', ')}. Available: ${VIEWPORTS.map((v) => v.id).join(', ')}`,
      )
    }
  }

  const threshold = values.threshold === undefined ? 0.1 : Number(values.threshold)
  if (!Number.isFinite(threshold) || threshold < 0 || threshold > 1) {
    throw new Error('--threshold must be a number between 0 and 1')
  }

  const settleMs = values.settle === undefined ? 350 : Number(values.settle)
  if (!Number.isFinite(settleMs) || settleMs < 0) {
    throw new Error('--settle must be a non-negative number')
  }

  return {
    pages: pageIds ? PAGES.filter((page) => pageIds.includes(page.id)) : PAGES,
    viewports: viewportIds ? VIEWPORTS.filter((viewport) => viewportIds.includes(viewport.id)) : VIEWPORTS,
    threshold,
    settleMs: Math.round(settleMs),
    stability: !values['no-stability'],
    noServer: values['no-server'],
    keepServer: values['keep-server'],
  }
}

async function prepareOutputDirectory() {
  const expected = path.join(PROJECT_ROOT, 'visual-diff')
  if (path.resolve(OUT_DIR) !== path.resolve(expected)) {
    throw new Error(`Refusing to clean unexpected output directory: ${OUT_DIR}`)
  }
  await fs.rm(OUT_DIR, { recursive: true, force: true })
  await fs.mkdir(OUT_DIR, { recursive: true })
}

function installDiagnostics(page) {
  const diagnostics = {
    consoleErrors: [],
    pageErrors: [],
    requestFailures: [],
    warnings: [],
  }
  page.on('console', (message) => {
    if (message.type() === 'error') {
      diagnostics.consoleErrors.push(message.text().slice(0, 500))
    }
  })
  page.on('pageerror', (error) => {
    diagnostics.pageErrors.push(String(error && error.message ? error.message : error).slice(0, 500))
  })
  page.on('requestfailed', (request) => {
    if (['document', 'script', 'stylesheet', 'image', 'font'].includes(request.resourceType())) {
      diagnostics.requestFailures.push(
        `${request.resourceType()} ${request.url()} — ${request.failure()?.errorText || 'failed'}`.slice(0, 500),
      )
    }
  })
  return diagnostics
}

function applyPersistentState(appKind) {
  const put = (storage, key, value) => {
    try {
      storage.setItem(key, value)
    } catch {
      /* storage can be unavailable for opaque origins */
    }
  }
  put(localStorage, 'ag_theme', 'light')
  put(sessionStorage, 'ag_theme', 'light')
  put(sessionStorage, 'ag_token', 'demo-token')
  if (appKind === 'original') {
    put(localStorage, 'ag_onboard_done', 'done')
  }
}

async function setPersistentState(page, kind) {
  await page.evaluate(applyPersistentState, kind)
}

async function overlayState(page) {
  return page.evaluate(() => {
    const visible = (el) => {
      if (!el) return false
      const style = getComputedStyle(el)
      if (style.display === 'none' || style.visibility === 'hidden') return false
      return !!(el.offsetWidth || el.offsetHeight || el.getClientRects().length)
    }
    const gate = document.querySelector('#access-gate') || document.querySelector('.gate')
    const onboarding = document.querySelector('.onboard')
    const app = document.querySelector('.app')
    return {
      gate: visible(gate),
      onboarding: visible(onboarding),
      app: visible(app),
      hash: location.hash,
    }
  })
}

async function clearBootGates(page, kind, diagnostics) {
  const skipSelector = kind === 'original' ? '[data-action="onboard-skip"]' : '.ob-skip'

  for (let attempt = 0; attempt < 24; attempt += 1) {
    const state = await overlayState(page)

    if (state.onboarding) {
      diagnostics.warnings.push('onboarding overlay was visible; clicked skip')
      const clicked = await page.evaluate((selector) => {
        const button = document.querySelector(selector)
        if (!button) return false
        button.click()
        return true
      }, skipSelector)
      if (!clicked) await page.click(skipSelector)
      await sleep(400)
      continue
    }

    if (state.gate) {
      diagnostics.warnings.push('access gate was visible; entered demo-token')
      const inputSelector = kind === 'original' ? '#gate-token' : '.gate input'
      const input = await page.$(inputSelector)
      if (input) {
        await input.click({ clickCount: 3 })
        await input.type(TOKEN)
      }
      if (kind === 'original') {
        await page.keyboard.press('Enter')
      } else {
        await page.evaluate(() => document.querySelector('.gate-enter')?.click())
      }
      await sleep(500)
      continue
    }

    if (state.app) return state
    await sleep(250)
  }

  const state = await overlayState(page)
  throw new Error(
    `App did not become ready (gate=${state.gate}, onboarding=${state.onboarding}, app=${state.app})`,
  )
}

async function resetScrollAndInput(page) {
  await page.evaluate(() => {
    window.scrollTo(0, 0)
    document.documentElement.scrollTop = 0
    document.body.scrollTop = 0
    document
      .querySelectorAll('.main, .room-scroll, .settings-content, .board-blocks, .discussion-body')
      .forEach((element) => {
        if (element instanceof HTMLElement) element.scrollTop = 0
      })
    const active = document.activeElement
    if (active && typeof active.blur === 'function') active.blur()
  })
  await page.mouse.move(0, 0)
}

async function readLayout(page) {
  return page.evaluate(() => {
    const rect = (selector) => {
      const element = document.querySelector(selector)
      if (!element) return null
      const box = element.getBoundingClientRect()
      if (!box.width && !box.height) return null
      return [Math.round(box.x), Math.round(box.y), Math.round(box.width), Math.round(box.height)]
    }
    const main = document.querySelector('.main')
    return {
      title: document.title,
      scrollHeight: document.documentElement.scrollHeight,
      mainScrollHeight: main instanceof HTMLElement ? main.scrollHeight : null,
      viewport: [window.innerWidth, window.innerHeight],
      landmarks: {
        topbar: rect('.topbar'),
        sidebar: rect('.sidebar, .global-nav'),
        tabbar: rect('.tabbar, .mobile-tabbar'),
        main: rect('main'),
        leaderIndex: rect('.leader-index'),
        room: rect('.room'),
        board: rect('.meeting-desktop, .meeting-medium, .meeting-mobile, .board-workspace, .nboard'),
        settingsContent: rect('.settings-content'),
      },
    }
  })
}

function decodePng(buffer) {
  return PNG.sync.read(buffer)
}

function compareScreenshots(first, second, threshold) {
  if (Buffer.compare(first, second) === 0) return { driftPixels: 0, totalPixels: null }
  const a = decodePng(first)
  const b = decodePng(second)
  if (a.width !== b.width || a.height !== b.height) {
    return { driftPixels: a.width * a.height, totalPixels: a.width * a.height, dimensionMismatch: true }
  }
  const scratch = new PNG({ width: a.width, height: a.height })
  const driftPixels = pixelmatch(a.data, b.data, scratch.data, a.width, a.height, {
    threshold,
    includeAA: false,
    alpha: 0.1,
  })
  return { driftPixels, totalPixels: a.width * a.height }
}

function buildDiff(originalBuffer, vueBuffer, threshold) {
  const original = decodePng(originalBuffer)
  const vue = decodePng(vueBuffer)
  if (original.width !== vue.width || original.height !== vue.height) {
    throw new Error(
      `Screenshot size mismatch: ${original.width}x${original.height} vs ${vue.width}x${vue.height}`,
    )
  }

  const { width, height } = original
  const totalPixels = width * height
  const diffImage = new PNG({ width, height })

  // Faded original as the diff background so changed areas can be located.
  for (let offset = 0; offset < original.data.length; offset += 4) {
    for (let channel = 0; channel < 3; channel += 1) {
      const value = original.data[offset + channel]
      diffImage.data[offset + channel] = Math.round(255 - (255 - value) * 0.18)
    }
    diffImage.data[offset + 3] = 255
  }
  const fadedBase = Buffer.from(diffImage.data)

  const diffPixels = pixelmatch(original.data, vue.data, diffImage.data, width, height, {
    threshold,
    includeAA: false,
    alpha: 0.1,
    diffColor: [255, 0, 140],
    aaColor: [255, 176, 0],
  })

  let minX = width
  let minY = height
  let maxX = -1
  let maxY = -1
  const gridSize = 24
  const changedCells = new Uint8Array(gridSize * gridSize)

  for (let y = 0; y < height; y += 1) {
    for (let x = 0; x < width; x += 1) {
      const offset = (y * width + x) * 4
      if (
        diffImage.data[offset] !== fadedBase[offset] ||
        diffImage.data[offset + 1] !== fadedBase[offset + 1] ||
        diffImage.data[offset + 2] !== fadedBase[offset + 2]
      ) {
        if (x < minX) minX = x
        if (x > maxX) maxX = x
        if (y < minY) minY = y
        if (y > maxY) maxY = y
        const cellX = Math.min(gridSize - 1, Math.floor((x * gridSize) / width))
        const cellY = Math.min(gridSize - 1, Math.floor((y * gridSize) / height))
        changedCells[cellY * gridSize + cellX] = 1
      }
    }
  }

  let changedCellCount = 0
  for (const cell of changedCells) changedCellCount += cell

  const bbox =
    maxX >= 0
      ? { x: minX, y: minY, width: maxX - minX + 1, height: maxY - minY + 1 }
      : null
  const bboxArea = bbox ? bbox.width * bbox.height : 0
  const ratio = diffPixels / totalPixels

  return {
    png: PNG.sync.write(diffImage),
    metrics: {
      diffPixels,
      totalPixels,
      ratio,
      ratioPercent: Number((ratio * 100).toFixed(4)),
      bbox,
      bboxArea,
      bboxDensity: bboxArea ? diffPixels / bboxArea : 0,
      grid: { size: gridSize, changedCells: changedCellCount, totalCells: gridSize * gridSize, coverage: changedCellCount / (gridSize * gridSize) },
    },
  }
}

async function captureComparison({ browser, kind, url, viewport, waitSelector, settleMs, threshold, stability }) {
  const page = await browser.newPage()
  const diagnostics = installDiagnostics(page)
  const started = Date.now()

  try {
    await page.setViewport({
      width: viewport.width,
      height: viewport.height,
      deviceScaleFactor: 1,
      isMobile: viewport.mobile,
      hasTouch: viewport.mobile,
    })
    await page.emulateMediaFeatures([
      { name: 'prefers-color-scheme', value: 'light' },
      { name: 'prefers-reduced-motion', value: 'reduce' },
    ])
    page.setDefaultNavigationTimeout(45000)
    await page.evaluateOnNewDocument(applyPersistentState, kind)

    await page.goto(url, { waitUntil: 'domcontentloaded', timeout: 45000 })
    // The query token is enough for the first load; persist onboarding/theme flags
    // at the real origin (file:// or http://), then load the requested route again.
    // Re-opening the original URL matters: the HTML prototype rewrites #/leaders to
    // #/leaders/l1/direct, and a plain reload would then render the collapsed-list
    // deep-link state instead of the requested root page.
    await setPersistentState(page, kind)
    await page.goto(url, { waitUntil: 'networkidle0', timeout: 45000 })
    await sleep(150)

    const bootState = await clearBootGates(page, kind, diagnostics)
    if (!bootState.app) throw new Error('app shell is not visible')

    await page.waitForSelector(waitSelector, { visible: true, timeout: 15000 })
    await page.evaluate(async () => {
      if (document.fonts && document.fonts.ready) await document.fonts.ready
    })
    await page.evaluate(
      () => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve))),
    )
    await page.addStyleTag({ content: DETERMINISTIC_CSS })
    await resetScrollAndInput(page)
    await sleep(settleMs)

    const screenshotOptions = { type: 'png', captureBeyondViewport: false }
    const first = Buffer.from(await page.screenshot(screenshotOptions))
    let finalShot = first
    let stabilityResult = { enabled: false, driftPixels: null, retried: false }

    if (stability) {
      await sleep(160)
      const second = Buffer.from(await page.screenshot(screenshotOptions))
      const drift = compareScreenshots(first, second, threshold)
      finalShot = second
      stabilityResult = {
        enabled: true,
        driftPixels: drift.driftPixels,
        driftTotalPixels: drift.totalPixels,
        retried: false,
      }
      if (drift.driftPixels > 0) {
        await sleep(400)
        const third = Buffer.from(await page.screenshot(screenshotOptions))
        const retryDrift = compareScreenshots(second, third, threshold)
        finalShot = third
        stabilityResult = {
          enabled: true,
          driftPixels: retryDrift.driftPixels,
          driftTotalPixels: retryDrift.totalPixels,
          retried: true,
        }
        if (retryDrift.driftPixels > 0) {
          diagnostics.warnings.push(
            `screenshots are not pixel-stable (${retryDrift.driftPixels} px drift after retry)`,
          )
        }
      }
    }

    const image = decodePng(finalShot)
    if (image.width !== viewport.width || image.height !== viewport.height) {
      throw new Error(
        `Unexpected screenshot size ${image.width}x${image.height}, expected ${viewport.width}x${viewport.height}`,
      )
    }

    const layout = await readLayout(page)
    const finalHash = await page.evaluate(() => location.hash)

    return {
      ok: true,
      screenshot: finalShot,
      finalHash,
      layout,
      stability: stabilityResult,
      diagnostics,
      elapsedMs: Date.now() - started,
    }
  } catch (error) {
    return {
      ok: false,
      error: String(error && error.stack ? error.stack : error).split('\n')[0],
      diagnostics,
      elapsedMs: Date.now() - started,
    }
  } finally {
    await page.close().catch(() => {})
  }
}

async function writeJson(filePath, value) {
  await fs.writeFile(filePath, `${JSON.stringify(value, null, 2)}\n`, 'utf8')
}

function comparabilityFor(pageDef, viewportId) {
  return pageDef.viewportComparability?.[viewportId] || pageDef.comparability
}

function comparabilityLabel(value) {
  if (value === 'comparable') return '可比'
  if (value === 'partial') return '部分可比'
  return '不可比（结构性）'
}

function mdLink(label, relativePath) {
  return `[${label}](${relativePath})`
}

function outRelative(filePath) {
  return path.relative(OUT_DIR, path.join(PROJECT_ROOT, filePath)).split(path.sep).join('/')
}

function stabilityPair(result) {
  const original = result.stability?.original
  const vue = result.stability?.vue
  if (!original?.enabled && !vue?.enabled) return 'skipped'
  const format = (value) => (value?.driftPixels == null ? '—' : `${num(value.driftPixels)} px`)
  const stable = original?.driftPixels === 0 && vue?.driftPixels === 0
  return `${format(original)} / ${format(vue)}${stable ? ' ✓' : ''}`
}

function buildReport({ results, failures, environment, meta, pages, viewports, threshold, settleMs, stability }) {
  const lines = []
  const resultByKey = new Map(results.map((result) => [`${result.pageId}@${result.viewport}`, result]))

  lines.push('# Visual Regression Report — 原 HTML vs Vue 原型')
  lines.push('')
  lines.push(`- 生成时间：${meta.generatedAtLocal}（${meta.generatedAtIso}）`)
  lines.push(`- 运行命令：\`node scripts/visual-diff.mjs\``)
  lines.push(`- 输出目录：\`visual-diff/\``)
  lines.push(`- 浏览器：${environment.chromeVersion}（headless，deviceScaleFactor=1）`)
  lines.push(`- 像素阈值：pixelmatch threshold=${threshold}（includeAA=false）`)
  lines.push(`- 视口：${viewports.map((viewport) => viewport.id).join('、')}；每页额外等待 ${settleMs}ms`)
  lines.push(`- 稳定性自检：${stability ? '开（间隔 160ms 连拍两张，差异应为 0）' : '关'}`)
  lines.push(`- Dev server：${environment.devServer.mode === 'started' ? `本次由脚本启动（pid ${environment.devServer.pid}，日志 \`${environment.devServer.log}\`）` : `复用 127.0.0.1:${environment.devServer.port} 上已运行的 Vite`}`)
  lines.push('- 门禁处理：原 HTML 预置 `sessionStorage.ag_token` 与 `localStorage.ag_onboard_done`；Vue 使用 `?token=demo-token&skipOnboarding=1` 深链，不依赖持久化。原 HTML 的 `#/leaders` 会改写 hash，报告记录最后渲染的 hash。')
  lines.push('- diff 图读法：底图是淡化后的原 HTML 截图；洋红为差异像素，琥珀为 pixelmatch 判定的抗锯齿差异。')
  lines.push('')
  lines.push('> 基线：本次运行结果为基线。ratio = diff pixels / total pixels；结构性差异页面不要求像素一致。')
  lines.push('')

  lines.push('## 结论：哪些页面可比')
  lines.push('')
  lines.push('| 页面 | 可比性 | 说明 |')
  lines.push('| --- | --- | --- |')
  for (const pageDef of pages) {
    const labels = viewports
      .map((viewport) => `${viewport.id}：${comparabilityLabel(comparabilityFor(pageDef, viewport.id))}`)
      .join('；')
    lines.push(`| ${mdEscape(pageDef.label)} | ${labels} | ${mdEscape(pageDef.verdict)} |`)
  }
  lines.push('')
  lines.push('- **可直接用于像素回归**：`settings-access`、`direct-l2`（桌面与移动均为同一界面；ratio 波动作为样式回归信号）。「可比」不等于像素一致，当前 ratio 主要来自组件化后的间距/侧栏宽度差异。')
  lines.push('- **仅部分可比**：`leaders-root` 移动端（两侧都是列表根页，行内容仍有差异）。')
  lines.push('- **不可直接比较**：`leaders-root` 桌面端（原 HTML 自动展开第一个房间，Vue 根页只有列表 + 空占位）、`meeting-l1`（会议从独立整页变为 workspace 内房间）。')
  lines.push('')

  lines.push('## Ratio 总览')
  lines.push('')
  lines.push(`| 页面 | ${viewports.map((viewport) => viewport.id).join(' | ')} |`)
  lines.push(`| --- | ${viewports.map(() => '---').join(' | ')} |`)
  for (const pageDef of pages) {
    const cells = viewports.map((viewport) => {
      const result = resultByKey.get(`${pageDef.id}@${viewport.id}`)
      if (!result) return '—'
      if (result.error) return 'ERROR'
      return pct(result.metrics.ratio)
    })
    lines.push(`| ${mdEscape(pageDef.label)} | ${cells.join(' | ')} |`)
  }
  lines.push('')

  lines.push('## 详细数值')
  lines.push('')
  lines.push('| 页面 | 视口 | 可比性 | Diff px | Total px | Ratio | 稳定性 drift（原始 / Vue） |')
  lines.push('| --- | --- | --- | ---: | ---: | ---: | --- |')
  for (const pageDef of pages) {
    for (const viewport of viewports) {
      const result = resultByKey.get(`${pageDef.id}@${viewport.id}`)
      if (!result) {
        lines.push(`| ${mdEscape(pageDef.label)} | ${viewport.id} | — | — | — | — | — | — | — |`)
        continue
      }
      if (result.error) {
        lines.push(
          `| ${mdEscape(pageDef.label)} | ${viewport.id} | ${comparabilityLabel(result.comparability)} | ERROR | — | — | — | — | — |`,
        )
        continue
      }
      lines.push(
        `| ${mdEscape(pageDef.label)} | ${viewport.id} | ${comparabilityLabel(result.comparability)} | ${num(result.metrics.diffPixels)} | ${num(result.metrics.totalPixels)} | ${pct(result.metrics.ratio)} | ${stabilityPair(result)} |`,
      )
    }
  }
  lines.push('')
  lines.push('稳定性列是同一页面间隔 160ms 连拍两张的 drift（原始 / Vue）；数值为 0 说明截图可复现，ratio 不是动画噪声造成的。')
  lines.push('')

  lines.push('## 运行诊断')
  lines.push('')
  const diagnosticIssues = []
  for (const result of results) {
    for (const side of ['original', 'vue']) {
      const diagnostics = result.diagnostics[side]
      const count =
        diagnostics.consoleErrors.length + diagnostics.pageErrors.length + diagnostics.requestFailures.length
      if (count) {
        diagnosticIssues.push(
          `${result.pageId}@${result.viewport} · ${side}：console ${diagnostics.consoleErrors.length}、pageerror ${diagnostics.pageErrors.length}、资源失败 ${diagnostics.requestFailures.length}`,
        )
      }
    }
  }
  if (diagnosticIssues.length) {
    for (const issue of diagnosticIssues) lines.push(`- ${issue}`)
  } else {
    lines.push('- 所有对比均无 console error、pageerror 或资源加载失败。')
  }
  lines.push('')

  lines.push('## 页面明细与预期差异')
  lines.push('')
  for (const pageDef of pages) {
    lines.push(`### ${pageDef.id} · ${pageDef.label}`)
    lines.push('')
    lines.push(`- 原 HTML：\`${pageOriginalUrl(pageDef)}\``)
    lines.push(`- Vue：\`${pageVueUrl(pageDef)}\``)
    lines.push(`- 预期差异：${pageDef.expected}`)
    lines.push(`- 判定：${pageDef.verdict}`)
    lines.push('')
    lines.push('| 视口 | 可比性 | Diff / Total | Ratio | 稳定性 drift（原始 / Vue） | 耗时 | 文件 |')
    lines.push('| --- | --- | --- | ---: | --- | ---: | --- |')
    for (const viewport of viewports) {
      const result = resultByKey.get(`${pageDef.id}@${viewport.id}`)
      if (!result || result.error) {
        lines.push(`| ${viewport.id} | — | ERROR | — | — | — | — | — | ${mdEscape(result?.error || 'not captured')} |`)
        continue
      }
      const files = `${mdLink('original', outRelative(result.files.original))} / ${mdLink('vue', outRelative(result.files.vue))} / ${mdLink('diff', outRelative(result.files.diff))}`
      lines.push(
        `| ${viewport.id} | ${comparabilityLabel(result.comparability)} | ${num(result.metrics.diffPixels)} / ${num(result.metrics.totalPixels)} | ${pct(result.metrics.ratio)} | ${stabilityPair(result)} | ${(result.elapsedMs / 1000).toFixed(1)}s | ${files} |`,
      )
    }
    lines.push('')
    const notes = []
    for (const viewport of viewports) {
      const result = resultByKey.get(`${pageDef.id}@${viewport.id}`)
      if (!result || result.error) continue
      const warnings = [
        ...(result.diagnostics.original?.warnings || []),
        ...(result.diagnostics.vue?.warnings || []),
      ]
      if (warnings.length) {
        notes.push(`${viewport.id} 警告：${warnings.join('；')}`)
      }
    }
    if (notes.length) {
      lines.push(`- 运行警告：${notes.join('；')}`)
      lines.push('')
    }
  }

  lines.push('## 布局特征（辅助判断结构性差异）')
  lines.push('')
  lines.push('| 页面 | 视口 | 原 HTML landmarks | Vue landmarks |')
  lines.push('| --- | --- | --- | --- |')
  for (const pageDef of pages) {
    for (const viewport of viewports) {
      const result = resultByKey.get(`${pageDef.id}@${viewport.id}`)
      if (!result || result.error) continue
      const describe = (layout) => {
        if (!layout) return '—'
        const marks = layout.landmarks
        const parts = []
        for (const key of ['sidebar', 'leaderIndex', 'room', 'board', 'tabbar']) {
          if (marks[key]) parts.push(`${key}:[${marks[key].join(',')}]`)
        }
        return `h=${layout.scrollHeight}${parts.length ? ' ' + parts.join(' ') : ''}`
      }
      lines.push(
        `| ${mdEscape(pageDef.label)} | ${viewport.id} | ${mdEscape(describe(result.layout.original))} | ${mdEscape(describe(result.layout.vue))} |`,
      )
    }
  }
  lines.push('')
  lines.push('landmark 格式为 `[x,y,width,height]`。例如 meeting-l1 的原 HTML 没有 leaderIndex/room（白板是独立整页），而 Vue 两者都有，这是 IA 变化的直接证据。')
  lines.push('')

  lines.push('## 判读与复跑')
  lines.push('')
  lines.push('1. 只有判定为「可比」的页面适合看 ratio 是否漂移；结构性差异页面的 ratio 只能作记录。')
  lines.push('2. 整页 ratio 受大面积留白稀释，结构性改版也可能只有 2%–5%；请结合「可比性」、页面明细和布局 landmarks 判断。')
  lines.push('3. 本 harness 不修改 `src/**`；每次都重新启动无痕浏览器页面，并清除 `visual-diff/` 后重新生成。')
  lines.push('4. 复跑：`npm run visual-diff` 或 `node scripts/visual-diff.mjs`；只跑部分页面：`node scripts/visual-diff.mjs --page=settings-access,direct-l2 --viewport=1440x1000`（过滤运行只保留所选页面的产物）。')
  lines.push('5. 如需更新基线，直接复跑并比较新旧 `report.json` 中同页同视口的 `metrics.ratio`；样式回归建议给可比页面设置 ±0.5–1.0 个百分点的噪声容差。')
  lines.push('')

  lines.push('## 环境')
  lines.push('')
  lines.push(`- Node：${environment.node}`)
  lines.push(`- 平台：${environment.platform}`)
  lines.push(`- Chrome：${environment.chromeVersion}`)
  lines.push(`- 原始文件：\`${ORIGINAL_HTML}\``)
  lines.push(`- Vue 基址：\`http://127.0.0.1:${environment.devServer.port}\``)
  lines.push(`- 依赖版本：puppeteer-core ${environment.packages['puppeteer-core']}、pixelmatch ${environment.packages.pixelmatch}、pngjs ${environment.packages.pngjs}`)
  lines.push('')

  if (failures.length) {
    lines.push('## 失败项')
    lines.push('')
    for (const failure of failures) {
      lines.push(`- \`${failure.pageId}@${failure.viewport}\`：${failure.error}`)
    }
    lines.push('')
  }

  return `${lines.join('\n')}\n`
}

async function main() {
  const options = parseCli()
  const chromePath = detectChrome()

  if (!fsSync.existsSync(ORIGINAL_HTML)) {
    throw new Error(`Original prototype not found: ${ORIGINAL_HTML}`)
  }

  await prepareOutputDirectory()

  console.log('Visual diff harness')
  console.log(`  original: ${ORIGINAL_HTML}`)
  console.log(`  vue:      http://127.0.0.1:${DEV_SERVER_PORT}/`)
  console.log(`  pages:    ${options.pages.map((page) => page.id).join(', ')}`)
  console.log(`  viewports:${options.viewports.map((viewport) => ` ${viewport.id}`).join(',')}`)
  console.log(`  threshold:${options.threshold}`)

  let server = null
  let browser = null
  const results = []
  const failures = []

  try {
    server = await ensureDevServer({ noServer: options.noServer })
    console.log(`  dev server: ${server.mode} (port ${server.port})`)

    browser = await puppeteer.launch({
      executablePath: chromePath,
      headless: true,
      defaultViewport: null,
      args: [
        '--no-sandbox',
        '--disable-dev-shm-usage',
        '--hide-scrollbars',
        '--force-device-scale-factor=1',
        '--force-color-profile=srgb',
      ],
    })
    const chromeVersion = await browser.version()

    for (const pageDef of options.pages) {
      for (const viewport of options.viewports) {
        if (!fsSync.existsSync(path.join(OUT_DIR, viewport.id))) {
          await fs.mkdir(path.join(OUT_DIR, viewport.id), { recursive: true })
        }
        console.log(`→ ${pageDef.id} @ ${viewport.id}`)

        const common = {
          browser,
          viewport,
          settleMs: options.settleMs,
          threshold: options.threshold,
          stability: options.stability,
        }
        const original = await captureComparison({
          ...common,
          kind: 'original',
          url: pageOriginalUrl(pageDef),
          waitSelector: pageDef.waitFor.original,
        })
        const vue = await captureComparison({
          ...common,
          kind: 'vue',
          url: pageVueUrl(pageDef),
          waitSelector: pageDef.waitFor.vue,
        })

        if (!original.ok || !vue.ok) {
          const error = [!original.ok ? `original: ${original.error}` : null, !vue.ok ? `vue: ${vue.error}` : null]
            .filter(Boolean)
            .join(' | ')
          failures.push({ pageId: pageDef.id, viewport: viewport.id, error })
          console.error(`  FAIL ${error}`)
          continue
        }

        const diff = buildDiff(original.screenshot, vue.screenshot, options.threshold)
        const baseName = `${pageDef.id}`
        const originalPath = path.join(OUT_DIR, viewport.id, `${baseName}-original.png`)
        const vuePath = path.join(OUT_DIR, viewport.id, `${baseName}-vue.png`)
        const diffPath = path.join(OUT_DIR, viewport.id, `${baseName}-diff.png`)
        await fs.writeFile(originalPath, original.screenshot)
        await fs.writeFile(vuePath, vue.screenshot)
        await fs.writeFile(diffPath, diff.png)

        const result = {
          pageId: pageDef.id,
          pageLabel: pageDef.label,
          viewport: viewport.id,
          width: viewport.width,
          height: viewport.height,
          comparability: comparabilityFor(pageDef, viewport.id),
          originalFinalHash: original.finalHash,
          vueFinalHash: vue.finalHash,
          files: {
            original: rel(originalPath),
            vue: rel(vuePath),
            diff: rel(diffPath),
          },
          metrics: diff.metrics,
          stability: {
            original: original.stability,
            vue: vue.stability,
          },
          layout: {
            original: original.layout,
            vue: vue.layout,
          },
          diagnostics: {
            original: original.diagnostics,
            vue: vue.diagnostics,
          },
          elapsedMs: original.elapsedMs + vue.elapsedMs,
        }
        results.push(result)

        console.log(
          `  ${pct(diff.metrics.ratio)} (${num(diff.metrics.diffPixels)} / ${num(diff.metrics.totalPixels)} px, ${comparabilityLabel(result.comparability)})`,
        )
      }
    }

    const meta = {
      generatedAtIso: new Date().toISOString(),
      generatedAtLocal: new Date().toLocaleString('zh-CN', {
        timeZone: 'Asia/Shanghai',
        hour12: false,
      }),
    }

    const pkg = JSON.parse(await fs.readFile(path.join(PROJECT_ROOT, 'package.json'), 'utf8'))
    const environment = {
      node: process.version,
      platform: `${process.platform} ${process.arch}`,
      chromeVersion,
      chromePath,
      originalBase: pathToFileURL(ORIGINAL_HTML).href,
      vueBase: `http://127.0.0.1:${DEV_SERVER_PORT}/`,
      devServer: {
        mode: server.mode,
        port: server.port,
        pid: server.pid,
        log: server.log || null,
      },
      packages: {
        'puppeteer-core': pkg.devDependencies['puppeteer-core'],
        pixelmatch: pkg.devDependencies.pixelmatch,
        pngjs: pkg.devDependencies.pngjs,
      },
    }

    const reportMarkdown = buildReport({
      results,
      failures,
      environment,
      meta,
      pages: options.pages,
      viewports: options.viewports,
      threshold: options.threshold,
      settleMs: options.settleMs,
      stability: options.stability,
    })

    const reportJson = {
      schemaVersion: 1,
      generatedAt: meta.generatedAtIso,
      generatedAtLocal: meta.generatedAtLocal,
      command: 'node scripts/visual-diff.mjs',
      threshold: options.threshold,
      settleMs: options.settleMs,
      stabilityCheck: options.stability,
      environment,
      pages: options.pages.map((pageDef) => ({
        id: pageDef.id,
        label: pageDef.label,
        originalRoute: pageDef.originalRoute,
        vueRoute: pageDef.vueRoute,
        originalUrl: pageOriginalUrl(pageDef),
        vueUrl: pageVueUrl(pageDef),
        comparability: pageDef.comparability,
        viewportComparability: pageDef.viewportComparability || null,
        expectedDifferences: pageDef.expected,
        verdict: pageDef.verdict,
      })),
      viewports: options.viewports,
      summary: {
        comparisons: results.length,
        failures: failures.length,
        comparable: results.filter((result) => result.comparability === 'comparable').length,
        partial: results.filter((result) => result.comparability === 'partial').length,
        structural: results.filter((result) => result.comparability === 'structural').length,
        meanRatio: results.length
          ? results.reduce((sum, result) => sum + result.metrics.ratio, 0) / results.length
          : null,
      },
      results,
      failures,
    }

    await fs.writeFile(path.join(OUT_DIR, 'report.md'), reportMarkdown, 'utf8')
    await writeJson(path.join(OUT_DIR, 'report.json'), reportJson)

    console.log('')
    console.log(`Report: ${rel(path.join(OUT_DIR, 'report.md'))}`)
    console.log(`JSON:   ${rel(path.join(OUT_DIR, 'report.json'))}`)
    console.log(
      `Done: ${results.length} comparison(s), ${failures.length} failure(s)` +
        (server.mode === 'started' && options.keepServer ? `, dev server pid ${server.pid} kept running` : ''),
    )

    if (failures.length) process.exitCode = 1
  } finally {
    if (browser) await browser.close().catch(() => {})
    await stopDevServer(server, options.keepServer)
  }
}

main().catch((error) => {
  console.error(`visual-diff failed: ${error.stack || error}`)
  process.exitCode = 1
})
