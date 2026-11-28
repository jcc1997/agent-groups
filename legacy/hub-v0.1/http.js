// http.js — 极小的 HTTP 工具：路由、JSON 读写、CORS、错误响应。
// 只依赖 node 标准库；路由模式支持 /api/projects/:id/requirements 这种写法。

import { HttpError } from './errors.js';

/** handler 自己写完响应时（如 SSE）返回它，server 就不再补 JSON。 */
export const RESPONSE_HANDLED = Symbol('response-handled');

/** 全部放开 CORS：平台只跑在本机（docs/design.md §17）。 */
export function applyCors(res) {
  res.setHeader('Access-Control-Allow-Origin', '*');
  res.setHeader('Access-Control-Allow-Methods', 'GET, POST, PATCH, DELETE, OPTIONS');
  res.setHeader('Access-Control-Allow-Headers', 'Content-Type');
  res.setHeader('Access-Control-Max-Age', '86400');
}

export function sendJson(res, status, body) {
  if (res.writableEnded) return;
  const text = JSON.stringify(body);
  res.writeHead(status, {
    'Content-Type': 'application/json; charset=utf-8',
    'Content-Length': Buffer.byteLength(text),
  });
  res.end(text);
}

/** 统一错误出口：HttpError 用自带状态码，其它一律 500 并打日志。 */
export function sendError(res, err) {
  const status = err instanceof HttpError ? err.status : 500;
  if (status >= 500) console.error('[http] 未处理异常:', err);
  if (res.headersSent) {
    if (!res.writableEnded) res.end();
    return;
  }
  sendJson(res, status, { error: err instanceof Error ? err.message : String(err) });
}

/** 读 JSON 请求体；空 body 视为 {}，非对象（含数组）视为 400。 */
export function readJsonBody(req, limit = 1024 * 1024) {
  return new Promise((resolve, reject) => {
    let chunks = [];
    let size = 0;
    let tooLarge = false;
    req.on('data', (chunk) => {
      if (tooLarge) return; // 已经超限：继续收完但不占内存，让客户端能拿到 413
      size += chunk.length;
      if (size > limit) {
        tooLarge = true;
        chunks = [];
        return;
      }
      chunks.push(chunk);
    });
    req.on('end', () => {
      if (tooLarge) return reject(new HttpError(413, '请求体过大'));
      const raw = Buffer.concat(chunks).toString('utf8').trim();
      if (!raw) return resolve({});
      let parsed;
      try {
        parsed = JSON.parse(raw);
      } catch {
        return reject(new HttpError(400, '请求体不是合法 JSON'));
      }
      if (parsed === null || typeof parsed !== 'object' || Array.isArray(parsed)) {
        return reject(new HttpError(400, '请求体必须是 JSON 对象'));
      }
      resolve(parsed);
    });
    req.on('error', reject);
  });
}

/** 把 /a/:id/b 编译成正则，并记下参数顺序。 */
function compilePattern(pattern) {
  const keys = [];
  const source = pattern
    .split('/')
    .map((segment) => {
      if (segment.startsWith(':')) {
        keys.push(segment.slice(1));
        return '([^/]+)';
      }
      return segment.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
    })
    .join('/');
  return { regex: new RegExp(`^${source}$`), keys };
}

export class Router {
  constructor() {
    this.routes = [];
  }

  add(method, pattern, handler) {
    const { regex, keys } = compilePattern(pattern);
    this.routes.push({ method, pattern, regex, keys, handler });
    return this;
  }

  get(pattern, handler) {
    return this.add('GET', pattern, handler);
  }

  post(pattern, handler) {
    return this.add('POST', pattern, handler);
  }

  patch(pattern, handler) {
    return this.add('PATCH', pattern, handler);
  }

  /** 按注册顺序匹配；返回 {handler, params} 或 null。 */
  match(method, pathname) {
    for (const route of this.routes) {
      if (route.method !== method) continue;
      const matched = route.regex.exec(pathname);
      if (!matched) continue;
      const params = {};
      try {
        route.keys.forEach((key, index) => {
          params[key] = decodeURIComponent(matched[index + 1]);
        });
      } catch {
        throw new HttpError(400, '路径参数编码错误');
      }
      return { handler: route.handler, params };
    }
    return null;
  }
}
