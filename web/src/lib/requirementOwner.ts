import type { Requirement } from '../api/types'

/**
 * Requirement owner + in-flight view helpers.
 *
 * The Hub derives `ownerStatus`, `inFlight`, `inFlightTaskIds` etc. on every
 * requirement read (list, detail, MCP). These pure helpers turn that
 * projection into display labels, a concise warning and the exact claim /
 * Boss-override guidance shown in the UI. They also tolerate older payloads
 * that lack the projection (derive from ownerAgentId / task counts).
 */

export type RequirementOwnerStatus = 'active' | 'left' | 'archived' | 'none'
export type RequirementOwnerTone = 'ok' | 'warn' | 'bad' | 'muted'
export type RequirementOwnerWarningTone = 'danger' | 'warn' | 'info' | 'claim'

export interface RequirementOwnerWarning {
  tone: RequirementOwnerWarningTone
  title: string
  detail: string
}

export interface RequirementOwnerView {
  status: RequirementOwnerStatus
  statusLabel: string
  statusTone: RequirementOwnerTone
  /** Resolved owner name/id, or "未分配负责人" for an unowned requirement. */
  ownerLabel: string
  inFlight: boolean
  /** e.g. "进行中工作 2 · 负责人运行中"; empty when not in flight (in_progress task). */
  inFlightLabel: string
  inFlightTaskCount: number
  inFlightTaskIds: string[]
  ownerRunning: boolean
  /** True only for another active leader's requirement with an in_progress task. */
  protectedInFlight: boolean
  /** Leaders may claim any requirement that is not protected in flight. */
  canLeaderClaim: boolean
  /** MCP ownership guidance when the requirement is not protected; empty otherwise. */
  claimHint: string
  warning: RequirementOwnerWarning
  /** Boss-only override endpoint for this requirement. */
  overridePath: string
  /** Boss override guidance shown when the in-flight guard applies. */
  overrideHint: string
}

const OWNER_STATUS_LABELS: Record<RequirementOwnerStatus, string> = {
  active: '在职',
  left: '已离开',
  archived: '已归档',
  none: '无负责人',
}

const OWNER_STATUS_TONES: Record<RequirementOwnerStatus, RequirementOwnerTone> = {
  active: 'ok',
  left: 'bad',
  archived: 'muted',
  none: 'warn',
}

export function requirementOwnerStatus(
  requirement: Pick<Requirement, 'ownerStatus' | 'ownerAgentId'>,
): RequirementOwnerStatus {
  const raw = (requirement.ownerStatus ?? '').toLowerCase()
  if (raw === 'active' || raw === 'left' || raw === 'archived' || raw === 'none') return raw
  return requirement.ownerAgentId ? 'active' : 'none'
}

export function requirementOwnerLabel(requirement: Pick<Requirement, 'ownerStatus' | 'ownerAgentId' | 'ownerName'>): string {
  const status = requirementOwnerStatus(requirement)
  if (status === 'none') return '未分配负责人'
  return requirement.ownerName?.trim() || requirement.ownerAgentId?.trim() || '未知负责人'
}

export function requirementOwnerInFlight(requirement: Pick<Requirement, 'inFlight' | 'inFlightTaskCount' | 'ownerRunning'>): boolean {
  if (typeof requirement.inFlight === 'boolean') return requirement.inFlight
  // ownerRunning is informational only: only explicitly marked in_progress
  // work makes a requirement in flight.
  return (requirement.inFlightTaskCount ?? 0) > 0
}

export function requirementOwnerView(requirement: Requirement): RequirementOwnerView {
  const status = requirementOwnerStatus(requirement)
  const ownerLabel = requirementOwnerLabel(requirement)
  const inFlightTaskIds = Array.isArray(requirement.inFlightTaskIds)
    ? requirement.inFlightTaskIds.filter((id) => typeof id === 'string' && id.trim() !== '')
    : []
  const inFlightTaskCount = requirement.inFlightTaskCount ?? inFlightTaskIds.length
  const ownerRunning = Boolean(requirement.ownerRunning)
  const inFlight = requirementOwnerInFlight(requirement)
  const protectedInFlight = status === 'active' && inFlight
  // Not protected (no in_progress task, or unowned/stale owner) => leaders and
  // the secretary may claim/transfer/release. Only an active other owner with
  // in_progress work is protected.
  const canLeaderClaim = !protectedInFlight
  const overridePath = `/api/v1/requirements/${encodeURIComponent(requirement.id)}/owner`

  const taskParts: string[] = []
  if (inFlightTaskCount > 0) {
    const firstIds = inFlightTaskIds.slice(0, 2).join('、')
    const more = inFlightTaskIds.length > 2 ? ' 等' : ''
    taskParts.push(`进行中工作 ${inFlightTaskCount}${firstIds ? `（${firstIds}${more}）` : ''}`)
  }
  const inFlightReason = taskParts.join('；') || '进行中工作'
  const inFlightParts = [...taskParts]
  if (inFlight && ownerRunning) inFlightParts.push('负责人运行中')
  const inFlightLabel = inFlight ? inFlightParts.join(' · ') || '进行中工作' : ''
  const ownerRunningNote = ownerRunning
    ? '负责人当前在运行（ownerRunning 仅为信息展示，不构成 in-flight，也不锁定归属）。'
    : ''

  let warning: RequirementOwnerWarning
  if (status === 'active' && inFlight) {
    warning = {
      tone: 'danger',
      title: '负责人正在处理中，其他人暂不可认领或接管',
      detail:
        `${ownerLabel} 是当前在职负责人，需求处于 in-flight（${inFlightReason}）。` +
        '除负责人本人（及其授权 niuma 继续处理自己的任务）外，其他非 Boss 的 leader / secretary ' +
        '的认领、转移、释放、需求信息修改或任务变更（requirement_owner / requirement_update / task_* 工具）会被拒绝；' +
        '白板写入不在该拦截范围。如确需变更归属，由 Boss 显式覆盖所有权（必填 reason / scope，写入审计，不发放绕过 token）。' +
        'in-flight 仅由 in_progress 任务判定；ownerRunning 仅为运行状态信息，不锁定归属。',
    }
  } else if (status === 'active') {
    warning = {
      tone: 'info',
      title: '由在职 leader 负责，当前没有进行中工作',
      detail:
        `${ownerLabel} 是当前在职负责人，目前没有 in_progress 任务（未被标为正在工作）。` +
        `${ownerRunningNote}` +
        'leader / secretary 可经 MCP requirement_owner 修改归属：leader 可 claim 归自己、transfer 给在职 leader 或 release 为无主；' +
        'secretary 可 claim（指定在职 leader）/ transfer / release。',
    }
  } else if (status === 'left') {
    warning = {
      tone: 'warn',
      title: '原负责人已离开，可认领',
      detail:
        `${ownerLabel} 已离开或不再是 leader（旧 owner 残留），需求可被认领：` +
        `leader 可 claim 归自己，secretary 可指定在职 leader 接手。历史任务、分支和验收证据都会保留` +
        `${inFlight ? `；仍有 ${inFlightReason}，认领后继续生效` : ''}。`,
    }
  } else if (status === 'archived') {
    warning = {
      tone: 'warn',
      title: '原负责人已归档，可认领',
      detail:
        `${ownerLabel} 已归档，不再是在职负责人，需求可被认领/转交：` +
        `leader 可 claim 归自己，secretary 可指定在职 leader。历史任务、分支和验收证据都会保留` +
        `${inFlight ? `；仍有 ${inFlightReason}，认领后继续生效` : ''}。`,
    }
  } else {
    warning = {
      tone: 'claim',
      title: '无负责人，可认领',
      detail:
        '需求尚未归属任何 leader。leader 可 claim 认领归自己；secretary 可指定在职 leader。' +
        `认领后其他人在 in-flight 期间不可接管${inFlight ? `（当前有 ${inFlightReason}）` : ''}。`,
    }
  }

  return {
    status,
    statusLabel: OWNER_STATUS_LABELS[status],
    statusTone: OWNER_STATUS_TONES[status],
    ownerLabel,
    inFlight,
    inFlightLabel,
    inFlightTaskCount,
    inFlightTaskIds,
    ownerRunning,
    protectedInFlight,
    canLeaderClaim,
    claimHint: canLeaderClaim
      ? 'MCP：requirement_owner { requirementId, action: "claim" | "transfer" | "release" }（无 in_progress 任务时 leader/secretary 可 claim/transfer/release；leader 可 claim 归自己，secretary 需传 ownerAgentId 指定在职 leader）'
      : '',
    warning,
    overridePath,
    overrideHint: protectedInFlight
      ? `Boss 覆盖：POST ${overridePath}（Boss token；body: { ownerAgentId, reason, scope }；ownerAgentId 传空字符串表示释放）`
      : '',
  }
}
