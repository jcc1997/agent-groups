#!/usr/bin/env node
// server.js — hub 进程入口：装配 store / SSE / 路由，监听本机端口。
//
// 环境变量：
//   PORT          监听端口，默认 7701
//   HOST          监听地址，默认 127.0.0.1（只跑本机，见 docs/design.md §17）
//   HUB_DATA_DIR  数据目录，默认 hub/data（冒烟脚本用临时目录覆盖）

import http from 'node:http';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

import { Store } from './store.js';
import { SseHub } from './sse.js';
import { Router, readJsonBody, sendJson, sendError, applyCors, RESPONSE_HANDLED } from './http.js';
import { registerRoutes } from './routes.js';
import { HttpError } from './errors.js';

const HUB_DIR = path.dirname(fileURLToPath(import.meta.url));
const PORT = Number(process.env.PORT || 7701);
const HOST = process.env.HOST || '127.0.0.1';
const DATA_DIR = process.env.HUB_DATA_DIR ? path.resolve(process.env.HUB_DATA_DIR) : path.join(HUB_DIR, 'data');
const BODY_METHODS = new Set(['POST', 'PUT', 'PATCH', 'DELETE']);

if (!Number.isInteger(PORT) || PORT < 0 || PORT > 65535) {
  console.error(`[hub] PORT 不合法: ${process.env.PORT}`);
  process.exit(1);
}

const store = new Store(DATA_DIR);
store.load();

const sse = new SseHub(store);
store.on('event', (event) => sse.broadcast(event));

const router = new Router();
registerRoutes(router, { store, sse });

const server = http.createServer(async (req, res) => {
  applyCors(res);

  // 预检请求直接放行（CORS 全开，只跑本机）。
  if (req.method === 'OPTIONS') {
    res.writeHead(204);
    res.end();
    return;
  }

  let url;
  try {
    url = new URL(req.url || '/', `http://${req.headers.host || HOST}`);
  } catch {
    sendError(res, new HttpError(400, '无法解析的 URL'));
    return;
  }

  try {
    const method = req.method || 'GET';
    const matched = router.match(method, url.pathname);
    if (!matched) throw new HttpError(404, `未知接口: ${method} ${url.pathname}`);

    const body = BODY_METHODS.has(method) ? await readJsonBody(req) : {};
    const result = await matched.handler({
      req,
      res,
      params: matched.params,
      query: url.searchParams,
      body,
    });
    if (result !== RESPONSE_HANDLED) sendJson(res, 200, result);
  } catch (err) {
    sendError(res, err);
  }
});

server.on('error', (err) => {
  if (err.code === 'EADDRINUSE') {
    console.error(`[hub] 端口 ${PORT} 已被占用，可用 PORT=<port> 换一个`);
  } else {
    console.error('[hub] 启动失败:', err);
  }
  process.exit(1);
});

server.listen(PORT, HOST, () => {
  console.log(`[hub] listening on http://${HOST}:${PORT}`);
  console.log(`[hub] data dir: ${DATA_DIR}`);
});

// 收到退出信号后先关 SSE 连接，再关 HTTP server，避免客户端挂死。
let closing = false;
function shutdown(signal) {
  if (closing) return;
  closing = true;
  console.log(`[hub] 收到 ${signal}，正在关闭…`);
  sse.close();
  server.close(() => process.exit(0));
  setTimeout(() => process.exit(0), 2000).unref();
}

process.on('SIGINT', () => shutdown('SIGINT'));
process.on('SIGTERM', () => shutdown('SIGTERM'));
