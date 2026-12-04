import fs from 'node:fs'
import http from 'node:http'
import path from 'node:path'
import type { Bus } from '../platform/bus.ts'
import type { AgentManager } from './agent-manager.ts'
import type { Services } from './services.ts'
import type { Trace } from '../platform/trace.ts'
import { handleApi } from './api.ts'
import type { PlatformConfig } from '../platform/config.ts'

export interface HttpServerOptions {
  host: string
  port: number
  bus: Bus
  services: Services
  manager: AgentManager
  trace: Trace
  webDist: string
  config: PlatformConfig
}

export interface HttpServerHandle {
  server: http.Server
  close(): Promise<void>
}

const MIME: Record<string, string> = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.json': 'application/json; charset=utf-8',
}

function serveStatic(webDist: string, req: http.IncomingMessage, res: http.ServerResponse): boolean {
  const url = new URL(req.url ?? '/', 'http://localhost')
  let pathname = decodeURIComponent(url.pathname)
  if (pathname === '/') pathname = '/index.html'
  const filePath = path.join(webDist, pathname)
  if (!filePath.startsWith(webDist)) {
    res.writeHead(403).end()
    return true
  }
  if (!fs.existsSync(filePath) || !fs.statSync(filePath).isFile()) return false
  res.writeHead(200, { 'content-type': MIME[path.extname(filePath)] ?? 'application/octet-stream' })
  fs.createReadStream(filePath).pipe(res)
  return true
}

function serveEvents(bus: Bus, req: http.IncomingMessage, res: http.ServerResponse): void {
  res.writeHead(200, {
    'content-type': 'text/event-stream; charset=utf-8',
    'cache-control': 'no-cache',
    connection: 'keep-alive',
  })
  res.write(': connected\n\n')
  const unsubscribe = bus.subscribe('event', (data) => {
    res.write(`data: ${JSON.stringify(data)}\n\n`)
  })
  const timer = setInterval(() => res.write(': ping\n\n'), 15000)
  req.on('close', () => {
    clearInterval(timer)
    unsubscribe()
  })
}

export async function startHttpServer(options: HttpServerOptions): Promise<HttpServerHandle> {
  const { bus, services, manager, trace, webDist, config } = options
  const server = http.createServer((req, res) => {
    const url = new URL(req.url ?? '/', 'http://localhost')
    if (url.pathname.startsWith('/api/') && url.pathname !== '/api/events') {
      const startedAt = Date.now()
      res.on('finish', () => {
        trace.write('http', { method: req.method, path: url.pathname, status: res.statusCode, ms: Date.now() - startedAt })
      })
    }

    if (url.pathname === '/api/events') {
      serveEvents(bus, req, res)
      return
    }

    void handleApi(req, res, { bus, services, manager, trace, config }).then((handled) => {
      if (handled) return
      if (serveStatic(webDist, req, res)) return
      res.writeHead(404, { 'content-type': 'application/json; charset=utf-8' })
      res.end(JSON.stringify({ ok: false, error: { code: 'NOT_FOUND', message: '没有这个路径', hint: '先跑 npm run build:web' } }))
    })
  })

  await new Promise<void>((resolve, reject) => {
    server.once('error', reject)
    server.listen(options.port, options.host, () => resolve())
  })

  return {
    server,
    close: () => new Promise<void>((resolve) => server.close(() => resolve())),
  }
}
