(() => {
  'use strict';

  if (window.top !== window) return;
  const LOADED_FLAG = '__agAcceptanceFeedbackContentV1';
  if (window[LOADED_FLAG]) return;
  window[LOADED_FLAG] = true;

  const RECORDING_STORAGE_KEY = '__ag_acceptance_feedback_recording_v1';
  const PRIORITIES = ['P0', 'P1', 'P2'];
  const MAX_EVENTS = 5000;
  const MAX_DOM_HTML = 800000;
  const MAX_VISIBLE_TEXT = 20000;
  const MAX_OUTER_HTML = 20000;
  const MAX_VALUE_LENGTH = 500;
  const MAX_SELECTION_TEXT = 10000;
  const INPUT_DEBOUNCE_MS = 400;
  const MUTATION_DEBOUNCE_MS = 300;
  const SCROLL_THROTTLE_MS = 200;
  const SNAPSHOT_MESSAGE_LIMIT = 6000000;
  const UPLOAD_CHUNK_CHARS = 2000000;
  const SHORTCUT_CHORD_MS = 1000;

  let host = null;
  let shadowRoot = null;
  let els = null;
  let lastPageSelectionText = '';
  let chordArmedAt = 0;
  let hoverRaf = 0;
  let hoverEvent = null;
  let selectionTimer = 0;

  const state = {
    mode: null,
    panelOpen: false,
    busy: false,
    pickerActive: false,
    priority: 'P1',
    selectedEl: null,
    selectedInfo: null,
    pickerHoverEl: null,
    pickerHoverInfo: null,
    recording: null,
    statusText: '',
    statusType: 'info',
    toastTimer: null,
    toastVisible: false,
    highlightLoop: false,
  };

  // ---------------------------------------------------------------------------
  // Small utilities
  // ---------------------------------------------------------------------------

  function clamp(value, min, max) {
    return Math.min(max, Math.max(min, value));
  }

  function round2(value) {
    const number = Number(value) || 0;
    return Math.round(number * 100) / 100;
  }

  function sleep(ms) {
    return new Promise((resolve) => setTimeout(resolve, ms));
  }

  function formatDuration(ms) {
    const totalSeconds = Math.max(0, Math.floor((Number(ms) || 0) / 1000));
    const minutes = Math.floor(totalSeconds / 60);
    const seconds = totalSeconds % 60;
    return `${String(minutes).padStart(2, '0')}:${String(seconds).padStart(2, '0')}`;
  }

  function elapsedMs(rec) {
    return Math.max(0, Math.round(Date.now() - rec.startedAt));
  }

  function errorText(error) {
    if (!error) return '操作失败，请重试';
    if (typeof error === 'string') return error;
    return error.message ? String(error.message) : String(error);
  }

  function isToolNode(node) {
    if (!node) return false;
    if (host && node === host) return true;
    if (host && typeof host.contains === 'function') {
      try {
        if (host.contains(node)) return true;
      } catch (error) {
        // Ignore cross-root containment errors.
      }
    }
    if (shadowRoot) {
      if (node === shadowRoot) return true;
      try {
        if (typeof node.getRootNode === 'function' && node.getRootNode() === shadowRoot) return true;
      } catch (error) {
        // Ignore.
      }
    }
    return false;
  }

  function isToolEvent(event) {
    if (!event) return false;
    if (host && event.target === host) return true;
    if (typeof event.composedPath === 'function') {
      const path = event.composedPath();
      if (Array.isArray(path)) {
        for (const node of path) {
          if ((host && node === host) || (shadowRoot && node === shadowRoot)) return true;
        }
      }
    }
    return isToolNode(event.target);
  }

  function elementFromEvent(event) {
    let target = event && event.target;
    if (!target) return null;
    if (target.nodeType === Node.TEXT_NODE) target = target.parentElement;
    if (!(target instanceof Element)) return null;
    if (isToolNode(target) || target === host) return null;
    return target;
  }

  // ---------------------------------------------------------------------------
  // Shadow DOM UI
  // ---------------------------------------------------------------------------

  const UI_HTML = `
    <div class="panel" hidden role="dialog" aria-label="验收记录">
      <div class="header">
        <div class="title-wrap">
          <span class="rec-dot recording-only" aria-hidden="true"></span>
          <span class="title">快照</span>
        </div>
        <div class="priorities" role="group" aria-label="优先级">
          <button type="button" class="prio p0" data-priority="P0">P0</button>
          <button type="button" class="prio p1" data-priority="P1">P1</button>
          <button type="button" class="prio p2" data-priority="P2">P2</button>
        </div>
        <button type="button" class="pick-btn" aria-pressed="false">选元素</button>
        <button type="button" class="head-send recording-only">发送 <span class="count-badge">0</span></button>
        <button type="button" class="close-btn" aria-label="关闭">×</button>
      </div>
      <div class="selected-bar" hidden>
        <span class="selected-text"></span>
        <button type="button" class="clear-selected">清除</button>
      </div>
      <div class="input-row">
        <textarea class="text-input" rows="2" spellcheck="false"></textarea>
        <button type="button" class="primary-btn">发送</button>
      </div>
      <div class="status" role="status" aria-live="polite" hidden></div>
    </div>
    <div class="picker-box" hidden></div>
    <div class="picker-label" hidden></div>
    <div class="toast" role="status" aria-live="polite" hidden></div>
  `;

  const UI_STYLE = `
    :host { all: initial; }
    *, *::before, *::after { box-sizing: border-box; }
    [hidden] { display: none !important; }
    button, textarea { font-family: inherit; }
    button { cursor: pointer; }
    button:disabled { opacity: 0.55; cursor: default; }
    .panel {
      position: fixed;
      left: 50%;
      bottom: 20px;
      transform: translateX(-50%);
      width: min(700px, calc(100vw - 24px));
      max-height: min(78vh, 560px);
      overflow: auto;
      padding: 10px 12px 12px;
      background: #ffffff;
      color: #1f2937;
      border: 1px solid #d7dce5;
      border-radius: 14px;
      box-shadow: 0 18px 50px rgba(15, 23, 42, 0.28), 0 2px 8px rgba(15, 23, 42, 0.12);
      font: 13px/1.45 -apple-system, BlinkMacSystemFont, "Segoe UI", "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei", sans-serif;
      pointer-events: auto;
      text-align: left;
    }
    .header { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; }
    .title-wrap { display: flex; align-items: center; min-width: 120px; flex: 1 1 160px; }
    .title { font-weight: 700; font-size: 14px; color: #111827; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
    .rec-dot { width: 8px; height: 8px; min-width: 8px; border-radius: 50%; background: #dc2626; display: inline-block; margin-right: 6px; animation: ag-pulse 1.4s ease-in-out infinite; }
    @keyframes ag-pulse { 0%, 100% { opacity: 1; } 50% { opacity: 0.35; } }
    .priorities { display: inline-flex; align-items: center; gap: 2px; padding: 2px; border-radius: 8px; background: #eef1f6; border: 1px solid #e2e8f0; }
    .prio { border: 0; background: transparent; color: #4b5563; padding: 4px 8px; border-radius: 6px; font-size: 12px; font-weight: 700; line-height: 1.2; }
    .prio:hover:not(:disabled) { background: #e2e8f0; }
    .prio.active { color: #ffffff; }
    .prio.p0.active { background: #dc2626; }
    .prio.p1.active { background: #d97706; }
    .prio.p2.active { background: #2563eb; }
    .pick-btn, .head-send, .close-btn, .clear-selected, .primary-btn {
      border: 1px solid #cfd6e2;
      background: #ffffff;
      color: #1f2937;
      border-radius: 8px;
      padding: 6px 10px;
      font-size: 12px;
      font-weight: 600;
      line-height: 1.25;
      white-space: nowrap;
    }
    .pick-btn:hover:not(:disabled), .head-send:hover:not(:disabled), .clear-selected:hover:not(:disabled), .primary-btn:hover:not(:disabled) { background: #f3f5f9; }
    .pick-btn.active { background: #e0e7ff; border-color: #6366f1; color: #3730a3; }
    .head-send { display: inline-flex; align-items: center; gap: 4px; background: #111827; border-color: #111827; color: #ffffff; }
    .head-send:hover:not(:disabled) { background: #1f2937; }
    .count-badge { display: inline-block; min-width: 16px; padding: 0 5px; border-radius: 999px; background: rgba(255, 255, 255, 0.22); font-size: 11px; line-height: 16px; text-align: center; }
    .close-btn { padding: 3px 7px; font-size: 18px; line-height: 1; border-color: transparent; background: transparent; color: #6b7280; }
    .close-btn:hover:not(:disabled) { background: #f1f5f9; color: #111827; }
    .panel[data-mode="snapshot"] .recording-only { display: none !important; }
    .panel[data-mode="recording"] .snapshot-only { display: none !important; }
    .selected-bar { display: flex; align-items: center; gap: 8px; margin-top: 8px; padding: 6px 8px; border-radius: 8px; background: #eef2ff; color: #3730a3; font-size: 12px; }
    .selected-text { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
    .clear-selected { padding: 3px 8px; font-size: 11px; border-color: #c7d2fe; color: #3730a3; background: #ffffff; }
    .input-row { display: flex; align-items: flex-end; gap: 8px; margin-top: 8px; }
    .text-input {
      flex: 1;
      min-width: 0;
      min-height: 48px;
      max-height: 130px;
      resize: vertical;
      padding: 8px 10px;
      border: 1px solid #cbd5e1;
      border-radius: 9px;
      background: #ffffff;
      color: #111827;
      font-size: 13px;
      line-height: 1.45;
      outline: none;
    }
    .text-input:focus { border-color: #6366f1; box-shadow: 0 0 0 3px rgba(99, 102, 241, 0.16); }
    .text-input[readonly] { background: #f8fafc; color: #64748b; }
    .primary-btn { min-width: 64px; padding: 9px 14px; border-color: #2563eb; background: #2563eb; color: #ffffff; }
    .primary-btn:hover:not(:disabled) { background: #1d4ed8; }
    .panel[data-mode="recording"] .primary-btn { border-color: #0f766e; background: #0f766e; }
    .panel[data-mode="recording"] .primary-btn:hover:not(:disabled) { background: #115e59; }
    .status { margin-top: 8px; padding: 6px 8px; border-radius: 8px; font-size: 12px; line-height: 1.4; word-break: break-word; background: #f1f5f9; color: #334155; }
    .status.info { background: #eff6ff; color: #1d4ed8; }
    .status.error { background: #fef2f2; color: #b91c1c; border: 1px solid #fecaca; }
    .status.success { background: #ecfdf5; color: #047857; }
    .picker-box { position: fixed; pointer-events: none; border: 2px solid #2563eb; background: rgba(37, 99, 235, 0.12); border-radius: 3px; box-shadow: 0 0 0 1px rgba(255, 255, 255, 0.85); }
    .picker-box.selected { border-color: #0d9488; background: rgba(13, 148, 136, 0.12); }
    .picker-label { position: fixed; pointer-events: none; max-width: 330px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; padding: 3px 7px; border-radius: 5px; background: #111827; color: #ffffff; font: 11px/1.4 -apple-system, BlinkMacSystemFont, "Segoe UI", "PingFang SC", sans-serif; box-shadow: 0 4px 12px rgba(0, 0, 0, 0.25); }
    .picker-label.selected { background: #0f766e; }
    .toast { position: fixed; left: 50%; top: 24px; transform: translateX(-50%); pointer-events: none; padding: 10px 16px; border-radius: 999px; background: #111827; color: #ffffff; font: 600 13px/1.3 -apple-system, BlinkMacSystemFont, "Segoe UI", "PingFang SC", sans-serif; box-shadow: 0 10px 30px rgba(0, 0, 0, 0.28); max-width: calc(100vw - 32px); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
    button:focus-visible, textarea:focus-visible { outline: 2px solid #6366f1; outline-offset: 1px; }
    @media (max-width: 560px) {
      .panel { bottom: 8px; width: calc(100vw - 16px); padding: 9px 10px 10px; border-radius: 12px; }
      .header { gap: 6px; }
      .title-wrap { flex-basis: 100%; }
      .prio { padding: 4px 7px; }
      .pick-btn, .head-send { padding: 5px 8px; }
    }
  `;

  function ensureHost() {
    if (host && host.isConnected && shadowRoot && els) return;
    host = document.createElement('div');
    host.setAttribute('data-ag-feedback-root', '1');
    host.style.setProperty('all', 'initial', 'important');
    host.style.setProperty('position', 'fixed', 'important');
    host.style.setProperty('inset', '0', 'important');
    host.style.setProperty('z-index', '2147483647', 'important');
    host.style.setProperty('pointer-events', 'none', 'important');
    host.style.setProperty('display', 'block', 'important');
    shadowRoot = host.attachShadow({ mode: 'open' });
    shadowRoot.innerHTML = `${UI_HTML}<style>${UI_STYLE}</style>`;
    (document.documentElement || document.body).appendChild(host);
    els = {
      panel: shadowRoot.querySelector('.panel'),
      title: shadowRoot.querySelector('.title'),
      prioBtns: Array.from(shadowRoot.querySelectorAll('.prio')),
      pickBtn: shadowRoot.querySelector('.pick-btn'),
      headSend: shadowRoot.querySelector('.head-send'),
      countBadge: shadowRoot.querySelector('.count-badge'),
      closeBtn: shadowRoot.querySelector('.close-btn'),
      selectedBar: shadowRoot.querySelector('.selected-bar'),
      selectedText: shadowRoot.querySelector('.selected-text'),
      clearSelected: shadowRoot.querySelector('.clear-selected'),
      input: shadowRoot.querySelector('.text-input'),
      primaryBtn: shadowRoot.querySelector('.primary-btn'),
      status: shadowRoot.querySelector('.status'),
      pickerBox: shadowRoot.querySelector('.picker-box'),
      pickerLabel: shadowRoot.querySelector('.picker-label'),
      toast: shadowRoot.querySelector('.toast'),
    };
    bindUIEvents();
  }

  function removeHostNow() {
    if (host && host.isConnected) host.remove();
    host = null;
    shadowRoot = null;
    els = null;
  }

  function removeHostIfIdle() {
    if (!state.panelOpen && !state.toastVisible && !state.pickerActive && host) removeHostNow();
  }

  function bindUIEvents() {
    // Keep tool UI events from reaching page listeners in the bubble phase.
    const stopBubbleTypes = [
      'click', 'dblclick', 'pointerdown', 'mousedown', 'mouseup',
      'input', 'change', 'keydown', 'keyup', 'keypress', 'wheel', 'contextmenu',
    ];
    for (const type of stopBubbleTypes) {
      shadowRoot.addEventListener(type, (event) => {
        event.stopPropagation();
      }, false);
    }

    for (const button of els.prioBtns) {
      button.addEventListener('click', () => {
        if (state.busy) return;
        const value = button.dataset.priority;
        if (!PRIORITIES.includes(value)) return;
        state.priority = value;
        updateUI();
      });
    }

    els.pickBtn.addEventListener('click', () => {
      togglePicker();
    });

    els.headSend.addEventListener('click', () => {
      sendRecording();
    });

    els.closeBtn.addEventListener('click', () => {
      requestClosePanel();
    });

    els.clearSelected.addEventListener('click', () => {
      if (state.busy) return;
      clearSelectedElement();
      focusInput();
    });

    els.primaryBtn.addEventListener('click', () => {
      if (state.busy) return;
      if (state.mode === 'snapshot') sendSnapshot();
      else if (state.mode === 'recording') addRecordingEntry();
    });

    els.input.addEventListener('keydown', (event) => {
      if (event.isComposing || event.keyCode === 229) return;
      if (event.key !== 'Enter') return;
      if (event.metaKey || event.ctrlKey) {
        event.preventDefault();
        event.stopPropagation();
        if (state.busy) return;
        if (state.mode === 'snapshot') sendSnapshot();
        else if (state.mode === 'recording') addRecordingEntry();
        return;
      }
      if (!event.shiftKey) {
        event.preventDefault();
        event.stopPropagation();
        if (state.busy) return;
        if (state.mode === 'snapshot') sendSnapshot();
        else if (state.mode === 'recording') addRecordingEntry();
      }
    });
  }

  function showHost() {
    ensureHost();
    if (host) host.style.setProperty('display', 'block', 'important');
  }

  function updateStatusOnly() {
    if (!els) return;
    const status = els.status;
    if (!state.statusText) {
      status.hidden = true;
      status.textContent = '';
      status.className = 'status';
      return;
    }
    status.hidden = false;
    status.textContent = state.statusText;
    status.className = `status ${state.statusType || 'info'}`;
  }

  function setStatus(text, type = 'info') {
    state.statusText = text ? String(text) : '';
    state.statusType = type || 'info';
    updateStatusOnly();
  }

  function updateTitle() {
    if (!els) return;
    let title = '快照';
    if (state.mode === 'recording' && state.recording) {
      const count = state.recording.entries.length;
      title = `录制中 · ${count} 条 · ${formatDuration(Date.now() - state.recording.startedAt)}`;
      if (els.countBadge) els.countBadge.textContent = String(count);
    }
    els.title.textContent = title;
  }

  function updateUI() {
    if (!els) return;
    els.panel.hidden = !state.panelOpen;
    if (!state.panelOpen) {
      hidePickerOverlays();
      return;
    }
    const mode = state.mode === 'recording' ? 'recording' : 'snapshot';
    els.panel.dataset.mode = mode;
    updateTitle();

    for (const button of els.prioBtns) {
      const active = button.dataset.priority === state.priority;
      button.classList.toggle('active', active);
      button.setAttribute('aria-pressed', active ? 'true' : 'false');
      button.disabled = !!state.busy;
    }
    els.pickBtn.classList.toggle('active', !!state.pickerActive);
    els.pickBtn.setAttribute('aria-pressed', state.pickerActive ? 'true' : 'false');
    els.pickBtn.disabled = !!state.busy;
    els.headSend.disabled = !!state.busy;
    els.closeBtn.disabled = !!state.busy;
    els.primaryBtn.disabled = !!state.busy;
    els.clearSelected.disabled = !!state.busy;

    els.primaryBtn.textContent = mode === 'recording' ? 'Add' : '发送';
    const count = state.recording ? state.recording.entries.length : 0;
    els.countBadge.textContent = String(count);
    els.input.placeholder = mode === 'recording'
      ? '这一段做了什么？Enter / Add 添加一条快照，Shift+Enter 换行'
      : '描述问题；Enter 发送，Shift+Enter 换行';
    els.input.readOnly = !!state.busy;
    els.input.setAttribute('aria-label', mode === 'recording' ? '录制条目描述' : '快照描述');

    const info = state.selectedInfo;
    if (info) {
      const snippet = String(info.text || '').replace(/\s+/g, ' ').trim();
      const full = `已选：${info.selector || info.tag || ''} / ${snippet || '（无文字）'}`;
      els.selectedBar.hidden = false;
      els.selectedText.textContent = full;
      els.selectedText.title = full;
    } else {
      els.selectedBar.hidden = true;
      els.selectedText.textContent = '';
      delete els.selectedText.title;
    }

    updateStatusOnly();
    if (!state.pickerActive) hidePickerOverlays();
  }

  function focusInput() {
    if (!els || !state.panelOpen) return;
    requestAnimationFrame(() => {
      if (!els) return;
      try {
        els.input.focus({ preventScroll: true });
      } catch (error) {
        try { els.input.focus(); } catch (ignored) {}
      }
    });
  }

  function showToast(text) {
    ensureHost();
    if (!els) return;
    if (state.toastTimer) clearTimeout(state.toastTimer);
    state.toastVisible = true;
    els.toast.hidden = false;
    els.toast.textContent = text;
    if (host) host.style.setProperty('display', 'block', 'important');
    state.toastTimer = setTimeout(() => {
      state.toastTimer = null;
      state.toastVisible = false;
      if (els) {
        els.toast.hidden = true;
        els.toast.textContent = '';
      }
      removeHostIfIdle();
    }, 2600);
  }

  // ---------------------------------------------------------------------------
  // Element info, selector generation, picker and highlighting
  // ---------------------------------------------------------------------------

  function cssEscape(value) {
    if (typeof CSS !== 'undefined' && CSS && typeof CSS.escape === 'function') return CSS.escape(String(value));
    return String(value).replace(/[^a-zA-Z0-9_-]/g, (ch) => `\\${ch}`);
  }

  function attrEscape(value) {
    return String(value).replace(/\\/g, '\\\\').replace(/"/g, '\\"').replace(/\n/g, '\\a ').replace(/\r/g, '');
  }

  function textSnippet(el, maxLength = 80) {
    if (!el) return '';
    let raw = '';
    try {
      raw = el.innerText || el.textContent || el.getAttribute('aria-label') || el.getAttribute('placeholder') || '';
    } catch (error) {
      raw = '';
    }
    raw = String(raw).replace(/\s+/g, ' ').trim();
    if (raw.length > maxLength) {
      return `${raw.slice(0, Math.max(0, maxLength - 1))}…`;
    }
    return raw;
  }

  function isUniqueSelector(selector, doc) {
    if (!selector) return false;
    try {
      return doc.querySelectorAll(selector).length === 1;
    } catch (error) {
      return false;
    }
  }

  function generateSelector(el) {
    if (!(el instanceof Element)) return '';
    const doc = el.ownerDocument || document;
    if (el === doc.documentElement) return 'html';
    const tag = el.localName || el.tagName.toLowerCase();

    const testId = el.getAttribute('data-testid');
    if (testId) {
      const byAttr = `[data-testid="${attrEscape(testId)}"]`;
      if (isUniqueSelector(byAttr, doc)) return byAttr;
      const withTag = `${tag}${byAttr}`;
      if (isUniqueSelector(withTag, doc)) return withTag;
    }

    if (el.id) {
      const byId = `#${cssEscape(el.id)}`;
      if (isUniqueSelector(byId, doc)) return byId;
    }

    const ariaLabel = el.getAttribute('aria-label');
    if (ariaLabel) {
      const withTag = `${tag}[aria-label="${attrEscape(ariaLabel)}"]`;
      if (isUniqueSelector(withTag, doc)) return withTag;
      const bare = `[aria-label="${attrEscape(ariaLabel)}"]`;
      if (isUniqueSelector(bare, doc)) return bare;
    }

    if (el.hasAttribute('name')) {
      const name = el.getAttribute('name') || '';
      const withTag = `${tag}[name="${attrEscape(name)}"]`;
      if (isUniqueSelector(withTag, doc)) return withTag;
    }

    const classes = Array.from(el.classList || []).filter((name) => name && name.length);
    if (classes.length) {
      const allClasses = `${tag}.${classes.map(cssEscape).join('.')}`;
      if (isUniqueSelector(allClasses, doc)) return allClasses;
      for (const className of classes) {
        const single = `${tag}.${cssEscape(className)}`;
        if (isUniqueSelector(single, doc)) return single;
      }
    }

    const parts = [];
    let current = el;
    let depth = 0;
    while (current && current.nodeType === Node.ELEMENT_NODE && current !== doc.documentElement && depth < 40) {
      if (current !== el) {
        if (current.id) {
          const anchor = `#${cssEscape(current.id)}`;
          if (isUniqueSelector(anchor, doc)) {
            parts.unshift(anchor);
            break;
          }
        }
        const ancestorTestId = current.getAttribute('data-testid');
        if (ancestorTestId) {
          const anchor = `[data-testid="${attrEscape(ancestorTestId)}"]`;
          if (isUniqueSelector(anchor, doc)) {
            parts.unshift(anchor);
            break;
          }
        }
      }
      const currentTag = current.localName || current.tagName.toLowerCase();
      let part = currentTag;
      const parent = current.parentElement;
      if (parent) {
        const sameTag = Array.from(parent.children).filter((child) => child.localName === current.localName);
        if (sameTag.length > 1) part += `:nth-of-type(${sameTag.indexOf(current) + 1})`;
      }
      parts.unshift(part);
      if (!parent || parent === doc.documentElement) {
        if (parent === doc.documentElement) parts.unshift('html');
        break;
      }
      current = parent;
      depth += 1;
    }
    const path = parts.join(' > ');
    return path || tag;
  }

  function safeSelector(el) {
    try {
      return generateSelector(el);
    } catch (error) {
      return (el && el.localName) || '';
    }
  }

  function describeAncestor(el) {
    if (!el) return '';
    const tag = el.localName || el.tagName.toLowerCase();
    let text = tag;
    if (el.id) text += `#${el.id}`;
    const testId = el.getAttribute('data-testid');
    if (testId) text += `[data-testid="${testId}"]`;
    const classes = Array.from(el.classList || []).slice(0, 2);
    if (classes.length) text += `.${classes.join('.')}`;
    return text;
  }

  function collectAncestors(el) {
    const ancestors = [];
    let parent = el ? el.parentElement : null;
    let depth = 0;
    while (parent && parent !== document.documentElement && depth < 8) {
      ancestors.push(describeAncestor(parent));
      parent = parent.parentElement;
      depth += 1;
    }
    return ancestors;
  }

  function collectElementInfo(el) {
    if (!(el instanceof Element)) return null;
    const rect = el.getBoundingClientRect();
    const computed = window.getComputedStyle(el);
    const attributes = {};
    const isPasswordInput = el.localName === 'input' && (el.getAttribute('type') || '').toLowerCase() === 'password';
    for (const attr of Array.from(el.attributes || [])) {
      if (isPasswordInput && attr.name.toLowerCase() === 'value') {
        attributes[attr.name] = '••••';
      } else {
        attributes[attr.name] = attr.value;
      }
    }
    const styleKeys = [
      'display', 'position', 'color', 'background-color', 'border', 'z-index',
      'font-size', 'font-weight', 'overflow', 'visibility', 'opacity',
      'pointer-events', 'box-sizing', 'border-radius',
    ];
    const styles = {};
    for (const key of styleKeys) {
      const value = computed.getPropertyValue(key);
      if (value) styles[key] = value;
    }
    let outerHTML = '';
    if (isPasswordInput) {
      try {
        const clone = el.cloneNode(true);
        if (clone.hasAttribute('value')) clone.setAttribute('value', '••••');
        outerHTML = clone.outerHTML || '';
      } catch (error) {
        outerHTML = '';
      }
    } else {
      outerHTML = el.outerHTML || '';
    }
    if (outerHTML.length > MAX_OUTER_HTML) outerHTML = `${outerHTML.slice(0, MAX_OUTER_HTML)}\n<!-- truncated -->`;
    return {
      selector: safeSelector(el),
      tag: el.localName || el.tagName.toLowerCase(),
      text: textSnippet(el, 200),
      outerHTML,
      rect: {
        x: round2(rect.x),
        y: round2(rect.y),
        width: round2(rect.width),
        height: round2(rect.height),
      },
      styles,
      ancestors: collectAncestors(el),
      attributes,
    };
  }

  function currentSelectedInfoForSave() {
    if (state.selectedEl && state.selectedEl.isConnected) {
      try {
        state.selectedInfo = collectElementInfo(state.selectedEl);
      } catch (error) {
        // Fall back to the snapshot captured at selection time.
      }
    }
    return state.selectedInfo || null;
  }

  function clearSelectedElement() {
    state.selectedEl = null;
    state.selectedInfo = null;
    updateUI();
    updateHighlights();
  }

  function hidePickerOverlays() {
    if (!els) return;
    els.pickerBox.hidden = true;
    els.pickerLabel.hidden = true;
  }

  function updateHighlights() {
    if (!els) return;
    if (!state.panelOpen || !host || host.style.display === 'none') {
      hidePickerOverlays();
      return;
    }
    let el = null;
    let info = null;
    let mode = '';
    if (state.pickerActive) {
      if (state.pickerHoverEl && state.pickerHoverEl.isConnected) {
        el = state.pickerHoverEl;
        info = state.pickerHoverInfo || {
          selector: safeSelector(el),
          tag: el.localName,
          text: textSnippet(el, 60),
        };
        mode = 'picker';
      }
    } else if (state.selectedEl && state.selectedEl.isConnected) {
      el = state.selectedEl;
      info = state.selectedInfo || {
        selector: safeSelector(el),
        tag: el.localName,
        text: textSnippet(el, 60),
      };
      mode = 'selected';
    }
    if (!el || !info) {
      hidePickerOverlays();
      return;
    }
    let rect;
    try {
      rect = el.getBoundingClientRect();
    } catch (error) {
      hidePickerOverlays();
      return;
    }
    if (!rect || rect.width <= 0 || rect.height <= 0) {
      hidePickerOverlays();
      return;
    }
    const vw = window.innerWidth;
    const vh = window.innerHeight;
    if (rect.right < 0 || rect.bottom < 0 || rect.left > vw || rect.top > vh) {
      hidePickerOverlays();
      return;
    }
    els.pickerBox.hidden = false;
    els.pickerBox.className = `picker-box${mode === 'selected' ? ' selected' : ''}`;
    els.pickerBox.style.left = `${rect.left}px`;
    els.pickerBox.style.top = `${rect.top}px`;
    els.pickerBox.style.width = `${rect.width}px`;
    els.pickerBox.style.height = `${rect.height}px`;

    const label = `${info.tag || el.localName} · ${info.selector || ''} · ${info.text || '（无文字）'}`;
    els.pickerLabel.hidden = false;
    els.pickerLabel.className = `picker-label${mode === 'selected' ? ' selected' : ''}`;
    els.pickerLabel.textContent = label;
    els.pickerLabel.title = label;
    let labelTop = rect.top - 28;
    if (labelTop < 4) labelTop = Math.min(vh - 28, rect.top + 4);
    const labelLeft = clamp(rect.left, 4, Math.max(4, vw - 336));
    els.pickerLabel.style.left = `${labelLeft}px`;
    els.pickerLabel.style.top = `${Math.max(4, labelTop)}px`;
  }

  function startHighlightLoop() {
    if (state.highlightLoop) return;
    state.highlightLoop = true;
    const tick = () => {
      if (!state.panelOpen) {
        state.highlightLoop = false;
        hidePickerOverlays();
        return;
      }
      updateHighlights();
      requestAnimationFrame(tick);
    };
    requestAnimationFrame(tick);
  }

  function setPickerHover(el) {
    if (state.pickerHoverEl === el) return;
    state.pickerHoverEl = el;
    state.pickerHoverInfo = el ? {
      selector: safeSelector(el),
      tag: el.localName || el.tagName.toLowerCase(),
      text: textSnippet(el, 60),
    } : null;
    if (!el) hidePickerOverlays();
    else updateHighlights();
  }

  function startPicker() {
    if (!state.panelOpen || state.busy) return;
    state.pickerActive = true;
    state.pickerHoverEl = null;
    state.pickerHoverInfo = null;
    hidePickerOverlays();
    updateUI();
  }

  function stopPicker() {
    state.pickerActive = false;
    state.pickerHoverEl = null;
    state.pickerHoverInfo = null;
    hidePickerOverlays();
    updateUI();
  }

  function togglePicker() {
    if (state.busy) return;
    if (state.pickerActive) stopPicker();
    else startPicker();
  }

  function selectElement(el) {
    if (!el || isToolNode(el)) return;
    state.selectedEl = el;
    try {
      state.selectedInfo = collectElementInfo(el);
    } catch (error) {
      state.selectedInfo = {
        selector: safeSelector(el),
        tag: el.localName || el.tagName.toLowerCase(),
        text: textSnippet(el, 200),
      };
    }
    state.pickerActive = false;
    state.pickerHoverEl = null;
    state.pickerHoverInfo = null;
    updateUI();
    updateHighlights();
    focusInput();
  }

  function onPickerMove(event) {
    if (!state.pickerActive) return;
    if (isToolEvent(event)) {
      setPickerHover(null);
      return;
    }
    hoverEvent = event;
    if (hoverRaf) return;
    hoverRaf = requestAnimationFrame(() => {
      hoverRaf = 0;
      const savedEvent = hoverEvent;
      hoverEvent = null;
      if (!state.pickerActive || !savedEvent) return;
      let el = elementFromEvent(savedEvent);
      if (!el && typeof document.elementFromPoint === 'function') {
        const candidate = document.elementFromPoint(savedEvent.clientX, savedEvent.clientY);
        if (candidate && !isToolNode(candidate)) el = candidate;
      }
      setPickerHover(el || null);
    });
  }

  function onPickerClickCapture(event) {
    if (!state.pickerActive) return;
    if (isToolEvent(event)) return;
    event.preventDefault();
    event.stopPropagation();
    event.stopImmediatePropagation();
    let el = state.pickerHoverEl && state.pickerHoverEl.isConnected ? state.pickerHoverEl : elementFromEvent(event);
    if (!el && typeof document.elementFromPoint === 'function') {
      const candidate = document.elementFromPoint(event.clientX, event.clientY);
      if (candidate && !isToolNode(candidate)) el = candidate;
    }
    if (!el) return;
    selectElement(el);
  }

  function onPickerPointerBlock(event) {
    if (!state.pickerActive) return;
    if (isToolEvent(event)) return;
    if (event.type !== 'pointerdown') event.preventDefault();
    event.stopPropagation();
    event.stopImmediatePropagation();
  }

  function onSelectionChange() {
    if (selectionTimer) return;
    selectionTimer = setTimeout(() => {
      selectionTimer = 0;
      updateSelectionFromPage();
    }, 30);
  }

  function updateSelectionFromPage() {
    try {
      const selection = window.getSelection();
      if (!selection || selection.rangeCount === 0) return;
      if (isToolNode(selection.anchorNode) || isToolNode(selection.focusNode)) return;
      const text = selection.toString().trim();
      if (text) lastPageSelectionText = text.slice(0, MAX_SELECTION_TEXT);
    } catch (error) {
      // Ignore selection errors.
    }
  }

  // ---------------------------------------------------------------------------
  // Page state, DOM snapshot and screenshots
  // ---------------------------------------------------------------------------

  function detectEnv(href) {
    try {
      const port = new URL(href).port;
      if (port === '9000') return 'walk';
      if (port === '9001') return 'done';
    } catch (error) {
      // Ignore invalid URLs.
    }
    return 'other';
  }

  function getPageState(selectionOverride) {
    const selectionText = selectionOverride !== undefined ? selectionOverride : lastPageSelectionText;
    let visibleText = '';
    try {
      if (document.body) visibleText = String(document.body.innerText || '').slice(0, MAX_VISIBLE_TEXT);
    } catch (error) {
      visibleText = '';
    }
    return {
      viewport: { width: window.innerWidth, height: window.innerHeight },
      scroll: {
        x: Math.round(window.scrollX || window.pageXOffset || 0),
        y: Math.round(window.scrollY || window.pageYOffset || 0),
      },
      devicePixelRatio: window.devicePixelRatio || 1,
      userAgent: navigator.userAgent,
      selectionText: selectionText || '',
      visibleText,
      env: detectEnv(location.href),
    };
  }

  function buildDomHtml() {
    let root;
    try {
      root = document.documentElement.cloneNode(true);
    } catch (error) {
      return '';
    }
    if (!root) return '';
    try {
      root.querySelectorAll('[data-ag-feedback-root]').forEach((node) => node.remove());
    } catch (error) {
      // Ignore cleanup errors.
    }
    let html = `<!doctype html>\n${root.outerHTML}`;
    if (html.length > MAX_DOM_HTML) {
      const marker = `\n<!-- [truncated: original ${html.length} chars] -->`;
      const keep = Math.max(0, MAX_DOM_HTML - marker.length);
      html = html.slice(0, keep) + marker;
    }
    return html;
  }

  function sendRuntimeMessage(message) {
    return new Promise((resolve, reject) => {
      try {
        chrome.runtime.sendMessage(message, (response) => {
          const lastError = chrome.runtime.lastError;
          if (lastError) {
            reject(new Error(lastError.message || String(lastError)));
            return;
          }
          resolve(response);
        });
      } catch (error) {
        reject(error);
      }
    });
  }

  async function captureVisibleTabClean() {
    const hadHost = !!host;
    if (hadHost) host.style.setProperty('display', 'none', 'important');
    try {
      await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
      await sleep(50);
      const response = await sendRuntimeMessage({ type: 'CAPTURE_VISIBLE_TAB' });
      if (!response || !response.ok || !response.dataUrl) {
        throw new Error((response && response.error) || '截图失败');
      }
      return response.dataUrl;
    } finally {
      if (host) {
        host.style.setProperty('display', (state.panelOpen || state.toastVisible) ? 'block' : 'none', 'important');
      }
    }
  }

  function loadImage(dataUrl) {
    return new Promise((resolve, reject) => {
      const image = new Image();
      image.onload = () => resolve(image);
      image.onerror = () => reject(new Error('截图解码失败'));
      image.src = dataUrl;
    });
  }

  async function cropElementFromViewport(viewportDataUrl, rect) {
    if (!rect) return null;
    const vw = window.innerWidth;
    const vh = window.innerHeight;
    const x = Number(rect.x) || 0;
    const y = Number(rect.y) || 0;
    const width = Number(rect.width) || 0;
    const height = Number(rect.height) || 0;
    const left = Math.max(0, x);
    const top = Math.max(0, y);
    const right = Math.min(vw, x + width);
    const bottom = Math.min(vh, y + height);
    const cssWidth = right - left;
    const cssHeight = bottom - top;
    if (cssWidth < 1 || cssHeight < 1) return null;
    try {
      const image = await loadImage(viewportDataUrl);
      const imageWidth = image.naturalWidth || image.width;
      const imageHeight = image.naturalHeight || image.height;
      if (!imageWidth || !imageHeight || !vw || !vh) return null;
      const scaleX = imageWidth / vw;
      const scaleY = imageHeight / vh;
      const sourceX = left * scaleX;
      const sourceY = top * scaleY;
      const sourceWidth = cssWidth * scaleX;
      const sourceHeight = cssHeight * scaleY;
      if (sourceWidth < 1 || sourceHeight < 1) return null;
      const canvas = document.createElement('canvas');
      canvas.width = Math.max(1, Math.round(sourceWidth));
      canvas.height = Math.max(1, Math.round(sourceHeight));
      const ctx = canvas.getContext('2d');
      if (!ctx) return null;
      ctx.drawImage(image, sourceX, sourceY, sourceWidth, sourceHeight, 0, 0, canvas.width, canvas.height);
      return canvas.toDataURL('image/png');
    } catch (error) {
      console.warn('[acceptance-feedback] element crop failed', error);
      return null;
    }
  }

  async function captureSnapshotData(selectedElement) {
    const url = location.href;
    const title = document.title;
    const pageState = getPageState();
    const domHtml = buildDomHtml();
    const viewport = await captureVisibleTabClean();
    let elementShot = null;
    if (selectedElement && selectedElement.rect) {
      elementShot = await cropElementFromViewport(viewport, selectedElement.rect);
    }
    const screenshots = { viewport };
    if (elementShot) screenshots.element = elementShot;
    return { url, title, pageState, domHtml, screenshots };
  }

  async function saveReport(payload) {
    const json = JSON.stringify(payload);
    if (json.length <= SNAPSHOT_MESSAGE_LIMIT) {
      const response = await sendRuntimeMessage({ type: 'SAVE_REPORT', payload });
      if (!response || !response.ok) throw new Error((response && response.error) || '保存失败：扩展后台无响应');
      return response;
    }
    const uploadId = `u_${Date.now()}_${Math.random().toString(36).slice(2, 10)}`;
    const totalChunks = Math.ceil(json.length / UPLOAD_CHUNK_CHARS);
    try {
      let response = await sendRuntimeMessage({ type: 'UPLOAD_BEGIN', uploadId, totalChunks });
      if (!response || !response.ok) throw new Error((response && response.error) || '大文件上传初始化失败');
      for (let index = 0; index < totalChunks; index += 1) {
        const chunk = json.slice(index * UPLOAD_CHUNK_CHARS, (index + 1) * UPLOAD_CHUNK_CHARS);
        response = await sendRuntimeMessage({ type: 'UPLOAD_CHUNK', uploadId, index, chunk });
        if (!response || !response.ok) throw new Error((response && response.error) || '大文件上传失败');
      }
      response = await sendRuntimeMessage({ type: 'UPLOAD_COMMIT', uploadId });
      if (!response || !response.ok) throw new Error((response && response.error) || '保存失败：扩展后台无响应');
      return response;
    } catch (error) {
      try {
        await sendRuntimeMessage({ type: 'UPLOAD_ABORT', uploadId });
      } catch (ignored) {}
      throw error;
    }
  }

  // ---------------------------------------------------------------------------
  // Panel lifecycle
  // ---------------------------------------------------------------------------

  function closePanelAndReset() {
    state.panelOpen = false;
    state.busy = false;
    state.pickerActive = false;
    state.pickerHoverEl = null;
    state.pickerHoverInfo = null;
    state.selectedEl = null;
    state.selectedInfo = null;
    state.statusText = '';
    state.statusType = 'info';
    state.recording = null;
    state.mode = null;
    state.priority = 'P1';
    if (els) {
      els.panel.hidden = true;
      els.input.value = '';
      els.pickerBox.hidden = true;
      els.pickerLabel.hidden = true;
      els.status.hidden = true;
    }
    if (host) {
      host.style.setProperty('display', state.toastVisible ? 'block' : 'none', 'important');
    }
    removeHostIfIdle();
  }

  function recordingHasContent(rec) {
    if (!rec) return false;
    const pendingText = els && els.input ? els.input.value.trim() : '';
    const pendingInputs = rec.pendingInputs ? rec.pendingInputs.size : 0;
    const pendingMutation = rec.pendingMutation ? rec.pendingMutation.count : 0;
    return (
      rec.entries.length > 0 ||
      rec.events.length > 0 ||
      pendingInputs > 0 ||
      pendingMutation > 0 ||
      !!rec.pendingScroll ||
      !!state.selectedEl ||
      !!state.selectedInfo ||
      pendingText.length > 0
    );
  }

  function clearPersistedRecording() {
    try {
      sessionStorage.removeItem(RECORDING_STORAGE_KEY);
    } catch (error) {
      // Ignore storage access errors.
    }
  }

  function requestClosePanel() {
    if (state.busy) return;
    if (state.mode === 'recording' && state.recording) {
      const rec = state.recording;
      if (recordingHasContent(rec)) {
        let confirmed = false;
        try {
          confirmed = window.confirm('放弃本次录制？已记录的条目和页面操作将丢失。');
        } catch (error) {
          confirmed = false;
        }
        if (!confirmed) return;
      }
      abandonRecording();
      return;
    }
    closePanelAndReset();
  }

  function abandonRecording() {
    const rec = state.recording;
    if (rec) stopRecordingRuntime(rec);
    clearPersistedRecording();
    closePanelAndReset();
  }

  function openSnapshotPanel() {
    if (state.busy) return;
    if (state.recording) {
      if (state.panelOpen) {
        setStatus('录制进行中：继续 Add 或点击发送', 'info');
        updateUI();
      }
      return;
    }
    if (state.panelOpen && state.mode === 'snapshot') {
      focusInput();
      return;
    }
    if (state.panelOpen) closePanelAndReset();
    clearPersistedRecording();
    state.mode = 'snapshot';
    state.panelOpen = true;
    state.busy = false;
    state.pickerActive = false;
    state.priority = 'P1';
    state.selectedEl = null;
    state.selectedInfo = null;
    state.pickerHoverEl = null;
    state.pickerHoverInfo = null;
    state.statusText = '';
    state.statusType = 'info';
    ensureHost();
    showHost();
    if (els) {
      els.input.value = '';
      els.toast.hidden = true;
    }
    updateSelectionFromPage();
    updateUI();
    startHighlightLoop();
    focusInput();
  }

  // ---------------------------------------------------------------------------
  // Snapshot flow
  // ---------------------------------------------------------------------------

  async function sendSnapshot() {
    if (state.busy || !state.panelOpen || state.mode !== 'snapshot') return;
    state.busy = true;
    updateUI();
    setStatus('正在截取页面并保存…', 'info');
    try {
      const text = els && els.input ? els.input.value.trim() : '';
      const selectedElement = currentSelectedInfoForSave();
      const captured = await captureSnapshotData(selectedElement);
      const payload = {
        kind: 'snapshot',
        priority: state.priority,
        createdAt: new Date().toISOString(),
        url: captured.url,
        title: captured.title,
        text,
        pageState: captured.pageState,
        domHtml: captured.domHtml,
        screenshots: captured.screenshots,
      };
      if (selectedElement) payload.selectedElement = selectedElement;
      setStatus('保存中…', 'info');
      const response = await saveReport(payload);
      showToast(`已保存 #${response.id}`);
      closePanelAndReset();
    } catch (error) {
      state.busy = false;
      updateUI();
      setStatus(errorText(error), 'error');
      focusInput();
    }
  }

  // ---------------------------------------------------------------------------
  // Recording state, persistence and events
  // ---------------------------------------------------------------------------

  function createRecordingState(startedAt, createdAt, entries, events) {
    return {
      startedAt,
      createdAt,
      entries: Array.isArray(entries) ? entries : [],
      events: Array.isArray(events) ? events : [],
      lastUrl: location.href,
      pendingInputs: new Map(),
      recentInputs: new Map(),
      pendingMutation: { count: 0, targets: [], firstTime: null, timer: null },
      pendingScroll: null,
      scrollTimer: null,
      uiTimer: null,
      urlPollTimer: null,
      mutationObserver: null,
      persistenceDisabled: false,
    };
  }

  function pushEvent(rec, event) {
    if (!rec || state.recording !== rec || !rec.events) return false;
    if (rec.events.length >= MAX_EVENTS) return false;
    const output = { ...event };
    const rawTime = typeof event.timeMs === 'number' ? event.timeMs : elapsedMs(rec);
    output.timeMs = Math.max(0, Math.round(rawTime));
    rec.events.push(output);
    return true;
  }

  function flushPendingInput(rec, target) {
    if (!rec || !rec.pendingInputs) return;
    const pending = rec.pendingInputs.get(target);
    if (!pending) return;
    if (pending.timer) {
      clearTimeout(pending.timer);
      pending.timer = null;
    }
    rec.pendingInputs.delete(target);
    const pushed = pushEvent(rec, {
      timeMs: pending.firstTime,
      type: pending.type,
      selector: pending.selector,
      value: pending.value,
    });
    if (pushed && rec.recentInputs) {
      if (rec.recentInputs.size > 80 && !rec.recentInputs.has(target)) rec.recentInputs.clear();
      rec.recentInputs.set(target, {
        event: rec.events[rec.events.length - 1],
        at: Date.now(),
      });
    }
  }

  function flushAllPendingInputs(rec) {
    if (!rec || !rec.pendingInputs || rec.pendingInputs.size === 0) return;
    for (const target of Array.from(rec.pendingInputs.keys())) flushPendingInput(rec, target);
  }

  function flushPendingMutation(rec) {
    if (!rec || !rec.pendingMutation) return;
    const pending = rec.pendingMutation;
    if (pending.timer) {
      clearTimeout(pending.timer);
      pending.timer = null;
    }
    if (!pending.count) return;
    const event = {
      type: 'mutation',
      count: pending.count,
      targets: pending.targets.slice(),
    };
    if (pending.firstTime !== null) event.timeMs = pending.firstTime;
    pending.count = 0;
    pending.targets = [];
    pending.firstTime = null;
    pushEvent(rec, event);
  }

  function flushPendingScroll(rec) {
    if (!rec) return;
    if (rec.scrollTimer) {
      clearTimeout(rec.scrollTimer);
      rec.scrollTimer = null;
    }
    if (!rec.pendingScroll) return;
    const pending = rec.pendingScroll;
    rec.pendingScroll = null;
    pushEvent(rec, { ...pending, type: 'scroll' });
  }

  function checkUrlChange(rec) {
    if (!rec || state.recording !== rec) return;
    if (location.href === rec.lastUrl) return;
    const previous = rec.lastUrl;
    rec.lastUrl = location.href;
    pushEvent(rec, {
      type: 'url',
      url: location.href,
      title: document.title,
      from: previous,
    });
  }

  function flushAllPendingEvents(rec) {
    if (!rec || state.recording !== rec) return;
    checkUrlChange(rec);
    flushAllPendingInputs(rec);
    flushPendingMutation(rec);
    flushPendingScroll(rec);
    checkUrlChange(rec);
  }

  function handleMutations(rec, mutations) {
    if (state.recording !== rec) return;
    let changed = false;
    for (const mutation of mutations) {
      if (!mutation || !mutation.target) continue;
      if (isToolNode(mutation.target)) continue;
      const pending = rec.pendingMutation;
      pending.count += 1;
      if (pending.firstTime === null) pending.firstTime = elapsedMs(rec);
      if (pending.targets.length < 5) {
        const targetEl = mutation.target.nodeType === Node.ELEMENT_NODE
          ? mutation.target
          : mutation.target.parentElement;
        if (targetEl && !isToolNode(targetEl)) {
          const selector = safeSelector(targetEl);
          if (selector && !pending.targets.includes(selector)) pending.targets.push(selector);
        }
      }
      changed = true;
    }
    if (!changed) return;
    if (!rec.pendingMutation.timer) {
      rec.pendingMutation.timer = setTimeout(() => {
        rec.pendingMutation.timer = null;
        flushPendingMutation(rec);
      }, MUTATION_DEBOUNCE_MS);
    }
  }

  function startMutationObserver(rec) {
    if (typeof MutationObserver === 'undefined') return;
    try {
      rec.mutationObserver = new MutationObserver((mutations) => handleMutations(rec, mutations));
      rec.mutationObserver.observe(document.documentElement, {
        subtree: true,
        childList: true,
        attributes: true,
      });
    } catch (error) {
      rec.mutationObserver = null;
    }
  }

  function startRecordingRuntime(rec) {
    if (!rec) return;
    rec.lastUrl = rec.lastUrl || location.href;
    startMutationObserver(rec);
    rec.urlPollTimer = setInterval(() => checkUrlChange(rec), 100);
    rec.uiTimer = setInterval(() => {
      if (state.recording === rec) updateTitle();
    }, 250);
  }

  function stopRecordingRuntime(rec) {
    if (!rec) return;
    if (rec.uiTimer) clearInterval(rec.uiTimer);
    if (rec.urlPollTimer) clearInterval(rec.urlPollTimer);
    rec.uiTimer = null;
    rec.urlPollTimer = null;
    if (rec.mutationObserver) {
      try { rec.mutationObserver.disconnect(); } catch (error) {}
      rec.mutationObserver = null;
    }
    if (rec.scrollTimer) clearTimeout(rec.scrollTimer);
    rec.scrollTimer = null;
    if (rec.pendingMutation && rec.pendingMutation.timer) clearTimeout(rec.pendingMutation.timer);
    if (rec.pendingMutation) rec.pendingMutation.timer = null;
    if (rec.pendingInputs) {
      for (const pending of rec.pendingInputs.values()) {
        if (pending.timer) clearTimeout(pending.timer);
      }
      rec.pendingInputs.clear();
    }
  }

  function handleRecordClick(event) {
    const rec = state.recording;
    if (!rec || state.pickerActive) return;
    if (isToolEvent(event)) return;
    const el = elementFromEvent(event);
    if (!el) return;
    flushAllPendingEvents(rec);
    pushEvent(rec, {
      type: 'click',
      selector: safeSelector(el),
      tag: el.localName || el.tagName.toLowerCase(),
      text: textSnippet(el, 80),
      x: Math.round(event.clientX),
      y: Math.round(event.clientY),
      clientX: Math.round(event.clientX),
      clientY: Math.round(event.clientY),
    });
  }

  function readControlValue(el) {
    try {
      if (el instanceof HTMLInputElement) {
        const type = (el.getAttribute('type') || 'text').toLowerCase();
        if (type === 'password') return '••••';
        if (type === 'file') return '[file]';
        return String(el.value || '').slice(0, MAX_VALUE_LENGTH);
      }
      if (el instanceof HTMLTextAreaElement) {
        return String(el.value || '').slice(0, MAX_VALUE_LENGTH);
      }
      if (el instanceof HTMLSelectElement) {
        return String(el.value || '').slice(0, MAX_VALUE_LENGTH);
      }
      if (el.isContentEditable) {
        return String(el.innerText || el.textContent || '').replace(/\r\n/g, '\n').slice(0, MAX_VALUE_LENGTH);
      }
    } catch (error) {
      return '';
    }
    return '';
  }

  function handleRecordInput(event) {
    const rec = state.recording;
    if (!rec) return;
    if (isToolEvent(event)) return;
    let target = event.target;
    if (target && target.nodeType === Node.TEXT_NODE) target = target.parentElement;
    if (!(target instanceof Element)) return;
    const isField = (
      target instanceof HTMLInputElement ||
      target instanceof HTMLTextAreaElement ||
      target instanceof HTMLSelectElement ||
      target.isContentEditable ||
      target.getAttribute('contenteditable') !== null
    );
    if (!isField) return;
    if (target instanceof HTMLInputElement) {
      const type = (target.getAttribute('type') || 'text').toLowerCase();
      if (['button', 'submit', 'reset', 'image'].includes(type)) return;
    }
    const value = readControlValue(target);
    const selector = safeSelector(target);
    const now = Date.now();
    let pending = rec.pendingInputs.get(target);
    if (event.type === 'change' && !pending && rec.recentInputs) {
      const recent = rec.recentInputs.get(target);
      if (recent && recent.event && now - recent.at <= INPUT_DEBOUNCE_MS) {
        recent.event.value = value;
        recent.event.selector = selector;
        recent.event.type = 'change';
        recent.at = now;
        return;
      }
    }
    if (!pending) {
      pending = {
        firstTime: Math.max(0, Math.round(now - rec.startedAt)),
        type: event.type === 'change' ? 'change' : 'input',
        selector,
        value,
        timer: null,
      };
      rec.pendingInputs.set(target, pending);
    } else {
      pending.value = value;
      pending.selector = selector;
      pending.type = event.type === 'change' ? 'change' : 'input';
      if (pending.timer) {
        clearTimeout(pending.timer);
        pending.timer = null;
      }
    }
    if (event.type === 'change') {
      flushPendingInput(rec, target);
    } else {
      pending.timer = setTimeout(() => {
        pending.timer = null;
        flushPendingInput(rec, target);
      }, INPUT_DEBOUNCE_MS);
    }
  }

  function handleRecordScroll(event) {
    const rec = state.recording;
    if (!rec) return;
    if (isToolEvent(event)) return;
    const target = event.target;
    let info = null;
    if (target === document || target === window || target === document.documentElement || target === document.body) {
      info = {
        x: Math.round(window.scrollX || window.pageXOffset || 0),
        y: Math.round(window.scrollY || window.pageYOffset || 0),
      };
    } else if (target instanceof Element && !isToolNode(target)) {
      info = {
        selector: safeSelector(target),
        x: Math.round(target.scrollLeft || 0),
        y: Math.round(target.scrollTop || 0),
      };
    }
    if (!info) return;
    rec.pendingScroll = {
      timeMs: Math.max(0, Math.round(Date.now() - rec.startedAt)),
      ...info,
    };
    if (!rec.scrollTimer) {
      rec.scrollTimer = setTimeout(() => {
        rec.scrollTimer = null;
        flushPendingScroll(rec);
      }, SCROLL_THROTTLE_MS);
    }
  }

  function serializeRecordingState(rec) {
    return {
      version: 1,
      mode: 'recording',
      startedAt: rec.startedAt,
      createdAt: rec.createdAt,
      lastUrl: rec.lastUrl || location.href,
      priority: state.priority,
      pendingText: els && els.input ? els.input.value : '',
      selectedElement: state.selectedInfo || null,
      entries: rec.entries,
      events: rec.events,
    };
  }

  function persistRecordingNow() {
    const rec = state.recording;
    if (!rec || rec.persistenceDisabled) return;
    const data = serializeRecordingState(rec);
    try {
      sessionStorage.setItem(RECORDING_STORAGE_KEY, JSON.stringify(data));
    } catch (error) {
      rec.persistenceDisabled = true;
      try { sessionStorage.removeItem(RECORDING_STORAGE_KEY); } catch (ignored) {}
      console.warn('[acceptance-feedback] recording state is too large for sessionStorage; refresh restore is disabled for this recording', error);
    }
  }

  function onPageHide() {
    const rec = state.recording;
    if (!rec) return;
    try { flushAllPendingEvents(rec); } catch (error) {}
    persistRecordingNow();
  }

  function restoreRecordingIfAny() {
    let raw = null;
    try {
      raw = sessionStorage.getItem(RECORDING_STORAGE_KEY);
    } catch (error) {
      return;
    }
    if (!raw) return;
    let saved = null;
    try {
      saved = JSON.parse(raw);
    } catch (error) {
      clearPersistedRecording();
      return;
    }
    if (
      !saved ||
      saved.version !== 1 ||
      typeof saved.startedAt !== 'number' ||
      !Number.isFinite(saved.startedAt) ||
      !Array.isArray(saved.entries) ||
      !Array.isArray(saved.events)
    ) {
      clearPersistedRecording();
      return;
    }
    if (state.recording || state.panelOpen) return;

    const startedAt = saved.startedAt;
    const createdAt = typeof saved.createdAt === 'string' ? saved.createdAt : new Date(startedAt).toISOString();
    const rec = createRecordingState(startedAt, createdAt, saved.entries, saved.events);
    rec.lastUrl = typeof saved.lastUrl === 'string' ? saved.lastUrl : location.href;

    state.mode = 'recording';
    state.panelOpen = true;
    state.busy = false;
    state.priority = PRIORITIES.includes(saved.priority) ? saved.priority : 'P1';
    state.selectedInfo = saved.selectedElement && typeof saved.selectedElement === 'object' ? saved.selectedElement : null;
    state.selectedEl = null;
    if (state.selectedInfo && state.selectedInfo.selector) {
      try {
        const found = document.querySelector(state.selectedInfo.selector);
        if (found && !isToolNode(found)) {
          state.selectedEl = found;
          state.selectedInfo = collectElementInfo(found);
        }
      } catch (error) {
        // Keep the saved snapshot if the selector cannot be resolved.
      }
    }
    state.recording = rec;
    ensureHost();
    if (els) {
      els.input.value = typeof saved.pendingText === 'string' ? saved.pendingText : '';
      els.toast.hidden = true;
    }
    startRecordingRuntime(rec);
    if (rec.lastUrl !== location.href) {
      const previous = rec.lastUrl;
      rec.lastUrl = location.href;
      pushEvent(rec, {
        type: 'url',
        url: location.href,
        title: document.title,
        from: previous,
      });
    }
    updateSelectionFromPage();
    updateUI();
    startHighlightLoop();
    setStatus('已恢复录制', 'info');
    focusInput();
  }

  // ---------------------------------------------------------------------------
  // Recording flow
  // ---------------------------------------------------------------------------

  function startRecordingMode() {
    if (state.busy) return;
    if (state.recording) {
      if (state.panelOpen) {
        setStatus('录制进行中：继续 Add 或点击发送', 'info');
        updateUI();
      }
      return;
    }
    if (state.panelOpen && state.mode === 'snapshot') {
      const hasText = !!(els && els.input && els.input.value.trim());
      if (hasText || state.selectedEl || state.selectedInfo) {
        setStatus('请先关闭当前快照面板，再开始录制', 'error');
        return;
      }
      closePanelAndReset();
    }
    clearPersistedRecording();
    state.mode = 'recording';
    state.panelOpen = true;
    state.busy = false;
    state.pickerActive = false;
    state.priority = 'P1';
    state.selectedEl = null;
    state.selectedInfo = null;
    state.pickerHoverEl = null;
    state.pickerHoverInfo = null;
    state.statusText = '';
    state.statusType = 'info';
    const startedAt = Date.now();
    const rec = createRecordingState(startedAt, new Date(startedAt).toISOString(), [], []);
    state.recording = rec;
    ensureHost();
    showHost();
    if (els) {
      els.input.value = '';
      els.toast.hidden = true;
    }
    updateSelectionFromPage();
    startRecordingRuntime(rec);
    updateUI();
    startHighlightLoop();
    focusInput();
  }

  async function addRecordingEntry(options = {}) {
    const rec = state.recording;
    if (state.busy || !state.panelOpen || state.mode !== 'recording' || !rec) return false;
    state.busy = true;
    updateUI();
    setStatus('正在截取快照…', 'info');
    try {
      flushAllPendingEvents(rec);
      const text = els && els.input ? els.input.value.trim() : '';
      const selectedElement = currentSelectedInfoForSave();
      const index = rec.entries.length + 1;
      const timeMs = elapsedMs(rec);
      const captured = await captureSnapshotData(selectedElement);
      const entry = {
        index,
        timeMs,
        priority: state.priority,
        url: captured.url,
        title: captured.title,
        text,
        pageState: captured.pageState,
        domHtml: captured.domHtml,
        screenshots: captured.screenshots,
      };
      if (selectedElement) entry.selectedElement = selectedElement;
      rec.entries.push(entry);

      if (els) els.input.value = '';
      state.selectedEl = null;
      state.selectedInfo = null;
      state.pickerActive = false;
      state.pickerHoverEl = null;
      state.pickerHoverInfo = null;
      lastPageSelectionText = '';
      state.busy = false;
      updateUI();
      updateHighlights();
      setStatus(`已添加第 ${index} 条`, 'info');
      persistRecordingNow();
      if (!options.auto) focusInput();
      return true;
    } catch (error) {
      state.busy = false;
      updateUI();
      setStatus(errorText(error), 'error');
      focusInput();
      return false;
    }
  }

  async function sendRecording() {
    let rec = state.recording;
    if (state.busy || !state.panelOpen || state.mode !== 'recording' || !rec) return;
    const pendingText = els && els.input ? els.input.value.trim() : '';
    const hasPending = pendingText.length > 0 || !!state.selectedEl || !!state.selectedInfo;
    if (rec.entries.length === 0 && !hasPending) {
      setStatus('先 Add 至少一条快照再发送', 'error');
      focusInput();
      return;
    }
    if (hasPending) {
      const added = await addRecordingEntry({ auto: true });
      if (!added) return;
      rec = state.recording;
      if (!rec) return;
    }
    state.busy = true;
    updateUI();
    setStatus('正在发送录制…', 'info');
    try {
      flushAllPendingEvents(rec);
      const payload = {
        kind: 'recording',
        priority: state.priority,
        createdAt: rec.createdAt,
        url: location.href,
        title: document.title,
        text: '',
        durationMs: elapsedMs(rec),
        entries: rec.entries,
        events: rec.events,
      };
      const response = await saveReport(payload);
      stopRecordingRuntime(rec);
      clearPersistedRecording();
      showToast(`已保存 #${response.id}`);
      closePanelAndReset();
    } catch (error) {
      state.busy = false;
      updateUI();
      setStatus(errorText(error), 'error');
      focusInput();
    }
  }

  // ---------------------------------------------------------------------------
  // Keyboard shortcuts and runtime messages
  // ---------------------------------------------------------------------------

  function keyMatches(event, letter) {
    const key = (event.key || '').toLowerCase();
    return key === letter || event.code === `Key${letter.toUpperCase()}`;
  }

  function onGlobalKeyDown(event) {
    if (event.isComposing || event.keyCode === 229) return;

    if (event.key === 'Escape') {
      if (state.pickerActive) {
        event.preventDefault();
        event.stopPropagation();
        event.stopImmediatePropagation();
        stopPicker();
        return;
      }
      if (state.panelOpen) {
        if (state.busy) return;
        event.preventDefault();
        event.stopPropagation();
        event.stopImmediatePropagation();
        requestClosePanel();
        return;
      }
      return;
    }

    const now = performance.now();
    if (chordArmedAt && now - chordArmedAt > SHORTCUT_CHORD_MS) chordArmedAt = 0;

    if (event.metaKey && !event.ctrlKey && !event.altKey && keyMatches(event, 'b')) {
      chordArmedAt = now;
      event.preventDefault();
      event.stopPropagation();
      event.stopImmediatePropagation();
      return;
    }

    if (chordArmedAt && now - chordArmedAt <= SHORTCUT_CHORD_MS) {
      const isP = keyMatches(event, 'p');
      const isV = keyMatches(event, 'v');
      if ((isP || isV) && !event.ctrlKey && !event.altKey) {
        chordArmedAt = 0;
        event.preventDefault();
        event.stopPropagation();
        event.stopImmediatePropagation();
        if (isP) openSnapshotPanel();
        else startRecordingMode();
        return;
      }
      if (['Meta', 'Shift', 'Control', 'Alt'].includes(event.key)) return;
      chordArmedAt = 0;
    }
  }

  function onRuntimeMessage(message, sender, sendResponse) {
    if (!message || typeof message !== 'object') return false;
    if (message.type === 'OPEN_SNAPSHOT') {
      if (state.recording) {
        if (state.panelOpen) {
          setStatus('录制进行中：继续 Add 或点击发送', 'info');
          updateUI();
        }
        sendResponse({ ok: true, ignored: true });
        return false;
      }
      if (state.panelOpen && state.mode === 'snapshot') {
        focusInput();
        sendResponse({ ok: true });
        return false;
      }
      openSnapshotPanel();
      if (!state.panelOpen) {
        sendResponse({ ok: false });
        return false;
      }
      sendResponse({ ok: true });
      return false;
    }
    return false;
  }

  // ---------------------------------------------------------------------------
  // Global listeners and init
  // ---------------------------------------------------------------------------

  window.addEventListener('keydown', onGlobalKeyDown, true);
  document.addEventListener('selectionchange', onSelectionChange, true);

  window.addEventListener('mousemove', onPickerMove, true);
  window.addEventListener('click', onPickerClickCapture, true);
  window.addEventListener('pointerdown', onPickerPointerBlock, true);
  window.addEventListener('mousedown', onPickerPointerBlock, true);
  window.addEventListener('mouseup', onPickerPointerBlock, true);
  document.addEventListener('mouseleave', () => {
    if (state.pickerActive) setPickerHover(null);
  });

  window.addEventListener('click', handleRecordClick, true);
  window.addEventListener('input', handleRecordInput, true);
  window.addEventListener('change', handleRecordInput, true);
  window.addEventListener('scroll', handleRecordScroll, true);

  window.addEventListener('pagehide', onPageHide);
  window.addEventListener('beforeunload', onPageHide);
  chrome.runtime.onMessage.addListener(onRuntimeMessage);

  restoreRecordingIfAny();
})();
