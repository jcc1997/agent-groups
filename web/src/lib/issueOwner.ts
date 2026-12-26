import type { Issue } from '../api/types'

/**
 * Issue owner + in-flight view helpers.
 *
 * The Hub derives `ownerStatus`, `inFlight`, `inFlightTaskIds` etc. on every
 * issue read (list, detail, MCP). These pure helpers turn that
 * projection into display labels, the in-flight summary and a plain-language
 * warning that is only present when the owner state needs attention. They also
 * tolerate older payloads that lack the projection (derive from ownerAgentId /
 * task counts).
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
  /**
   * Plain-language notice for owner states that need attention (in flight,
   * left/archived owner, unowned). Null for a healthy active owner.
   */
  warning: IssueOwnerWarning | null
  /** Boss-only override endpoint for this issue. */
  overridePath: string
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
  const inFlightSuffix = inFlight ? `；仍有${inFlightReason}，认领后会继续生效` : ''

  let warning: IssueOwnerWarning | null
  if (status === 'active' && inFlight) {
    warning = {
      tone: 'danger',
      title: '负责人正在处理中，其他人暂不可认领或接管',
      detail:
        `${ownerLabel} 正在处理中（${inFlightReason}），为避免冲突，其他 leader 暂时不能认领、改派或修改这个 issue。` +
        '如确需变更归属，请由 Boss 确认后改派。',
    }
  } else if (status === 'active') {
    // A healthy active owner with no in-progress work needs no notice; the
    // header already shows the owner and the "在职" chip.
    warning = null
  } else if (status === 'left') {
    warning = {
      tone: 'warn',
      title: '原负责人已离开，可认领',
      detail:
        `${ownerLabel} 已离开或不再是在职 leader，这个 issue 可以重新认领或转交给在职 leader` +
        `${inFlightSuffix}。`,
    }
  } else if (status === 'archived') {
    warning = {
      tone: 'warn',
      title: '原负责人已归档，可认领',
      detail:
        `${ownerLabel} 已归档，不再是在职负责人，这个 issue 可以重新认领或转交给在职 leader` +
        `${inFlightSuffix}。`,
    }
  } else {
    warning = {
      tone: 'claim',
      title: '无负责人，可认领',
      detail:
        '这个 issue 还没有负责人，可以认领或指定一位在职 leader' +
        `${inFlight ? `（当前有${inFlightReason}）` : ''}。`,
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
    warning,
    overridePath,
  }
}
