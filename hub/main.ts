import fs from 'node:fs'
import { Bus } from '../platform/bus.ts'
import { loadConfig } from '../platform/config.ts'
import { startSocketServer } from '../platform/runtime-client.ts'
import { Trace } from '../platform/trace.ts'
import { openStore } from '../platform/store.ts'
import { AgentManager } from './agent-manager.ts'
import { dispatchPending } from './dispatch.ts'
import { startHttpServer } from './server.ts'
import { createServices } from './services.ts'
import { startHealthMonitor } from './health.ts'
import { startAttentionMonitor } from './attention.ts'
import { startCuratorWatcher } from './curator/watcher.ts'

async function main(): Promise<void> {
  const config = loadConfig()
  const store = openStore(config.dbPath)
  const services = createServices(store)
  const bus = new Bus()
  const trace = new Trace(`${config.home}/trace.jsonl`)
  const manager = new AgentManager(services, config, bus, trace)
  trace.write('hub.start', { pid: process.pid, port: config.port, home: config.home })

  fs.writeFileSync(config.pidPath, String(process.pid))

  const socketServer = await startSocketServer(config.socketPath, (frame, reply) => {
    manager.handleFrame(frame, reply)
  })

  const httpServer = await startHttpServer({
    host: config.host,
    port: config.port,
    bus,
    services,
    manager,
    trace,
    webDist: config.webDist,
    config,
  })

  const tick = setInterval(() => {
    void dispatchPending(services, manager, bus).catch((error) => console.error('[hub] dispatch tick failed', error))
  }, 500)

  const stopHealth = startHealthMonitor({ services, manager, trace })
  const stopAttention = startAttentionMonitor({ services, manager, trace })
  const stopCuratorWatcher = startCuratorWatcher({ services, config, trace })

  console.log(`[hub] listening http://${config.host}:${config.port}`)
  console.log(`[hub] home ${config.home}`)

  const shutdown = async (): Promise<void> => {
    console.log('[hub] shutting down')
    clearInterval(tick)
    stopHealth()
    stopAttention()
    stopCuratorWatcher()
    await httpServer.close()
    await socketServer.close()
    store.close()
    try {
      fs.unlinkSync(config.pidPath)
    } catch {
      // 已被删除
    }
    process.exit(0)
  }

  process.on('SIGINT', () => void shutdown())
  process.on('SIGTERM', () => void shutdown())
}

main().catch((error) => {
  console.error('[hub] fatal', error)
  process.exit(1)
})
