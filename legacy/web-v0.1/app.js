/* Agent Groups — 前端（纯静态，无构建、无框架）
 *
 * 数据来源：hub REST http://127.0.0.1:7701（可用 ?api= 覆盖）
 * 实时：EventSource /api/events（房间里带 ?room=<id>）
 * 契约：docs/api.md；hub 额外提供的列表端点（/api/rooms、/api/approvals）作为首选，
 *       拿不到（404）时退回 SSE hello 快照，保证严格按契约也能用。
 *
 * 离线策略：所有写操作/拉取失败不白屏；顶部一条离线提示，页面继续用 localStorage 里
 *           上一次成功的数据渲染，hub 回来后自动重连并刷新。
 */
(function () {
  'use strict';

  /* ------------------------------------------------------------------ *
   * 0. 小工具
   * ------------------------------------------------------------------ */
  var $ = function (sel, root) { return (root || document).querySelector(sel); };
  var $$ = function (sel, root) { return Array.prototype.slice.call((root || document).querySelectorAll(sel)); };

  var ESC = { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' };
  function esc(v) {
    return String(v == null ? '' : v).replace(/[&<>"']/g, function (c) { return ESC[c]; });
  }
  var escAttr = esc;

  function asArr(v) { return Array.isArray(v) ? v : []; }
  function pick(obj, keys, dflt) {
    if (!obj) return dflt;
    for (var i = 0; i < keys.length; i++) {
      if (obj[keys[i]] != null && obj[keys[i]] !== '') return obj[keys[i]];
    }
    return dflt;
  }
  function truncate(s, n) {
    s = String(s == null ? '' : s).replace(/\s+/g, ' ').trim();
    return s.length > n ? s.slice(0, n) + '…' : s;
  }
  function pad2(n) { return (n < 10 ? '0' : '') + n; }
  function fmtTime(ts) {
    var d = new Date(Number(ts));
    if (!ts || isNaN(d.getTime())) return '';
    var now = new Date();
    var hm = pad2(d.getHours()) + ':' + pad2(d.getMinutes());
    if (d.toDateString() === now.toDateString()) return hm;
    return pad2(d.getMonth() + 1) + '-' + pad2(d.getDate()) + ' ' + hm;
  }
  function fmtDate(ts) {
    var d = new Date(Number(ts));
    if (!ts || isNaN(d.getTime())) return '';
    return d.getFullYear() + '-' + pad2(d.getMonth() + 1) + '-' + pad2(d.getDate());
  }
  function timeAgo(ts) {
    var t = Number(ts) || 0;
    if (!t) return '';
    var diff = Math.max(0, Date.now() - t);
    if (diff < 60 * 1000) return '刚刚';
    if (diff < 3600 * 1000) return Math.floor(diff / 60000) + ' 分钟前';
    if (diff < 86400 * 1000) return Math.floor(diff / 3600000) + ' 小时前';
    return Math.floor(diff / 86400000) + ' 天前';
  }
  function initial(name) {
    var s = String(name || '').replace(/^[\s·•|_-]+|[\s·•|_-]+$/g, '');
    var m = s.match(/[\p{L}\p{N}]/u);
    return m ? m[0].toUpperCase() : '?';
  }
  function shortName(name) {
    var s = String(name || '');
    var i = s.indexOf('·');
    return (i > 0 ? s.slice(0, i) : s).trim() || s;
  }
  function memberClass(name) {
    var sum = 0;
    String(name || '').split('').forEach(function (c) { sum += c.charCodeAt(0); });
    return 'w' + (sum % 3 + 1);
  }

  /* ------------------------------------------------------------------ *
   * 1. 配置与状态
   * ------------------------------------------------------------------ */
  var qs = new URLSearchParams(location.search);
  var API = String(qs.get('api') || localStorage.getItem('ag.api') || 'http://127.0.0.1:7701').replace(/\/+$/, '');
  var CACHE_KEY = 'ag.state.v1@' + API;
  var VIEWS = ['todo', 'meeting', 'approval', 'accept', 'leaders', 'projects'];
  var CACHE_MSG_LIMIT = 120;

  var S = {
    online: false,
    everOnline: false,
    reason: 'net',          // net | sse
    checked: false,
    lastSync: 0,
    cacheAt: 0,
    syncing: false,
    loadedOnce: false,

    projects: [],
    reqByProject: {},       // projectId -> Requirement[]
    reqDetail: {},          // requirementId -> {…requirement, nodes:[]}
    rooms: {},              // roomId -> Room
    msgsByRoom: {},         // roomId -> Message[]
    approvals: {},          // approvalId -> Approval
    acceptances: [],        // 契约 v0.1 没有验收对象；若有数据则兼容渲染
    agents: [],

    route: { name: 'todo', roomId: null, approvalId: null, acceptId: null, projectId: null, reqId: null },
    loadingRoom: null,
    meetingSig: '',
    boardSig: '',
    sending: false,
    deciding: false,
    es: null,
    esKey: null,
    retryTimer: null,
    saveTimer: null,
    toastTimer: null,
    modalCtx: {},
    detailLoading: {}
  };

  /* ------------------------------------------------------------------ *
   * 2. 本地缓存（离线时保留上一次数据）
   * ------------------------------------------------------------------ */
  function saveCache() {
    clearTimeout(S.saveTimer);
    S.saveTimer = setTimeout(function () {
      try {
        var msgs = {};
        Object.keys(S.msgsByRoom).forEach(function (k) {
          msgs[k] = asArr(S.msgsByRoom[k]).slice(-CACHE_MSG_LIMIT);
        });
        localStorage.setItem(CACHE_KEY, JSON.stringify({
          at: Date.now(),
          projects: S.projects,
          reqByProject: S.reqByProject,
          reqDetail: S.reqDetail,
          rooms: S.rooms,
          msgsByRoom: msgs,
          approvals: S.approvals,
          acceptances: S.acceptances,
          agents: S.agents
        }));
      } catch (e) { /* 配额/隐私模式：忽略 */ }
    }, 180);
  }

  function loadCache() {
    try {
      var raw = localStorage.getItem(CACHE_KEY);
      if (!raw) return false;
      var c = JSON.parse(raw);
      if (!c || typeof c !== 'object') return false;
      S.projects = asArr(c.projects);
      S.reqByProject = c.reqByProject && typeof c.reqByProject === 'object' ? c.reqByProject : {};
      S.reqDetail = c.reqDetail && typeof c.reqDetail === 'object' ? c.reqDetail : {};
      S.rooms = c.rooms && typeof c.rooms === 'object' ? c.rooms : {};
      S.msgsByRoom = c.msgsByRoom && typeof c.msgsByRoom === 'object' ? c.msgsByRoom : {};
      S.approvals = c.approvals && typeof c.approvals === 'object' ? c.approvals : {};
      S.acceptances = asArr(c.acceptances);
      S.agents = asArr(c.agents);
      S.cacheAt = Number(c.at) || 0;
      return !!(S.projects.length || S.agents.length || S.projects.length || Object.keys(S.rooms).length || Object.keys(S.approvals).length);
    } catch (e) { return false; }
  }

  /* ------------------------------------------------------------------ *
   * 3. 网络层
   * ------------------------------------------------------------------ */
  function markOnline() {
    S.checked = true;
    if (S.online) return;
    S.online = true;
    S.reason = 'net';
    refreshBanner();
    if (S.everOnline && S.loadedOnce) toast('已连上 hub');
    S.everOnline = true;
  }

  function markOffline(reason) {
    S.checked = true;
    S.online = false;
    S.reason = reason || 'net';
    refreshBanner();
    // 让当前视图的文案/空态从「正在连接」切到「连不上 hub」（会议/批准不重绘，避免打断对话）
    if (document.readyState !== 'loading' && S.route.name !== 'meeting' && S.route.name !== 'approval') renderAll();
  }

  function refreshBanner() {
    var b = $('#offline-banner');
    if (!b) return;
    if (!S.checked || S.online) {
      // 首次连接还在探，或已在线：不显示
      b.classList.remove('on');
      b.classList.remove('reconnecting');
      document.body.classList.remove('has-banner');
      return;
    }
    var txt = b.querySelector('.btxt');
    var btn = $('#retry-btn');
    var when = S.lastSync || S.cacheAt;
    var cacheNote = when
      ? '显示的是 ' + timeAgo(when) + '缓存的上一份数据。'
      : '还没有可用的缓存数据。';
    var why = S.reason === 'sse' ? '与 hub 的连接断了' : '连不上 hub';
    b.classList.toggle('reconnecting', S.reason === 'sse');
    txt.innerHTML = '<b>离线</b> · ' + esc(why) + '（<code>' + esc(API) + '</code>）。' + esc(cacheNote);
    if (btn) btn.textContent = S.reason === 'sse' ? '立即重连' : '重试';
    b.classList.add('on');
    document.body.classList.add('has-banner');
  }

  function api(method, path, body, opts) {
    opts = opts || {};
    var ctl = typeof AbortController !== 'undefined' ? new AbortController() : null;
    var timer = setTimeout(function () { if (ctl) ctl.abort(); }, opts.timeout || 8000);
    var init = { method: method, headers: {}, cache: 'no-store' };
    if (ctl) init.signal = ctl.signal;
    if (body !== undefined && body !== null) {
      init.headers['Content-Type'] = 'application/json';
      init.body = JSON.stringify(body);
    }
    return fetch(API + path, init).then(function (res) {
      return res.text().then(function (txt) {
        var data = null;
        if (txt) { try { data = JSON.parse(txt); } catch (e) { data = txt; } }
        if (!res.ok) {
          var err = new Error((data && (data.error || data.message)) || ('HTTP ' + res.status));
          err.status = res.status;
          err.data = data;
          throw err;
        }
        markOnline();
        return data;
      });
    }).catch(function (e) {
      if (e && e.name === 'AbortError') { e.message = '请求超时'; }
      if (!e.status) markOffline('net'); // 网络层失败才判离线；HTTP 4xx 不算
      throw e;
    }).finally(function () { clearTimeout(timer); });
  }

  // hub 扩展端点：契约里没有，拿不到就返回 undefined（调用方退回契约内方案）
  function optionalApi(path) {
    return api('GET', path).catch(function (e) {
      if (e.status === 404 || e.status === 405 || e.status === 501) return undefined;
      throw e;
    });
  }

  function optionalWrite(method, path, body) {
    return api(method, path, body).catch(function (e) {
      if (e.status === 404 || e.status === 405 || e.status === 501) return undefined;
      throw e;
    });
  }

  function checkHealth() {
    return api('GET', '/api/health', null, { timeout: 2500 })
      .then(function () { return true; })
      .catch(function () { return false; });
  }

  /* ------------------------------------------------------------------ *
   * 4. 数据吸收
   * ------------------------------------------------------------------ */
  function mergeRoom(room) {
    if (!room || !room.id) return;
    var old = S.rooms[room.id] || {};
    var next = Object.assign({}, old, room);
    delete next.messages; // 消息单独存在 msgsByRoom
    S.rooms[room.id] = next;
    if (Array.isArray(room.messages)) mergeMessages(room.id, room.messages);
    if (Array.isArray(room.approvals)) mergeApprovals(room.approvals);
  }

  function mergeRooms(list, replace) {
    if (!Array.isArray(list)) return;
    if (replace) {
      var next = {};
      list.forEach(function (r) { if (r && r.id) next[r.id] = Object.assign({}, S.rooms[r.id] || {}, r, { messages: undefined }); });
      Object.keys(next).forEach(function (k) { delete next[k].messages; });
      S.rooms = next;
    } else {
      list.forEach(mergeRoom);
    }
  }

  function mergeApprovals(list, replace) {
    if (!Array.isArray(list)) return;
    if (replace) {
      var next = {};
      list.forEach(function (a) { if (a && a.id) next[a.id] = Object.assign({}, S.approvals[a.id] || {}, a); });
      S.approvals = next;
    } else {
      list.forEach(function (a) { if (a && a.id) S.approvals[a.id] = Object.assign({}, S.approvals[a.id] || {}, a); });
    }
  }

  function mergeAgents(list) {
    if (!Array.isArray(list)) return;
    S.agents = list.filter(function (a) { return a && a.id; }).map(function (a) { return Object.assign({}, a); });
  }

  function mergeAcceptances(list) {
    if (Array.isArray(list)) S.acceptances = list.filter(Boolean);
  }

  function messageKey(m) {
    if (m && m.id) return String(m.id);
    return String((m && m.from) || '') + '|' + String((m && m.ts) || '') + '|' + String((m && m.text) || '');
  }

  function mergeMessages(roomId, list, replace) {
    if (!roomId || !Array.isArray(list)) return [];
    var cur = replace ? [] : asArr(S.msgsByRoom[roomId]).slice();
    var seen = {};
    cur.forEach(function (m) { seen[messageKey(m)] = true; });
    list.forEach(function (m) {
      if (!m || typeof m !== 'object') return;
      var k = messageKey(m);
      if (seen[k]) return;
      seen[k] = true;
      cur.push(m);
    });
    cur.sort(function (a, b) { return (Number(a.ts) || 0) - (Number(b.ts) || 0); });
    S.msgsByRoom[roomId] = cur;
    return cur;
  }

  function absorbMessage(m, roomId) {
    if (!m || typeof m !== 'object') return false;
    var rid = m.roomId || roomId;
    if (!rid) return false;
    m = Object.assign({}, m, { roomId: rid });
    var list = asArr(S.msgsByRoom[rid]);
    var k = messageKey(m);
    for (var i = 0; i < list.length; i++) {
      if (messageKey(list[i]) === k) {
        // 已有（可能 SSE 与 POST 响应重复）：补齐字段，不算新消息
        S.msgsByRoom[rid][i] = Object.assign({}, list[i], m);
        return false;
      }
    }
    list.push(m);
    list.sort(function (a, b) { return (Number(a.ts) || 0) - (Number(b.ts) || 0); });
    S.msgsByRoom[rid] = list;
    if (S.rooms[rid]) S.rooms[rid].lastMessageAt = Number(m.ts) || Date.now();
    saveCache();
    return true;
  }

  function absorbRoomDetail(room) {
    if (!room || !room.id) return null;
    mergeRoom(room);
    return S.rooms[room.id];
  }

  /* ------------------------------------------------------------------ *
   * 5. 同步
   * ------------------------------------------------------------------ */
  function syncAll(opts) {
    if (S.syncing) return Promise.resolve();
    S.syncing = true;
    var tasks = [
      api('GET', '/api/projects').then(function (p) { if (Array.isArray(p)) S.projects = p; }),
      api('GET', '/api/agents').then(function (a) { if (Array.isArray(a)) S.agents = a; })
    ];
    return Promise.all(tasks).then(function () {
      return Promise.all(S.projects.map(function (p) {
        return api('GET', '/api/projects/' + encodeURIComponent(p.id) + '/requirements')
          .then(function (list) { if (Array.isArray(list)) S.reqByProject[p.id] = list; })
          .catch(function () { /* 单个项目失败不影响整体；保留缓存 */ });
      }));
    }).then(function () {
      return Promise.all([
        optionalApi('/api/rooms').then(function (rooms) {
          if (rooms === undefined) return;
          mergeRooms(Array.isArray(rooms) ? rooms : asArr(rooms && rooms.rooms), true);
        }),
        optionalApi('/api/approvals').then(function (list) {
          if (list === undefined) return;
          mergeApprovals(Array.isArray(list) ? list : asArr(list && list.approvals), true);
        })
      ]);
    }).then(function () {
      return warmRequirements();
    }).then(function () {
      S.lastSync = Date.now();
      S.loadedOnce = true;
      saveCache();
      renderAll();
      if (S.route.name === 'meeting') renderMeetingMeta();
    }).catch(function (e) {
      console.warn('[sync]', e);
      if (e && !e.status) markOffline('net');
    }).finally(function () { S.syncing = false; });
  }

  // 待办卡片要用到画布节点数/最近一条消息：把 open 房间的需求详情和房间消息预热一下
  function warmRequirements() {
    var ids = {};
    openRooms().forEach(function (r) { if (r.requirementId) ids[r.requirementId] = true; });
    if (S.route.reqId) ids[S.route.reqId] = true;
    var list = Object.keys(ids).filter(function (id) { return !S.reqDetail[id]; }).slice(0, 12);
    var roomIds = openRooms()
      .filter(function (r) { return !Array.isArray(S.msgsByRoom[r.id]); })
      .map(function (r) { return r.id; })
      .slice(0, 6);
    return Promise.all(list.map(function (id) { return loadRequirementDetail(id); })).then(function () {
      return Promise.all(roomIds.map(function (id) {
        return api('GET', '/api/rooms/' + encodeURIComponent(id))
          .then(function (room) { absorbRoomDetail(room); })
          .catch(function () {});
      }));
    });
  }

  function loadRequirementDetail(reqId, force) {
    if (!reqId) return Promise.resolve(null);
    if (S.reqDetail[reqId] && !force) return Promise.resolve(S.reqDetail[reqId]);
    if (S.detailLoading[reqId]) return S.detailLoading[reqId];
    var p = api('GET', '/api/requirements/' + encodeURIComponent(reqId)).then(function (d) {
      if (d && typeof d === 'object') {
        S.reqDetail[reqId] = Object.assign({}, S.reqDetail[reqId] || {}, d);
        if (!Array.isArray(S.reqDetail[reqId].nodes)) S.reqDetail[reqId].nodes = asArr(d.nodes);
        saveCache();
      }
      return S.reqDetail[reqId] || null;
    }).catch(function () { return S.reqDetail[reqId] || null; })
      .finally(function () { delete S.detailLoading[reqId]; });
    S.detailLoading[reqId] = p;
    return p;
  }

  function ensureRequirementDetail(reqId) {
    return loadRequirementDetail(reqId).then(function () {
      if (S.route.name === 'meeting') renderBoard();
      if (S.route.name === 'projects' && S.route.reqId === reqId) renderProjects();
      if (S.route.name === 'todo') renderTodo();
      return S.reqDetail[reqId];
    });
  }

  /* ------------------------------------------------------------------ *
   * 6. SSE
   * ------------------------------------------------------------------ */
  function parseEvent(ev) {
    try {
      var d = JSON.parse(ev.data);
      if (d && typeof d === 'object' && d.payload && d.type) return d.payload; // 宽容：包一层的也认
      if (d && typeof d === 'object' && d.data && d.type) return d.data;
      return d;
    } catch (e) { return null; }
  }

  function connectEvents(roomId) {
    var key = roomId ? String(roomId) : '__all__';
    if (S.es && S.esKey === key && S.es.readyState !== 2) return;
    closeEvents();
    if (typeof EventSource === 'undefined') return;
    var url = API + '/api/events' + (roomId ? '?room=' + encodeURIComponent(roomId) : '');
    var es;
    try { es = new EventSource(url); } catch (e) { return; }
    S.es = es;
    S.esKey = key;

    es.onopen = function () {
      var wasOffline = S.checked && !S.online;
      markOnline();
      if (wasOffline || Date.now() - S.lastSync > 20000) syncAll();
      if (S.route.name === 'meeting' && S.route.roomId) enterRoom(S.route.roomId, true);
    };
    es.onerror = function () {
      // readyState 0 = 浏览器正在自动重连；2 = 已关闭，需要我们兜底重试
      markOffline(S.everOnline ? 'sse' : 'net');
      if (es.readyState === 2) scheduleRetry();
    };
    es.addEventListener('hello', function (ev) { onHello(parseEvent(ev)); });
    es.addEventListener('message', function (ev) { onSseMessage(parseEvent(ev)); });
    es.addEventListener('room', function (ev) { onSseRoom(parseEvent(ev)); });
    es.addEventListener('agent', function (ev) { onSseAgent(parseEvent(ev)); });
    // hub 扩展事件（契约里没有；监听不到也不影响）
    es.addEventListener('approval', function (ev) { onSseApproval(parseEvent(ev)); });
  }

  function closeEvents() {
    if (S.es) { try { S.es.close(); } catch (e) {} }
    S.es = null;
    S.esKey = null;
  }

  function scheduleRetry() {
    if (S.retryTimer) return;
    S.retryTimer = setTimeout(function () {
      S.retryTimer = null;
      if (S.online) return;
      checkHealth().then(function (ok) {
        if (ok) { syncAll(); connectEvents(S.route.name === 'meeting' ? S.route.roomId : null); }
        else scheduleRetry();
      });
    }, 3500);
  }

  function onHello(d) {
    if (!d || typeof d !== 'object') return;
    var roomChanged = false;
    if (Array.isArray(d.rooms)) { mergeRooms(d.rooms); roomChanged = true; }
    if (Array.isArray(d.agents)) { mergeAgents(d.agents); }
    if (Array.isArray(d.approvals)) { mergeApprovals(d.approvals); }
    if (Array.isArray(d.acceptances)) { mergeAcceptances(d.acceptances); }
    if (d.room && d.room.id) {
      mergeRoom(d.room);
      if (Array.isArray(d.messages)) mergeMessages(d.room.id, d.messages, true);
      if (S.route.name === 'meeting' && S.route.roomId === d.room.id) {
        S.meetingSig = '';
        renderMeeting();
      }
      if (S.route.name === 'approval') {
        var ap = S.approvals[S.route.approvalId];
        if (ap && ap.roomId === d.room.id) renderApproval();
      }
    }
    if (roomChanged) { saveCache(); renderAll(); }
  }

  function onSseMessage(m) {
    if (!m || typeof m !== 'object') return;
    var rid = m.roomId || (S.route.name === 'meeting' ? S.route.roomId : null);
    if (!rid) return;
    var isNew = absorbMessage(m, rid);
    if (!isNew) return;
    if (S.route.name === 'meeting' && S.route.roomId === rid) {
      appendMessageToStream(m);
      if (m.focusNodeId) handleFocusNode(m.focusNodeId);
    } else if (S.route.name === 'approval') {
      var ap = S.approvals[S.route.approvalId];
      if (ap && ap.roomId === rid) renderApproval();
    }
    if (S.route.name === 'todo' || S.route.name === 'leaders') renderAll();
  }

  function onSseRoom(room) {
    if (!room || !room.id) return;
    var old = S.rooms[room.id];
    var wasClosed = old && old.status === 'closed';
    mergeRoom(room);
    saveCache();
    if (room.status === 'closed' && !wasClosed) {
      if (S.route.name === 'meeting' && S.route.roomId === room.id) {
        toast('这场会已经结束了');
        navigate('todo');
        return;
      }
    }
    if (S.route.name === 'meeting' && S.route.roomId === room.id) {
      S.meetingSig = '';
      renderMeetingMeta();
      renderBoard();
    } else {
      renderAll();
    }
  }

  function onSseAgent(agent) {
    if (!agent || !agent.id) return;
    var found = false;
    S.agents = S.agents.map(function (a) {
      if (a.id === agent.id) { found = true; return Object.assign({}, a, agent); }
      return a;
    });
    if (!found) S.agents.push(agent);
    saveCache();
    if (S.route.name === 'leaders' || S.route.name === 'meeting') renderAll();
  }

  function onSseApproval(ap) {
    if (!ap || !ap.id) return;
    S.approvals[ap.id] = Object.assign({}, S.approvals[ap.id] || {}, ap);
    saveCache();
    if (S.route.name === 'todo' || S.route.name === 'leaders' || S.route.name === 'approval') renderAll();
  }

  /* ------------------------------------------------------------------ *
   * 7. 派生查询
   * ------------------------------------------------------------------ */
  function allRequirements() {
    var out = [];
    Object.keys(S.reqByProject).forEach(function (k) { out = out.concat(asArr(S.reqByProject[k])); });
    return out;
  }
  function requirementById(id) {
    if (!id) return null;
    var all = allRequirements();
    for (var i = 0; i < all.length; i++) if (all[i] && all[i].id === id) return all[i];
    var d = S.reqDetail[id];
    return d && d.id ? d : null;
  }
  function projectById(id) {
    if (!id) return null;
    for (var i = 0; i < S.projects.length; i++) if (S.projects[i].id === id) return S.projects[i];
    return null;
  }
  function agentById(id) {
    if (!id) return null;
    for (var i = 0; i < S.agents.length; i++) if (S.agents[i].id === id) return S.agents[i];
    return null;
  }
  function openRooms() {
    return Object.keys(S.rooms).map(function (k) { return S.rooms[k]; }).filter(function (r) { return r && r.status !== 'closed'; });
  }
  function roomById(id) { return id ? S.rooms[id] || null : null; }
  function currentRoom() { return roomById(S.route.roomId); }
  function openRoomForRequirement(reqId) {
    var rs = openRooms();
    for (var i = 0; i < rs.length; i++) if (rs[i].requirementId === reqId) return rs[i];
    return null;
  }
  function requirementOfRoom(room) {
    if (!room) return null;
    return requirementById(room.requirementId) || (S.reqDetail[room.requirementId] && S.reqDetail[room.requirementId].id ? S.reqDetail[room.requirementId] : null);
  }
  function leaderOfRequirement(req) { return req ? agentById(req.leaderId) : null; }
  function requirementOfApproval(ap) {
    if (!ap || !ap.roomId) return null;
    var room = roomById(ap.roomId);
    return room ? requirementOfRoom(room) : null;
  }
  function nodesOfRequirement(reqId) {
    var d = S.reqDetail[reqId];
    return d ? asArr(d.nodes) : [];
  }
  function findNode(nodeId) {
    var room = currentRoom();
    if (!room) return null;
    var nodes = nodesOfRequirement(room.requirementId);
    for (var i = 0; i < nodes.length; i++) if (nodes[i] && nodes[i].id === nodeId) return nodes[i];
    // 兜底：在任意已加载的板里找
    var keys = Object.keys(S.reqDetail);
    for (var j = 0; j < keys.length; j++) {
      var ns = asArr(S.reqDetail[keys[j]].nodes);
      for (var k = 0; k < ns.length; k++) if (ns[k] && ns[k].id === nodeId) return ns[k];
    }
    return null;
  }

  /* ------------------------------------------------------------------ *
   * 8. toast / modal
   * ------------------------------------------------------------------ */
  function toast(msg, type, ms) {
    var el = $('#toast');
    if (!el) return;
    el.textContent = msg;
    el.className = 'on' + (type === 'err' ? ' err' : '');
    clearTimeout(S.toastTimer);
    S.toastTimer = setTimeout(function () { el.className = ''; }, ms || (type === 'err' ? 4200 : 2400));
  }

  function openModal(id, ctx) {
    var m = document.getElementById(id);
    if (!m) return;
    S.modalCtx = ctx || {};
    if (id === 'newleader') {
      $('#nl-name').value = '';
      $('#nl-runtime').value = 'dsh';
      $('#nl-cwd').value = '';
      setTimeout(function () { $('#nl-name').focus(); }, 30);
    } else if (id === 'newproject') {
      $('#np-name').value = '';
      setTimeout(function () { $('#np-name').focus(); }, 30);
    } else if (id === 'newreq') {
      var sel = $('#nr-leader');
      sel.innerHTML = '<option value="">不指定</option>' + S.agents.map(function (a) {
        return '<option value="' + escAttr(a.id) + '">' + esc(a.name || a.id) + '</option>';
      }).join('');
      $('#nr-title').value = '';
      setTimeout(function () { $('#nr-title').focus(); }, 30);
    } else if (id === 'newroom') {
      var req = requirementById(S.modalCtx.reqId);
      $('#nr-topic').value = req ? (req.title || '') : '';
      $('#nr-parts').value = '';
      setTimeout(function () { $('#nr-topic').focus(); }, 30);
    }
    m.classList.add('on');
  }

  function closeModal(id) {
    var m = typeof id === 'string' ? document.getElementById(id) : id;
    if (m) m.classList.remove('on');
  }

  function closeAllModals() { $$('.modal.on').forEach(function (m) { m.classList.remove('on'); }); }

  /* ------------------------------------------------------------------ *
   * 9. 路由
   * ------------------------------------------------------------------ */
  function navigate(name, params) {
    var hash = '#' + name + (params && params.length ? '/' + params.map(encodeURIComponent).join('/') : '');
    if (location.hash === hash) { handleRoute(); return; }
    location.hash = hash;
  }

  function handleRoute() {
    var raw = String(location.hash || '').replace(/^#/, '');
    if (!raw) { raw = 'todo'; }
    var parts = raw.split('/').map(function (x) { try { return decodeURIComponent(x); } catch (e) { return x; } });
    var name = parts[0];
    if (VIEWS.indexOf(name) === -1) { name = 'todo'; parts = ['todo']; }

    S.route = {
      name: name,
      roomId: name === 'meeting' ? (parts[1] || null) : null,
      approvalId: name === 'approval' ? (parts[1] || null) : null,
      acceptId: name === 'accept' ? (parts[1] || null) : null,
      projectId: name === 'projects' ? (parts[1] || null) : null,
      reqId: name === 'projects' ? (parts[2] || null) : null
    };

    VIEWS.forEach(function (v) {
      var el = document.getElementById('v-' + v);
      if (el) el.classList.toggle('on', v === name);
    });
    $$('.rail button').forEach(function (b) { b.classList.toggle('on', b.dataset.go === name); });
    document.body.dataset.view = name;
    $('#meeting-body').classList.remove('open');
    S.meetingSig = '';

    renderAll();
    afterRoute();
  }

  function afterRoute() {
    var r = S.route;
    if (r.name === 'meeting') {
      if (!r.roomId) { navigate('todo'); return; }
      connectEvents(r.roomId);
      enterRoom(r.roomId);
    } else if (r.name === 'approval') {
      connectEvents(null);
      enterApproval(r.approvalId);
    } else if (r.name === 'accept') {
      connectEvents(null);
      renderAccept();
    } else if (r.name === 'leaders') {
      connectEvents(null);
      if (!S.loadedOnce || Date.now() - S.lastSync > 15000) syncAll();
    } else if (r.name === 'projects') {
      connectEvents(null);
      if (r.reqId) ensureRequirementDetail(r.reqId);
      if (!S.loadedOnce) syncAll();
    } else {
      connectEvents(null);
      if (!S.loadedOnce) syncAll();
    }
  }

  function renderAll() {
    try {
      var n = S.route.name;
      if (n === 'todo') renderTodo();
      else if (n === 'meeting') renderMeeting();
      else if (n === 'approval') renderApproval();
      else if (n === 'accept') renderAccept();
      else if (n === 'leaders') renderLeaders();
      else if (n === 'projects') renderProjects();
    } catch (e) {
      console.error('[render]', e);
      toast('页面渲染出错：' + e.message, 'err');
    }
  }

  /* ------------------------------------------------------------------ *
   * 10. 待办
   * ------------------------------------------------------------------ */
  function buildTodoItems() {
    var pending = Object.keys(S.approvals).map(function (k) { return S.approvals[k]; })
      .filter(function (a) { return a && a.status === 'pending'; });
    // 接管申请（kind=claim）走「人员」页顶部，不占待办；待办只放越界批准
    var pendingDecisions = pending.filter(function (a) { return !/claim|接管/i.test(String(a.kind || '')); });
    var approvalRoomIds = {};
    pendingDecisions.forEach(function (a) { if (a.roomId) approvalRoomIds[a.roomId] = true; });

    var meetings = openRooms()
      .filter(function (r) { return !approvalRoomIds[r.id]; })
      .map(function (r) { return { type: 'meeting', room: r, req: requirementOfRoom(r) }; })
      .sort(function (a, b) {
        return (Number(b.room.lastMessageAt || b.room.createdAt) || 0) - (Number(a.room.lastMessageAt || a.room.createdAt) || 0);
      });

    var approvals = pendingDecisions
      .map(function (a) { return { type: 'approval', approval: a }; })
      .sort(function (a, b) {
        return (Number(b.approval.createdAt || b.approval.ts) || 0) - (Number(a.approval.createdAt || a.approval.ts) || 0);
      });

    return meetings.concat(approvals);
  }

  function emptyBlock(title, body, hint) {
    return '<div class="empty"><b>' + esc(title) + '</b>' + body + (hint ? '<div class="hint">' + hint + '</div>' : '') + '</div>';
  }

  function renderTodo() {
    var items = buildTodoItems();
    var list = $('#todo-list');
    var sub = $('#todo-sub');
    if (!list) return;

    var leaderCount = S.agents.length;
    if (!S.online && !S.checked) {
      sub.textContent = '正在连接 hub…';
    } else if (!S.online) {
      sub.textContent = '连不上 hub';
    } else if (items.length) {
      sub.textContent = items.length + ' 件在等你';
    } else {
      sub.textContent = leaderCount ? '没有等你的' : '还没有 leader';
    }

    if (!items.length) {
      if (!S.agents.length && S.online) {
        list.innerHTML = emptyBlock('还没有 leader',
          '第一次用：去「人员」页点「新增 leader」，平台会把会话拉起来，等它认领。',
          '认领之后它会带着需求、会议、批准来找你，待办里才会长出卡片。');
      } else if (!S.online) {
        list.innerHTML = emptyBlock(S.checked ? '连不上 hub' : '正在连接 hub…',
          '页面不会白屏：hub 一回来这里会自动刷新。',
          '如果 hub 没起，在终端跑 <code>node web/mock-api.js</code> 可以先用 mock 看效果。');
      } else {
        list.innerHTML = emptyBlock('现在没有等你出手的事',
          '会议、批准、验收都会出现在这里；干活状态在「人员」页看。',
          '想去看看板？从「项目」→ 需求进去。');
      }
    } else {
      list.innerHTML = items.map(function (it) {
        return it.type === 'meeting' ? meetingCard(it) : approvalCard(it);
      }).join('');
    }
  }

  function meetingCard(item) {
    var room = item.room, req = item.req;
    var proj = req ? projectById(req.projectId) : null;
    var leader = req ? leaderOfRequirement(req) : null;
    var nodes = req ? nodesOfRequirement(req.id) : [];
    var msgs = asArr(S.msgsByRoom[room.id]);
    var last = msgs[msgs.length - 1];
    var parts = asArr(room.participants).map(function (p) { return typeof p === 'string' ? p : (p && p.name); }).filter(Boolean);
    var leaderName = leader ? leader.name : (pick(room, ['leader', 'owner'], '') || 'leader');

    var boardFact = nodes.length
      ? nodes.length + ' 个节点：' + nodes.slice(0, 4).map(function (n) { return n.title || n.id; }).join(' · ') + (nodes.length > 4 ? '…' : '')
      : (S.reqDetail[room.requirementId] ? '还没摆节点' : '正在加载画布…');
    var lastFact = last
      ? displayName(last) + '：' + truncate(last.text, 30) + (last.ts ? ' · ' + fmtTime(last.ts) : '')
      : (room.lastMessageAt ? '最近一条 · ' + fmtTime(room.lastMessageAt) : '还没人说话');

    return '' +
      '<article class="card m">' +
        '<div class="crow">' +
          '<div class="who"><span class="av lead big">' + esc(initial(leaderName)) + '</span>' +
            '<div><div class="nm">' + esc(leaderName) + '</div><div class="pj">' + esc(proj ? proj.name : (req ? req.title : '未挂项目')) + '</div></div>' +
          '</div>' +
          '<span class="kind m">会 议</span>' +
        '</div>' +
        '<h3>' + esc(room.topic || '未命名会议') + '</h3>' +
        '<div class="facts">' +
          fact('参与', parts.length ? parts.join('、') : '你') +
          fact('画布', boardFact) +
          fact('最近', lastFact) +
        '</div>' +
        '<div class="cfoot"><button class="btn primary sm" data-room="' + escAttr(room.id) + '">进入会场</button></div>' +
      '</article>';
  }

  function approvalCard(item) {
    var a = item.approval;
    var req = requirementOfApproval(a);
    var proj = req ? projectById(req.projectId) : null;
    var leader = req ? leaderOfRequirement(req) : (agentById(a.leaderId) || null);
    var room = a.roomId ? roomById(a.roomId) : null;
    var leaderName = leader ? leader.name : 'leader';
    return '' +
      '<article class="card a">' +
        '<div class="crow">' +
          '<div class="who"><span class="av lead big">' + esc(initial(leaderName)) + '</span>' +
            '<div><div class="nm">' + esc(leaderName) + '</div><div class="pj">' + esc(proj ? proj.name : (room ? room.topic : '未关联项目')) + '</div></div>' +
          '</div>' +
          '<span class="kind a">批 准</span>' +
        '</div>' +
        '<h3>' + esc(a.title || '一条待批的事') + '</h3>' +
        '<div class="facts">' +
          fact('类型', approvalKindLabel(a.kind)) +
          fact('说明', a.detail || '—') +
          (room ? fact('在哪', room.topic || room.id) : '') +
        '</div>' +
        '<div class="cfoot"><button class="btn primary sm" data-approval="' + escAttr(a.id) + '">去批</button></div>' +
      '</article>';
  }

  function fact(k, v) {
    return '<div class="fact"><span class="k">' + esc(k) + '</span><span class="v">' + esc(v == null ? '—' : v) + '</span></div>';
  }

  function approvalKindLabel(kind) {
    var k = String(kind || '').toLowerCase();
    if (k === 'claim') return '接管申请';
    if (k === 'boundary') return '越界申请';
    return kind || '批准';
  }

  /* ------------------------------------------------------------------ *
   * 11. 消息渲染（会议 / 批准共用）
   * ------------------------------------------------------------------ */
  function roleFlags(m) {
    var role = String((m && m.role) || '').toLowerCase();
    var from = String((m && m.from) || '');
    var isYou = ['you', 'user', 'me', 'human', 'owner'].indexOf(role) !== -1 || from === '你' || from === '我';
    var isLead = !isYou && (['leader', 'lead'].indexOf(role) !== -1 || /leader/i.test(from));
    return { isYou: isYou, isLead: isLead };
  }
  function displayName(m) {
    if (!m) return '某人';
    var f = roleFlags(m);
    if (f.isYou) return '你';
    return m.from || (f.isLead ? 'leader' : '某人');
  }
  function textHtml(text) {
    var safe = esc(text);
    return safe.replace(/@([^\s@，。！？、,.!?：:；;]+)/g, '<span class="at">@$1</span>');
  }
  function msgHtml(m) {
    var f = roleFlags(m);
    var name = displayName(m);
    var avCls = f.isYou ? 'you' : f.isLead ? 'lead' : memberClass(name);
    var avText = f.isYou ? '你' : initial(name);
    var node = m.focusNodeId ? findNode(m.focusNodeId) : null;
    var jump = m.focusNodeId
      ? '<button class="jump' + (node ? '' : ' miss') + '" data-focus="' + escAttr(m.focusNodeId) + '">↗ ' + esc(node ? (node.title || node.id) : '画布节点') + '</button>'
      : '';
    return '' +
      '<div class="msg" data-mid="' + escAttr(messageKey(m)) + '">' +
        '<span class="av ' + avCls + '">' + esc(avText) + '</span>' +
        '<div class="b">' +
          '<div class="mh"><b>' + esc(name) + '</b><time>' + esc(fmtTime(m.ts)) + '</time></div>' +
          '<div class="txt">' + textHtml(m.text) + '</div>' +
          jump +
        '</div>' +
      '</div>';
  }

  function appendMessageToStream(m) {
    var stream = $('#stream');
    if (!stream) return;
    var mid = messageKey(m);
    var existing = stream.querySelector('[data-mid="' + cssEscape(mid) + '"]');
    if (existing) return;
    var nearBottom = stream.scrollHeight - stream.scrollTop - stream.clientHeight < 120;
    var prevEmpty = stream.querySelector('.empty');
    if (prevEmpty) prevEmpty.remove();
    stream.insertAdjacentHTML('beforeend', msgHtml(m));
    if (nearBottom) stream.scrollTop = stream.scrollHeight;
  }

  function cssEscape(s) {
    if (window.CSS && CSS.escape) return CSS.escape(s);
    return String(s).replace(/["\\]/g, '\\$&');
  }

  function renderStream(streamEl, roomId, emptyTitle, emptyBody) {
    var msgs = asArr(S.msgsByRoom[roomId]);
    if (!msgs.length) {
      streamEl.innerHTML = '<div class="empty" style="margin:2px 0"><b>' + esc(emptyTitle || '还没有人说话') + '</b>' + esc(emptyBody || '发一句，房间里的会话会收到。') + '</div>';
      return;
    }
    streamEl.innerHTML = msgs.map(msgHtml).join('');
    streamEl.scrollTop = streamEl.scrollHeight;
  }

  /* ------------------------------------------------------------------ *
   * 12. 会议（对话 + 无限画布）
   * ------------------------------------------------------------------ */
  function enterRoom(roomId, silent) {
    if (!roomId) { navigate('todo'); return; }
    if (S.loadingRoom === roomId) return;
    S.loadingRoom = roomId;
    // 房间本身或它的历史消息没拉过 → 拉一次房间详情（含 messages）
    var needDetail = !S.rooms[roomId] || !Array.isArray(S.msgsByRoom[roomId]);

    var loaded = Promise.resolve();
    if (needDetail) {
      loaded = api('GET', '/api/rooms/' + encodeURIComponent(roomId))
        .then(function (r) { absorbRoomDetail(r); })
        .catch(function (e) {
          if (!silent && !S.rooms[roomId]) toast('加载房间失败：' + e.message, 'err');
        });
    }

    loaded.then(function () {
      if (S.route.name !== 'meeting' || S.route.roomId !== roomId) return;
      var room = roomById(roomId);
      renderMeeting();
      connectEvents(roomId);
      if (room && room.requirementId) {
        return loadRequirementDetail(room.requirementId).then(function () {
          if (S.route.name !== 'meeting' || S.route.roomId !== roomId) return;
          // silent=true 是 SSE 重连触发的重进：不再 fit，免得把用户拖走的画布拽回来
          renderBoard(silent ? {} : { fit: true });
        });
      }
    }).finally(function () {
      if (S.loadingRoom === roomId) S.loadingRoom = null;
    });
  }

  function renderMeetingMeta() {
    var room = currentRoom();
    var titleEl = $('#meeting-title');
    var subEl = $('#meeting-sub');
    var closeBtn = $('#close-meeting');
    var say = $('#say');
    if (!titleEl || !subEl) return;
    if (!room) {
      titleEl.textContent = '会议';
      subEl.textContent = S.online ? '房间不存在或还没加载' : '连不上 hub';
      if (closeBtn) closeBtn.disabled = true;
      return;
    }
    titleEl.textContent = room.topic || '未命名会议';
    var req = requirementOfRoom(room);
    var proj = req ? projectById(req.projectId) : null;
    var leader = req ? leaderOfRequirement(req) : null;
    var parts = asArr(room.participants).map(function (p) { return typeof p === 'string' ? p : (p && p.name); }).filter(Boolean);
    var bits = [];
    if (proj && proj.name) bits.push(proj.name);
    if (leader && leader.name) bits.push(shortName(leader.name));
    // 参与人里去掉「你」和 leader 本人（他们已经单独出现过），避免标题重复
    var others = parts.filter(function (p) {
      return p && p !== '你' && p !== '我' && (!leader || p !== leader.name);
    });
    if (others.length) bits.push(others.join('、'));
    subEl.textContent = bits.join(' · ');
    var closed = room.status === 'closed';
    if (closeBtn) {
      closeBtn.disabled = closed;
      closeBtn.textContent = closed ? '已结束' : '结束会议';
    }
    if (say) {
      say.disabled = closed;
      say.placeholder = closed ? '这场会已经结束了' : '说你的判断，@某人 让他补充……';
    }
    var send = $('#say-send');
    if (send) send.disabled = closed;
  }

  function renderMeeting() {
    renderMeetingMeta();
    var room = currentRoom();
    var stream = $('#stream');
    if (!stream) return;
    if (!room) {
      stream.innerHTML = '<div class="empty" style="margin:2px 0"><b>房间还没加载出来</b>' +
        (S.online ? '等一下，或者回待办重新进。' : 'hub 连不上，显示不了房间内容。') + '</div>';
      return;
    }
    var msgs = asArr(S.msgsByRoom[room.id]);
    var sig = room.id + '|' + msgs.length + '|' + msgs.map(function (m) { return m.id || messageKey(m); }).join(',') + '|' + room.status;
    if (sig !== S.meetingSig) {
      S.meetingSig = sig;
      renderStream(stream, room.id, '还没人说话', '这会还没开始聊。发一句，房间里的会话会收到。');
    }
    renderBoard();
  }

  /* ---------- 画布 ---------- */
  var cv = null, world = null;
  var cam = { x: -40, y: -40, z: 1 };
  var camRaf = null;

  function boardAvailable() { return !!(cv && world); }

  function applyCam() {
    if (!boardAvailable()) return;
    world.style.transform = 'translate(' + cam.x + 'px,' + cam.y + 'px) scale(' + cam.z + ')';
    var z = $('#zoom');
    if (z) z.textContent = Math.round(cam.z * 100) + '%';
  }

  function animateCam(from, to) {
    if (camRaf) cancelAnimationFrame(camRaf);
    var t0 = performance.now(), d = 420;
    (function step(t) {
      var k = Math.min(1, (t - t0) / d);
      var e = 1 - Math.pow(1 - k, 3);
      cam = { x: from.x + (to.x - from.x) * e, y: from.y + (to.y - from.y) * e, z: from.z + (to.z - from.z) * e };
      applyCam();
      if (k < 1) camRaf = requestAnimationFrame(step);
    })(t0);
  }

  function centerOn(nodeId, z) {
    if (!boardAvailable()) return;
    var el = document.getElementById('node-' + nodeId);
    if (!el) return;
    var r = el.getBoundingClientRect();
    var cr = cv.getBoundingClientRect();
    var wantZ = z || Math.max(cam.z, 0.9);
    var wx = (r.left - cr.left - cam.x) / cam.z + r.width / (2 * cam.z);
    var wy = (r.top - cr.top - cam.y) / cam.z + r.height / (2 * cam.z);
    animateCam({ x: cam.x, y: cam.y, z: cam.z }, { x: cr.width / 2 - wx * wantZ, y: cr.height / 2 - wy * wantZ, z: wantZ });
    flashNode(nodeId);
  }

  function flashNode(nodeId) {
    var el = document.getElementById('node-' + nodeId);
    if (!el) return;
    el.classList.remove('flash');
    void el.offsetWidth;
    el.classList.add('flash');
    setTimeout(function () { el.classList.remove('flash'); }, 1100);
  }

  function fitNow(animateIt) {
    if (!boardAvailable()) return;
    var nodes = Array.prototype.slice.call(world.children).filter(function (n) { return n.classList && n.classList.contains('node'); });
    if (!nodes.length) { applyCam(); return; }
    var x1 = 1e9, y1 = 1e9, x2 = -1e9, y2 = -1e9;
    nodes.forEach(function (n) {
      var l = parseFloat(n.style.left) || 0, t = parseFloat(n.style.top) || 0;
      x1 = Math.min(x1, l); y1 = Math.min(y1, t);
      x2 = Math.max(x2, l + n.offsetWidth); y2 = Math.max(y2, t + n.offsetHeight);
    });
    var cr = cv.getBoundingClientRect();
    if (!cr.width || !cr.height) return;
    var pad = 34;
    var z = Math.min((cr.width - pad * 2) / Math.max(1, x2 - x1), (cr.height - pad * 2 - 40) / Math.max(1, y2 - y1), 1.1);
    z = Math.max(0.32, Math.min(2, z));
    var nx = pad - x1 * z + (cr.width - pad * 2 - (x2 - x1) * z) / 2;
    var ny = pad - y1 * z + (cr.height - pad * 2 - 40 - (y2 - y1) * z) / 2;
    if (animateIt === false) { cam = { x: nx, y: ny, z: z }; applyCam(); }
    else animateCam({ x: cam.x, y: cam.y, z: cam.z }, { x: nx, y: ny, z: z });
  }

  function handleFocusNode(nodeId) {
    if (!nodeId) return;
    if (centerOnIfPossible(nodeId)) return;
    ensureBoard().then(function () {
      if (!centerOnIfPossible(nodeId)) {
        // 画布上确实没有这个节点：不打断对话
        console.info('[focusNode] 画布上找不到节点', nodeId);
      }
    });
  }
  function centerOnIfPossible(nodeId) {
    if (document.getElementById('node-' + nodeId)) { centerOn(nodeId); return true; }
    return false;
  }
  function ensureBoard() {
    var room = currentRoom();
    if (!room) return Promise.resolve();
    return loadRequirementDetail(room.requirementId).then(function () {
      if (S.route.name === 'meeting' && S.route.roomId === room.id) renderBoard();
    });
  }

  var KIND_TAGS = {
    '问题': '问题', 'question': '问题', 'issue': '问题',
    '立场': '立场', 'position': '立场', 'view': '立场',
    '证据': '证据', 'evidence': '证据', 'proof': '证据',
    '收敛': '收敛', '结论': '结论', 'decision': '结论', 'conclusion': '结论',
    '笔记': '笔记', 'note': '笔记', 'task': '任务', '任务': '任务'
  };
  function kindTag(kind) {
    if (!kind) return '节点';
    return KIND_TAGS[String(kind)] || KIND_TAGS[String(kind).toLowerCase()] || String(kind);
  }
  function kindCls(kind) {
    var k = String(kind || '').toLowerCase();
    if (/问题|question|issue/.test(k)) return 'c1';
    if (/收敛|结论|decision|conclusion/.test(k)) return 'c2';
    return '';
  }
  function bodyHtml(body) {
    var raw = String(body == null ? '' : body);
    if (raw.indexOf('```') !== -1) {
      return raw.split('```').map(function (part, i) {
        if (i % 2 === 1) return '<pre>' + esc(part.replace(/^\n+/, '').replace(/\s+$/, '')) + '</pre>';
        var t = part.trim();
        return t ? '<p>' + esc(t) + '</p>' : '';
      }).join('');
    }
    var trimmed = raw.trim();
    return trimmed ? '<p>' + esc(trimmed) + '</p>' : '';
  }
  function nodeHtml(n) {
    var x = Number(n.x);
    var y = Number(n.y);
    var w = Number(n.w);
    if (!isFinite(x)) x = 0;
    if (!isFinite(y)) y = 0;
    if (!isFinite(w) || w <= 0) w = 280;
    return '<div class="node ' + kindCls(n.kind) + '" id="node-' + escAttr(n.id) + '" ' +
      'style="left:' + x + 'px;top:' + y + 'px;width:' + w + 'px">' +
      '<div class="tag">' + esc(kindTag(n.kind)) + '</div>' +
      '<h4>' + esc(n.title || '未命名节点') + '</h4>' +
      bodyHtml(n.body) +
      '</div>';
  }

  function renderBoard(opts) {
    opts = opts || {};
    if (!boardAvailable()) return;
    var room = currentRoom();
    var reqId = room ? room.requirementId : (S.route.reqId || null);
    var nodes = reqId ? nodesOfRequirement(reqId) : [];
    var sig = String(reqId) + '|' + (S.reqDetail[reqId] ? 'loaded' : 'loading') + '|' +
      nodes.map(function (n) { return [n.id, n.x, n.y, n.w, n.kind, n.title, n.body].join(','); }).join(';');
    var needRender = !!opts.force || sig !== S.boardSig;
    S.boardSig = sig;

    if (needRender) {
      var oldEmpty = $('#board-empty');
      if (oldEmpty) oldEmpty.remove();
      world.innerHTML = nodes.map(nodeHtml).join('');
      if (!nodes.length) {
        var msg = !room ? (S.online ? '房间还没加载出来' : '连不上 hub') : (S.reqDetail[reqId] ? '这块板还是空的' : '正在加载画布…');
        var hint = S.reqDetail[reqId] ? '会前它应该先把要讲的东西摆上来。' : '';
        var d = document.createElement('div');
        d.id = 'board-empty';
        d.className = 'empty';
        d.style.cssText = 'position:absolute;left:24px;top:24px;width:300px;background:#fff';
        d.innerHTML = '<b>' + esc(msg) + '</b>' + (hint ? esc(hint) : '');
        cv.appendChild(d);
      }
    }
    if (opts.fit) {
      // 同步 fit 一次（节点已插入，offsetWidth 可读），再补一帧兜布局
      fitNow(false);
      requestAnimationFrame(function () { fitNow(false); });
    }
  }

  /* ---------- 会议：发消息 / 结束会议 ---------- */
  function sendRoomMessage(roomId, text, afterAppend) {
    return api('POST', '/api/rooms/' + encodeURIComponent(roomId) + '/messages', {
      from: '你', role: 'you', text: text, focusNodeId: null
    }).then(function (m) {
      if (m && typeof m === 'object') {
        var added = absorbMessage(m, roomId);
        if (added && afterAppend) afterAppend(m);
      }
      return m;
    });
  }

  function sendMeetingMessage() {
    var say = $('#say');
    var btn = $('#say-send');
    if (!say) return;
    var text = say.value.trim();
    if (!text || S.sending) return;
    var room = currentRoom();
    if (!room) { toast('房间还没加载出来', 'err'); return; }
    if (room.status === 'closed') { toast('这场会已经结束了', 'err'); return; }
    S.sending = true;
    if (btn) btn.disabled = true;
    sendRoomMessage(room.id, text, function (m) {
      if (S.route.name === 'meeting' && S.route.roomId === room.id) appendMessageToStream(m);
    }).then(function () {
      say.value = '';
    }).catch(function (e) {
      toast('发送失败：' + e.message, 'err');
    }).finally(function () {
      S.sending = false;
      if (btn) btn.disabled = false;
      say.focus();
    });
  }

  function openCloseModal() {
    var room = currentRoom();
    if (!room) { toast('房间还没加载出来', 'err'); return; }
    if (room.status === 'closed') { toast('这场会已经结束了'); return; }
    ensureBoard().then(function () {
      var nodes = nodesOfRequirement(room.requirementId);
      var items = nodes.map(function (n) {
        var body = String(n.body || '').replace(/\s+/g, ' ').trim();
        return (n.title || '') + (body ? '：' + truncate(body, 110) : '');
      });
      if (!items.length) items = [''];
      $('#close-list').innerHTML = items.map(function (t) {
        return '<label class="krow"><input type="checkbox" checked />' +
          '<input type="text" value="' + escAttr(t) + '" placeholder="打算补进项目知识的一条…" />' +
          '</label>';
      }).join('') + '<div class="hint" style="font-size:11px;color:var(--faint)">勾掉的不写；可以直接改。条目全部来自这块板的节点。</div>';
      openModal('modal');
      $('#modal-ok').disabled = false;
      $('#modal-ok').textContent = '确认，写进去';
    });
  }

  function submitCloseMeeting() {
    var room = currentRoom();
    if (!room) return;
    var btn = $('#modal-ok');
    var items = $$('#close-list .krow').filter(function (row) {
      var cb = row.querySelector('input[type=checkbox]');
      return !cb || cb.checked;
    }).map(function (row) {
      var input = row.querySelector('input[type=text]');
      return input ? input.value.trim() : '';
    }).filter(Boolean);

    if (btn) { btn.disabled = true; btn.textContent = '写进去…'; }
    api('POST', '/api/rooms/' + encodeURIComponent(room.id) + '/close', { knowledgeItems: items })
      .then(function () {
        S.rooms[room.id] = Object.assign({}, S.rooms[room.id], { status: 'closed', knowledgeItems: items });
        saveCache();
        closeModal('modal');
        toast('已写入项目知识，这场会结束');
        navigate('todo');
        syncAll();
      })
      .catch(function (e) {
        toast('结束会议失败：' + e.message, 'err');
      })
      .finally(function () {
        if (btn) { btn.disabled = false; btn.textContent = '确认，写进去'; }
      });
  }

  /* ------------------------------------------------------------------ *
   * 13. 批准
   * ------------------------------------------------------------------ */
  function enterApproval(id) {
    var a = id ? S.approvals[id] : null;
    if (!a && id) {
      optionalApi('/api/approvals/' + encodeURIComponent(id)).then(function (fresh) {
        if (fresh && fresh.id) {
          S.approvals[fresh.id] = Object.assign({}, S.approvals[fresh.id] || {}, fresh);
          if (S.route.name === 'approval' && S.route.approvalId === id) enterApproval(id);
        }
      }).catch(function () {});
    }
    var ap = S.approvals[id];
    // 房间对象可能已经从列表里有了，但历史消息还没拉过 → 只判断消息是否已加载
    if (ap && ap.roomId && !Array.isArray(S.msgsByRoom[ap.roomId])) {
      api('GET', '/api/rooms/' + encodeURIComponent(ap.roomId)).then(function (r) {
        absorbRoomDetail(r);
        if (S.route.name === 'approval' && S.route.approvalId === id) renderApproval();
      }).catch(function () {});
    }
    renderApproval();
  }

  function renderApproval() {
    var id = S.route.approvalId;
    var a = id ? S.approvals[id] : null;
    var titleEl = $('#approval-title');
    var subEl = $('#approval-sub');
    var stream = $('#approval-stream');
    var actions = $('#approval-actions');
    var say = $('#approval-say');
    var send = $('#approval-send');
    if (!titleEl || !stream) return;

    if (!a) {
      titleEl.textContent = '批准';
      subEl.textContent = S.online ? '找不到这条批准' : '连不上 hub';
      stream.innerHTML = emptyBlock('找不到这条批准', '它可能已经被处理，或者链接不对。', '回待办看看还有什么在等你。');
      actions.innerHTML = '<button class="btn ghost sm" data-go="todo">回待办</button>';
      if (say) say.disabled = true;
      if (send) send.disabled = true;
      return;
    }

    var req = requirementOfApproval(a);
    var proj = req ? projectById(req.projectId) : null;
    var leader = req ? leaderOfRequirement(req) : agentById(a.leaderId);
    var subBits = [];
    if (proj && proj.name) subBits.push(proj.name);
    subBits.push(a.leaderId && agentById(a.leaderId) ? agentById(a.leaderId).name : (leader ? leader.name : 'leader'));
    subBits.push(approvalKindLabel(a.kind));
    titleEl.textContent = a.title || '一条待批的事';
    subEl.textContent = subBits.join(' · ');

    var room = a.roomId ? roomById(a.roomId) : null;
    var msgs = a.roomId ? asArr(S.msgsByRoom[a.roomId]) : [];
    if (msgs.length) {
      stream.innerHTML = msgs.map(msgHtml).join('');
      stream.scrollTop = stream.scrollHeight;
    } else {
      stream.innerHTML = '<div class="empty" style="margin:2px 0"><b>这条批准没有关联对话</b>' +
        esc(a.detail || '背景写在详情里，你可以直接批，或者让它补充。') + '</div>';
    }

    var canTalk = !!a.roomId && a.status === 'pending';
    if (say) { say.disabled = !canTalk; say.placeholder = canTalk ? '回一句，或者直接批……' : (a.roomId ? '这条批准已经处理过了' : '这条批准没有关联对话'); }
    if (send) send.disabled = !canTalk;

    if (a.status === 'pending') {
      actions.innerHTML = '' +
        '<button class="btn primary" id="approve-ok">批准</button>' +
        '<button class="btn ghost" id="approve-no">不批</button>' +
        '<span class="note">批了它才动手；不批它会把理由记下来</span>';
    } else {
      var label = a.status === 'granted' ? '已批准' : a.status === 'denied' ? '已拒绝' : String(a.status);
      actions.innerHTML = '<span class="note">' + esc(label) + ' · 这条批准已经处理过了</span>' +
        '<button class="btn ghost sm" data-go="todo">回待办</button>';
    }
  }

  function sendApprovalMessage() {
    var a = S.approvals[S.route.approvalId];
    var say = $('#approval-say');
    if (!a || !a.roomId || !say) return;
    var text = say.value.trim();
    if (!text || S.sending) return;
    S.sending = true;
    var btn = $('#approval-send');
    if (btn) btn.disabled = true;
    sendRoomMessage(a.roomId, text).then(function () {
      say.value = '';
      renderApproval();
    }).catch(function (e) {
      toast('发送失败：' + e.message, 'err');
    }).finally(function () {
      S.sending = false;
      if (btn) btn.disabled = false;
    });
  }

  function decideApproval(id, granted) {
    if (S.deciding) return;
    var a = S.approvals[id];
    if (!a) return;
    S.deciding = true;
    $$('#approval-actions button, #leaders-body button').forEach(function (b) { b.disabled = true; });
    api('POST', '/api/approvals/' + encodeURIComponent(id), { granted: !!granted })
      .then(function () {
        S.approvals[id] = Object.assign({}, S.approvals[id], { status: granted ? 'granted' : 'denied' });
        saveCache();
        toast(granted ? '已批准' : '已拒绝');
        if (S.route.name === 'approval') renderApproval();
        renderTodo();
        renderLeaders();
        if (S.route.name === 'approval') setTimeout(function () { navigate('todo'); }, 500);
      })
      .catch(function (e) {
        toast((granted ? '批准' : '拒绝') + '失败：' + e.message, 'err');
      })
      .finally(function () {
        S.deciding = false;
        $$('#approval-actions button, #leaders-body button').forEach(function (b) { b.disabled = false; });
      });
  }

  /* ------------------------------------------------------------------ *
   * 14. 验收（v0.1 契约里还没有验收对象：保留视图，空态，不造假数据）
   * ------------------------------------------------------------------ */
  function enterAccept(id) { renderAccept(); }

  function renderAccept() {
    var titleEl = $('#accept-title');
    var subEl = $('#accept-sub');
    var report = $('#accept-report');
    var actions = $('#accept-actions');
    var chat = $('#accept-chat');
    if (!report) return;
    var id = S.route.acceptId;
    var list = asArr(S.acceptances);
    var a = (id && list.filter(function (x) { return x && x.id === id; })[0]) || list[0];

    if (!a) {
      titleEl.textContent = '验收';
      subEl.textContent = 'v0.1 还没有验收对象';
      report.innerHTML = emptyBlock('还没有待验收的交付',
        '验收是「会议 / 批准」之外的第三类待办：一条需求做完了，leader 把报告推到你面前。',
        'docs/api.md 的 v0.1 契约里还没有 acceptance 对象，所以这里先保持空态——视图和布局按原型留好了，接口一落地就能直接长出来。');
      actions.innerHTML = '<span class="note">接口未定，先只看报告</span>';
      if (chat) chat.innerHTML = '<div class="empty" style="margin:2px 0"><b>没有对话</b>验收的讨论要等这个对象落地。</div>';
      return;
    }

    var reqTitle = a.requirementTitle || (requirementById(a.requirementId) || {}).title || '';
    titleEl.textContent = a.title || '验收报告';
    subEl.textContent = [reqTitle, a.date ? fmtDate(a.date) : fmtDate(a.createdAt)].filter(Boolean).join(' · ');
    report.innerHTML = '' +
      '<h2 style="font-size:17px;font-weight:650;letter-spacing:-.01em">' + esc(a.title || '验收报告') + '</h2>' +
      '<div style="font-size:11.5px;color:var(--faint);margin:4px 0 18px">' + esc([reqTitle, fmtDate(a.createdAt)].filter(Boolean).join(' · ')) + '</div>' +
      '<div style="font-size:13px;line-height:22px;color:#2b3038;white-space:pre-wrap">' + esc(a.body || a.report || '（报告正文为空）') + '</div>';
    actions.innerHTML = '<span class="note">接口未定，先只看报告</span>';
    if (chat) chat.innerHTML = '<div class="empty" style="margin:2px 0"><b>没有对话</b>验收的讨论要等这个对象落地。</div>';
  }

  /* ------------------------------------------------------------------ *
   * 15. 人员
   * ------------------------------------------------------------------ */
  function pendingClaims() {
    return Object.keys(S.approvals).map(function (k) { return S.approvals[k]; }).filter(function (a) {
      return a && a.status === 'pending' && /claim|接管/i.test(String(a.kind || ''));
    });
  }

  function claimBlock(a) {
    var room = a.roomId ? roomById(a.roomId) : null;
    var facts = [];
    facts.push(fact('类型', approvalKindLabel(a.kind)));
    if (a.detail) facts.push(fact('为什么', a.detail));
    if (room) facts.push(fact('关联', room.topic || room.id));
    var fromBits = [];
    if (a.from) fromBits.push(a.from);
    if (a.cwd && String(a.from || '').indexOf(a.cwd) === -1) fromBits.push(a.cwd);
    if (fromBits.length) facts.push(fact('从哪来', fromBits.join(' · ')));
    return '' +
      '<div class="claim" data-claim="' + escAttr(a.id) + '">' +
        '<h3>有个会话申请接管' + (a.title ? '「' + esc(a.title) + '」' : '') + '</h3>' +
        '<div class="facts">' + facts.join('') + '</div>' +
        '<div class="acts">' +
          '<button class="btn ghost sm" data-decide="deny" data-approval-id="' + escAttr(a.id) + '">拒绝</button>' +
          '<button class="btn primary sm" data-decide="grant" data-approval-id="' + escAttr(a.id) + '">确认接管</button>' +
        '</div>' +
      '</div>';
  }

  function agentRow(a, req) {
    var room = req ? openRoomForRequirement(req.id) : null;
    var proj = req ? projectById(req.projectId) : null;
    var status = String(a.status || '').toLowerCase();
    var offline = status === 'offline';
    var where = offline ? '会话断了，等你重连'
      : room ? '在开会 · ' + (room.topic || '未命名会议')
        : status === 'running' ? '在干活' : '空闲';
    var line2 = [req ? (req.title || '') : '', req ? (proj ? proj.name : '') : ''].filter(Boolean).join(' · ');
    var line3 = [a.runtime, a.cwd].filter(Boolean).join(' · ');
    var dotCls = offline ? '' : room || status === 'running' ? 'busy' : 'on';
    var statTxt = offline ? '离线' : room ? '会议中' : status === 'running' ? '在线' : '空闲';
    return '' +
      '<div class="lrow"' + (offline ? ' style="opacity:.62"' : '') + '>' +
        '<span class="av lead big">' + esc(initial(a.name || a.id)) + '</span>' +
        '<div class="lm"><div class="n">' + esc(a.name || a.id) + '</div>' +
          '<div class="d">' + esc(where) + '</div>' +
          '<div class="p">' + esc(line2 || line3 || '—') + '</div>' +
        '</div>' +
        '<div class="stat"><span class="dot ' + dotCls + '"></span>' + esc(statTxt) + '</div>' +
      '</div>';
  }

  function renderLeaders() {
    var body = $('#leaders-body');
    if (!body) return;
    var claims = pendingClaims();
    var agents = S.agents;
    var online = agents.filter(function (a) { return String(a.status || '').toLowerCase() !== 'offline'; });
    var offline = agents.filter(function (a) { return String(a.status || '').toLowerCase() === 'offline'; });
    var sub = $('#leaders-sub');
    if (sub) sub.textContent = S.agents.length ? (online.length + ' 个在，' + offline.length + ' 个不在') : (S.online ? '还没有 leader' : '连不上 hub');

    if (!agents.length) {
      body.innerHTML = (claims.map(claimBlock).join('')) + emptyBlock(S.online ? '还没有 leader' : '连不上 hub',
        S.online ? '点右上角「新增 leader」，选个运行时、给它一个名字，平台会把会话拉起来等它认领。'
          : '页面保留上一次的数据；hub 回来这里会自动刷新。',
        S.online ? '认领批准会出现在这个页面的顶部。' : '');
      return;
    }

    var html = claims.map(claimBlock).join('');

    var byId = {};
    agents.forEach(function (a) { byId[a.id] = a; });
    function reqOfAgent(a) {
      var all = allRequirements();
      for (var i = 0; i < all.length; i++) if (all[i] && all[i].leaderId === a.id) return all[i];
      return null;
    }

    html += '<div class="sect">在的</div>';
    if (!online.length) html += '<div class="empty" style="margin-bottom:10px"><b>没有在线的</b>会话都断了，等你重连。</div>';
    online.forEach(function (a) { html += agentRow(a, reqOfAgent(a)); });

    html += '<div class="sect">不在的</div>';
    if (!offline.length) html += '<div class="empty"><b>都在</b>没有掉线的会话。</div>';
    offline.forEach(function (a) { html += agentRow(a, reqOfAgent(a)); });

    body.innerHTML = html;
  }

  /* ------------------------------------------------------------------ *
   * 16. 项目
   * ------------------------------------------------------------------ */
  function renderProjects() {
    var body = $('#p-body');
    if (!body) return;
    var title = $('#p-title'), sub = $('#p-sub'), actions = $('#p-actions');
    var pid = S.route.projectId, rid = S.route.reqId;

    if (!pid) {
      title.textContent = '项目';
      sub.textContent = S.projects.length ? S.projects.length + ' 个项目，一直在长' : (S.online ? '还没有项目' : '连不上 hub');
      actions.innerHTML = '<button class="btn ghost sm" data-open="newproject">新建项目</button>';
      if (!S.projects.length) {
        body.innerHTML = emptyBlock(S.online ? '还没有项目' : '连不上 hub',
          S.online ? '项目只有你能建。建一个，再让 leader 往上挂需求。' : '页面保留上一次的数据；hub 回来这里会自动刷新。',
          S.online ? '' : '如果 hub 没起，先 <code>node web/mock-api.js</code> 看效果。');
        return;
      }
      body.innerHTML = S.projects.map(function (p) {
        var reqs = asArr(S.reqByProject[p.id]);
        var leaders = {};
        reqs.forEach(function (r) { if (r && r.leaderId) leaders[r.leaderId] = true; });
        var names = Object.keys(leaders).map(function (id) { var a = agentById(id); return a ? a.name : id; });
        return '<div class="prow" data-proj="' + escAttr(p.id) + '">' +
          '<div class="pn"><b>' + esc(p.name || p.id) + '</b><span>' + reqs.length + ' 条需求' + (names.length ? ' · ' + esc(names.join('、')) : '') + '</span></div>' +
          '<span class="chev">›</span></div>';
      }).join('');
      return;
    }

    var project = projectById(pid);
    if (!project) {
      title.textContent = '项目';
      sub.textContent = S.online ? '找不到这个项目' : '连不上 hub';
      actions.innerHTML = '<button class="btn ghost sm" data-go="projects">回项目</button>';
      body.innerHTML = emptyBlock('找不到这个项目', '它可能被删了，或者链接不对。');
      return;
    }
    var reqs = asArr(S.reqByProject[pid]);

    if (!rid) {
      title.textContent = project.name || pid;
      sub.textContent = reqs.length + ' 条需求';
      actions.innerHTML = '<button class="btn ghost sm" data-open="newreq" data-pid="' + escAttr(pid) + '">新建需求</button>';
      body.innerHTML = '<div class="crumb"><b>项目</b><span>/</span>' + esc(project.name || pid) + '</div>' +
        (reqs.length ? reqs.map(function (r) {
          var leader = agentById(r.leaderId);
          var status = r.status === 'closed' ? '已关闭' : '开着';
          return '<div class="prow" data-proj="' + escAttr(pid) + '" data-req="' + escAttr(r.id) + '">' +
            '<div class="pn"><b>' + esc(r.title || r.id) + '</b><span>' + esc([status, leader ? leader.name : '未挂 leader'].join(' · ')) + '</span></div>' +
            '<span class="pill">' + esc(status) + '</span><span class="chev">›</span></div>';
        }).join('') : emptyBlock('这个项目还没有需求', '需求是你跟 leader 聊出来的；聊到它觉得够了就开一条。'));
      return;
    }

    var detail = S.reqDetail[rid];
    var req = (detail && detail.id) ? detail : requirementById(rid) || { id: rid, title: rid };
    title.textContent = req.title || rid;
    var leader = agentById(req.leaderId);
    sub.textContent = [project.name, req.status === 'closed' ? '已关闭' : '开着', leader ? leader.name : ''].filter(Boolean).join(' · ');
    actions.innerHTML = '<button class="btn primary sm" data-open="newroom" data-pid="' + escAttr(pid) + '" data-reqid="' + escAttr(rid) + '">开一场会</button>';
    var nodes = asArr(req.nodes);
    body.innerHTML = '<div class="crumb"><b>项目</b><span>/</span><span style="color:var(--faint);margin:0">' + esc(project.name || pid) + '</span><span>/</span><b>' + esc(req.title || rid) + '</b></div>' +
      (nodes.length ? nodes.map(function (n) {
        return '<div class="prow sub2" style="cursor:default">' +
          '<div class="pn"><b style="font-weight:500">' + esc(n.title || n.id) + '</b>' +
            (n.body ? '<span>' + esc(truncate(n.body, 60)) + '</span>' : '') + '</div>' +
          '<span class="todo">' + esc(kindTag(n.kind)) + '</span></div>';
      }).join('') : '<div class="empty"><b>' + (detail ? '这块板还没有节点' : (S.online ? '正在加载画布…' : '连不上 hub，画布加载不了')) + '</b>' + (detail ? '会前它会把要讲的东西摆到板上。' : '') + '</div>');
  }

  /* ------------------------------------------------------------------ *
   * 17. 写操作：新建项目 / 需求 / 房间 / leader
   * ------------------------------------------------------------------ */
  function createProject() {
    var name = $('#np-name').value.trim();
    if (!name) { toast('给项目起个名字', 'err'); return; }
    var btn = $('#np-ok');
    if (btn) btn.disabled = true;
    api('POST', '/api/projects', { name: name }).then(function (p) {
      if (p && p.id) S.projects.push(p);
      S.reqByProject[(p && p.id) || ''] = S.reqByProject[(p && p.id) || ''] || [];
      saveCache();
      closeModal('newproject');
      toast('项目已建');
      renderProjects();
    }).catch(function (e) { toast('建项目失败：' + e.message, 'err'); })
      .finally(function () { if (btn) btn.disabled = false; });
  }

  function createRequirement() {
    var title = $('#nr-title').value.trim();
    var leaderId = $('#nr-leader').value;
    var pid = S.modalCtx.projectId || S.route.projectId;
    if (!title) { toast('给需求起个标题', 'err'); return; }
    if (!pid) { toast('先选一个项目', 'err'); return; }
    var btn = $('#nr-ok');
    if (btn) btn.disabled = true;
    api('POST', '/api/projects/' + encodeURIComponent(pid) + '/requirements', { title: title })
      .then(function (r) {
        if (r && r.id) {
          if (!S.reqByProject[pid]) S.reqByProject[pid] = [];
          S.reqByProject[pid].push(r);
          if (leaderId) {
            // hub 扩展端点：契约里没有改需求 leader 的接口，拿不到就不改
            optionalWrite('PATCH', '/api/requirements/' + encodeURIComponent(r.id), { leaderId: leaderId })
              .catch(function () {});
          }
        }
        saveCache();
        closeModal('newreq');
        toast('需求已建');
        renderProjects();
        syncAll();
      })
      .catch(function (e) { toast('建需求失败：' + e.message, 'err'); })
      .finally(function () { if (btn) btn.disabled = false; });
  }

  function createRoom() {
    var rid = S.modalCtx.reqId || S.route.reqId;
    var topic = $('#nr-topic').value.trim();
    var partsRaw = $('#nr-parts').value.trim();
    if (!rid) { toast('先选一条需求', 'err'); return; }
    if (!topic) { toast('写一句这会要谈什么', 'err'); return; }
    var req = requirementById(rid);
    var leader = req ? leaderOfRequirement(req) : null;
    var participants = [{ name: '你', role: 'you' }];
    if (leader && leader.name) participants.push({ name: leader.name, role: 'leader' });
    partsRaw.split(/[,，、\s]+/).map(function (x) { return x.trim(); }).filter(Boolean).forEach(function (name) {
      participants.push({ name: name, role: 'member' });
    });
    var btn = $('#nr-room-ok');
    if (btn) btn.disabled = true;
    api('POST', '/api/rooms', { requirementId: rid, topic: topic, participants: participants })
      .then(function (room) {
        if (room && room.id) {
          absorbRoomDetail(room);
          saveCache();
          closeModal('newroom');
          toast('会场开好了');
          navigate('meeting', [room.id]);
        } else {
          throw new Error('返回里没有房间 id');
        }
      })
      .catch(function (e) { toast('开会失败：' + e.message, 'err'); })
      .finally(function () { if (btn) btn.disabled = false; });
  }

  function createLeader() {
    var name = $('#nl-name').value.trim();
    var runtime = $('#nl-runtime').value;
    var cwd = $('#nl-cwd').value.trim();
    if (!name) { toast('给它一个名字', 'err'); return; }
    var btn = $('#nl-ok');
    if (btn) btn.disabled = true;
    api('POST', '/api/agents', { name: name, runtime: runtime, cwd: cwd || '~' })
      .then(function (a) {
        if (a && a.id) {
          var found = false;
          S.agents = S.agents.map(function (x) { if (x.id === a.id) { found = true; return Object.assign({}, x, a); } return x; });
          if (!found) S.agents.push(a);
        }
        saveCache();
        closeModal('newleader');
        toast('会话已拉起，等它认领');
        renderLeaders();
        syncAll();
      })
      .catch(function (e) { toast('新增 leader 失败：' + e.message, 'err'); })
      .finally(function () { if (btn) btn.disabled = false; });
  }

  /* ------------------------------------------------------------------ *
   * 18. 事件绑定
   * ------------------------------------------------------------------ */
  function bindUI() {
    // 路由 / 跳转 / 画布跳转（统一委托）
    document.addEventListener('click', function (e) {
      var t = e.target;
      var go = t.closest('[data-go]');
      if (go) { navigate(go.dataset.go); return; }
      var room = t.closest('[data-room]');
      if (room) { navigate('meeting', [room.dataset.room]); return; }
      var ap = t.closest('[data-approval]');
      if (ap && !t.closest('[data-decide]')) { navigate('approval', [ap.dataset.approval]); return; }
      var ac = t.closest('[data-accept]');
      if (ac) { navigate('accept', [ac.dataset.accept]); return; }
      var proj = t.closest('[data-proj]');
      if (proj) {
        var pid = proj.dataset.proj;
        var rid = proj.dataset.req;
        navigate('projects', rid ? [pid, rid] : [pid]);
        return;
      }
      var focus = t.closest('[data-focus]');
      if (focus) { handleFocusNode(focus.dataset.focus); return; }
      var open = t.closest('[data-open]');
      if (open) {
        var which = open.dataset.open;
        if (which === 'newreq') openModal('newreq', { projectId: open.dataset.pid || S.route.projectId });
        else if (which === 'newroom') openModal('newroom', { reqId: open.dataset.reqid || S.route.reqId, projectId: open.dataset.pid });
        else openModal(which);
        return;
      }
      var close = t.closest('[data-close]');
      if (close) { closeModal(close.dataset.close); return; }
      var decide = t.closest('[data-decide]');
      if (decide) {
        decideApproval(decide.dataset.approvalId, decide.dataset.decide === 'grant');
        return;
      }
      if (t.closest('#retry-btn')) { retryNow(); return; }
    });

    // modal 背景点击关闭
    $$('.modal').forEach(function (m) {
      m.addEventListener('click', function (e) { if (e.target === m) m.classList.remove('on'); });
    });
    document.addEventListener('keydown', function (e) { if (e.key === 'Escape') closeAllModals(); });

    // 会议
    $('#say-send').onclick = sendMeetingMessage;
    $('#say').addEventListener('keydown', function (e) { if (e.key === 'Enter') sendMeetingMessage(); });
    $('#close-meeting').onclick = openCloseModal;
    $('#modal-ok').onclick = submitCloseMeeting;
    $('#open-board').onclick = function () {
      var b = $('#meeting-body');
      b.classList.toggle('open');
      if (b.classList.contains('open')) setTimeout(function () { fitNow(true); }, 260);
    };
    $('#todo-refresh').onclick = function () { retryNow(); };

    // 批准
    $('#approval-send').onclick = sendApprovalMessage;
    $('#approval-say').addEventListener('keydown', function (e) { if (e.key === 'Enter') sendApprovalMessage(); });
    $('#approval-actions').addEventListener('click', function (e) {
      var t = e.target;
      if (t.closest('#approve-ok')) decideApproval(S.route.approvalId, true);
      else if (t.closest('#approve-no')) decideApproval(S.route.approvalId, false);
    });

    // 人员 / 弹窗
    $('#new-leader').onclick = function () { openModal('newleader'); };
    $('#nl-ok').onclick = createLeader;
    $('#np-ok').onclick = createProject;
    $('#nr-ok').onclick = createRequirement;
    $('#nr-room-ok').onclick = createRoom;

    // 画布
    cv = $('#cv');
    world = $('#world');
    if (cv && world) {
      cv.addEventListener('pointerdown', function (e) {
        if (e.target.closest('.cbtn')) return;
        var drag = { x: e.clientX, y: e.clientY, cx: cam.x, cy: cam.y };
        cv.classList.add('drag');
        try { cv.setPointerCapture(e.pointerId); } catch (err) {}
        function move(ev) {
          if (!drag) return;
          cam.x = drag.cx + (ev.clientX - drag.x);
          cam.y = drag.cy + (ev.clientY - drag.y);
          applyCam();
        }
        function up() {
          drag = null;
          cv.classList.remove('drag');
          cv.removeEventListener('pointermove', move);
          cv.removeEventListener('pointerup', up);
          cv.removeEventListener('pointercancel', up);
        }
        cv.addEventListener('pointermove', move);
        cv.addEventListener('pointerup', up);
        cv.addEventListener('pointercancel', up);
      });
      cv.addEventListener('wheel', function (e) {
        e.preventDefault();
        if (e.ctrlKey || e.metaKey) {
          var r = cv.getBoundingClientRect();
          var mx = e.clientX - r.left, my = e.clientY - r.top;
          var nz = Math.min(2, Math.max(0.32, cam.z * (1 - e.deltaY * 0.01)));
          cam.x = mx - (mx - cam.x) * (nz / cam.z);
          cam.y = my - (my - cam.y) * (nz / cam.z);
          cam.z = nz;
        } else {
          cam.x -= e.deltaX;
          cam.y -= e.deltaY;
        }
        applyCam();
      }, { passive: false });
      $('#z-in').onclick = function () { cam.z = Math.min(2, cam.z * 1.2); applyCam(); };
      $('#z-out').onclick = function () { cam.z = Math.max(0.32, cam.z / 1.2); applyCam(); };
      $('#fit').onclick = function () { fitNow(true); };
      window.addEventListener('resize', function () {
        if (S.route.name === 'meeting' && boardAvailable()) fitNow(false);
      });
    }

    window.addEventListener('hashchange', handleRoute);

    window.addEventListener('error', function (e) {
      console.error('[window.error]', e.error || e.message);
    });
    window.addEventListener('unhandledrejection', function (e) {
      console.error('[unhandledrejection]', e.reason);
    });
  }

  function retryNow() {
    if (S.retryTimer) { clearTimeout(S.retryTimer); S.retryTimer = null; }
    if (S.reason === 'sse' && S.es) {
      try { S.es.close(); } catch (e) {}
      S.es = null;
      S.esKey = null;
    }
    checkHealth().then(function (ok) {
      if (ok) {
        connectEvents(S.route.name === 'meeting' ? S.route.roomId : null);
        syncAll();
      } else {
        markOffline('net');
        toast('还是连不上 hub', 'err');
        scheduleRetry();
      }
    });
  }

  /* ------------------------------------------------------------------ *
   * 19. 启动
   * ------------------------------------------------------------------ */
  function boot() {
    bindUI();
    var cached = loadCache();
    if (cached) {
      // 先用缓存把页面撑起来，不白屏
      S.checked = false;
      S.loadedOnce = true; // 有缓存就算有数据
      S.lastSync = S.cacheAt;
      refreshBanner();
    }
    handleRoute();
    if (!cached) {
      // 首屏兜底：即使 hub 慢，也显示连接中的空态
      renderAll();
    }
    checkHealth().then(function (ok) {
      if (ok) {
        markOnline();
        syncAll();
      } else {
        markOffline('net');
        refreshBanner();
        scheduleRetry();
      }
    });
  }

  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', boot);
  else boot();
})();
