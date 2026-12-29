#!/usr/bin/env node
// Local issue-10 acceptance feedback recorder (infra, not part of the product).
// Serves a small HTML page, accepts pasted/dropped screenshots + URL + text,
// and writes records under .dev/acceptance-feedback/ (ignored local output) so
// the Leader can read them directly.
import http from 'node:http'
import fs from 'node:fs/promises'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const TOOL_DIR = path.dirname(fileURLToPath(import.meta.url))
const REPO_ROOT = path.resolve(TOOL_DIR, '..', '..')
const OUTPUT_ROOT = path.resolve(
  process.env.FEEDBACK_OUT_DIR || path.join(REPO_ROOT, '.dev', 'acceptance-feedback'),
)
const DATA_DIR = path.join(OUTPUT_ROOT, 'data')
const SHOTS_DIR = path.join(DATA_DIR, 'shots')
const ISSUES_FILE = path.join(DATA_DIR, 'issues.json')
const MD_FILE = path.join(DATA_DIR, 'findings.md')
const INDEX_HTML = path.join(TOOL_DIR, 'index.html')
const HOST = process.env.HOST || '127.0.0.1'
const PORT = Number(process.env.PORT || 4178)
const MAX_BODY = 60 * 1024 * 1024
const MAX_SHOT = 12 * 1024 * 1024

// New acceptance-report output root (CONTRACT.md): defaults to the shared
// ignored .dev/acceptance-feedback directory, overridable with FEEDBACK_OUT_DIR
// for isolated testing.
const REPORT_ROOT = OUTPUT_ROOT
const REPORT_DIR = path.join(REPORT_ROOT, 'reports')
const REPORT_SHOTS_DIR = path.join(REPORT_ROOT, 'shots')
const REPORT_SNAPSHOTS_DIR = path.join(REPORT_ROOT, 'snapshots')
const REPORT_FINDINGS_FILE = path.join(REPORT_ROOT, 'findings.md')
const MAX_REPORT_BODY = 200 * 1024 * 1024
const MAX_REPORT_SHOT = 20 * 1024 * 1024
const PRIORITIES = new Set(['P0', 'P1', 'P2'])

await fs.mkdir(SHOTS_DIR, { recursive: true })
await fs.mkdir(REPORT_DIR, { recursive: true })
await fs.mkdir(REPORT_SHOTS_DIR, { recursive: true })
await fs.mkdir(REPORT_SNAPSHOTS_DIR, { recursive: true })

async function loadIssues() {
  try {
    const raw = await fs.readFile(ISSUES_FILE, 'utf8')
    const parsed = JSON.parse(raw)
    return Array.isArray(parsed) ? parsed : []
  } catch {
    return []
  }
}

function escMd(s) {
  return String(s ?? '').replace(/\r\n/g, '\n').trim()
}

function renderMarkdown(issues) {
  const now = new Date().toISOString()
  const sorted = [...issues].sort((a, b) => b.num - a.num)
  const lines = [
    '# issue 10 验收问题记录',
    '',
    `更新时间：${now}`,
    `共 ${issues.length} 条`,
    '',
  ]
  if (!sorted.length) {
    lines.push('（还没有记录）', '')
  }
  for (const issue of sorted) {
    lines.push(`## #${issue.num} · ${issue.envLabel || issue.env || '未分类'} · ${issue.createdAt}`)
    lines.push('')
    if (issue.url) lines.push(`- URL：${issue.url}`)
    lines.push('')
    lines.push('**描述**')
    lines.push('')
    lines.push(escMd(issue.description) || '（无文字描述）')
    lines.push('')
    if (issue.screenshots?.length) {
      lines.push('**截图**')
      lines.push('')
      for (const shot of issue.screenshots) {
        lines.push(`- [${shot.name || shot.file}](shots/${shot.file})`)
        lines.push('')
        lines.push(`![${shot.name || shot.file}](shots/${shot.file})`)
        lines.push('')
      }
    }
    lines.push('---', '')
  }
  return lines.join('\n')
}

let writeChain = Promise.resolve()
function persist(issues) {
  writeChain = writeChain.then(async () => {
    await fs.writeFile(ISSUES_FILE, JSON.stringify(issues, null, 2) + '\n')
    await fs.writeFile(MD_FILE, renderMarkdown(issues))
  })
  return writeChain
}

function sendJson(res, status, payload) {
  const body = JSON.stringify(payload)
  res.writeHead(status, {
    'Content-Type': 'application/json; charset=utf-8',
    'Cache-Control': 'no-store',
    'Content-Length': Buffer.byteLength(body),
  })
  res.end(body)
}

function sendText(res, status, text, headers = {}) {
  res.writeHead(status, {
    'Content-Type': 'text/plain; charset=utf-8',
    'Cache-Control': 'no-store',
    ...headers,
  })
  res.end(text)
}

function readBody(req) {
  return new Promise((resolve, reject) => {
    const chunks = []
    let size = 0
    req.on('data', (chunk) => {
      size += chunk.length
      if (size > MAX_BODY) {
        reject(Object.assign(new Error('body too large'), { status: 413 }))
        req.destroy()
        return
      }
      chunks.push(chunk)
    })
    req.on('end', () => resolve(Buffer.concat(chunks).toString('utf8')))
    req.on('error', reject)
  })
}

function parseDataUrl(dataUrl) {
  if (typeof dataUrl !== 'string') return null
  const match = /^data:image\/(png|jpe?g|webp|gif);base64,([A-Za-z0-9+/=\r\n]+)$/.exec(dataUrl)
  if (!match) return null
  const mime = match[1].toLowerCase()
  const ext = mime === 'jpeg' || mime === 'jpg' ? 'jpg' : mime
  const buffer = Buffer.from(match[2].replace(/\r\n/g, ''), 'base64')
  if (!buffer.length || buffer.length > MAX_SHOT) return { error: '截图大小超限或为空（单张最多 12MB）' }
  return { ext, buffer }
}

async function handleCreateIssue(req, res) {
  const raw = await readBody(req)
  let input
  try {
    input = JSON.parse(raw || '{}')
  } catch {
    return sendJson(res, 400, { ok: false, error: 'invalid JSON' })
  }
  const description = typeof input.description === 'string' ? input.description.trim() : ''
  const url = typeof input.url === 'string' ? input.url.trim() : ''
  const env = ['walk', 'done', 'other'].includes(input.env) ? input.env : 'other'
  const envLabel = env === 'walk' ? '从头走一遍' : env === 'done' ? '走完的样子' : '其他页面'
  const rawShots = Array.isArray(input.screenshots) ? input.screenshots : []
  if (!description && !rawShots.length) {
    return sendJson(res, 400, { ok: false, error: '请至少写一句描述或贴一张截图' })
  }
  if (rawShots.length > 8) {
    return sendJson(res, 400, { ok: false, error: '一次最多 8 张截图' })
  }
  const decoded = []
  for (const [index, item] of rawShots.entries()) {
    const parsed = parseDataUrl(item?.dataUrl)
    if (!parsed || parsed.error) {
      return sendJson(res, 400, { ok: false, error: parsed?.error || `第 ${index + 1} 张图片格式不支持（支持 PNG/JPEG/WebP/GIF）` })
    }
    decoded.push({
      name: typeof item.name === 'string' && item.name.trim() ? item.name.trim().slice(0, 120) : `截图 ${index + 1}`,
      ...parsed,
    })
  }

  const issues = await loadIssues()
  const nextNum = issues.reduce((max, issue) => Math.max(max, Number(issue.num) || 0), 0) + 1
  const id = `issue-${nextNum}`
  const createdAt = new Date().toISOString()
  const screenshots = []
  for (const [index, shot] of decoded.entries()) {
    const file = `${id}-${index + 1}.${shot.ext}`
    await fs.writeFile(path.join(SHOTS_DIR, file), shot.buffer)
    screenshots.push({ file, name: shot.name })
  }
  const record = {
    id,
    num: nextNum,
    env,
    envLabel,
    url,
    description,
    createdAt,
    screenshots,
  }
  issues.push(record)
  await persist(issues)
  console.log(`[feedback] recorded #${nextNum} (${envLabel}) shots=${screenshots.length} url=${url}`)
  return sendJson(res, 200, { ok: true, issue: record, count: issues.length })
}

async function handleDeleteIssue(res, id) {
  const issues = await loadIssues()
  const target = issues.find((issue) => issue.id === id)
  if (!target) return sendJson(res, 404, { ok: false, error: 'not found' })
  for (const shot of target.screenshots || []) {
    await fs.rm(path.join(SHOTS_DIR, path.basename(shot.file)), { force: true })
  }
  const next = issues.filter((issue) => issue.id !== id)
  await persist(next)
  console.log(`[feedback] deleted #${target.num}`)
  return sendJson(res, 200, { ok: true, count: next.length })
}

async function serveShot(res, name) {
  const base = path.basename(name)
  if (base !== name || !/^issue-\d+-\d+\.(png|jpg|jpeg|webp|gif)$/.test(base)) {
    return sendText(res, 400, 'bad shot name')
  }
  try {
    const data = await fs.readFile(path.join(SHOTS_DIR, base))
    const ext = base.split('.').pop()
    const type = ext === 'jpg' || ext === 'jpeg' ? 'image/jpeg' : `image/${ext}`
    res.writeHead(200, { 'Content-Type': type, 'Cache-Control': 'no-store' })
    res.end(data)
  } catch {
    sendText(res, 404, 'not found')
  }
}

// ---------------------------------------------------------------------------
// Acceptance reports (CONTRACT.md v1): POST/GET /api/reports
// ---------------------------------------------------------------------------

class ReportError extends Error {
  constructor(status, message) {
    super(message)
    this.status = status
  }
}

function isPlainObject(v) {
  return !!v && typeof v === 'object' && !Array.isArray(v)
}

function cleanText(v, max = 200) {
  const s = String(v ?? '').replace(/\s+/g, ' ').trim()
  if (!s) return ''
  return s.length > max ? `${s.slice(0, max - 1)}…` : s
}

function bulletText(label, value) {
  const v = String(value ?? '').replace(/\r\n/g, '\n')
  if (!v.trim()) return `- ${label}：（无）`
  const [first, ...rest] = v.split('\n')
  if (!rest.length) return `- ${label}：${first}`
  return [`- ${label}：${first}`, ...rest.map((line) => `  ${line}`)].join('\n')
}

function pad3(n) {
  return String(n).padStart(3, '0')
}

function readReportBody(req) {
  return new Promise((resolve, reject) => {
    const declared = Number(req.headers['content-length'])
    if (Number.isFinite(declared) && declared > MAX_REPORT_BODY) {
      return reject(new ReportError(413, '请求体过大（上限 200MB）'))
    }
    const chunks = []
    let size = 0
    let tooLarge = false
    req.on('data', (chunk) => {
      if (tooLarge) return
      size += chunk.length
      if (size > MAX_REPORT_BODY) {
        tooLarge = true
        chunks.length = 0
        reject(new ReportError(413, '请求体过大（上限 200MB）'))
        return
      }
      chunks.push(chunk)
    })
    req.on('end', () => {
      if (!tooLarge) resolve(Buffer.concat(chunks).toString('utf8'))
    })
    req.on('error', (err) => {
      if (!tooLarge) reject(err)
    })
  })
}

function parseReportDataUrl(value, label) {
  if (value == null || value === '') return null
  if (typeof value !== 'string') {
    throw new ReportError(400, `${label} 必须是 data URL 字符串`)
  }
  const match = /^data:image\/(png|jpe?g|webp|gif);base64,([\s\S]+)$/i.exec(value)
  if (!match) {
    throw new ReportError(400, `${label} 格式不支持（支持 PNG/JPEG/WebP/GIF 的 data URL）`)
  }
  const mime = match[1].toLowerCase()
  const ext = mime === 'jpeg' || mime === 'jpg' ? 'jpg' : mime
  const b64 = match[2].replace(/\s+/g, '')
  if (!b64 || !/^[A-Za-z0-9+/]+={0,2}$/.test(b64) || b64.length % 4 === 1) {
    throw new ReportError(400, `${label} 不是有效的 base64 图片数据`)
  }
  if (b64.includes('=') && b64.length % 4 !== 0) {
    throw new ReportError(400, `${label} 不是有效的 base64 图片数据`)
  }
  const unpadded = b64.replace(/=+$/, '')
  const estimated = Math.floor((unpadded.length * 3) / 4)
  if (estimated > MAX_REPORT_SHOT) {
    throw new ReportError(413, `${label} 超过单张上限 20MB`)
  }
  const buffer = Buffer.from(b64, 'base64')
  if (!buffer.length) {
    throw new ReportError(400, `${label} 图片内容为空`)
  }
  if (buffer.length > MAX_REPORT_SHOT) {
    throw new ReportError(413, `${label} 超过单张上限 20MB`)
  }
  return { buffer, ext, mime }
}

function parseReportScreenshots(raw, label) {
  if (raw == null) return { viewport: null, element: null }
  if (!isPlainObject(raw)) {
    throw new ReportError(400, `${label} 的 screenshots 必须是对象`)
  }
  return {
    viewport: parseReportDataUrl(raw.viewport, `${label} viewport 截图`),
    element: parseReportDataUrl(raw.element, `${label} element 截图`),
  }
}

function parseReportDomHtml(value, label) {
  if (value == null || value === '') return ''
  if (typeof value !== 'string') {
    throw new ReportError(400, `${label} 的 domHtml 必须是字符串`)
  }
  return value.trim() ? value : ''
}

function parseReportRequest(input) {
  if (!isPlainObject(input)) {
    throw new ReportError(400, '请求体必须是 JSON 对象')
  }
  const kind = input.kind
  if (kind !== 'snapshot' && kind !== 'recording') {
    throw new ReportError(400, 'kind 只支持 snapshot 或 recording')
  }
  const priority = PRIORITIES.has(input.priority) ? input.priority : 'P1'
  const createdAt =
    typeof input.createdAt === 'string' &&
    input.createdAt.trim() &&
    !Number.isNaN(Date.parse(input.createdAt))
      ? input.createdAt.trim()
      : new Date().toISOString()
  const url = typeof input.url === 'string' ? input.url : ''
  const title = typeof input.title === 'string' ? input.title : ''
  const text = typeof input.text === 'string' ? input.text : ''
  const pageState = isPlainObject(input.pageState) ? input.pageState : {}
  const selectedElement = isPlainObject(input.selectedElement) ? input.selectedElement : undefined

  if (kind === 'snapshot') {
    const screenshots = parseReportScreenshots(input.screenshots, 'snapshot')
    const domHtml = parseReportDomHtml(input.domHtml, 'snapshot')
    if (!text.trim() && !screenshots.viewport && !domHtml) {
      throw new ReportError(400, 'snapshot 至少需要 text、screenshots.viewport 或 domHtml 之一')
    }
    return {
      kind,
      priority,
      createdAt,
      url,
      title,
      text,
      pageState,
      selectedElement,
      screenshots,
      domHtml,
    }
  }

  if (!Array.isArray(input.entries) || input.entries.length === 0) {
    throw new ReportError(400, 'recording 必须包含至少 1 条 entries')
  }
  if (!Array.isArray(input.events)) {
    throw new ReportError(400, 'recording 的 events 必须是数组')
  }
  const entries = input.entries.map((entry, i) => {
    const label = `recording 第 ${i + 1} 条`
    if (!isPlainObject(entry)) {
      throw new ReportError(400, `${label}必须是对象`)
    }
    const screenshots = parseReportScreenshots(entry.screenshots, label)
    const domHtml = parseReportDomHtml(entry.domHtml, label)
    const entryText = typeof entry.text === 'string' ? entry.text : ''
    if (!entryText.trim() && !screenshots.viewport && !domHtml) {
      throw new ReportError(400, `${label}至少需要 text、screenshots.viewport 或 domHtml 之一`)
    }
    const parsedEntry = {
      index: Number.isInteger(entry.index) && entry.index > 0 ? entry.index : i + 1,
      timeMs:
        typeof entry.timeMs === 'number' && Number.isFinite(entry.timeMs) && entry.timeMs >= 0
          ? entry.timeMs
          : 0,
      priority: PRIORITIES.has(entry.priority) ? entry.priority : priority,
      url: typeof entry.url === 'string' ? entry.url : '',
      title: typeof entry.title === 'string' ? entry.title : '',
      text: entryText,
      pageState: isPlainObject(entry.pageState) ? entry.pageState : {},
      screenshots,
      domHtml,
    }
    if (isPlainObject(entry.selectedElement)) parsedEntry.selectedElement = entry.selectedElement
    return parsedEntry
  })
  const durationMs =
    typeof input.durationMs === 'number' && Number.isFinite(input.durationMs) && input.durationMs >= 0
      ? input.durationMs
      : 0
  return {
    kind,
    priority,
    createdAt,
    url,
    title,
    text,
    pageState,
    selectedElement,
    durationMs,
    entries,
    events: input.events,
  }
}

function selectedElementLines(el, bullet = '- ') {
  if (!isPlainObject(el)) return []
  const lines = []
  if (el.selector) lines.push(`${bullet}selector：${cleanText(el.selector, 200)}`)
  if (el.tag) lines.push(`${bullet}tag：${cleanText(el.tag, 60)}`)
  if (el.text) lines.push(`${bullet}text：${cleanText(el.text, 200)}`)
  if (el.outerHTML) lines.push(`${bullet}简短 html：${cleanText(el.outerHTML, 240)}`)
  if (isPlainObject(el.rect)) {
    const r = el.rect
    lines.push(`${bullet}rect：x=${r.x} y=${r.y} w=${r.width} h=${r.height}`)
  }
  return lines
}

function pageStateLines(ps, bullet = '- ') {
  if (!isPlainObject(ps)) return []
  const lines = []
  if (isPlainObject(ps.viewport)) {
    lines.push(`${bullet}viewport：${ps.viewport.width}×${ps.viewport.height}`)
  }
  if (isPlainObject(ps.scroll)) {
    lines.push(`${bullet}scroll：x=${ps.scroll.x}, y=${ps.scroll.y}`)
  }
  if (ps.devicePixelRatio != null) {
    lines.push(`${bullet}devicePixelRatio：${ps.devicePixelRatio}`)
  }
  if (ps.env) lines.push(`${bullet}env：${ps.env}`)
  if (ps.userAgent) lines.push(`${bullet}userAgent：${cleanText(ps.userAgent, 240)}`)
  if (ps.visibleText) lines.push(`${bullet}可见文字摘要：${cleanText(ps.visibleText, 300)}`)
  return lines
}

function screenshotBulletLabel(file) {
  return /-element\.[a-z0-9]+$/i.test(file) ? `元素：${file}` : `视口：${file}`
}

function formatEventLine(ev) {
  if (!isPlainObject(ev)) {
    return `event · ${cleanText(JSON.stringify(ev), 200)}`
  }
  const time = typeof ev.timeMs === 'number' && Number.isFinite(ev.timeMs) ? `[+${ev.timeMs}ms]` : '[+?ms]'
  const type = typeof ev.type === 'string' && ev.type ? ev.type : 'event'
  const parts = []
  switch (type) {
    case 'click':
      if (ev.selector) parts.push(`selector=${cleanText(ev.selector, 160)}`)
      if (ev.tag) parts.push(`tag=${cleanText(ev.tag, 40)}`)
      if (ev.text) parts.push(`text=${cleanText(ev.text, 80)}`)
      if (ev.clientX != null || ev.clientY != null) {
        parts.push(`(${ev.clientX ?? '?'}, ${ev.clientY ?? '?'})`)
      } else if (ev.x != null || ev.y != null) {
        parts.push(`(${ev.x ?? '?'}, ${ev.y ?? '?'})`)
      }
      break
    case 'input':
    case 'change':
      if (ev.selector) parts.push(`selector=${cleanText(ev.selector, 160)}`)
      if (ev.value != null) parts.push(`value=${cleanText(ev.value, 200)}`)
      break
    case 'scroll':
      parts.push(`x=${ev.x ?? '?'} y=${ev.y ?? '?'}`)
      break
    case 'url':
      parts.push(cleanText(ev.url, 300) || '（空）')
      if (ev.title) parts.push(`title=${cleanText(ev.title, 120)}`)
      break
    case 'mutation':
      if (ev.count != null) parts.push(`count=${ev.count}`)
      if (Array.isArray(ev.targets)) {
        parts.push(`targets=${ev.targets.map((t) => cleanText(t, 80)).join(', ')}`)
      }
      break
    default: {
      const rest = { ...ev }
      delete rest.timeMs
      delete rest.type
      const restText = cleanText(JSON.stringify(rest), 200)
      if (restText) parts.push(restText)
      break
    }
  }
  return `${time} ${type}${parts.length ? ` · ${parts.join(' · ')}` : ''}`
}

function renderReportTxt(record) {
  const lines = [
    `# 验收问题 ${record.id}`,
    '',
    `- 类型：${record.kind}`,
    `- 优先级：${record.priority}`,
    `- 时间：${record.createdAt}`,
    `- URL：${record.url || '（无）'}`,
    `- 标题：${record.title || '（无）'}`,
    '',
  ]
  if (record.kind === 'snapshot') {
    const selectionText =
      isPlainObject(record.pageState) && typeof record.pageState.selectionText === 'string'
        ? record.pageState.selectionText
        : ''
    lines.push('## 输入文字', '', record.text || '（无）', '')
    lines.push('## 选中文字', '', selectionText || '（无）', '')
    lines.push('## 选中元素', '')
    const elLines = selectedElementLines(record.selectedElement)
    lines.push(...(elLines.length ? elLines : ['- （无）']), '')
    lines.push('## 截图', '')
    if (record.files.screenshots.length) {
      for (const file of record.files.screenshots) lines.push(`- ${screenshotBulletLabel(file)}`)
    } else {
      lines.push('- （无）')
    }
    lines.push('')
    lines.push('## DOM 快照', '')
    lines.push(`- ${record.files.dom || '（无）'}`, '')
    lines.push('## 页面状态', '')
    const psLines = pageStateLines(record.pageState)
    lines.push(...(psLines.length ? psLines : ['- （无）']), '')
    return lines.join('\n')
  }

  lines.push(`- 录制时长：${record.durationMs}ms（${(record.durationMs / 1000).toFixed(1)}s）`)
  lines.push(`- 条目数：${record.entries.length}`)
  lines.push(`- 事件数：${record.events.length}`)
  lines.push('')
  lines.push('## 快照条目', '')
  if (!record.entries.length) lines.push('（无）', '')
  for (const entry of record.entries) {
    lines.push(`### 条目 ${entry.index} · +${entry.timeMs}ms · ${entry.priority}`, '')
    lines.push(`- URL：${entry.url || '（无）'}`)
    lines.push(`- 标题：${entry.title || '（无）'}`)
    lines.push(bulletText('文字', entry.text))
    const selectionText =
      isPlainObject(entry.pageState) && typeof entry.pageState.selectionText === 'string'
        ? entry.pageState.selectionText
        : ''
    lines.push(bulletText('选中文字', selectionText))
    lines.push('- 选中元素：')
    const elLines = selectedElementLines(entry.selectedElement, '  - ')
    lines.push(...(elLines.length ? elLines : ['  - （无）']))
    lines.push('- 截图：')
    if (entry.files.screenshots.length) {
      for (const file of entry.files.screenshots) lines.push(`  - ${screenshotBulletLabel(file)}`)
    } else {
      lines.push('  - （无）')
    }
    lines.push(`- DOM 快照：${entry.files.dom || '（无）'}`)
    lines.push('- 页面状态：')
    const psLines = pageStateLines(entry.pageState, '  - ')
    lines.push(...(psLines.length ? psLines : ['  - （无）']))
    lines.push('')
  }
  lines.push('## 页面操作时间线', '')
  if (!record.events.length) lines.push('（无事件）', '')
  for (const ev of record.events) lines.push(`- ${formatEventLine(ev)}`)
  if (record.events.length) lines.push('')
  return lines.join('\n')
}

function summarizeRecordForIndex(record) {
  const base = typeof record.text === 'string' ? cleanText(record.text, 120) : ''
  if (record.kind === 'recording') {
    const entryCount = Array.isArray(record.entries) ? record.entries.length : 0
    const eventCount = Array.isArray(record.events) ? record.events.length : 0
    const counts = `${entryCount} 条快照 / ${eventCount} 个事件`
    return base ? `${counts} — ${base}` : counts
  }
  if (base) return base
  const shotCount = Array.isArray(record.files?.screenshots) ? record.files.screenshots.length : 0
  return shotCount ? `（${shotCount} 张截图）` : '（无文字）'
}

function renderFindingsIndex(records) {
  const sorted = [...records].sort((a, b) => (Number(a.num) || 0) - (Number(b.num) || 0))
  const lines = [
    '# 验收记录索引',
    '',
    `更新时间：${new Date().toISOString()}`,
    `共 ${sorted.length} 条`,
    '',
  ]
  if (!sorted.length) lines.push('（还没有记录）', '')
  for (const r of sorted) {
    const id = r.id || pad3(Number(r.num) || 0)
    lines.push(
      `- **#${id}** · ${r.createdAt || '（无时间）'} · ${r.kind || 'unknown'} · ${r.priority || 'P1'} · ${r.url || '（无 URL）'} — ${summarizeRecordForIndex(r)}`
    )
  }
  if (sorted.length) lines.push('')
  return lines.join('\n')
}

async function listReportJsonNames() {
  try {
    const names = await fs.readdir(REPORT_DIR)
    return names.filter((name) => /^\d+\.json$/.test(name))
  } catch (err) {
    if (err.code === 'ENOENT') return []
    throw err
  }
}

async function loadReportRecords() {
  const names = await listReportJsonNames()
  const records = []
  for (const name of names) {
    try {
      const raw = await fs.readFile(path.join(REPORT_DIR, name), 'utf8')
      const parsed = JSON.parse(raw)
      if (isPlainObject(parsed)) records.push(parsed)
    } catch (err) {
      console.warn(`[feedback] skip unreadable report ${name}: ${err.message}`)
    }
  }
  return records
}

async function writeFilesAtomically(entries) {
  const pending = []
  const committed = []
  try {
    for (const entry of entries) {
      const dir = path.dirname(entry.abs)
      await fs.mkdir(dir, { recursive: true })
      const tmp = path.join(
        dir,
        `.${path.basename(entry.abs)}.${process.pid}.${Date.now()}.${Math.random().toString(36).slice(2)}.tmp`
      )
      await fs.writeFile(tmp, entry.data)
      pending.push({ tmp, abs: entry.abs })
    }
    for (const item of pending) {
      await fs.rename(item.tmp, item.abs)
      committed.push(item.abs)
      item.renamed = true
    }
  } catch (err) {
    for (const item of pending) {
      if (!item.renamed) await fs.rm(item.tmp, { force: true }).catch(() => {})
    }
    for (const file of committed) {
      await fs.rm(file, { force: true }).catch(() => {})
    }
    throw err
  }
}

async function saveReportNow(parsed) {
  await fs.mkdir(REPORT_DIR, { recursive: true })
  await fs.mkdir(REPORT_SHOTS_DIR, { recursive: true })
  await fs.mkdir(REPORT_SNAPSHOTS_DIR, { recursive: true })
  const existingNames = await listReportJsonNames()
  const existingRecords = await loadReportRecords()
  let maxNum = 0
  for (const name of existingNames) {
    const value = Number.parseInt(name, 10)
    if (Number.isFinite(value) && value > maxNum) maxNum = value
  }
  const num = maxNum + 1
  const id = pad3(num)
  const relTxt = `reports/${id}.txt`
  const relJson = `reports/${id}.json`
  const filesToWrite = []
  const addFile = (relPath, data) => {
    const abs = path.resolve(REPORT_ROOT, relPath)
    if (abs !== REPORT_ROOT && !abs.startsWith(REPORT_ROOT + path.sep)) {
      throw new ReportError(500, '输出路径越界')
    }
    filesToWrite.push({ abs, data })
    return relPath
  }

  const record = {
    id,
    num,
    kind: parsed.kind,
    priority: parsed.priority,
    createdAt: parsed.createdAt,
    url: parsed.url,
    title: parsed.title,
    text: parsed.text,
    pageState: parsed.pageState,
  }
  if (parsed.selectedElement !== undefined) record.selectedElement = parsed.selectedElement
  record.files = { txt: relTxt, json: relJson, dom: null, screenshots: [] }

  if (parsed.kind === 'snapshot') {
    let domRel = null
    if (parsed.domHtml) {
      domRel = addFile(`snapshots/${id}.html`, parsed.domHtml)
    }
    const shotPaths = []
    if (parsed.screenshots.viewport) {
      const rel = `shots/${id}.${parsed.screenshots.viewport.ext}`
      addFile(rel, parsed.screenshots.viewport.buffer)
      shotPaths.push(rel)
    }
    if (parsed.screenshots.element) {
      const rel = `shots/${id}-element.${parsed.screenshots.element.ext}`
      addFile(rel, parsed.screenshots.element.buffer)
      shotPaths.push(rel)
    }
    record.files.dom = domRel
    record.files.screenshots = shotPaths
  } else {
    record.durationMs = parsed.durationMs
    record.events = parsed.events
    record.entries = parsed.entries.map((entry, i) => {
      const seq = pad3(i + 1)
      let domRel = null
      const shotPaths = []
      if (entry.domHtml) {
        domRel = addFile(`snapshots/${id}-${seq}.html`, entry.domHtml)
      }
      if (entry.screenshots.viewport) {
        const rel = `shots/${id}-${seq}.${entry.screenshots.viewport.ext}`
        addFile(rel, entry.screenshots.viewport.buffer)
        shotPaths.push(rel)
      }
      if (entry.screenshots.element) {
        const rel = `shots/${id}-${seq}-element.${entry.screenshots.element.ext}`
        addFile(rel, entry.screenshots.element.buffer)
        shotPaths.push(rel)
      }
      const out = {
        index: entry.index,
        timeMs: entry.timeMs,
        priority: entry.priority,
        url: entry.url,
        title: entry.title,
        text: entry.text,
        pageState: entry.pageState,
      }
      if (entry.selectedElement !== undefined) out.selectedElement = entry.selectedElement
      out.files = { dom: domRel, screenshots: shotPaths }
      return out
    })
  }

  const txt = renderReportTxt(record)
  const jsonText = JSON.stringify(record, null, 2) + '\n'
  addFile(relTxt, txt)
  addFile(relJson, jsonText)
  addFile('findings.md', renderFindingsIndex([...existingRecords, record]))

  await writeFilesAtomically(filesToWrite)
  console.log(
    `[feedback] saved report ${id} (${record.kind}, ${record.priority}) files=${filesToWrite.length}`
  )
  return {
    ok: true,
    id,
    num,
    files: { txt: relTxt, json: relJson },
  }
}

let reportWriteChain = Promise.resolve()
function enqueueReportSave(parsed) {
  const run = reportWriteChain.then(() => saveReportNow(parsed))
  reportWriteChain = run.catch(() => {})
  return run
}

async function handleCreateReport(req, res) {
  let raw
  try {
    raw = await readReportBody(req)
  } catch (err) {
    throw err
  }
  let input
  try {
    input = JSON.parse(raw)
  } catch {
    throw new ReportError(400, 'invalid JSON')
  }
  const parsed = parseReportRequest(input)
  const result = await enqueueReportSave(parsed)
  return sendJson(res, 200, result)
}

async function handleListReports(res) {
  const records = await loadReportRecords()
  records.sort((a, b) => (Number(a.num) || 0) - (Number(b.num) || 0))
  return sendJson(res, 200, { ok: true, count: records.length, reports: records })
}

const server = http.createServer(async (req, res) => {
  try {
    const u = new URL(req.url || '/', `http://${req.headers.host || `${HOST}:${PORT}`}`)
    const pathname = decodeURIComponent(u.pathname)
    if (req.method === 'GET' && (pathname === '/' || pathname === '/index.html')) {
      const html = await fs.readFile(INDEX_HTML)
      res.writeHead(200, {
        'Content-Type': 'text/html; charset=utf-8',
        'Cache-Control': 'no-store',
      })
      return res.end(html)
    }
    if (req.method === 'GET' && pathname === '/health') {
      return sendJson(res, 200, { ok: true, port: PORT, dataDir: DATA_DIR, outDir: REPORT_ROOT })
    }
    if (req.method === 'GET' && pathname === '/api/issues') {
      const issues = await loadIssues()
      return sendJson(res, 200, { ok: true, issues: [...issues].sort((a, b) => b.num - a.num) })
    }
    if (req.method === 'POST' && pathname === '/api/issues') {
      return await handleCreateIssue(req, res)
    }
    if (req.method === 'DELETE' && pathname.startsWith('/api/issues/')) {
      return await handleDeleteIssue(res, pathname.slice('/api/issues/'.length))
    }
    if (req.method === 'POST' && pathname === '/api/reports') {
      return await handleCreateReport(req, res)
    }
    if (req.method === 'GET' && pathname === '/api/reports') {
      return await handleListReports(res)
    }
    if (req.method === 'GET' && pathname === '/export.md') {
      const issues = await loadIssues()
      const md = renderMarkdown(issues)
      res.writeHead(200, {
        'Content-Type': 'text/markdown; charset=utf-8',
        'Content-Disposition': 'attachment; filename="acceptance-issue-10.md"',
        'Cache-Control': 'no-store',
      })
      return res.end(md)
    }
    if (req.method === 'GET' && pathname.startsWith('/shots/')) {
      return await serveShot(res, pathname.slice('/shots/'.length))
    }
    return sendText(res, 404, 'not found')
  } catch (error) {
    const status = error.status || 500
    if (status >= 500) console.error('[feedback] error', error)
    if (res.headersSent) return res.end()
    if (status === 413) res.setHeader('Connection', 'close')
    sendJson(res, status, { ok: false, error: error.message || 'internal error' })
  }
})

server.listen(PORT, HOST, () => {
  console.log(`[feedback] listening on http://${HOST}:${PORT}`)
  console.log(`[feedback] data dir: ${DATA_DIR}`)
})
