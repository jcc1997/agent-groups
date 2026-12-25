import type { Issue } from '../api/types'

/**
 * Issue owner + in-flight view helpers.
 *
 * The Hub derives `ownerStatus`, `inFlight`, `inFlightTaskIds` etc. on every
 * issue read (list, detail, MCP). These pure helpers turn that
 * projection into display labels, a concise warning and the exact claim /
 * Boss-override guidance shown in the UI. They also tolerate older payloads
 * that lack the projection (derive from ownerAgentId / task counts).
 */

export type IssueOwnerStatus = 'active' | 'left' | 'archived' | 'none'
export type IssueOwnerTone = 'ok' | 'warn' | 'bad' | 'muted'
export type IssueOwnerWarningTone = 'danger' | 'warn' | 'info' | 'claim'

export interface IssueOwnerWarning {
  tone: IssueOwnerWarningTone
  title: string
  detail: string
}

export interface IssueOwnerView {
  status: IssueOwnerStatus
  statusLabel: string
  statusTone: IssueOwnerTone
  /** Resolved owner name/id, or "未分配负责人" for an unowned issue. */
  ownerLabel: string
  inFlight: boolean
  /** e.g. "进行中工作 2 · 负责人运行中"; empty when not in flight (in_progress task). */
  inFlightLabel: string
  inFlightTaskCount: number
  inFlightTaskIds: string[]
  ownerRunning: boolean
  /** True only for another active leader's issue with an in_progress task. */
  protectedInFlight: boolean
  /** Leaders may claim any issue that is not protected in flight. */
  canLeaderClaim: boolean
  /** MCP ownership guidance when the issue is not protected; empty otherwise. */
  claimHint: string
  warning: IssueOwnerWarning
  /** Boss-only override endpoint for this issue. */
  overridePath: string
  /** Boss override guidance shown when the in-flight guard applies. */
  overrideHint: string
}

const OWNER_STATUS_LABELS: Record<IssueOwnerStatus, string> = {
  active: '在职',
  left: '已离开',
  archived: '已归档',
  none: '无负责人',
}

const OWNER_STATUS_TONES: Record<IssueOwnerStatus, IssueOwnerTone> = {
  active: 'ok',
  left: 'bad',
  archived: 'muted',
  none: 'warn',
}

export function issueOwnerStatus(
  issue: Pick<Issue, 'ownerStatus' | 'ownerAgentId'>,
): IssueOwnerStatus {
  const raw = (issue.ownerStatus ?? '').toLowerCase()
  if (raw === 'active' || raw === 'left' || raw === 'archived' || raw === 'none') return raw
  return issue.ownerAgentId ? 'active' : 'none'
}

export function issueOwnerLabel(issue: Pick<Issue, 'ownerStatus' | 'ownerAgentId' | 'ownerName'>): string {
  const status = issueOwnerStatus(issue)
  if (status === 'none') return '未分配负责人'
  return issue.ownerName?.trim() || issue.ownerAgentId?.trim() || '未知负责人'
}

export function issueOwnerInFlight(issue: Pick<Issue, 'inFlight' | 'inFlightTaskCount' | 'ownerRunning'>): boolean {
  if (typeof issue.inFlight === 'boolean') return issue.inFlight
  // ownerRunning is informational only: only explicitly marked in_progress
  // work makes an issue in flight.
  return (issue.inFlightTaskCount ?? 0) > 0
}

export function issueOwnerView(issue: Issue): IssueOwnerView {
  const status = issueOwnerStatus(issue)
  const ownerLabel = issueOwnerLabel(issue)
  const inFlightTaskIds = Array.isArray(issue.inFlightTaskIds)
    ? issue.inFlightTaskIds.filter((id) => typeof id === 'string' && id.trim() !== '')
    : []
  const inFlightTaskCount = issue.inFlightTaskCount ?? inFlightTaskIds.length
  const ownerRunning = Boolean(issue.ownerRunning)
  const inFlight = issueOwnerInFlight(issue)
  const protectedInFlight = status === 'active' && inFlight
  // Not protected (no in_progress task, or unowned/stale owner) => leaders and
  // the cos may claim/transfer/release. Only an active other owner with
  // in_progress work is protected.
  const canLeaderClaim = !protectedInFlight
  const overridePath = `/api/v1/issues/${encodeURIComponent(issue.id)}/owner`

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

  let warning: IssueOwnerWarning
  if (status === 'active' && inFlight) {
    warning = {
      tone: 'danger',
      title: '负责人正在处理中，其他人暂不可认领或接管',
      detail:
        `${ownerLabel} 是当前在职负责人，issue 处于 in-flight（${inFlightReason}）。` +
        '除负责人本人（及其授权 niuma 继续处理自己的任务）外，其他非 Boss 的 leader / CoS ' +
        '的认领、转移、释放、issue 信息修改或任务变更（issue_owner / issue_update / task_* 工具）会被拒绝；' +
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
        'leader / CoS 可经 MCP issue_owner 修改归属：leader 可 claim 归自己、transfer 给在职 leader 或 release 为无主；' +
        'CoS 可 claim（指定在职 leader）/ transfer / release。',
    }
  } else if (status === 'left') {
    warning = {
      tone: 'warn',
      title: '原负责人已离开，可认领',
      detail:
        `${ownerLabel} 已离开或不再是 leader（旧 owner 残留），issue 可被认领：` +
        `leader 可 claim 归自己，CoS 可指定在职 leader 接手。历史任务、分支和验收证据都会保留` +
        `${inFlight ? `；仍有 ${inFlightReason}，认领后继续生效` : ''}。`,
    }
  } else if (status === 'archived') {
    warning = {
      tone: 'warn',
      title: '原负责人已归档，可认领',
      detail:
        `${ownerLabel} 已归档，不再是在职负责人，issue 可被认领/转交：` +
        `leader 可 claim 归自己，CoS 可指定在职 leader。历史任务、分支和验收证据都会保留` +
        `${inFlight ? `；仍有 ${inFlightReason}，认领后继续生效` : ''}。`,
    }
  } else {
    warning = {
      tone: 'claim',
      title: '无负责人，可认领',
      detail:
        'issue 尚未归属任何 leader。leader 可 claim 认领归自己；CoS 可指定在职 leader。' +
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
      ? 'MCP：issue_owner { issueId, action: "claim" | "transfer" | "release" }（无 in_progress 任务时 leader/CoS 可 claim/transfer/release；leader 可 claim 归自己，CoS 需传 ownerAgentId 指定在职 leader）'
      : '',
    warning,
    overridePath,
    overrideHint: protectedInFlight
      ? `Boss 覆盖：POST ${overridePath}（Boss token；body: { ownerAgentId, reason, scope }；ownerAgentId 传空字符串表示释放）`
      : '',
  }
}
