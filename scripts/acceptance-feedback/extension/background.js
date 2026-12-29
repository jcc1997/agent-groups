'use strict';

// Local helper contract: POST http://127.0.0.1:4178/api/reports
// helperBaseUrl can optionally be set in chrome.storage.local for testing on another port.
const DEFAULT_HELPER_BASE = 'http://127.0.0.1:4178';
const UPLOAD_TTL_MS = 120000;

const uploads = new Map();
let captureQueue = Promise.resolve();
let lastCaptureAt = 0;

function sleep(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

async function getHelperBase() {
  try {
    const stored = await chrome.storage.local.get('helperBaseUrl');
    const value = stored && typeof stored.helperBaseUrl === 'string' ? stored.helperBaseUrl.trim() : '';
    if (/^http:\/\/(127\.0\.0\.1|localhost):\d{1,5}$/.test(value)) return value.replace(/\/+$/, '');
  } catch {
    // Ignore storage errors and fall back to the contract default.
  }
  return DEFAULT_HELPER_BASE;
}

function cleanupUpload(uploadId) {
  const upload = uploads.get(uploadId);
  if (upload && upload.timer) clearTimeout(upload.timer);
  uploads.delete(uploadId);
}

async function postReportJson(json) {
  const base = await getHelperBase();
  const controller = new AbortController();
  const timeout = setTimeout(() => controller.abort(), 120000);
  try {
    const response = await fetch(`${base}/api/reports`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: json,
      signal: controller.signal,
    });
    let text = '';
    try {
      text = await response.text();
    } catch {
      // Ignore an empty/unreadable body; status still tells us what happened.
    }
    let data = null;
    if (text) {
      try {
        data = JSON.parse(text);
      } catch {
        data = null;
      }
    }
    if (!response.ok) {
      const detail = data && data.error ? String(data.error) : text ? text.slice(0, 300).trim() : '';
      const prefix = response.status === 400 || response.status === 413 ? '校验失败' : '本地助手错误';
      const message = detail ? (detail.startsWith(prefix) ? detail : `${prefix}：${detail}`) : `${prefix}（HTTP ${response.status}）`;
      return { ok: false, status: response.status, error: message };
    }
    if (!data || data.ok !== true) {
      const detail = data && data.error ? String(data.error) : '返回格式异常';
      return { ok: false, status: response.status, error: `保存失败：${detail}` };
    }
    return data;
  } catch (error) {
    if (error && error.name === 'AbortError') {
      return { ok: false, error: '连接本地助手超时，请确认 node server.mjs 正在运行' };
    }
    return {
      ok: false,
      error: `助手未连接：请先在 .dev/acceptance-feedback 下运行 node server.mjs（${base}）`,
    };
  } finally {
    clearTimeout(timeout);
  }
}

function captureVisibleTabThrottled(windowId) {
  const run = async () => {
    for (let attempt = 0; attempt < 2; attempt += 1) {
      const wait = Math.max(0, 560 - (Date.now() - lastCaptureAt));
      if (wait > 0) await sleep(wait);
      lastCaptureAt = Date.now();
      try {
        if (typeof windowId === 'number') {
          return await chrome.tabs.captureVisibleTab(windowId, { format: 'png' });
        }
        return await chrome.tabs.captureVisibleTab({ format: 'png' });
      } catch (error) {
        const message = error && error.message ? error.message : String(error);
        if (attempt === 0 && /MAX_CAPTURE_VISIBLE_TAB_CALLS_PER_SECOND|rate/i.test(message)) {
          await sleep(650);
          continue;
        }
        throw error;
      }
    }
    throw new Error('截图失败：截图频率受限');
  };
  const next = captureQueue.then(run, run);
  captureQueue = next.catch(() => {});
  return next;
}

chrome.action.onClicked.addListener((tab) => {
  if (!tab || typeof tab.id !== 'number') return;
  const openSnapshot = () => chrome.tabs.sendMessage(tab.id, { type: 'OPEN_SNAPSHOT' });
  openSnapshot().catch(async () => {
    try {
      await chrome.scripting.executeScript({ target: { tabId: tab.id }, files: ['content.js'] });
      await openSnapshot();
    } catch (error) {
      console.warn('[acceptance-feedback] failed to open snapshot panel', error);
    }
  });
});

chrome.runtime.onMessage.addListener((message, sender, sendResponse) => {
  if (!message || typeof message !== 'object') return false;

  if (message.type === 'CAPTURE_VISIBLE_TAB') {
    const windowId = sender && sender.tab ? sender.tab.windowId : undefined;
    captureVisibleTabThrottled(windowId)
      .then((dataUrl) => {
        if (typeof dataUrl !== 'string' || !dataUrl.startsWith('data:image/')) {
          sendResponse({ ok: false, error: '截图失败：未获得有效图片' });
          return;
        }
        sendResponse({ ok: true, dataUrl });
      })
      .catch((error) => {
        const detail = error && error.message ? error.message : String(error);
        sendResponse({ ok: false, error: `截图失败：${detail}` });
      });
    return true;
  }

  if (message.type === 'SAVE_REPORT') {
    let json;
    try {
      json = JSON.stringify(message.payload);
      if (!json || json.length < 2) throw new Error('empty payload');
    } catch {
      sendResponse({ ok: false, error: '保存失败：请求数据无效' });
      return false;
    }
    postReportJson(json).then(sendResponse, (error) => {
      sendResponse({ ok: false, error: `保存失败：${error && error.message ? error.message : String(error)}` });
    });
    return true;
  }

  if (message.type === 'UPLOAD_BEGIN') {
    const uploadId = typeof message.uploadId === 'string' ? message.uploadId : '';
    const totalChunks = Number(message.totalChunks);
    if (!uploadId || !Number.isInteger(totalChunks) || totalChunks < 1) {
      sendResponse({ ok: false, error: '大文件上传参数无效' });
      return false;
    }
    cleanupUpload(uploadId);
    const timer = setTimeout(() => cleanupUpload(uploadId), UPLOAD_TTL_MS);
    uploads.set(uploadId, {
      totalChunks,
      chunks: new Array(totalChunks),
      received: 0,
      timer,
    });
    sendResponse({ ok: true });
    return false;
  }

  if (message.type === 'UPLOAD_CHUNK') {
    const upload = uploads.get(message.uploadId);
    if (!upload) {
      sendResponse({ ok: false, error: '上传会话已过期，请重试' });
      return false;
    }
    const index = Number(message.index);
    if (!Number.isInteger(index) || index < 0 || index >= upload.totalChunks || typeof message.chunk !== 'string') {
      sendResponse({ ok: false, error: '大文件上传分片无效' });
      return false;
    }
    if (upload.chunks[index] === undefined) upload.received += 1;
    upload.chunks[index] = message.chunk;
    sendResponse({ ok: true });
    return false;
  }

  if (message.type === 'UPLOAD_COMMIT') {
    const uploadId = message.uploadId;
    const upload = uploads.get(uploadId);
    if (!upload) {
      sendResponse({ ok: false, error: '上传会话已过期，请重试' });
      return false;
    }
    if (upload.received !== upload.totalChunks || upload.chunks.some((chunk) => typeof chunk !== 'string')) {
      sendResponse({ ok: false, error: '大文件上传分片不完整，请重试' });
      return false;
    }
    const json = upload.chunks.join('');
    cleanupUpload(uploadId);
    postReportJson(json).then(sendResponse, (error) => {
      sendResponse({ ok: false, error: `保存失败：${error && error.message ? error.message : String(error)}` });
    });
    return true;
  }

  if (message.type === 'UPLOAD_ABORT') {
    cleanupUpload(message.uploadId);
    sendResponse({ ok: true });
    return false;
  }

  return false;
});
