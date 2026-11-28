#!/usr/bin/env node
/* 端到端自测：真 Chrome（headless）+ 真 HTTP/SSE，不用任何测试框架。
 *
 *   node --experimental-websocket web/test/e2e.js               # 用 web/mock-api.js
 *   node --experimental-websocket web/test/e2e.js --server=hub  # 用真 hub（hub/server.js）
 *
 * 它会：
 *   1. 起 web/mock-api.js（7701，与页面默认 API 地址一致）
 *   2. 用 CDP 驱动 headless Chrome 打开 web/index.html
 *   3. 跑：待办加载 / 进会场 / 发消息（SSE 追加 + focusNodeId 飘画布）/ 点击锚点跳转 /
 *          结束会议回待办 / 批准 / 项目下钻 / 人员 / 手机布局 / 关掉 hub 的离线提示与缓存保留
 *   4. 截图存到 web/test/screenshots/
 *
 * 需要本机装了 Google Chrome（或用 CHROME_BIN 指定）。
 */
'use strict';

const { spawn } = require('child_process');
const fs = require('fs');
const path = require('path');

const ROOT = path.resolve(__dirname, '..', '..');
const WEB = path.resolve(__dirname, '..');
const OUT = path.join(__dirname, 'screenshots');
const CHROME = process.env.CHROME_BIN || '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome';
const DEBUG_PORT = 9333;
const MOCK_PORT = 7701;
const PROFILE = '/tmp/ag-e2e-chrome-profile';
const PAGE_URL = 'file://' + path.join(WEB, 'index.html');
const SERVER = ((process.argv.find((a) => a.startsWith('--server=')) || '').split('=')[1] || 'mock').toLowerCase();
const HUB_DATA_DIR = '/tmp/ag-e2e-hub-data';
const BASE = 'http://127.0.0.1:' + MOCK_PORT;

const results = [];
let failures = 0;
function check(name, ok, detail) {
  results.push({ name, ok: !!ok, detail: detail === undefined ? '' : String(detail) });
  if (!ok) failures++;
  console.log((ok ? '  ok   ' : '  FAIL ') + name + (detail ? '  [' + detail + ']' : ''));
}
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

/* ------------------------------------------------------------------ *
 * 极简 CDP 客户端
 * ------------------------------------------------------------------ */
class CDP {
  constructor(ws) {
    this.ws = ws;
    this.id = 0;
    this.pending = new Map();
    this.listeners = new Map();
    this.consoleErrors = [];
    this.exceptions = [];
    ws.addEventListener('message', (ev) => {
      let msg;
      try { msg = JSON.parse(ev.data); } catch (e) { return; }
      if (msg.id && this.pending.has(msg.id)) {
        const p = this.pending.get(msg.id);
        this.pending.delete(msg.id);
        if (msg.error) p.reject(new Error(msg.error.message || JSON.stringify(msg.error)));
        else p.resolve(msg.result);
        return;
      }
      if (msg.method) {
        if (msg.method === 'Runtime.exceptionThrown') {
          const d = msg.params.exceptionDetails || {};
          this.exceptions.push((d.exception && (d.exception.description || d.exception.value)) || d.text || 'exception');
        }
        if (msg.method === 'Runtime.consoleAPICalled' && msg.params.type === 'error') {
          this.consoleErrors.push((msg.params.args || []).map((a) => a.value || a.description || '').join(' '));
        }
        const fns = this.listeners.get(msg.method) || [];
        fns.forEach((fn) => { try { fn(msg.params); } catch (e) {} });
      }
    });
  }
  static connect(url) {
    const ws = new WebSocket(url);
    return new Promise((resolve, reject) => {
      ws.addEventListener('open', () => resolve(new CDP(ws)));
      ws.addEventListener('error', (e) => reject(new Error('CDP websocket error')));
    });
  }
  send(method, params) {
    const id = ++this.id;
    return new Promise((resolve, reject) => {
      this.pending.set(id, { resolve, reject });
      this.ws.send(JSON.stringify({ id, method, params: params || {} }));
    });
  }
  close() { try { this.ws.close(); } catch (e) {} }
}

async function httpJson(url, method) {
  const res = await fetch(url, { method: method || 'GET' });
  return res.json();
}

/* ------------------------------------------------------------------ *
 * 浏览器操作辅助
 * ------------------------------------------------------------------ */
let cdp;
async function evaluate(expr) {
  const r = await cdp.send('Runtime.evaluate', { expression: expr, returnByValue: true, awaitPromise: true });
  if (r.exceptionDetails) {
    const d = r.exceptionDetails;
    throw new Error((d.exception && (d.exception.description || d.exception.value)) || d.text || 'eval failed');
  }
  return r.result ? r.result.value : undefined;
}
async function waitFor(expr, timeoutMs, label) {
  const t0 = Date.now();
  const timeout = timeoutMs || 8000;
  while (Date.now() - t0 < timeout) {
    let v;
    try { v = await evaluate(expr); } catch (e) { v = false; }
    if (v) return v;
    await sleep(80);
  }
  throw new Error('waitFor timeout: ' + (label || expr));
}
async function click(selector) {
  const ok = await evaluate(`(function(){var el=document.querySelector(${JSON.stringify(selector)});if(!el)return false;el.click();return true;})()`);
  if (!ok) throw new Error('click 失败，找不到 ' + selector);
}
async function setInput(selector, value) {
  const ok = await evaluate(`(function(){var el=document.querySelector(${JSON.stringify(selector)});if(!el)return false;el.value=${JSON.stringify(value)};el.dispatchEvent(new Event('input',{bubbles:true}));return true;})()`);
  if (!ok) throw new Error('setInput 失败 ' + selector);
}
async function screenshot(name) {
  const r = await cdp.send('Page.captureScreenshot', { format: 'png' });
  fs.writeFileSync(path.join(OUT, name), Buffer.from(r.data, 'base64'));
}
async function navigate(url) {
  await cdp.send('Page.navigate', { url });
  await sleep(300);
  await waitFor("document.readyState==='complete'", 8000, 'readyState');
}
async function viewport(width, height, mobile) {
  await cdp.send('Emulation.setDeviceMetricsOverride', {
    width, height, deviceScaleFactor: mobile ? 2 : 1, mobile: !!mobile
  });
}
function text(selector) {
  return evaluate(`(function(){var el=document.querySelector(${JSON.stringify(selector)});return el?el.textContent.trim():null;})()`);
}
function count(selector) {
  return evaluate(`document.querySelectorAll(${JSON.stringify(selector)}).length`);
}
function hasClass(selector, cls) {
  return evaluate(`(function(){var el=document.querySelector(${JSON.stringify(selector)});return !!el&&el.classList.contains(${JSON.stringify(cls)});})()`);
}

/* ------------------------------------------------------------------ *
 * 起 mock hub
 * ------------------------------------------------------------------ */
let serverProc = null;
function startServer() {
  const isHub = SERVER === 'hub';
  const args = isHub
    ? [path.join(ROOT, 'hub', 'server.js')]
    : [path.join(WEB, 'mock-api.js'), '--port', String(MOCK_PORT)];
  if (isHub) fs.rmSync(HUB_DATA_DIR, { recursive: true, force: true });
  const env = Object.assign({}, process.env, isHub ? { PORT: String(MOCK_PORT), HUB_DATA_DIR } : {});
  return new Promise((resolve, reject) => {
    serverProc = spawn(process.execPath, args, { cwd: ROOT, env, stdio: ['ignore', 'pipe', 'pipe'] });
    let out = '';
    const onData = (b) => {
      out += b.toString();
      if (/listening on|hub listening|server listening/i.test(out)) { clearTimeout(t); resolve(); }
    };
    serverProc.stdout.on('data', onData);
    serverProc.stderr.on('data', (b) => { out += b.toString(); });
    const t = setTimeout(() => reject(new Error((isHub ? 'hub' : 'mock hub') + ' 没起来：\n' + out)), 8000);
    serverProc.on('exit', (code) => { if (code && code !== 0 && code !== null) console.error('server 退出', code, out.slice(0, 400)); });
  });
}
async function stopServer() {
  if (!serverProc) return;
  const p = serverProc;
  serverProc = null;
  await new Promise((resolve) => {
    let done = false;
    const finish = () => { if (!done) { done = true; resolve(); } };
    p.on('exit', finish);
    setTimeout(() => { try { p.kill('SIGKILL'); } catch (e) {} finish(); }, 1500);
    try { p.kill('SIGTERM'); } catch (e) { finish(); }
  });
  // 等端口真的关掉，避免离线测试撞到还没退干净的进程
  for (let i = 0; i < 30; i++) {
    try { await fetch(BASE + '/api/health'); } catch (e) { return; }
    await sleep(100);
  }
}

async function rest(method, pathName, body) {
  const r = await fetch(BASE + pathName, {
    method,
    headers: body ? { 'Content-Type': 'application/json' } : undefined,
    body: body ? JSON.stringify(body) : undefined
  });
  const text = await r.text();
  let data = null;
  try { data = text ? JSON.parse(text) : null; } catch (e) { data = text; }
  if (!r.ok) throw new Error(method + ' ' + pathName + ' -> ' + r.status + ' ' + text);
  return data;
}

// 真 hub 是空库：用 REST 造一份和 mock 等价的数据，让同一套 UI 断言能跑
async function seedHub() {
  console.log('   seeding real hub via REST...');
  const ag = [];
  const agentSeeds = [
    ['A · leader', 'dsh', '~/work/game'],
    ['B · leader', 'codex', '~/work/site'],
    ['C · leader', 'dsh', '~/work/pay'],
    ['阿岚', 'dsh', '~/work/game'],
    ['阿禾', 'dsh', '~/work/game']
  ];
  for (const [name, runtime, cwd] of agentSeeds) ag.push(await rest('POST', '/api/agents', { name, runtime, cwd }));
  await rest('PATCH', '/api/agents/' + ag[0].id, { status: 'running' });
  await rest('PATCH', '/api/agents/' + ag[1].id, { status: 'offline' });
  await rest('PATCH', '/api/agents/' + ag[2].id, { status: 'idle' });

  const p1 = await rest('POST', '/api/projects', { name: '游戏素材生成' });
  const p2 = await rest('POST', '/api/projects', { name: '官网改版' });
  const p3 = await rest('POST', '/api/projects', { name: '支付对账' });

  const r1 = await rest('POST', '/api/projects/' + p1.id + '/requirements', { title: '素材批量出图' });
  const r2 = await rest('POST', '/api/projects/' + p1.id + '/requirements', { title: '风格一致性合格线' });
  const r3 = await rest('POST', '/api/projects/' + p2.id + '/requirements', { title: '首页只动首屏' });
  const r4 = await rest('POST', '/api/projects/' + p3.id + '/requirements', { title: '对账批次化' });
  await rest('PATCH', '/api/requirements/' + r1.id, { leaderId: ag[0].id });
  await rest('PATCH', '/api/requirements/' + r2.id, { leaderId: ag[0].id });
  await rest('PATCH', '/api/requirements/' + r3.id, { leaderId: ag[1].id });
  await rest('PATCH', '/api/requirements/' + r4.id, { leaderId: ag[2].id });

  const node = async (reqId, title, body, x, y, w, kind) =>
    rest('POST', '/api/requirements/' + reqId + '/nodes', { title, body, x, y, w, kind });
  await node(r1.id, '底稿这一档怎么走', '美术那边常规素材要快，风格不能跑。现在两条路，成本和稳定度是反着的。', 0, 0, 280, '问题');
  await node(r1.id, '图生图', '吃现有风格库，出图稳、返工少。\n每张多一次底稿生成，贵四成。', 300, 0, 280, '立场');
  await node(r1.id, '两档的差别', '```\nconst draft = strategy === "img2img"\n  ? await refine(styleRef, seed)\n  : await generate(prompt, seed);\n```', 0, 175, 280, '证据');
  await node(r1.id, '拆成两段', '底稿走文生图，定稿那一步再回风格库。\n\n一万张多花约 300 块，换来返工少一半。', 300, 180, 280, '收敛');
  await node(r2.id, '合格线怎么定', '风格一致性到哪一档算合格，现在没有可量化的口径。', 0, 0, 300, '问题');
  await node(r3.id, '首屏以外不动', '这次只动首屏的栅格和加载顺序，内容区一行不改。', 0, 0, 300, '问题');
  await node(r3.id, '索引方案', '```\nCREATE INDEX CONCURRENTLY idx_list_created\n  ON listings (created_at DESC);\n```', 320, 0, 280, '证据');
  await node(r4.id, '批次怎么切', '一批最多两千条，按入账时间切，异常单独落表。', 0, 0, 300, '问题');
  await node(r4.id, '异常表结构', '保留原始报文，方便重放和人工核。', 320, 0, 280, '证据');
  await node(r4.id, '跨零点那一批', '跨零点时批次边界落在两天之间，还没测到。', 0, 200, 300, '问题');

  const room1 = await rest('POST', '/api/rooms', {
    requirementId: r1.id, topic: '底稿那一档怎么走',
    participants: [{ name: '你', role: 'you' }, { name: ag[0].name, role: 'leader' }, { name: ag[3].name, role: 'member' }, { name: ag[4].name, role: 'member' }]
  });
  const room2 = await rest('POST', '/api/rooms', {
    requirementId: r3.id, topic: '要在生产库上动一次索引',
    participants: [{ name: '你', role: 'you' }, { name: ag[1].name, role: 'leader' }]
  });

  const msg = (roomId, from, role, text, focusNodeId) =>
    rest('POST', '/api/rooms/' + roomId + '/messages', { from, role, text, focusNodeId: focusNodeId || null });
  await msg(room1.id, ag[0].name, 'leader', '这会要定一件事：底稿用图生图还是文生图。我倾向混合，但成本那块我没有把握。', 'n_1');
  await msg(room1.id, ag[3].name, 'member', '图生图稳、返工少。代价是每张多一次底稿生成，成本高四成。', 'n_2');
  await msg(room1.id, ag[4].name, 'member', '文生图便宜、快，但风格得靠提示词反复磨，不稳的那批要人工挑。我把两档的差别摆到板上了。', 'n_3');
  await msg(room1.id, '你', 'you', '@阿禾 四成是按现在的价算的？', null);
  await msg(room1.id, ag[4].name, 'member', '是。按当前单价，一万张差 1200 块左右。', null);
  await msg(room1.id, ag[0].name, 'leader', '那不用二选一。底稿走文生图，定稿再走图生图回风格库。代价我算到板上那张表里了。', 'n_4');
  await msg(room2.id, ag[1].name, 'leader', '这个项目定的规矩是「动线上必须先问」。我现在要做的这件事正好在这条线上，所以来问你。', null);
  await msg(room2.id, ag[1].name, 'leader', '要加的索引只读不写，重建大概 40 秒，那 40 秒里列表页会慢。我想今晚做，明天就不用手忙脚乱。', null);
  await msg(room2.id, '你', 'you', '40 秒有人在线吗？', null);
  await msg(room2.id, ag[1].name, 'leader', '夜里两点，最近一周这个点并发不超过三个。我可以在你批之前先跑一遍影子表验证。', null);

  await rest('POST', '/api/approvals', {
    roomId: room2.id, kind: 'boundary', title: '要在生产库上动一次索引',
    detail: '这个项目定的规矩是「动线上必须先问」。要加的索引只读不写，重建 40 秒，那 40 秒里列表页会慢。它想今晚做，先跑影子表验证。'
  });
  await rest('POST', '/api/approvals', {
    roomId: null, kind: 'claim', title: 'B · leader',
    detail: '原来那个会话三分钟前断了，手上还有一件事卡着。新会话申请接回来，会拿到 B 名下全部笔记和项目知识。'
  });
  console.log('   seeded:', [p1.id, p2.id, p3.id, r1.id, r2.id, r3.id, r4.id, room1.id, room2.id].join(', '));
}

/* ------------------------------------------------------------------ *
 * 主流程
 * ------------------------------------------------------------------ */
async function main() {
  fs.mkdirSync(OUT, { recursive: true });
  fs.rmSync(PROFILE, { recursive: true, force: true });

  console.log('\n[0] 起 ' + (SERVER === 'hub' ? '真 hub（hub/server.js）' : 'mock hub（web/mock-api.js）'));
  await startServer();
  if (SERVER === 'hub') await seedHub();

  console.log('[1] 起 headless Chrome');
  const chrome = spawn(CHROME, [
    '--headless=new', '--disable-gpu', '--no-sandbox', '--no-first-run', '--no-default-browser-check',
    '--disable-background-networking', '--disable-sync', '--disable-extensions',
    '--remote-debugging-port=' + DEBUG_PORT, '--user-data-dir=' + PROFILE,
    '--window-size=1440,900', 'about:blank'
  ], { stdio: 'ignore' });

  let targets = null;
  for (let i = 0; i < 80; i++) {
    try {
      targets = await httpJson('http://127.0.0.1:' + DEBUG_PORT + '/json/list');
      if (targets && targets.length) break;
    } catch (e) { /* 等 */ }
    await sleep(150);
  }
  if (!targets || !targets.length) throw new Error('连不上 Chrome 调试端口');
  const page = targets.find((t) => t.type === 'page');
  cdp = await CDP.connect(page.webSocketDebuggerUrl);
  await cdp.send('Page.enable');
  await cdp.send('Runtime.enable');
  await viewport(1440, 900, false);

  try {
    /* ---------------- 待办 ---------------- */
    console.log('\n[2] 待办：真实 REST 数据');
    await navigate(PAGE_URL);
    await waitFor("document.querySelectorAll('#todo-list .card').length===2", 10000, '2 张待办卡片');
    check('待办渲染出 2 张卡片（1 会议 + 1 越界批准）', (await count('#todo-list .card.m')) === 1 && (await count('#todo-list .card.a')) === 1);
    check('标题栏显示件数', /2 件在等你/.test(await text('#todo-sub')), await text('#todo-sub'));
    check('离线条不显示', !(await hasClass('#offline-banner', 'on')));
    check('页面不是白屏（有可见内容）', (await evaluate("document.body.innerText.trim().length")) > 100);
    await screenshot('01-todo.png');

    /* ---------------- 进会场 ---------------- */
    console.log('\n[3] 会议：房间 + 画布');
    await click('#todo-list .card.m .btn');
    await waitFor("location.hash==='#meeting/r_1' && document.querySelectorAll('#stream .msg').length>=6", 10000, '进入 r_1');
    await waitFor("document.querySelectorAll('#stream .msg').length>=6", 6000, '6 条历史消息');
    await waitFor("document.querySelectorAll('#world .node').length===4", 6000, '4 个画布节点');
    await waitFor("document.getElementById('world').style.transform!==''", 6000, '画布 fit');
    check('会议标题正确', (await text('#meeting-title')) === '底稿那一档怎么走', await text('#meeting-title'));
    check('对话流 6 条历史消息', (await count('#stream .msg')) === 6, await count('#stream .msg'));
    check('画布 4 个节点', (await count('#world .node')) === 4, await count('#world .node'));
    const cam0 = await evaluate("document.getElementById('world').style.transform");
    check('画布已 fit（有 transform）', /translate/.test(cam0), cam0);
    check('消息带锚点按钮 4 个', (await count('#stream .jump')) === 4, await count('#stream .jump'));
    await screenshot('02-meeting.png');

    /* ---------------- 发消息：1 秒内出现 + SSE 追加 + 飘画布 ---------------- */
    console.log('\n[4] 发消息 → POST + SSE 追加 + focusNodeId 飘画布');
    const roomIdForTest = 'r_1';
    const camBefore = await evaluate("document.getElementById('world').style.transform");
    const before = await count('#stream .msg');
    await setInput('#say', '@leader 就按你说的两段式来，成本我认。');
    const t0 = Date.now();
    await click('#say-send');
    await waitFor(`document.querySelectorAll('#stream .msg').length>=${before + 1}`, 1000, '自己发的消息 1s 内出现');
    const mineMs = Date.now() - t0;
    check('自己发的消息 <1s 出现在对话流', mineMs < 1000, mineMs + 'ms');
    if (SERVER === 'hub') {
      // 真 hub 不会自动回复（runtime 还没接）：由测试通过 REST 注入一条，验证前端 SSE 处理
      await rest('POST', '/api/rooms/' + roomIdForTest + '/messages', {
        from: 'A · leader', role: 'leader', text: '收到，我把「两档的差别」那块更新了，你看一眼。', focusNodeId: 'n_3'
      });
    }
    await waitFor(`document.querySelectorAll('#stream .msg').length>=${before + 2}`, 4000, 'SSE leader 回复');
    const replyMs = Date.now() - t0;
    check(SERVER === 'hub' ? '外部写入的消息经 SSE 实时追加（<3s）' : 'leader 回复经 SSE 追加（总 <3s）', replyMs < 3000, replyMs + 'ms');
    const lastReply = await evaluate("(function(){var ms=document.querySelectorAll('#stream .msg');var m=ms[ms.length-1];return {from:m.querySelector('.mh b').textContent,text:m.querySelector('.txt').textContent,jump:!!m.querySelector('.jump')};})()");
    check('回复来自 leader 且带锚点', /leader/.test(lastReply.from) && lastReply.jump, JSON.stringify(lastReply));
    await sleep(600);
    const camAfter = await evaluate("document.getElementById('world').style.transform");
    check('收到 focusNodeId 后画布飘过去了（transform 变化）', camAfter !== camBefore, camBefore + ' -> ' + camAfter);
    await screenshot('03-meeting-after-message.png');

    /* ---------------- 点消息里的锚点跳回 ---------------- */
    console.log('\n[5] 点锚点跳回画布节点');
    const camMid = await evaluate("document.getElementById('world').style.transform");
    // 视口可能已经停在某个节点上：依次点不同的锚点，只要有一个把画布挪动就算通过
    const focuses = await evaluate("(function(){var seen={};return Array.prototype.map.call(document.querySelectorAll('#stream .jump'),function(b){var f=b.dataset.focus;if(seen[f])return null;seen[f]=1;return f;}).filter(Boolean);})()");
    let moved = false, camFocus = camMid, clickedFocus = null;
    for (let i = 0; i < focuses.length && !moved; i++) {
      await evaluate('(function(){var j=document.querySelector(\'#stream .jump[data-focus="' + focuses[i] + '"]\');if(j)j.click();})()');
      await sleep(480);
      camFocus = await evaluate("document.getElementById('world').style.transform");
      clickedFocus = focuses[i];
      if (camFocus !== camMid) moved = true;
    }
    check('点锚点后画布移动', moved, 'focus=' + clickedFocus + ' ' + camMid + ' -> ' + camFocus);

    /* ---------------- 结束会议 ---------------- */
    console.log('\n[6] 结束会议：提交 knowledgeItems → 回待办');
    await click('#close-meeting');
    await waitFor("document.getElementById('modal').classList.contains('on')", 3000, '结束会议弹窗');
    const rows = await count('#close-list .krow');
    check('弹窗里列出板上节点作为知识条目候选', rows === 4, rows);
    await evaluate("(function(){var rows=document.querySelectorAll('#close-list .krow');rows[0].querySelector('input[type=checkbox]').click();rows[1].querySelector('input[type=text]').value='底稿走文生图，定稿回风格库（e2e 改过）';})()");
    await screenshot('04-close-meeting.png');
    const roomBefore = await httpJson('http://127.0.0.1:' + MOCK_PORT + '/api/rooms/r_1');
    check('结束前房间是 open', roomBefore.status === 'open');
    await click('#modal-ok');
    await waitFor("location.hash==='#todo'", 5000, '回待办');
    await sleep(300);
    const roomAfter = await httpJson('http://127.0.0.1:' + MOCK_PORT + '/api/rooms/r_1');
    check('POST /close 后房间 closed', roomAfter.status === 'closed');
    check('知识条目已提交（勾掉一条 → 剩 3 条）', Array.isArray(roomAfter.knowledgeItems) && roomAfter.knowledgeItems.length === 3, JSON.stringify(roomAfter.knowledgeItems));
    check('条目内容与页面编辑后一致', (roomAfter.knowledgeItems || []).indexOf('底稿走文生图，定稿回风格库（e2e 改过）') !== -1, JSON.stringify(roomAfter.knowledgeItems));
    await waitFor("document.querySelectorAll('#todo-list .card').length===1", 6000, '待办变 1 条（只剩 a_1）');
    check('回待办后已结束的会议不再出现', (await count('#todo-list .card.m')) === 0);
    check('接管申请不占待办（在人员页）', (await count('#todo-list .card.a')) === 1, await count('#todo-list .card.a'));

    /* ---------------- 批准 ---------------- */
    console.log('\n[7] 批准：对话 + 批准接口');
    await click('#todo-list .card.a .btn');
    await waitFor("location.hash==='#approval/a_1' && document.querySelectorAll('#approval-stream .msg').length>=4", 8000, '批准视图');
    check('批准页带对话（4 条）', (await count('#approval-stream .msg')) === 4, await count('#approval-stream .msg'));
    check('批准按钮存在', (await count('#approve-ok')) === 1);
    await screenshot('05-approval.png');
    await click('#approve-ok');
    await waitFor("location.hash==='#todo'", 5000, '批准后回待办');
    await sleep(300);
    const approvals = await httpJson('http://127.0.0.1:' + MOCK_PORT + '/api/approvals');
    const a1 = approvals.find((a) => a.id === 'a_1');
    check('POST /api/approvals/a_1 {granted:true} 生效', a1 && a1.status === 'granted', a1 && a1.status);
    await waitFor("document.querySelectorAll('#todo-list .card').length===1", 6000, '批准后待办重排');
    check('批过的批准从待办消失', (await count('#todo-list .card.a')) === 0, await count('#todo-list .card.a'));
    check('关联房间仍是 open，以会议身份回到待办', (await count('#todo-list .card.m')) === 1, await count('#todo-list .card.m'));

    /* ---------------- 项目下钻 ---------------- */
    console.log('\n[8] 项目 → 需求 → 画布节点');
    await click('.rail button[data-go="projects"]');
    await waitFor("location.hash==='#projects' && document.querySelectorAll('#p-body .prow').length===3", 8000, '3 个项目');
    check('项目列表 3 个', (await count('#p-body .prow')) === 3);
    await screenshot('06-projects.png');
    const firstProj = await evaluate("document.querySelector('#p-body .prow').getAttribute('data-proj')");
    await evaluate("document.querySelector('#p-body .prow').click()");
    await waitFor("document.querySelectorAll('#p-body .prow[data-req]').length>0", 8000, '需求列表');
    check('项目下有需求', (await count('#p-body .prow[data-req]')) >= 2, await count('#p-body .prow[data-req]'));
    await evaluate("document.querySelector('#p-body .prow[data-req]').click()");
    await waitFor("document.querySelectorAll('#p-body .prow.sub2').length>=2", 8000, '需求子节点');
    check('需求详情列出画布节点', (await count('#p-body .prow.sub2')) >= 2, await count('#p-body .prow.sub2'));
    check('需求详情有「开一场会」入口', (await count('[data-open="newroom"]')) === 1);
    await screenshot('07-project-detail.png');

    /* ---------------- 从页面开会（POST /api/rooms） ---------------- */
    console.log('\n[8b] 开一场会 → POST /api/rooms → 进会场');
    await click('[data-open="newroom"]');
    await waitFor("document.getElementById('newroom').classList.contains('on')", 3000, '开会弹窗');
    await setInput('#nr-topic', 'e2e 新开的一场会');
    await click('#nr-room-ok');
    await waitFor("location.hash.indexOf('#meeting/')===0", 8000, '跳到新会场');
    await sleep(600);
    const rooms = await httpJson('http://127.0.0.1:' + MOCK_PORT + '/api/rooms');
    const created = rooms.find((r) => r.topic === 'e2e 新开的一场会');
    check('POST /api/rooms 真的建出房间', !!created, created && created.id);
    check('新会场标题正确', (await text('#meeting-title')) === 'e2e 新开的一场会', await text('#meeting-title'));
    check('新会场沿用需求的画布（4 个节点）', (await count('#world .node')) === 4, await count('#world .node'));
    await screenshot('08b-new-room.png');

    /* ---------------- 人员 ---------------- */
    console.log('\n[9] 人员：分组 + 接管申请');
    await click('.rail button[data-go="leaders"]');
    await waitFor("document.querySelectorAll('#leaders-body .lrow').length>=4", 8000, '人员列表');
    check('人员行 >=4', (await count('#leaders-body .lrow')) >= 4, await count('#leaders-body .lrow'));
    check('顶部有待处理的接管申请', (await count('#leaders-body .claim')) === 1);
    await screenshot('08-leaders.png');
    await click('#leaders-body [data-decide="grant"]');
    await waitFor("!document.querySelector('#leaders-body .claim')", 5000, '接管申请处理完');
    check('确认接管后申请消失', (await count('#leaders-body .claim')) === 0);

    /* ---------------- 验收视图（v0.1 契约里没有验收对象） ---------------- */
    console.log('\n[9b] 验收视图：保留视图 + 空态（不造假数据）');
    await evaluate("location.hash='#accept'");
    await waitFor("document.getElementById('v-accept').classList.contains('on')", 4000, '验收视图');
    const acceptText = await text('#accept-report');
    check('验收视图存在且显示空态', /还没有待验收的交付/.test(acceptText), acceptText.slice(0, 60));
    check('验收视图说明接口未定，不放按钮', /接口未定/.test(await text('#accept-actions')), await text('#accept-actions'));
    await screenshot('08c-accept-empty.png');

    /* ---------------- 手机布局 ---------------- */
    console.log('\n[10] 手机布局：白板抽屉');
    await viewport(390, 844, true);
    await navigate(PAGE_URL + '#meeting/r_2');
    await waitFor("document.querySelectorAll('#stream .msg').length>=4", 10000, '手机端进房间');
    check('手机上对话可见', (await count('#stream .msg')) >= 4);
    const drawerTopBefore = await evaluate("getComputedStyle(document.getElementById('board')).top");
    await screenshot('09-mobile-meeting.png');
    await click('#open-board');
    await sleep(400);
    const opened = await hasClass('#meeting-body', 'open');
    check('点白板按钮抽屉抽上来', opened);
    check('抽屉 top 变了', (await evaluate("getComputedStyle(document.getElementById('board')).top")) !== drawerTopBefore, drawerTopBefore);
    await screenshot('10-mobile-board.png');
    await viewport(1440, 900, false);

    /* ---------------- 离线 ---------------- */
    console.log('\n[11] 离线：顶部提示 + 保留上一次数据');
    await navigate(PAGE_URL + '#projects');
    await waitFor("document.querySelectorAll('#p-body .prow').length===3", 8000, '项目页 3 条');
    check('离线前项目页有数据', (await count('#p-body .prow')) === 3, await count('#p-body .prow'));
    await stopServer();
    await waitFor("document.getElementById('offline-banner').classList.contains('on')", 12000, '离线提示出现');
    const banner = await text('#offline-banner');
    check('顶部出现明确的离线提示', /离线/.test(banner) && /127\.0\.0\.1:7701/.test(banner), banner);
    check('离线时页面内容还在（未白屏）', (await evaluate("document.body.innerText.trim().length")) > 100);
    check('离线时保留上一次的项目数据', (await count('#p-body .prow')) === 3, await count('#p-body .prow'));
    await screenshot('11-offline.png');
    // 重新加载（hub 仍不在）：http 全挂，靠 localStorage 缓存渲染
    await cdp.send('Page.reload', { ignoreCache: true });
    await sleep(1200);
    await waitFor("document.readyState==='complete'", 10000, '重载完成');
    await waitFor("document.getElementById('offline-banner').classList.contains('on')", 12000, '重载后离线提示');
    await waitFor("document.querySelectorAll('#p-body .prow').length===3", 8000, '重载后项目仍 3 条');
    check('重载（hub 仍不在）后仍有离线提示', await hasClass('#offline-banner', 'on'));
    check('重载后保留上一次数据（项目 3 条）', (await count('#p-body .prow')) === 3, await count('#p-body .prow'));
    check('重载后不是白屏', (await evaluate("document.body.innerText.trim().length")) > 100);
    await screenshot('12-offline-reload-cached.png');

    // 连缓存都没有时也不能白屏：清掉 localStorage、回到待办再重载
    await evaluate("location.hash='#todo'");
    await sleep(300);
    await evaluate("localStorage.clear()");
    await cdp.send('Page.reload', { ignoreCache: true });
    await sleep(1200);
    await waitFor("document.readyState==='complete'", 10000, '无缓存重载完成');
    await waitFor("document.getElementById('offline-banner').classList.contains('on')", 12000, '无缓存离线提示');
    check('无缓存 + hub 不在：仍有离线提示', await hasClass('#offline-banner', 'on'));
    check('无缓存 + hub 不在：页面不白屏（有空态）', (await count('#todo-list .empty')) >= 1 && (await evaluate("document.body.innerText.trim().length")) > 80);
    await screenshot('13-offline-no-cache.png');

    /* ---------------- 无 console 异常 ---------------- */
    console.log('\n[12] 页面错误检查');
    const realExceptions = cdp.exceptions.filter((e) => !/Failed to fetch|ERR_CONNECTION_REFUSED|net::/i.test(e));
    check('页面没有未捕获异常', realExceptions.length === 0, realExceptions.slice(0, 3).join(' | '));
    const realConsoleErrors = cdp.consoleErrors.filter((e) => !/Failed to load resource|ERR_CONNECTION_REFUSED|net::|EventSource/i.test(e));
    check('页面没有 console.error', realConsoleErrors.length === 0, realConsoleErrors.slice(0, 3).join(' | '));
  } finally {
    cdp.close();
    try { chrome.kill('SIGKILL'); } catch (e) {}
    await stopServer();
  }
}

const okAll = () => failures === 0;
main().then(() => {
  console.log('\n================ ' + (okAll() ? '全部通过' : failures + ' 项失败') + ' ================');
  console.log('截图: ' + OUT);
  process.exit(okAll() ? 0 : 1);
}).catch((e) => {
  console.error('\n[e2e] 失败：', e && e.stack || e);
  try { cdp && cdp.close(); } catch (err) {}
  process.exit(1);
});
