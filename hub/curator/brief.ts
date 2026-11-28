// 给 leader 的「记忆摘要」：项目 profile + boss memory + 最近决策。
// 用途：boss 直聊投递、requirement_read/task_read 自动附带，让 agent 不用主动查也能看到。
import * as bossMemory from '../../modules/boss-memory/index.ts'
import { readProjectProfile } from '../../modules/work/knowledge.ts'
import type { Services } from '../services.ts'

/** 找到某个 leader 当前负责的项目：优先 open 需求，其次最新需求；只有一个项目时兜底。 */
export function resolveProjectForLeader(services: Services, leaderAgentId: string): string | null {
  let fallback: string | null = null
  for (const project of services.work.listProjects()) {
    const requirements = services.work.listRequirements(project.id)
    const owned = requirements.filter((requirement) => requirement.ownerAgentId === leaderAgentId)
    if (owned.some((requirement) => requirement.status === 'open')) return project.id
    if (!fallback && owned.length > 0) fallback = project.id
  }
  if (fallback) return fallback
  const projects = services.work.listProjects()
  return projects.length === 1 ? projects[0]!.id : null
}

export function buildMemoryBrief(services: Services, projectId: string, limitBytes = 2400): string {
  const parts: string[] = []
  const profile = readProjectProfile(projectId)
  if (profile?.text.trim()) parts.push(`## 项目 profile\n${profile.text.trim()}`)
  const memories = bossMemory.listBossMemories(services.store, projectId)
  if (memories.length > 0) {
    const rendered = bossMemory.renderBossMemories(memories, 1200)
    if (rendered.text.trim()) parts.push(`## boss 记忆（当前有效）\n${rendered.text.trim()}`)
  }
  try {
    const decisions = services.knowledge
      .kbIndex(projectId)
      .filter((entry) => entry.type === 'memory' && entry.kind === 'decision')
      .slice(0, 3)
    if (decisions.length > 0) {
      parts.push(`## 最近决策\n${decisions.map((entry) => `- ${entry.title}`).join('\n')}`)
    }
  } catch {
    // 知识库还没初始化时忽略
  }
  if (parts.length === 0) return ''
  const text = parts.join('\n\n')
  return Buffer.byteLength(text, 'utf8') <= limitBytes ? text : `${text.slice(0, limitBytes)}…`
}
