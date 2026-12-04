// 生成 MVP 报告用的架构/流程图（纯 SVG，无外部依赖）。
import fs from 'node:fs'
import path from 'node:path'

const OUT = path.resolve(import.meta.dirname, '..', 'docs', 'diagrams')
const FONT = `-apple-system,BlinkMacSystemFont,'PingFang SC','Hiragino Sans GB','Microsoft YaHei',sans-serif`
const C = {
  bg: '#f6f7f9', ink: '#1f2937', muted: '#64748b', line: '#94a3b8',
  blue: '#e8f0fe', blueLine: '#7ba3e8', green: '#e9f7ef', greenLine: '#7cc39a',
  amber: '#fff6e5', amberLine: '#e8b86d', purple: '#f3ecff', purpleLine: '#b79ae8',
  gray: '#eef1f5', grayLine: '#c2cad6', white: '#ffffff', dark: '#334155',
}
const esc = (s) => String(s).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
function rect(x, y, w, h, fill, stroke, rx = 10) {
  return `<rect x="${x}" y="${y}" width="${w}" height="${h}" rx="${rx}" fill="${fill}" stroke="${stroke}" stroke-width="1.4"/>`
}
function text(x, y, s, { size = 15, weight = 400, fill = C.ink, anchor = 'start' } = {}) {
  return `<text x="${x}" y="${y}" font-family="${FONT}" font-size="${size}" font-weight="${weight}" fill="${fill}" text-anchor="${anchor}">${esc(s)}</text>`
}
function box({ x, y, w, h, title, lines = [], fill = C.white, stroke = C.grayLine, titleSize = 16 }) {
  const parts = [rect(x, y, w, h, fill, stroke)]
  parts.push(text(x + 14, y + 26, title, { size: titleSize, weight: 650 }))
  lines.forEach((line, i) => parts.push(text(x + 14, y + 49 + i * 20, line, { size: 13, fill: C.muted })))
  return parts.join('')
}
function arrow(x1, y1, x2, y2, label = '', { dashed = false, color = C.line } = {}) {
  const mx = (x1 + x2) / 2
  const my = (y1 + y2) / 2
  const dash = dashed ? ' stroke-dasharray="6 5"' : ''
  const labelText = label ? text(mx, my - 8, label, { size: 11, fill: C.muted, anchor: 'middle' }) : ''
  return `<line x1="${x1}" y1="${y1}" x2="${x2}" y2="${y2}" stroke="${color}" stroke-width="1.6"${dash} marker-end="url(#arrow)"/>${labelText}`
}
function envelope(w, h, title, subtitle, body) {
  return `<svg xmlns="http://www.w3.org/2000/svg" width="${w}" height="${h}" viewBox="0 0 ${w} ${h}">
<defs><marker id="arrow" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto"><path d="M0,0 L10,5 L0,10 z" fill="${C.line}"/></marker></defs>
<rect width="100%" height="100%" fill="${C.bg}"/>
${text(40, 52, title, { size: 24, weight: 700 })}
${subtitle ? text(40, 78, subtitle, { size: 14, fill: C.muted }) : ''}
${body}
</svg>`
}

// 1. 产品/运行架构
{
  const p = []
  p.push(box({ x: 40, y: 110, w: 230, h: 74, title: 'boss（唯一人类）', lines: ['目标 / 决策 / 验收'], fill: C.amber, stroke: C.amberLine }))
  p.push(box({ x: 360, y: 110, w: 220, h: 74, title: 'Web UI', lines: ['待办 · 直聊 · 房间 · 验收'], fill: C.blue, stroke: C.blueLine }))
  p.push(box({ x: 620, y: 110, w: 180, h: 74, title: 'CLI', lines: ['init · 项目 · 启停'], fill: C.blue, stroke: C.blueLine }))
  p.push(rect(40, 230, 1080, 500, '#fbfcfe', '#c9d3e0', 16))
  p.push(text(60, 260, 'hub（本地进程）', { size: 18, weight: 700 }))
  p.push(box({ x: 64, y: 282, w: 300, h: 76, title: 'HTTP API + SSE', lines: ['给 Web / CLI；事件推送'], fill: C.white, stroke: C.grayLine }))
  p.push(box({ x: 390, y: 282, w: 300, h: 76, title: 'Agent Manager', lines: ['拉起 DSH host · 投递 · 状态'], fill: C.white, stroke: C.grayLine }))
  p.push(box({ x: 716, y: 282, w: 380, h: 76, title: '健康 / 注意力 / Curator', lines: ['stalled 检测 · 空闲提醒 · 记忆维护'], fill: C.purple, stroke: C.purpleLine }))
  const mods = [
    ['work', '项目 / 需求 / 任务 / 知识库'], ['rooms', '房间 / 成员 / 消息 / 线程'],
    ['delivery', '订阅 / 信封 / 追平 / 闸门'], ['inbox', 'notice 通知'],
    ['todos', 'boss 待办 / 会议 / 审批 / 验收'], ['agent', '生命周期 / 配置 / 说明书'],
    ['workspace', 'git worktree / 分支 / 合并'], ['containers', '镜像 / 容器 / exec'],
  ]
  mods.forEach(([name, desc], i) => {
    const col = i % 4
    const row = Math.floor(i / 4)
    p.push(box({ x: 64 + col * 258, y: 392 + row * 104, w: 240, h: 86, title: name, lines: [desc], fill: C.green, stroke: C.greenLine, titleSize: 15 }))
  })
  p.push(box({ x: 64, y: 616, w: 500, h: 86, title: 'SQLite（WAL）', lines: ['项目/需求/任务/房间/消息/待办/验收/记忆'], fill: C.gray, stroke: C.grayLine }))
  p.push(box({ x: 596, y: 616, w: 500, h: 86, title: 'AG_HOME 文件', lines: ['知识库 / 工作区 / trace / runs / agent DSH_HOME'], fill: C.gray, stroke: C.grayLine }))
  // DSH hosts
  p.push(box({ x: 1180, y: 270, w: 380, h: 110, title: 'DSH host · leader', lines: ['独立 profile / DSH_HOME / 会话', 'driver 插件注入平台工具'], fill: C.amber, stroke: C.amberLine }))
  p.push(box({ x: 1180, y: 410, w: 380, h: 110, title: 'DSH host · niuma', lines: ['独立 profile / DSH_HOME / 会话', 'driver 插件注入平台工具'], fill: C.amber, stroke: C.amberLine }))
  p.push(box({ x: 1180, y: 550, w: 380, h: 120, title: '工作区 / 容器', lines: ['项目 git worktree + 分支合并', '容器服务：镜像 / exec / 端口'], fill: C.blue, stroke: C.blueLine }))
  p.push(arrow(270, 147, 360, 147, '使用'))
  p.push(arrow(470, 184, 470, 230, 'HTTP / SSE'))
  p.push(arrow(720, 184, 720, 230, ''))
  p.push(arrow(470, 366, 470, 392, '调用'))
  p.push(arrow(940, 366, 940, 392, '事件'))
  p.push(arrow(1070, 440, 1180, 330, 'Unix socket JSONL'))
  p.push(arrow(1180, 470, 1070, 460, '', { dashed: true }))
  p.push(arrow(1360, 380, 1360, 410, '派活'))
  p.push(arrow(1360, 520, 1360, 550, '执行'))
  p.push(arrow(1180, 610, 1096, 620, '', { dashed: true }))
  p.push(arrow(300, 660, 270, 616, ''))
  p.push(arrow(800, 660, 760, 616, ''))
  p.push(text(40, 790, '说明：hub 负责状态、房间、投递、验收与记忆；agent 通过 driver 插件调用平台工具；原生文件操作不经过 hub。', { size: 14, fill: C.muted }))
  fs.writeFileSync(path.join(OUT, 'mvp-product-architecture.svg'), envelope(1600, 840, 'MVP 产品与运行架构', 'boss → hub → DSH agents + 工作区/容器；2026-11-27 实际实现', p.join('\n')))
}

// 2. 模块架构
{
  const p = []
  const layers = [
    { y: 110, label: '入口层', items: [['Web UI', '待办/直聊/房间/验收'], ['CLI', 'init/项目/启停']] },
    { y: 240, label: 'hub 层', items: [['api / server', 'HTTP/SSE/静态'], ['agent-manager', 'host 生命周期/投递'], ['dispatch', '事件分发'], ['health / attention', 'stalled / 空闲提醒'], ['curator', '记忆维护任务']] },
    { y: 430, label: '领域模块', items: [['work', '项目/需求/任务/知识库'], ['rooms', '房间/消息/线程/水位'], ['delivery', '订阅/信封/追平'], ['inbox', '通知'], ['todos', '待办/验收/会议/审批'], ['agent', '生命周期/配置/说明书'], ['workspace', 'git/worktree'], ['containers', '镜像/容器']] },
    { y: 640, label: '平台底座', items: [['config', '配置'], ['store', 'SQLite/migration'], ['trace / bus', '事件/记录'], ['http / unix', 'HTTP + socket']] },
    { y: 790, label: '运行层', items: [['DSH host + driver', 'agent 运行时/工具注入'], ['Docker', '容器运行时'], ['AG_HOME', '知识库/workspace/runs']] },
  ]
  layers.forEach((layer) => {
    p.push(rect(40, layer.y, 1520, 100, '#fbfcfe', '#d5dce6', 12))
    p.push(text(56, layer.y + 28, layer.label, { size: 15, weight: 700 }))
    const startX = 200
    const gap = 18
    const width = Math.floor((1320 - gap * (layer.items.length - 1)) / layer.items.length)
    layer.items.forEach(([name, desc], i) => {
      p.push(box({ x: startX + i * (width + gap), y: layer.y + 40, w: width, h: 48, title: name, lines: [], fill: C.white, stroke: C.grayLine, titleSize: 13 }))
      p.push(text(startX + i * (width + gap) + 12, layer.y + 78, desc, { size: 11, fill: C.muted }))
    })
  })
  p.push(arrow(760, 210, 760, 240, '调用'))
  p.push(arrow(760, 340, 760, 430, '使用模块'))
  p.push(arrow(760, 530, 760, 640, '读写状态'))
  p.push(arrow(760, 740, 760, 790, '运行'))
  p.push(arrow(560, 530, 560, 790, '工作区/容器', { dashed: true }))
  p.push(arrow(980, 530, 980, 790, '容器运行', { dashed: true }))
  p.push(text(40, 925, '说明：模块之间不是严格分层；delivery→rooms/inbox/agent、rooms→work/agent、work→workspace 是主要依赖。', { size: 13, fill: C.muted }))
  fs.writeFileSync(path.join(OUT, 'mvp-module-architecture.svg'), envelope(1600, 960, 'MVP 模块架构', '入口 / hub / 领域模块 / 平台底座 / 运行层', p.join('\n')))
}

// 3. 核心流程
{
  const p = []
  const steps = [
    { x: 60, y: 150, w: 250, h: 92, title: '1. boss 直聊', lines: ['目标 / 范围 / 验收口径'], fill: C.amber, stroke: C.amberLine },
    { x: 380, y: 150, w: 260, h: 92, title: '2. leader 对齐', lines: ['确认范围 + 这一轮不做什么'], fill: C.blue, stroke: C.blueLine },
    { x: 710, y: 150, w: 270, h: 92, title: '3. 立项 / 拆任务', lines: ['requirement_create + 办公室 + task'], fill: C.blue, stroke: C.blueLine },
    { x: 1050, y: 150, w: 250, h: 92, title: '4. niuma 执行', lines: ['设计 → 开发 → 自测（worktree）'], fill: C.green, stroke: C.greenLine },
    { x: 1360, y: 150, w: 200, h: 92, title: '5. QA 验证', lines: ['独立验证 + 代码评审'], fill: C.green, stroke: C.greenLine },
    { x: 1050, y: 340, w: 250, h: 92, title: '6. leader 提交验收', lines: ['acceptance_submit + 证据'], fill: C.blue, stroke: C.blueLine },
    { x: 710, y: 340, w: 270, h: 92, title: '7. boss 裁决', lines: ['accepted / rejected + 原因'], fill: C.amber, stroke: C.amberLine },
    { x: 380, y: 340, w: 260, h: 92, title: '8. 关闭 / 收尾', lines: ['关需求 · 停下属 · 写验收记忆'], fill: C.gray, stroke: C.grayLine },
  ]
  steps.forEach((s) => p.push(box(s)))
  p.push(arrow(310, 196, 380, 196, '需求'))
  p.push(arrow(640, 196, 710, 196, '确认'))
  p.push(arrow(980, 196, 1050, 196, '派活'))
  p.push(arrow(1300, 196, 1360, 196, '交付'))
  p.push(arrow(1460, 242, 1460, 340, ''))
  p.push(arrow(1360, 386, 1300, 386, '验证通过'))
  p.push(arrow(1050, 386, 980, 386, '提交'))
  p.push(arrow(710, 386, 640, 386, '裁决'))
  p.push(arrow(380, 386, 310, 386, '通过'))
  // rejected loop
  p.push(`<path d="M 845 432 L 845 540 L 1175 540 L 1175 432" fill="none" stroke="${C.line}" stroke-width="1.6" stroke-dasharray="6 5" marker-end="url(#arrow)"/>`)
  p.push(text(1010, 562, '打回：修复后重新验证/提交', { size: 13, fill: C.muted, anchor: 'middle' }))
  // memory/curator side
  p.push(rect(380, 610, 1180, 190, '#fbfcfe', '#d5dce6', 14))
  p.push(text(400, 642, '贯穿全程：记忆与纪律', { size: 16, weight: 700 }))
  p.push(box({ x: 410, y: 664, w: 330, h: 108, title: '直聊 / 验收 / 关闭事件', lines: ['30s 静默 / accepted / closed'], fill: C.purple, stroke: C.purpleLine, titleSize: 14 }))
  p.push(box({ x: 780, y: 664, w: 330, h: 108, title: 'curator（一次性 LLM）', lines: ['读取对话 + 记忆 + profile', '输出结构化操作'], fill: C.purple, stroke: C.purpleLine, titleSize: 14 }))
  p.push(box({ x: 1150, y: 664, w: 370, h: 108, title: 'boss memory / profile / KB', lines: ['校验、去重、supersede、consolidation', '自动注入 leader 下一轮上下文'], fill: C.purple, stroke: C.purpleLine, titleSize: 14 }))
  p.push(arrow(740, 718, 780, 718, '触发'))
  p.push(arrow(1110, 718, 1150, 718, '写回'))
  p.push(text(40, 850, '房间与交付：leader 在办公室组织 niuma；boss 不进办公室；验收房间提交后到裁决前 leader 必须留在验收房间。', { size: 13, fill: C.muted }))
  fs.writeFileSync(path.join(OUT, 'mvp-core-flow.svg'), envelope(1620, 880, 'MVP 核心流程', '从 boss 聊出需求，到验收关闭；记忆贯穿全程', p.join('\n')))
}

// 4. 记忆流
{
  const p = []
  p.push(box({ x: 50, y: 120, w: 300, h: 100, title: '对话 / 事件', lines: ['boss 与 leader 直聊', '验收裁决 / 需求关闭'], fill: C.amber, stroke: C.amberLine }))
  p.push(box({ x: 420, y: 120, w: 300, h: 100, title: '触发与游标', lines: ['直聊静默 30s', 'job 记录 input_cursor'], fill: C.blue, stroke: C.blueLine }))
  p.push(box({ x: 790, y: 120, w: 340, h: 100, title: '上下文组装', lines: ['最近对话 / active boss memory', '项目 profile / 需求与验收摘要'], fill: C.blue, stroke: C.blueLine }))
  p.push(box({ x: 1200, y: 120, w: 330, h: 100, title: 'LLM 调用', lines: ['pi-ai · OpenCode Go', '一次性、无工具、无会话'], fill: C.purple, stroke: C.purpleLine }))
  p.push(box({ x: 1200, y: 300, w: 330, h: 110, title: '结构化输出', lines: ['profile?', 'operations: add/update/supersede'], fill: C.purple, stroke: C.purpleLine }))
  p.push(box({ x: 790, y: 300, w: 340, h: 110, title: 'hub 校验 / 去重', lines: ['JSON schema + 长度/条数上限', '相似度去重 + 语义 consolidation'], fill: C.green, stroke: C.greenLine }))
  p.push(box({ x: 420, y: 300, w: 300, h: 110, title: '写回记忆', lines: ['boss memory（supersede 保留历史）', 'profile.md（覆盖写 + git）'], fill: C.green, stroke: C.greenLine }))
  p.push(box({ x: 50, y: 300, w: 300, h: 110, title: '注入下一轮', lines: ['boss 直聊投递信封', 'requirement_read / task_read'], fill: C.amber, stroke: C.amberLine }))
  p.push(box({ x: 50, y: 500, w: 1480, h: 120, title: '失败与审计', lines: ['解析失败 / 模型错误：job 记 error + trace，不阻塞主流程；下一次触发重试', '每条变更带 evidence 与 actor=curator，可回放、可审计；已废弃条目保留历史，不物理删除'], fill: C.gray, stroke: C.grayLine }))
  p.push(arrow(350, 170, 420, 170, '触发'))
  p.push(arrow(720, 170, 790, 170, 'JSON 上下文'))
  p.push(arrow(1130, 170, 1200, 170, 'prompt'))
  p.push(arrow(1365, 220, 1365, 300, '解析'))
  p.push(arrow(1200, 355, 1130, 355, '校验'))
  p.push(arrow(790, 355, 720, 355, '应用'))
  p.push(arrow(420, 355, 350, 355, '写回'))
  p.push(arrow(200, 300, 200, 220, '读取', { dashed: true }))
  p.push(arrow(950, 220, 950, 300, 'memoryBrief', { dashed: true }))
  fs.writeFileSync(path.join(OUT, 'mvp-memory-flow.svg'), envelope(1580, 680, 'MVP 记忆维护流程（curator）', '一次性 LLM 任务：不常驻、无工具、平台校验后写回', p.join('\n')))
}

console.log('generated 4 diagrams')
