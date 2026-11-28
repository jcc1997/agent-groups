import type { Acceptance } from '../platform/contracts.ts'
import { memoryCapture } from '../modules/work/knowledge.ts'
import type { AgentManager } from './agent-manager.ts'
import type { Services } from './services.ts'

/**
 * 验收通过后的联动：关需求 → 停该 leader 下属 → 写知识（MVP 先记审计）。
 * 由 HTTP/API 层调用；模块之间不互相订阅事件。
 */
export async function onAcceptanceAccepted(services: Services, manager: AgentManager, acceptance: Acceptance): Promise<{ requirementClosed: boolean; stoppedAgents: string[]; kbWritten: boolean }> {
  const requirement = services.work.getRequirement(acceptance.requirementId)
  const closed = services.work.closeRequirement(requirement.id)
  const stopped: string[] = []
  for (const worker of services.agent.listSubordinates(services.store, acceptance.leaderId)) {
    try {
      await manager.stop(worker.id)
      stopped.push(worker.id)
    } catch {
      // 已经离线就跳过
    }
  }
  let kbWritten = false
  try {
    memoryCapture({
      projectId: requirement.projectId,
      agentId: acceptance.leaderId,
      text: [
        `需求「${requirement.title}」验收通过。`,
        `验收摘要：${acceptance.summary}`,
        `验收分支：${acceptance.branch}`,
        `证据：${acceptance.evidence}`,
      ].join('\n'),
      kind: 'decision',
      scope: requirement.id,
      refs: [requirement.id, acceptance.id],
    })
    kbWritten = true
  } catch {
    // 知识库不可用时不影响验收闭环，审计里记录
  }
  services.store.run(
    'INSERT INTO audits(actor_id, action, detail, ts) VALUES(?,?,?,?)',
    acceptance.leaderId,
    'acceptance.accepted',
    JSON.stringify({ requirementId: requirement.id, acceptanceId: acceptance.id, stopped, kbWritten }),
    new Date().toISOString(),
  )
  return { requirementClosed: closed.status === 'closed', stoppedAgents: stopped, kbWritten }
}
