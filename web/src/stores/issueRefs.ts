import { ref } from 'vue'
import { defineStore } from 'pinia'
import { listIssues } from '../api/projects'
import type { Issue } from '../api/types'
import { issueRefTarget, type IssueRefTarget } from '../lib/issueRefs'
import { useProjectsStore } from './projects'

type IssueRefLoadState = 'loading' | 'ok' | 'error'

/**
 * Lazy per-project issue lookup used by Markdown `#11` references.
 *
 * Resolution prefers already-loaded data (`projects.details[projectId].issues`
 * and `projects.issueDetails`), and falls back to the existing
 * `GET /api/v1/issues?projectId=` endpoint once per project. No new backend
 * API or schema is introduced.
 */
export const useIssueRefsStore = defineStore('issueRefs', () => {
  const projects = useProjectsStore()
  const lists = ref<Record<string, Issue[]>>({})
  const states = ref<Record<string, IssueRefLoadState>>({})
  const tokens = new Map<string, number>()
  let tokenSeq = 0

  async function load(projectId: string): Promise<void> {
    if (!projectId) return
    if (states.value[projectId] === 'loading') return
    const token = ++tokenSeq
    tokens.set(projectId, token)
    states.value = { ...states.value, [projectId]: 'loading' }
    try {
      const issues = await listIssues(projectId)
      if (tokens.get(projectId) !== token) return
      lists.value = { ...lists.value, [projectId]: issues }
      states.value = { ...states.value, [projectId]: 'ok' }
    } catch {
      if (tokens.get(projectId) !== token) return
      states.value = { ...states.value, [projectId]: 'error' }
    }
  }

  /** Kick off the one-time project issue fetch unless already loaded/loading. */
  function ensure(projectId: string | undefined | null): void {
    const id = (projectId ?? '').trim()
    if (!id) return
    if (states.value[id] === 'loading' || states.value[id] === 'ok') return
    void load(id)
  }

  /** Re-fetch a project's issues after an issue/task activity event. */
  function refresh(projectId: string | undefined | null): void {
    const id = (projectId ?? '').trim()
    if (!id) return
    if (states.value[id] === 'loading') return
    void load(id)
  }

  /**
   * Issue targets keyed by `#number` for one project. Loaded project detail
   * and issue details override the earlier list snapshot so title/status stay
   * fresh after edits.
   */
  function targetsFor(projectId: string | undefined | null): Map<number, IssueRefTarget> {
    const id = (projectId ?? '').trim()
    const targets = new Map<number, IssueRefTarget>()
    if (!id) return targets
    const add = (issue: Issue | undefined, fallbackProjectId = ''): void => {
      if (!issue) return
      const target = issueRefTarget(issue, fallbackProjectId)
      if (target && target.projectId === id) targets.set(target.number, target)
    }
    for (const issue of lists.value[id] ?? []) add(issue, id)
    for (const detail of Object.values(projects.issueDetails)) add(detail.issue)
    for (const issue of projects.details[id]?.issues ?? []) add(issue, id)
    return targets
  }

  return {
    lists,
    states,
    ensure,
    refresh,
    targetsFor,
  }
})
