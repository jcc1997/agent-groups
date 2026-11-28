/* 空库首跑验证：按 lead 实际会走的路走一遍
 * 空 hub → 打开页面 → 新增 leader → 新建项目 → 新建需求 → 开一场会 → 发消息 → 结束会议
 *
 *   node --experimental-websocket web/test/first-run.js
 *
 * 会自己起 hub/server.js（/tmp 临时数据目录，不碰 hub/data），headless Chrome 驱动，
 * 截图写到 web/test/screenshots/14..18。
 */
'use strict';
const { spawn } = require('child_process');
const fs = require('fs');
const path = require('path');

const ROOT = path.resolve(__dirname, '..', '..');
const WEB = path.resolve(__dirname, '..');
const CHROME = '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome';
const BASE = 'http://127.0.0.1:7701';
const DEBUG = 9335;
const PROFILE = '/tmp/ag-firstrun-profile';
const DATA = '/tmp/ag-firstrun-hub-data';
const OUT = path.join(WEB, 'test', 'screenshots');
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

let pass = 0, fail = 0;
function check(name, ok, detail) {
  if (ok) { pass++; console.log('  ok   ' + name + (detail ? ' [' + detail + ']' : '')); }
  else { fail++; console.log('  FAIL ' + name + (detail ? ' [' + detail + ']' : '')); }
}

class CDP {
  constructor(ws) {
    this.ws = ws; this.id = 0; this.pending = new Map(); this.errors = []; this.exceptions = [];
    ws.addEventListener('message', (ev) => {
      const m = JSON.parse(ev.data);
      if (m.id && this.pending.has(m.id)) {
        const p = this.pending.get(m.id); this.pending.delete(m.id);
        m.error ? p.reject(new Error(m.error.message)) : p.resolve(m.result);
      } else if (m.method === 'Runtime.exceptionThrown') {
        const d = m.params.exceptionDetails || {};
        this.exceptions.push((d.exception && (d.exception.description || d.exception.value)) || d.text);
      } else if (m.method === 'Runtime.consoleAPICalled' && m.params.type === 'error') {
        this.errors.push((m.params.args || []).map((a) => a.value || a.description || '').join(' '));
      }
    });
  }
  static connect(url) { const ws = new WebSocket(url); return new Promise((res, rej) => { ws.addEventListener('open', () => res(new CDP(ws))); ws.addEventListener('error', rej); }); }
  send(method, params) { const id = ++this.id; return new Promise((res, rej) => { this.pending.set(id, { resolve: res, reject: rej }); this.ws.send(JSON.stringify({ id, method, params: params || {} })); }); }
}
let cdp;
async function ev(expr) {
  const r = await cdp.send('Runtime.evaluate', { expression: expr, returnByValue: true, awaitPromise: true });
  if (r.exceptionDetails) throw new Error(JSON.stringify(r.exceptionDetails));
  return r.result ? r.result.value : undefined;
}
async function waitFor(expr, ms, label) {
  const t0 = Date.now();
  while (Date.now() - t0 < (ms || 8000)) {
    if (await ev(expr).catch(() => false)) return true;
    await sleep(80);
  }
  throw new Error('waitFor timeout: ' + (label || expr));
}
async function click(sel) { if (!(await ev(`(function(){var e=document.querySelector(${JSON.stringify(sel)});if(!e)return false;e.click();return true;})()`))) throw new Error('no ' + sel); }
async function fill(sel, v) { await ev(`(function(){var e=document.querySelector(${JSON.stringify(sel)});e.value=${JSON.stringify(v)};e.dispatchEvent(new Event('input',{bubbles:true}));})()`); }
async function shot(name) { const r = await cdp.send('Page.captureScreenshot', { format: 'png' }); fs.writeFileSync(path.join(OUT, name), Buffer.from(r.data, 'base64')); }
async function rest(method, p, body) {
  const r = await fetch(BASE + p, { method, headers: body ? { 'Content-Type': 'application/json' } : undefined, body: body ? JSON.stringify(body) : undefined });
  const t = await r.text();
  let d = null; try { d = t ? JSON.parse(t) : null; } catch (e) { d = t; }
  if (!r.ok) throw new Error(method + ' ' + p + ' ' + r.status + ' ' + t);
  return d;
}

(async () => {
  fs.mkdirSync(OUT, { recursive: true });
  fs.rmSync(PROFILE, { recursive: true, force: true });
  fs.rmSync(DATA, { recursive: true, force: true });
  const hub = spawn(process.execPath, [path.join(ROOT, 'hub', 'server.js')], {
    cwd: ROOT, env: Object.assign({}, process.env, { PORT: '7701', HUB_DATA_DIR: DATA }), stdio: ['ignore', 'pipe', 'pipe']
  });
  hub.stdout.on('data', () => {});
  for (let i = 0; i < 50; i++) { try { await rest('GET', '/api/health'); break; } catch (e) { await sleep(100); } }

  const chrome = spawn(CHROME, ['--headless=new', '--disable-gpu', '--no-sandbox', '--no-first-run', '--no-default-browser-check',
    '--remote-debugging-port=' + DEBUG, '--user-data-dir=' + PROFILE, '--window-size=1440,900', 'about:blank'], { stdio: 'ignore' });
  let targets = null;
  for (let i = 0; i < 80; i++) { try { targets = await (await fetch('http://127.0.0.1:' + DEBUG + '/json/list')).json(); if (targets.length) break; } catch (e) {} await sleep(150); }
  cdp = await CDP.connect(targets.find((t) => t.type === 'page').webSocketDebuggerUrl);
  await cdp.send('Page.enable'); await cdp.send('Runtime.enable');
  await cdp.send('Emulation.setDeviceMetricsOverride', { width: 1440, height: 900, deviceScaleFactor: 1, mobile: false });

  try {
    console.log('\n[首跑] 空库打开页面');
    await cdp.send('Page.navigate', { url: 'file://' + path.join(WEB, 'index.html') });
    await sleep(500);
    await waitFor("document.querySelector('#todo-list .empty') && /还没有 leader/.test(document.querySelector('#todo-list').textContent)", 10000, '空库空态');
    check('空库首屏是「还没有 leader」空态', true);
    check('空库不显示离线条', !(await ev("document.getElementById('offline-banner').classList.contains('on')")));
    await shot('14-first-run-empty.png');

    console.log('[首跑] 人员页新增 leader');
    await click('.rail button[data-go="leaders"]');
    await waitFor("document.getElementById('v-leaders').classList.contains('on')", 5000);
    await click('#new-leader');
    await waitFor("document.getElementById('newleader').classList.contains('on')", 3000);
    await fill('#nl-name', 'A · leader');
    await fill('#nl-cwd', '~/work/game');
    await click('#nl-ok');
    await waitFor("document.querySelectorAll('#leaders-body .lrow').length===1", 6000, 'leader 出现在人员页');
    const agents = await rest('GET', '/api/agents');
    check('POST /api/agents 真的建了会话', agents.length === 1 && agents[0].name === 'A · leader', JSON.stringify(agents[0] && agents[0].name));
    await shot('15-first-run-leader.png');

    console.log('[首跑] 新建项目 → 新建需求');
    await click('.rail button[data-go="projects"]');
    await waitFor("document.getElementById('v-projects').classList.contains('on')", 5000);
    await click('[data-open="newproject"]');
    await waitFor("document.getElementById('newproject').classList.contains('on')", 3000);
    await fill('#np-name', '游戏素材生成');
    await click('#np-ok');
    await waitFor("document.querySelectorAll('#p-body .prow').length===1", 6000, '项目出现');
    check('POST /api/projects 生效', (await rest('GET', '/api/projects')).length === 1);

    await ev("document.querySelector('#p-body .prow').click()");
    await waitFor("document.getElementById('p-body').textContent.indexOf('还没有需求')>=0", 6000, '项目下需求空态');
    await click('[data-open="newreq"]');
    await waitFor("document.getElementById('newreq').classList.contains('on')", 3000);
    await fill('#nr-title', '素材批量出图');
    await ev("document.querySelector('#nr-leader').value=document.querySelector('#nr-leader').options[1].value");
    await click('#nr-ok');
    await waitFor("document.querySelectorAll('#p-body .prow[data-req]').length===1", 8000, '需求出现');
    const reqs = await rest('GET', '/api/projects/p_1/requirements');
    check('POST /api/projects/:id/requirements 生效', reqs.length === 1 && reqs[0].title === '素材批量出图');
    check('新需求挂上了 leader（PATCH 扩展端点）', reqs[0].leaderId != null, reqs[0].leaderId);
    await shot('16-first-run-project.png');

    console.log('[首跑] 从需求开一场会 → 发消息 → 结束会议');
    await ev("document.querySelector('#p-body .prow[data-req]').click()");
    await waitFor("document.querySelectorAll('#p-body .prow.sub2').length===0", 5000, '需求详情');
    await click('[data-open="newroom"]');
    await waitFor("document.getElementById('newroom').classList.contains('on')", 3000);
    await fill('#nr-topic', '底稿这一档怎么走');
    await click('#nr-room-ok');
    await waitFor("location.hash.indexOf('#meeting/')===0", 8000, '进会场');
    await sleep(400);
    check('会议标题正确', (await ev("document.getElementById('meeting-title').textContent")) === '底稿这一档怎么走');
    check('空画布有空态提示', (await ev("document.querySelector('#board-empty')?document.querySelector('#board-empty').textContent:''")).indexOf('还是空的') >= 0);

    const t0 = Date.now();
    await fill('#say', '这会先定底稿走哪条路。');
    await click('#say-send');
    await waitFor("document.querySelectorAll('#stream .msg').length===1", 1500, '消息出现');
    check('空库里发第一条消息 <1s 出现', Date.now() - t0 < 1000, (Date.now() - t0) + 'ms');
    const rooms = await rest('GET', '/api/rooms');
    check('POST /api/rooms/:id/messages 落库', rooms.length === 1 && (await rest('GET', '/api/rooms/' + rooms[0].id)).messages.length === 1);
    await shot('17-first-run-meeting.png');

    await click('#close-meeting');
    await waitFor("document.getElementById('modal').classList.contains('on')", 3000);
    check('空画布时结束会议给一条可填的候选', (await ev("document.querySelectorAll('#close-list .krow').length")) === 1);
    await fill('#close-list .krow input[type=text]', '底稿走文生图，定稿回风格库');
    await click('#modal-ok');
    await waitFor("location.hash==='#todo'", 6000, '回待办');
    const room = await rest('GET', '/api/rooms/' + rooms[0].id);
    check('POST /api/rooms/:id/close 生效', room.status === 'closed');
    check('knowledgeItems 真的提交了', JSON.stringify(room.knowledgeItems) === JSON.stringify(['底稿走文生图，定稿回风格库']), JSON.stringify(room.knowledgeItems));
    check('结束后待办没有会议卡片', (await ev("document.querySelectorAll('#todo-list .card.m').length")) === 0);
    await shot('18-first-run-closed.png');

    const realErr = cdp.exceptions.filter((e) => !/Failed to fetch|ERR_CONNECTION|net::/i.test(e || ''));
    check('首跑过程无未捕获异常', realErr.length === 0, realErr.slice(0, 2).join(' | '));
  } finally {
    try { cdp.ws.close(); } catch (e) {}
    try { chrome.kill('SIGKILL'); } catch (e) {}
    try { hub.kill('SIGKILL'); } catch (e) {}
  }
  console.log('\n首跑结果: ' + (fail === 0 ? '全部通过' : fail + ' 项失败') + ' (' + pass + ' ok)');
  process.exit(fail === 0 ? 0 : 1);
})().catch((e) => { console.error('FAILED', e); try { process.exit(1); } catch (x) {} });
