import { ref } from 'vue'
import { defineStore } from 'pinia'
import {
  addIssueRelatedDoc as addIssueRelatedDocApi,
  createIssue as createIssueApi,
  createProject,
  getProject,
  getIssue,
  getIssueChanges as getIssueChangesApi,
  getProjectPlaybook,
  listProjects,
  normalizeProject,
  overrideIssueOwner as overrideIssueOwnerApi,
  removeIssueRelatedDoc as removeIssueRelatedDocApi,
  updateIssue as updateIssueApi,
  updateProject,
  updateProjectPlaybook,
  type CreateIssueInput,
  type CreateProjectInput,
  type ProjectDetail,
  type IssueDetail,
} from '../api/projects'
import { errorMessage } from '../api/client'
import { isNotFoundError } from '../lib/projectView'
import { asRecord, pick, pickString } from '../api/normalize'
import type {
  Issue,
  IssueChange,
  IssueOwnerOverrideInput,
  IssueOwnerOverrideResult,
  IssuePatch,
  IssueRelatedDoc,
  Project,
  ProjectPatch,
  ProjectPlaybook,
} from '../api/types'

export type IssueActivityKind = 'issue' | 'task'

export interface IssueActivityEvent {
  projectId: string
  issueId: string
  kind: IssueActivityKind
  action: string
  seq: number
}

export const useProjectsStore = defineStore('projects', () => {
  const projects = ref<Project[]>([])
  const loading = ref(false)
  const error = ref('')
  const loaded = ref(false)

  const details = ref<Record<string, ProjectDetail>>({})
  const detailLoading = ref<Record<string, boolean>>({})
  const detailError = ref<Record<string, string>>({})
  /** True when the last GET /projects/{id} failed with 404/NOT_FOUND. */
  const detailNotFound = ref<Record<string, boolean>>({})

  const issueDetails = ref<Record<string, IssueDetail>>({})
  const issueLoading = ref<Record<string, boolean>>({})
  const issueError = ref<Record<string, string>>({})
  /** True when the last GET /issues/{id} failed with 404/NOT_FOUND. */
  const issueNotFound = ref<Record<string, boolean>>({})

  const issueChanges = ref<Record<string, IssueChange[]>>({})
  const issueChangesLoading = ref<Record<string, boolean>>({})
  const issueChangesError = ref<Record<string, string>>({})
  const issueChangesTokens = new Map<string, number>()
  let issueChangesToken = 0

  const updating = ref<Record<string, boolean>>({})
  const playbooks = ref<Record<string, ProjectPlaybook>>({})
  const playbookLoading = ref<Record<string, boolean>>({})
  const playbookError = ref<Record<string, string>>({})
  const playbookSaving = ref<Record<string, boolean>>({})

  /** Latest SSE issue.updated / task.updated event; the active workspace watches it. */
  const issueActivity = ref<IssueActivityEvent | null>(null)
  let issueActivitySeq = 0

  const byId = () => new Map(projects.value.map((project) => [project.id, project]))

  async function loadProjects(force = false): Promise<Project[]> {
    if (loaded.value && !force) return projects.value
    loading.value = true
    error.value = ''
    try {
      projects.value = await listProjects()
      loaded.value = true
      return projects.value
    } catch (cause) {
      error.value = errorMessage(cause)
      return projects.value
    } finally {
      loading.value = false
    }
  }

  /** Merge one authoritative project payload into the list and loaded detail. */
  function applyProjectUpdate(project: Project): void {
    if (!project?.id) return
    const index = projects.value.findIndex((item) => item.id === project.id)
    if (index >= 0) {
      projects.value[index] = { ...projects.value[index], ...project }
    } else {
      projects.value = [project, ...projects.value]
      loaded.value = true
    }
    const detail = details.value[project.id]
    if (detail) {
      details.value = {
        ...details.value,
        [project.id]: {
          ...detail,
          project: { ...detail.project, ...project },
        },
      }
    }
  }

  /** Parse an SSE `project.updated` payload `{projectId, project}`. */
  function applyProjectUpdated(raw: unknown): Project | undefined {
    const data = asRecord(raw)
    const candidate = pick(data, 'project')
    const project = normalizeProject(candidate ?? data)
    const id =
      project.id ||
      pickString(data, 'projectId', 'project_id') ||
      pickString(asRecord(candidate), 'id', 'projectId', 'project_id') ||
      ''
    if (!id) return undefined
    const normalized = { ...project, id }
    applyProjectUpdate(normalized)
    return normalized
  }

  /** Parse an SSE `playbook.updated` payload `{projectId, content, updatedAt}`. */
  function applyPlaybookUpdated(raw: unknown): ProjectPlaybook | undefined {
    const data = asRecord(raw)
    const projectId = pickString(data, 'projectId', 'project_id') ?? ''
    if (!projectId) return undefined
    const content = typeof data.content === 'string' ? data.content : undefined
    if (content === undefined) return undefined
    const updatedAt = pickString(data, 'updatedAt', 'updated_at') ?? playbooks.value[projectId]?.updatedAt
    const next: ProjectPlaybook = {
      projectId,
      content,
      ...(updatedAt ? { updatedAt } : {}),
    }
    playbooks.value = { ...playbooks.value, [projectId]: next }
    // Keep the project projection's playbook field in sync when present.
    const index = projects.value.findIndex((item) => item.id === projectId)
    if (index >= 0) {
      const current = projects.value[index]
      if (current && Object.prototype.hasOwnProperty.call(current, 'playbook')) {
        projects.value[index] = { ...current, playbook: content }
      }
    }
    return next
  }

  /** POST /projects then prepends the new project to the list. */
  async function create(input: CreateProjectInput): Promise<Project> {
    const project = await createProject(input)
    projects.value = [project, ...projects.value.filter((item) => item.id !== project.id)]
    loaded.value = true
    return project
  }

  /** POST /projects/{id}/issues then insert the normalized issue into the loaded detail. */
  async function createIssue(projectId: string, input: CreateIssueInput): Promise<Issue> {
    if (!projectId) throw new Error('projectId is required')
    const created = await createIssueApi(projectId, input)
    const detail = details.value[projectId]
    if (detail) {
      details.value = {
        ...details.value,
        [projectId]: {
          ...detail,
          issues: [created, ...detail.issues.filter((item) => item.id !== created.id)],
        },
      }
    }
    return created
  }

  /** Apply one authoritative issue projection to detail + every loaded list. */
  function applyIssueProjection(updated: Issue): void {
    if (!updated.id) return
    const issueId = updated.id
    const detail = issueDetails.value[issueId]
    if (detail) {
      issueDetails.value = {
        ...issueDetails.value,
        [issueId]: { ...detail, issue: updated },
      }
    }
    let detailsChanged = false
    const nextDetails: Record<string, ProjectDetail> = { ...details.value }
    for (const [projectId, projectDetail] of Object.entries(details.value)) {
      const index = projectDetail.issues.findIndex((item) => item.id === issueId)
      if (index < 0) continue
      const nextIssues = [...projectDetail.issues]
      nextIssues[index] = updated
      nextDetails[projectId] = { ...projectDetail, issues: nextIssues }
      detailsChanged = true
    }
    if (detailsChanged) details.value = nextDetails
  }

  /**
   * PATCH /issues/{id}: replace the loaded issue detail and every loaded
   * project-detail list entry with the server projection.
   */
  async function updateIssue(issueId: string, patch: IssuePatch): Promise<Issue> {
    if (!issueId) throw new Error('issueId is required')
    const updated = await updateIssueApi(issueId, patch)
    applyIssueProjection(updated)
    return updated
  }

  /**
   * POST /issues/{id}/owner: apply the returned issue projection and expose
   * previousOwnerAgentId/changed/action to the caller.
   */
  async function overrideIssueOwner(
    issueId: string,
    input: IssueOwnerOverrideInput,
  ): Promise<IssueOwnerOverrideResult> {
    if (!issueId) throw new Error('issueId is required')
    const result = await overrideIssueOwnerApi(issueId, input)
    applyIssueProjection(result.issue)
    return result
  }

  /**
   * POST /issues/{id}/docs: link one existing project-knowledge document.
   * Updates the loaded issue detail's relatedDocs in place (dedupe by path)
   * and returns the Hub's `added` flag (false when already linked).
   */
  async function addIssueRelatedDoc(
    issueId: string,
    path: string,
  ): Promise<{ doc: IssueRelatedDoc; added: boolean }> {
    if (!issueId) throw new Error('issueId is required')
    const result = await addIssueRelatedDocApi(issueId, path)
    const detail = issueDetails.value[issueId]
    if (detail) {
      const current = detail.relatedDocs ?? []
      const next = [...current.filter((item) => item.path !== result.doc.path), result.doc]
      issueDetails.value = {
        ...issueDetails.value,
        [issueId]: { ...detail, relatedDocs: next },
      }
    }
    return result
  }

  /**
   * DELETE /issues/{id}/docs?path=...: unlink one related document. Updates
   * the loaded issue detail's relatedDocs in place and returns the Hub's
   * `removed` flag (false when nothing was linked).
   */
  async function removeIssueRelatedDoc(
    issueId: string,
    path: string,
  ): Promise<{ path: string; removed: boolean }> {
    if (!issueId) throw new Error('issueId is required')
    const result = await removeIssueRelatedDocApi(issueId, path)
    const detail = issueDetails.value[issueId]
    if (detail) {
      const next = (detail.relatedDocs ?? []).filter((item) => item.path !== result.path)
      issueDetails.value = {
        ...issueDetails.value,
        [issueId]: { ...detail, relatedDocs: next },
      }
    }
    return result
  }

  /**
   * GET /issues/{id}/changes?limit=50. Failures are stored per issue and never
   * thrown so changes loading cannot block the rest of the issue page.
   */
  async function loadIssueChanges(
    issueId: string,
    force = false,
    limit = 50,
  ): Promise<IssueChange[] | undefined> {
    if (!issueId) return undefined
    if (!force && issueChanges.value[issueId] && !issueChangesError.value[issueId]) {
      return issueChanges.value[issueId]
    }
    const token = ++issueChangesToken
    issueChangesTokens.set(issueId, token)
    issueChangesLoading.value = { ...issueChangesLoading.value, [issueId]: true }
    issueChangesError.value = { ...issueChangesError.value, [issueId]: '' }
    try {
      const list = await getIssueChangesApi(issueId, limit)
      if (issueChangesTokens.get(issueId) === token) {
        issueChanges.value = { ...issueChanges.value, [issueId]: list }
      }
      return list
    } catch (cause) {
      if (issueChangesTokens.get(issueId) === token) {
        issueChangesError.value = { ...issueChangesError.value, [issueId]: errorMessage(cause) }
      }
      return undefined
    } finally {
      if (issueChangesTokens.get(issueId) === token) {
        const nextLoading = { ...issueChangesLoading.value }
        delete nextLoading[issueId]
        issueChangesLoading.value = nextLoading
      }
    }
  }

  /**
   * Parse an SSE issue.updated / task.updated payload ({projectId, issueId,
   * action}) and bump the activity so the open workspace refreshes once.
   */
  function applyIssueActivity(raw: unknown, kind: IssueActivityKind = 'issue'): IssueActivityEvent | undefined {
    const data = asRecord(raw)
    const projectId = pickString(data, 'projectId', 'project_id') ?? ''
    if (!projectId) return undefined
    const event: IssueActivityEvent = {
      projectId,
      issueId: pickString(data, 'issueId', 'issue_id') ?? '',
      kind,
      action: pickString(data, 'action') ?? '',
      seq: ++issueActivitySeq,
    }
    issueActivity.value = event
    return event
  }

  /** PATCH /projects/{id}: updates the list + loaded detail with the server projection. */
  async function update(id: string, patch: ProjectPatch): Promise<Project> {
    if (!id) throw new Error('projectId is required')
    updating.value = { ...updating.value, [id]: true }
    try {
      const project = await updateProject(id, patch)
      const normalized = { ...projects.value.find((item) => item.id === id), ...project, id }
      applyProjectUpdate(normalized)
      return normalized
    } finally {
      const next = { ...updating.value }
      delete next[id]
      updating.value = next
    }
  }

  /** Loads every project detail so the list can show issue counts. */
  async function prefetchDetails(): Promise<void> {
    await Promise.all(
      projects.value.map(async (project) => {
        if (details.value[project.id]) return
        try {
          details.value[project.id] = await getProject(project.id)
        } catch {
          // A single failed detail must not break the list.
        }
      }),
    )
  }

  async function loadProject(projectId: string, force = false): Promise<ProjectDetail | undefined> {
    if (details.value[projectId] && !force) return details.value[projectId]
    detailLoading.value[projectId] = true
    detailError.value[projectId] = ''
    detailNotFound.value = { ...detailNotFound.value, [projectId]: false }
    try {
      const detail = await getProject(projectId)
      details.value[projectId] = detail
      const index = projects.value.findIndex((project) => project.id === detail.project.id)
      if (index >= 0) projects.value[index] = { ...projects.value[index], ...detail.project }
      else if (detail.project.id) projects.value.push(detail.project)
      return detail
    } catch (cause) {
      detailError.value[projectId] = errorMessage(cause)
      if (isNotFoundError(cause)) {
        detailNotFound.value = { ...detailNotFound.value, [projectId]: true }
      }
      return undefined
    } finally {
      detailLoading.value[projectId] = false
    }
  }

  /**
   * Refresh a project's issue counts for list rows without replacing the
   * list's already-current project metadata (SSE project.updated may be newer
   * than this detail payload).
   */
  async function refreshProjectCounts(projectId: string): Promise<void> {
    try {
      const detail = await getProject(projectId)
      const existing = details.value[projectId]
      details.value[projectId] = existing
        ? { ...detail, project: existing.project }
        : detail
    } catch {
      // Counts are best-effort on the project list.
    }
  }

  async function loadIssue(issueId: string, force = false): Promise<IssueDetail | undefined> {
    if (issueDetails.value[issueId] && !force) return issueDetails.value[issueId]
    issueLoading.value[issueId] = true
    issueError.value[issueId] = ''
    issueNotFound.value = { ...issueNotFound.value, [issueId]: false }
    try {
      const detail = await getIssue(issueId)
      issueDetails.value[issueId] = detail
      return detail
    } catch (cause) {
      issueError.value[issueId] = errorMessage(cause)
      if (isNotFoundError(cause)) {
        issueNotFound.value = { ...issueNotFound.value, [issueId]: true }
      }
      return undefined
    } finally {
      issueLoading.value[issueId] = false
    }
  }

  /* ------------------------------- playbook ------------------------------- */

  async function loadPlaybook(projectId: string, force = false): Promise<ProjectPlaybook | undefined> {
    if (!projectId) return undefined
    if (playbooks.value[projectId] && !force) return playbooks.value[projectId]
    playbookLoading.value = { ...playbookLoading.value, [projectId]: true }
    playbookError.value = { ...playbookError.value, [projectId]: '' }
    try {
      const playbook = await getProjectPlaybook(projectId)
      playbooks.value = { ...playbooks.value, [projectId]: playbook }
      return playbook
    } catch (cause) {
      playbookError.value = { ...playbookError.value, [projectId]: errorMessage(cause) }
      return undefined
    } finally {
      const next = { ...playbookLoading.value }
      delete next[projectId]
      playbookLoading.value = next
    }
  }

  async function savePlaybook(projectId: string, content: string): Promise<ProjectPlaybook> {
    if (!projectId) throw new Error('projectId is required')
    if (playbookSaving.value[projectId]) throw new Error('Playbook 正在保存，请稍候。')
    playbookSaving.value = { ...playbookSaving.value, [projectId]: true }
    try {
      const saved = await updateProjectPlaybook(projectId, content)
      playbooks.value = { ...playbooks.value, [projectId]: saved }
      playbookError.value = { ...playbookError.value, [projectId]: '' }
      return saved
    } finally {
      const next = { ...playbookSaving.value }
      delete next[projectId]
      playbookSaving.value = next
    }
  }

  function reset(): void {
    projects.value = []
    loaded.value = false
    error.value = ''
    details.value = {}
    detailLoading.value = {}
    detailError.value = {}
    detailNotFound.value = {}
    issueDetails.value = {}
    issueLoading.value = {}
    issueError.value = {}
    issueNotFound.value = {}
    issueChanges.value = {}
    issueChangesLoading.value = {}
    issueChangesError.value = {}
    issueChangesTokens.clear()
    updating.value = {}
    playbooks.value = {}
    playbookLoading.value = {}
    playbookError.value = {}
    playbookSaving.value = {}
    issueActivity.value = null
  }

  return {
    projects,
    loading,
    error,
    loaded,
    details,
    detailLoading,
    detailError,
    detailNotFound,
    issueDetails,
    issueLoading,
    issueError,
    issueNotFound,
    issueChanges,
    issueChangesLoading,
    issueChangesError,
    updating,
    playbooks,
    playbookLoading,
    playbookError,
    playbookSaving,
    issueActivity,
    byId,
    loadProjects,
    create,
    createIssue,
    updateIssue,
    overrideIssueOwner,
    addIssueRelatedDoc,
    removeIssueRelatedDoc,
    loadIssueChanges,
    applyIssueActivity,
    update,
    applyProjectUpdate,
    applyProjectUpdated,
    applyPlaybookUpdated,
    prefetchDetails,
    loadProject,
    refreshProjectCounts,
    loadIssue,
    loadPlaybook,
    savePlaybook,
    reset,
  }
})
