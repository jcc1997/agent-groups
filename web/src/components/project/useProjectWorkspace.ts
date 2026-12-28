import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter, type LocationQueryRaw } from 'vue-router'
import { errorMessage } from '../../api/client'
import { getKnowledgeFile, getKnowledgeTree } from '../../api/knowledge'
import { getBoard as getBoardApi } from '../../api/boards'
import { cancelIssue, reopenIssue, type CreateProjectInput } from '../../api/projects'
import type {
  Agent,
  Issue,
  IssueChange,
  IssueOwnerOverrideInput,
  IssueOwnerOverrideResult,
  IssuePatch,
  BoardReadResult,
  KnowledgeFile,
  KnowledgeFileContent,
  KnowledgeFileWriteResult,
  Project,
  ProjectPatch,
  Task,
} from '../../api/types'
import {
  activeLeaderOptions,
  issueTracksFromPlaybook,
  leaderFilterOptions,
  normalizeIssueFilterPatch,
  parseIssueListFilters,
  visibleIssuesForList,
  withIssueListFilters,
  withoutIssueListFilters,
  type CreateIssueFormValue,
  type IssueFilterOption,
  type IssueListFilters,
  type IssueQuery,
} from '../../lib/issueList'
import { isNotFoundError, issueCanCancel, issueCanReopen } from '../../lib/projectView'
import { projectCreateInput, projectEditPatch, type ProjectFormValue } from '../../lib/projectForm'
import {
  readLastProjectId,
  rememberLastProjectId,
  selectInitialProjectId,
} from '../../lib/projectShell'
import { routePath } from '../../router'
import { isBoardDocPath } from '../../lib/projectDocs'
import {
  isProjectDetailRoute,
  isProjectIssueRoute,
  isProjectKnowledgeRoute,
  isProjectOverviewRoute,
  isProjectPlaybookRoute,
  isProjectsRootRoute,
} from '../../lib/routeTable'
import { useAgentsStore } from '../../stores/agents'
import { useEventsStore } from '../../stores/events'
import { useNodesStore } from '../../stores/nodes'
import { useProjectsStore, type IssueActivityEvent } from '../../stores/projects'
import { useUiStore } from '../../stores/ui'
import type { PageProps, Route } from '../../types'

interface WorkspaceOptions {
  /** Desktop `/projects` shows the first project's overview beside the project rail. */
  rootOverview?: boolean
}

/**
 * Real-data workspace for the desktop project pages (F).
 *
 * Owns the fetch/error/loading state for projects, issues, knowledge
 * files and the issue lifecycle actions; both shells only arrange the
 * prototype layouts around it. No mock data is read here.
 */
export function useProjectWorkspace(props: PageProps, options: WorkspaceOptions = {}) {
  const routerRoute = useRoute()
  const router = useRouter()
  const projectsStore = useProjectsStore()
  const agentsStore = useAgentsStore()
  const events = useEventsStore()
  const nodesStore = useNodesStore()
  const ui = useUiStore()
  const rootOverview = options.rootOverview === true

  const createOpen = ref(false)
  const creating = ref(false)
  const createIssueOpen = ref(false)
  const creatingIssue = ref(false)
  const editOpen = ref(false)
  const savingEdit = ref(false)
  const lastViewedId = ref(readLastProjectId())
  const routeHash = computed(() => {
    const fromRouter = typeof routerRoute.hash === 'string' ? routerRoute.hash : ''
    const fromRoute = (props.route as { hash?: string }).hash ?? ''
    const fromWindow = typeof window !== 'undefined' ? window.location.hash : ''
    return (fromRouter || fromRoute || fromWindow || '').replace(/^#/, '')
  })

  const routeName = computed(() => props.route.name)

  /** Project surfaces that load the knowledge tree (overview/docs, or `/projects` overview). */
  function showsKnowledgeSurface(route: Route): boolean {
    return (
      isProjectOverviewRoute(route) ||
      isProjectKnowledgeRoute(route) ||
      (rootOverview && isProjectsRootRoute(route))
    )
  }

  /** Project surfaces that can seed the issue-track options from the playbook. */
  function showsPlaybookSurface(route: Route): boolean {
    return isProjectOverviewRoute(route) || (rootOverview && isProjectsRootRoute(route))
  }

  const projectId = computed(() => {
    const route = props.route
    return isProjectDetailRoute(route) ? route.projectId : ''
  })
  const issueId = computed(() => (isProjectIssueRoute(props.route) ? props.route.issueId : ''))
  const knowledgeFileId = computed(() =>
    isProjectKnowledgeRoute(props.route) ? props.route.fileId : '',
  )

  const projects = computed<Project[]>(() => projectsStore.projects)
  const projectsLoading = computed(() => projectsStore.loading)
  const projectsLoaded = computed(() => projectsStore.loaded)
  const projectsError = computed(() => projectsStore.error)

  /**
   * Project shown in the pane: route project, or the remembered/first project
   * on desktop `/projects`. Remembered ids that vanished or are archived fall
   * back to the first active project, then the first project.
   */
  const initialProjectId = computed(() =>
    selectInitialProjectId(projects.value, lastViewedId.value),
  )
  const activeProjectId = computed(() => {
    if (projectId.value) return projectId.value
    if (rootOverview && isProjectsRootRoute(props.route)) return initialProjectId.value
    return ''
  })

  const activeProjectDetail = computed(() => {
    const id = activeProjectId.value
    return id ? projectsStore.details[id] : undefined
  })
  const project = computed<Project | undefined>(() => {
    const id = activeProjectId.value
    if (!id) return undefined
    return projects.value.find((item) => item.id === id) ?? activeProjectDetail.value?.project
  })
  const issues = computed<Issue[]>(() => activeProjectDetail.value?.issues ?? [])
  /** URL-backed list filters; changing them only rewrites the query string. */
  const issueFilters = computed<IssueListFilters>(() => parseIssueListFilters(routerRoute.query))
  const visibleIssues = computed<Issue[]>(() => visibleIssuesForList(issues.value, issueFilters.value))

  let pendingIssueQuery: LocationQueryRaw | null = null
  function currentIssueQuery(): IssueQuery {
    return (pendingIssueQuery ?? routerRoute.query) as IssueQuery
  }

  function applyIssueQuery(query: LocationQueryRaw): void {
    pendingIssueQuery = query
    // Chain rapid select changes from the pending query so a slow replace
    // cannot drop the previous filter change.
    void router
      .replace({ query })
      .catch(() => {})
      .finally(() => {
        if (pendingIssueQuery === query) pendingIssueQuery = null
      })
  }

  function updateIssueFilter(key: keyof IssueListFilters, value: string): void {
    const base = currentIssueQuery()
    const current = pendingIssueQuery ? parseIssueListFilters(base) : issueFilters.value
    const next = normalizeIssueFilterPatch(current, key, value)
    applyIssueQuery(withIssueListFilters(base, next) as LocationQueryRaw)
  }

  function clearIssueFilters(): void {
    applyIssueQuery(withoutIssueListFilters(currentIssueQuery()) as LocationQueryRaw)
  }

  const projectLoading = computed(() => Boolean(activeProjectId.value && projectsStore.detailLoading[activeProjectId.value]))
  const projectNotFound = computed(() =>
    Boolean(activeProjectId.value && projectsStore.detailNotFound[activeProjectId.value]),
  )
  const projectError = computed(() => {
    const id = activeProjectId.value
    if (!id || projectsStore.detailNotFound[id]) return ''
    return projectsStore.detailError[id] ?? ''
  })

  const issueDetail = computed(() => (issueId.value ? projectsStore.issueDetails[issueId.value] : undefined))
  const selectedIssue = computed<Issue | undefined>(() => {
    const id = issueId.value
    if (!id) return undefined
    const fromDetail = issueDetail.value?.issue
    if (fromDetail && (!fromDetail.projectId || fromDetail.projectId === projectId.value)) return fromDetail
    return issues.value.find((item) => item.id === id)
  })
  const issueTasks = computed<Task[]>(() => issueDetail.value?.tasks ?? [])
  const issueLoading = computed(() => Boolean(issueId.value && projectsStore.issueLoading[issueId.value]))
  const issueNotFound = computed(() =>
    Boolean(issueId.value && projectsStore.issueNotFound[issueId.value]),
  )
  const issueError = computed(() => {
    const id = issueId.value
    if (!id || projectsStore.issueNotFound[id]) return ''
    return projectsStore.issueError[id] ?? ''
  })
  const issueChanges = computed<IssueChange[]>(() =>
    issueId.value ? projectsStore.issueChanges[issueId.value] ?? [] : [],
  )
  const issueChangesLoading = computed(() =>
    Boolean(issueId.value && projectsStore.issueChangesLoading[issueId.value]),
  )
  const issueChangesError = computed(() =>
    issueId.value ? projectsStore.issueChangesError[issueId.value] ?? '' : '',
  )
  const issueActionBusy = ref(false)
  const issueActionError = ref('')
  const issueActionRetry = ref<(() => Promise<void>) | null>(null)
  const pendingTaskId = ref('')

  const agents = computed<Agent[]>(() => agentsStore.agents)
  const activeLeaders = computed<IssueFilterOption[]>(() => activeLeaderOptions(agents.value))
  const issueLeaderOptions = computed<IssueFilterOption[]>(() =>
    leaderFilterOptions(agents.value, issues.value, issueFilters.value.leader),
  )
  const canCancel = computed(() => issueCanCancel(selectedIssue.value))
  const canReopen = computed(() => issueCanReopen(selectedIssue.value))

  /* ----------------------------- knowledge ------------------------------- */

  const knowledgeFiles = ref<KnowledgeFile[]>([])
  const knowledgeLoading = ref(false)
  const knowledgeError = ref('')
  const fileContent = ref<KnowledgeFileContent | null>(null)
  const fileLoaded = ref(false)
  const fileLoading = ref(false)
  const fileError = ref('')
  const fileNotFound = ref(false)
  const board = ref<BoardReadResult | null>(null)
  const boardLoading = ref(false)
  const boardError = ref('')
  const boardNotFound = ref(false)
  let knowledgeSeq = 0
  let fileSeq = 0
  let boardSeq = 0

  /* ------------------------------- actions -------------------------------- */

  async function loadProjects(force = false): Promise<void> {
    await projectsStore.loadProjects(force)
    if (projectsStore.projects.length) void projectsStore.prefetchDetails()
  }

  function prefetchProjects(): void {
    if (projects.value.length) void projectsStore.prefetchDetails()
  }

  function openProject(id: string): void {
    rememberProjectId(id)
    props.onNavigate(routePath({ name: 'project', projectId: id }))
  }

  function openIssue(id: string, fromProjectId = activeProjectId.value, focusTaskId = ''): void {
    if (!fromProjectId || !id) return
    pendingTaskId.value = focusTaskId
    issueActionError.value = ''
    issueActionRetry.value = null
    props.onNavigate(
      routePath({ name: 'project-issue', projectId: fromProjectId, issueId: id }),
    )
  }

  function backToProject(): void {
    const id = projectId.value || activeProjectId.value
    if (id) props.onNavigate(routePath({ name: 'project', projectId: id }))
    else props.onNavigate('/projects')
  }

  function openProjects(): void {
    props.onNavigate('/projects')
  }

  function openSettings(): void {
    const id = activeProjectId.value
    if (id) props.onNavigate(routePath({ name: 'project-settings', projectId: id }))
  }

  function openKnowledge(fileId = ''): void {
    const id = activeProjectId.value
    if (id) props.onNavigate(routePath({ name: 'project-knowledge', projectId: id, fileId }))
  }

  function openIssuesTab(projectIdValue = activeProjectId.value): void {
    if (projectIdValue) props.onNavigate(routePath({ name: 'project', projectId: projectIdValue }))
  }

  function openPlaybookTab(projectIdValue = activeProjectId.value): void {
    if (projectIdValue) props.onNavigate(routePath({ name: 'project-playbook', projectId: projectIdValue }))
  }

  function openDocsTab(projectIdValue = activeProjectId.value): void {
    if (projectIdValue) props.onNavigate(routePath({ name: 'project-knowledge', projectId: projectIdValue, fileId: '' }))
  }

  function openLeader(agentId: string): void {
    if (agentId) props.onNavigate(routePath({ name: 'leader', leaderId: agentId, room: 'direct' }))
  }

  function openPendingRequest(url: string): void {
    if (url) props.onNavigate(url)
  }

  async function updateSelectedIssue(patch: IssuePatch): Promise<Issue> {
    const issue = selectedIssue.value
    if (!issue) throw new Error('issue 不存在或已关闭')
    const updated = await projectsStore.updateIssue(issue.id, patch)
    // Every successful write on this page refreshes the change log (a failed
    // changes fetch is surfaced inside the changes section and never rolls
    // the write back).
    await projectsStore.loadIssueChanges(issue.id, true)
    return updated
  }

  async function editSelectedIssue(input: { title: string; waitingOnIssueId: string }): Promise<void> {
    const issue = selectedIssue.value
    if (!issue) throw new Error('issue 不存在或已关闭')
    await updateSelectedIssue({
      title: input.title.trim(),
      waitingOnIssueId: input.waitingOnIssueId.trim(),
    })
    ui.toast('issue 已更新')
  }

  /**
   * Runs one issue lifecycle action and keeps a retry closure on failure so the
   * action error banner can re-run the original operation with the same inputs
   * (no confirmation again). `issueActionBusy` guards the action and each retry,
   * so duplicate clicks and overlapping actions never submit twice.
   */
  async function runIssueAction(
    action: () => Promise<void>,
    failureLabel: string,
    isRetry = false,
  ): Promise<void> {
    if (issueActionBusy.value) return
    issueActionBusy.value = true
    if (!isRetry) {
      issueActionError.value = ''
      issueActionRetry.value = null
    }
    try {
      await action()
      issueActionError.value = ''
      issueActionRetry.value = null
    } catch (cause) {
      issueActionError.value = errorMessage(cause)
      issueActionRetry.value = () => runIssueAction(action, failureLabel, true)
      ui.toast(`${failureLabel}：${issueActionError.value}`, 'error')
    } finally {
      issueActionBusy.value = false
    }
  }

  async function retryIssueAction(): Promise<void> {
    if (issueActionBusy.value) return
    const retry = issueActionRetry.value
    if (!retry) return
    await retry()
  }

  async function archiveSelectedIssue(archived: boolean): Promise<void> {
    const issue = selectedIssue.value
    if (!issue || issueActionBusy.value) return
    const result = await ui.confirm({
      title: archived ? '归档 issue？' : '取消归档 issue？',
      body: archived
        ? '归档后 issue 默认从 issue 列表隐藏，任务和改动记录都会保留；可在筛选「已归档」里查看。'
        : '取消归档后 issue 恢复显示在 issue 列表中。',
      confirmLabel: archived ? '归档' : '取消归档',
      cancelLabel: '取消',
      danger: archived,
      confirmTestId: archived ? 'issue-archive-confirm' : 'issue-unarchive-confirm',
      cancelTestId: archived ? 'issue-archive-cancel' : 'issue-unarchive-cancel',
    })
    if (!result.ok) return
    await runIssueAction(async () => {
      await updateSelectedIssue({ archived })
      ui.toast(archived ? 'issue 已归档' : 'issue 已取消归档')
    }, archived ? '归档失败' : '取消归档失败')
  }

  async function overrideSelectedIssueOwner(
    input: IssueOwnerOverrideInput,
  ): Promise<IssueOwnerOverrideResult> {
    const issue = selectedIssue.value
    if (!issue) throw new Error('issue 不存在或已关闭')
    const result = await projectsStore.overrideIssueOwner(issue.id, input)
    await projectsStore.loadIssueChanges(issue.id, true)
    ui.toast(result.changed ? '负责人已更新' : '负责人未变化')
    return result
  }

  function retryIssueChanges(): void {
    const id = issueId.value
    if (id) void projectsStore.loadIssueChanges(id, true)
  }

  /* ------------------------------- playbook ------------------------------- */

  const formNodes = computed(() => nodesStore.activeNodes)
  const playbook = computed(() => {
    const id = projectId.value
    return id ? projectsStore.playbooks[id] : undefined
  })
  const playbookContent = computed(() => {
    const id = projectId.value
    if (!id) return ''
    const loaded = projectsStore.playbooks[id]
    if (loaded) return loaded.content
    return project.value?.playbook ?? ''
  })
  /** Issue-list Track options: project.playbook, falling back to GET playbook when empty. */
  const issuePlaybookContent = computed(() => {
    const id = activeProjectId.value
    if (!id) return ''
    const loaded = projectsStore.playbooks[id]
    const projectPlaybook = project.value?.playbook ?? activeProjectDetail.value?.project.playbook ?? ''
    if (loaded && loaded.content.trim()) return loaded.content
    if (projectPlaybook.trim()) return projectPlaybook
    return loaded?.content ?? ''
  })
  const issueTracks = computed<string[]>(() => issueTracksFromPlaybook(issuePlaybookContent.value))
  /**
   * Issue detail Track options: Playbook-defined Tracks only. Tracks are not
   * a stored entity (PRD 4.13): they are written in the Playbook `## Track`
   * section and an issue just carries one as a label, so the Playbook content
   * is preferred; backend `detail.tracks` and the project Playbook are
   * equivalent fallbacks when the detail payload omits the Playbook.
   */
  const issueDetailTracks = computed<string[]>(() => {
    const detail = issueDetail.value
    const detailPlaybook = detail?.playbook ?? ''
    if (detailPlaybook.trim()) return issueTracksFromPlaybook(detailPlaybook)
    if (detail?.tracks?.length) {
      const seen = new Set<string>()
      const names: string[] = []
      for (const raw of detail.tracks) {
        const name = (raw ?? '').trim()
        if (!name || seen.has(name)) continue
        seen.add(name)
        names.push(name)
      }
      if (names.length) return names
    }
    return issueTracks.value
  })
  const playbookUpdatedAt = computed(() => playbook.value?.updatedAt)
  const playbookLoading = computed(() =>
    Boolean(projectId.value && projectsStore.playbookLoading[projectId.value]),
  )
  const playbookError = computed(() =>
    projectId.value ? projectsStore.playbookError[projectId.value] ?? '' : '',
  )
  const playbookSaving = computed(() =>
    Boolean(projectId.value && projectsStore.playbookSaving[projectId.value]),
  )

  async function retryPlaybook(): Promise<void> {
    const id = projectId.value
    if (id) await projectsStore.loadPlaybook(id, true)
  }

  async function savePlaybook(content: string): Promise<string | undefined> {
    const id = projectId.value
    if (!id) return '项目还没有准备好，请稍后再试。'
    try {
      await projectsStore.savePlaybook(id, content)
      return undefined
    } catch (cause) {
      return errorMessage(cause)
    }
  }

  function openCreate(): void {
    void nodesStore.load()
    createOpen.value = true
  }

  function closeCreate(): void {
    if (creating.value) return
    createOpen.value = false
  }

  async function createProject(value: ProjectFormValue): Promise<string | undefined> {
    if (creating.value) return undefined
    creating.value = true
    try {
      const input: CreateProjectInput = projectCreateInput(value)
      const created = await projectsStore.create(input)
      createOpen.value = false
      rememberProjectId(created.id)
      ui.toast(`项目「${created.name}」已创建`)
      await projectsStore.loadProject(created.id)
      props.onNavigate(routePath({ name: 'project', projectId: created.id }))
      return undefined
    } catch (cause) {
      return errorMessage(cause)
    } finally {
      creating.value = false
    }
  }

  function openCreateIssue(): void {
    if (!activeProjectId.value) return
    createIssueOpen.value = true
  }

  function closeCreateIssue(): void {
    if (creatingIssue.value) return
    createIssueOpen.value = false
  }

  async function createIssue(value: CreateIssueFormValue): Promise<string | undefined> {
    if (creatingIssue.value) return undefined
    const pid = activeProjectId.value
    if (!pid) return '项目还没有准备好，请稍后再试。'
    creatingIssue.value = true
    try {
      const created = await projectsStore.createIssue(pid, {
        title: value.title,
        goal: value.goal,
        track: value.track,
        priority: value.priority,
        ownerAgentId: value.ownerAgentId,
        waitingOnIssueId: value.waitingOnIssueId,
      })
      createIssueOpen.value = false
      ui.toast(`issue「${created.title}」已创建`)
      if (created.id) openIssue(created.id, pid)
      return undefined
    } catch (cause) {
      return errorMessage(cause)
    } finally {
      creatingIssue.value = false
    }
  }

  function openEdit(): void {
    void nodesStore.load()
    editOpen.value = true
  }

  function closeEdit(): void {
    if (savingEdit.value) return
    editOpen.value = false
  }

  async function updateProject(value: ProjectFormValue, projectIdOverride = activeProjectId.value): Promise<string | undefined> {
    if (!projectIdOverride || savingEdit.value) return undefined
    savingEdit.value = true
    try {
      const patch: ProjectPatch = projectEditPatch(value)
      const updated = await projectsStore.update(projectIdOverride, patch)
      editOpen.value = false
      ui.toast(`项目「${updated.name}」已更新`)
      return undefined
    } catch (cause) {
      return errorMessage(cause)
    } finally {
      savingEdit.value = false
    }
  }

  async function setProjectArchived(project: Project, archived: boolean): Promise<void> {
    if (!project?.id) return
    if (archived) {
      const result = await ui.confirm({
        title: '归档项目？',
        body: '归档后项目默认从项目栏隐藏，issue、知识库与 Playbook 都会保留；可在「显示已归档」里取消归档。',
        confirmLabel: '归档',
        cancelLabel: '取消',
        danger: true,
        confirmTestId: 'project-archive-confirm',
        cancelTestId: 'project-archive-cancel',
      })
      if (!result.ok) return
    }
    try {
      const updated = await projectsStore.update(project.id, { status: archived ? 'archived' : 'active' })
      ui.toast(
        archived ? `项目「${updated.name}」已归档` : `项目「${updated.name}」已取消归档`,
      )
    } catch (cause) {
      ui.toast(`操作失败：${errorMessage(cause)}`, 'error')
    }
  }

  function archiveProject(project: Project): Promise<void> {
    return setProjectArchived(project, true)
  }

  function unarchiveProject(project: Project): Promise<void> {
    return setProjectArchived(project, false)
  }

  function rememberProjectId(projectIdValue: string): void {
    if (!projectIdValue) return
    lastViewedId.value = projectIdValue
    rememberLastProjectId(projectIdValue)
  }

  function agentById(agentId?: string): Agent | undefined {
    return agentId ? agentsStore.byId.get(agentId) : undefined
  }

  function ownerOf(issue: Issue): Agent | undefined {
    return agentById(issue.ownerAgentId)
  }

  /* ------------------------- project / issue ----------------------- */

  function issuesOf(id: string): Issue[] {
    return projectsStore.details[id]?.issues ?? []
  }

  function projectDetailLoaded(id: string): boolean {
    return Boolean(projectsStore.details[id])
  }

  function projectDetailLoading(id: string): boolean {
    return Boolean(projectsStore.detailLoading[id])
  }

  function projectDetailError(id: string): string {
    return projectsStore.detailError[id] ?? ''
  }

  function ensureProject(id: string, force = false): Promise<unknown> {
    if (!id) return Promise.resolve(undefined)
    return projectsStore.loadProject(id, force)
  }

  function ensureIssue(id: string, force = false): Promise<unknown> {
    if (!id) return Promise.resolve(undefined)
    return projectsStore.loadIssue(id, force)
  }

  function issueDetailOf(id: string) {
    return id ? projectsStore.issueDetails[id] : undefined
  }

  function issueLoadingOf(id: string): boolean {
    return Boolean(id && projectsStore.issueLoading[id])
  }

  function issueErrorOf(id: string): string {
    return id ? projectsStore.issueError[id] ?? '' : ''
  }

  async function refreshIssue(): Promise<void> {
    const jobs: Promise<unknown>[] = []
    if (projectId.value) jobs.push(projectsStore.loadProject(projectId.value, true))
    if (issueId.value) {
      jobs.push(projectsStore.loadIssue(issueId.value, true))
      jobs.push(projectsStore.loadIssueChanges(issueId.value, true))
    }
    await Promise.all(jobs)
  }

  async function retryProject(): Promise<void> {
    const id = activeProjectId.value
    if (!id) return
    await Promise.all([projectsStore.loadProject(id, true), loadKnowledge(id)])
  }

  async function cancelSelectedIssue(): Promise<void> {
    const issue = selectedIssue.value
    if (!issue || issueActionBusy.value) return
    const result = await ui.confirm({
      title: '取消 issue？',
      body: '取消后 issue 关闭，之后仍可重新打开；原因会写入审计记录。',
      confirmLabel: '取消 issue',
      danger: true,
      note: { label: '取消原因（可选）', placeholder: '例如：issue 方向调整', required: false },
      noteTestId: 'issue-reason-input',
      confirmTestId: 'issue-cancel-confirm',
      cancelTestId: 'issue-cancel-dismiss',
    })
    if (!result.ok) return
    await runIssueAction(async () => {
      await cancelIssue(issue.id, result.note)
      await refreshIssue()
      ui.toast('issue 已取消')
    }, '取消失败')
  }

  async function reopenSelectedIssue(): Promise<void> {
    const issue = selectedIssue.value
    if (!issue || issueActionBusy.value) return
    const result = await ui.confirm({
      title: '重开 issue？',
      body: '重开会开启新一轮验收（验收轮次 +1），issue 回到进行中；任务与知识库保留。',
      confirmLabel: '重开 issue',
      confirmTestId: 'issue-reopen-confirm',
      cancelTestId: 'issue-reopen-dismiss',
    })
    if (!result.ok) return
    await runIssueAction(async () => {
      await reopenIssue(issue.id)
      await refreshIssue()
      ui.toast('issue 已重开，等待新一轮交付/验收')
    }, '重开失败')
  }

  /* ------------------------------ knowledge ------------------------------- */

  function resetBoard(): void {
    boardSeq += 1
    board.value = null
    boardError.value = ''
    boardNotFound.value = false
    boardLoading.value = false
  }

  function resetFile(): void {
    fileSeq += 1
    fileContent.value = null
    fileLoaded.value = false
    fileError.value = ''
    fileNotFound.value = false
    fileLoading.value = false
    resetBoard()
  }

  function resetKnowledge(): void {
    knowledgeSeq += 1
    knowledgeFiles.value = []
    knowledgeError.value = ''
    knowledgeLoading.value = false
    resetFile()
  }

  async function loadKnowledge(pid = activeProjectId.value): Promise<void> {
    if (!pid) {
      resetKnowledge()
      return
    }
    const seq = ++knowledgeSeq
    knowledgeLoading.value = true
    knowledgeError.value = ''
    try {
      const tree = await getKnowledgeTree(pid)
      if (seq !== knowledgeSeq) return
      knowledgeFiles.value = tree.files
    } catch (cause) {
      if (seq !== knowledgeSeq) return
      knowledgeFiles.value = []
      knowledgeError.value = errorMessage(cause)
    } finally {
      if (seq === knowledgeSeq) knowledgeLoading.value = false
    }
  }

  async function loadFile(pid = projectId.value, path = knowledgeFileId.value): Promise<void> {
    if (!pid || !path) {
      resetFile()
      return
    }
    const seq = ++fileSeq
    // A background refresh of the open file keeps its current content on
    // screen (no skeleton, no scroll jump); a new path starts from scratch.
    const keepExisting = Boolean(fileContent.value && fileContent.value.path === path)
    if (!keepExisting) {
      fileContent.value = null
      fileLoaded.value = false
    }
    fileLoading.value = true
    fileError.value = ''
    fileNotFound.value = false
    try {
      const file = await getKnowledgeFile(pid, path)
      if (seq !== fileSeq) return
      fileContent.value = file
      fileLoaded.value = true
    } catch (cause) {
      if (seq !== fileSeq) return
      if (isNotFoundError(cause)) {
        fileContent.value = null
        fileLoaded.value = false
        fileNotFound.value = true
      } else {
        fileError.value = errorMessage(cause)
        if (!keepExisting) {
          fileContent.value = null
          fileLoaded.value = false
        }
      }
    } finally {
      if (seq === fileSeq) fileLoading.value = false
    }
  }

  async function loadBoard(pid = projectId.value, path = knowledgeFileId.value): Promise<void> {
    if (!pid || !path || !isBoardDocPath(path)) {
      resetBoard()
      return
    }
    const seq = ++boardSeq
    boardLoading.value = true
    boardError.value = ''
    boardNotFound.value = false
    try {
      const result = await getBoardApi(pid, path)
      if (seq !== boardSeq) return
      board.value = result
    } catch (cause) {
      if (seq !== boardSeq) return
      if (isNotFoundError(cause)) {
        boardNotFound.value = true
        board.value = null
      } else {
        boardError.value = errorMessage(cause)
      }
    } finally {
      if (seq === boardSeq) boardLoading.value = false
    }
  }

  function reloadKnowledge(): Promise<void> {
    return loadKnowledge()
  }

  function reloadFile(): Promise<void> {
    return loadFile()
  }

  function reloadBoard(): Promise<void> {
    return loadBoard()
  }

  /** PUT knowledge/file success: apply the projection and refresh tree metadata. */
  function applyKnowledgeFileSaved(result: KnowledgeFileWriteResult): void {
    fileContent.value = {
      path: result.path,
      content: result.content,
      bytes: result.bytes,
      ...(result.updatedAt ? { updatedAt: result.updatedAt } : {}),
    }
    fileLoaded.value = true
    fileError.value = ''
    fileNotFound.value = false
  }

  /* ------------------------------- watchers ------------------------------- */

  onMounted(() => {
    void loadProjects()
  })

  // Active project + knowledge: fetch detail for the rail/overview and the
  // knowledge tree whenever the project changes or an overview/knowledge
  // surface becomes visible.
  watch(
    () => [activeProjectId.value, props.route.name] as const,
    ([pid], previous) => {
      const route = props.route
      const previousPid = previous?.[0] ?? ''
      if (!isProjectKnowledgeRoute(route) && pid !== previousPid) {
        resetFile()
      }
      if (pid !== previousPid) {
        knowledgeSeq += 1
        knowledgeFiles.value = []
        knowledgeError.value = ''
        knowledgeLoading.value = false
      }
      if (!pid) return
      // Revalidate on route entry: issue/task events that arrive while another
      // route is open (e.g. the Boss reading the board or chatting with CoS)
      // only bump the global activity marker; cached details would otherwise
      // stay stale until a full reload.
      void projectsStore.loadProject(pid, true)
      void agentsStore.load()
      if (isProjectPlaybookRoute(route)) void projectsStore.loadPlaybook(pid)
      if (showsKnowledgeSurface(route)) {
        void loadKnowledge(pid)
      }
    },
    { immediate: true },
  )

  // Remember the opened project for `/projects` (root) across reloads.
  watch(
    activeProjectId,
    (id) => {
      if (id) rememberProjectId(id)
    },
    { immediate: true },
  )

  // Issue detail (tasks + changes) for `/projects/:id/issues/:issueId`.
  // Changing issue or project reloads both surfaces.
  watch(
    () => [props.route.name, projectId.value, issueId.value] as const,
    ([, , id]) => {
      issueActionError.value = ''
      issueActionRetry.value = null
      issueActionBusy.value = false
      if (isProjectIssueRoute(props.route) && id) {
        // Same revalidation as the project detail: the cached issue may be
        // from before events that fired while another route was open.
        void projectsStore.loadIssue(id, true)
        void projectsStore.loadIssueChanges(id, true)
      }
    },
    { immediate: true },
  )

  // Track options source: project.playbook is normally present in the project
  // detail; only when it is empty (e.g. older payload) fall back to GET playbook.
  const issuePlaybookFallbackFor = ref('')
  watch(
    () =>
      [
        activeProjectId.value,
        routeName.value,
        issuePlaybookContent.value,
        Boolean(activeProjectDetail.value),
      ] as const,
    ([pid, , content, detailLoaded]) => {
      if (!pid) {
        issuePlaybookFallbackFor.value = ''
        return
      }
      if (!detailLoaded) return
      if (content.trim()) {
        issuePlaybookFallbackFor.value = ''
        return
      }
      if (!showsPlaybookSurface(props.route)) return
      if (projectsStore.playbooks[pid] || projectsStore.playbookLoading[pid]) return
      if (issuePlaybookFallbackFor.value === pid) return
      issuePlaybookFallbackFor.value = pid
      void projectsStore.loadPlaybook(pid)
    },
    { immediate: true },
  )

  // SSE issue.updated / task.updated: reload the open project (and any loaded
  // issue detail) through a coalescing queue so rapid events never stack
  // concurrent fetches. URL filters and scroll position are untouched.
  let issueEventQueued = false
  let issueRefreshRunning = false
  let queuedIssueProjectId = ''
  const queuedIssueDetailIds = new Set<string>()

  async function drainIssueEvents(): Promise<void> {
    if (issueRefreshRunning) return
    issueRefreshRunning = true
    try {
      while (issueEventQueued) {
        issueEventQueued = false
        const projectIdValue = queuedIssueProjectId
        const detailIds = [...queuedIssueDetailIds]
        queuedIssueDetailIds.clear()
        if (!projectIdValue) continue
        const jobs: Promise<unknown>[] = [projectsStore.loadProject(projectIdValue, true)]
        for (const detailId of detailIds) {
          if (projectsStore.issueDetails[detailId]) {
            jobs.push(projectsStore.loadIssue(detailId, true))
          }
        }
        // Changes refresh once per coalesced SSE batch, for the open issue.
        if (issueId.value) {
          jobs.push(projectsStore.loadIssueChanges(issueId.value, true))
        }
        await Promise.all(jobs)
      }
    } finally {
      issueRefreshRunning = false
    }
  }

  function queueIssueActivity(event: IssueActivityEvent): void {
    const pid = activeProjectId.value
    if (!pid || event.projectId !== pid) return
    if (!projectsStore.details[pid]) return
    queuedIssueProjectId = pid
    const targetIssueId = event.issueId || issueId.value
    if (targetIssueId && projectsStore.issueDetails[targetIssueId]) {
      queuedIssueDetailIds.add(targetIssueId)
    }
    // Any issue/task event in the open project also refreshes the open issue
    // detail so its tasks, Brief and pendingRequest banner stay current.
    const openIssueId = issueId.value
    if (openIssueId && projectsStore.issueDetails[openIssueId]) {
      queuedIssueDetailIds.add(openIssueId)
    }
    issueEventQueued = true
    void drainIssueEvents()
  }

  watch(
    () => projectsStore.issueActivity,
    (event) => {
      if (event) queueIssueActivity(event)
    },
    { flush: 'sync' },
  )

  // SSE reconnect catch-up: reload the open project, issue and knowledge
  // surfaces so a gap while disconnected cannot leave stale detail data.
  watch(
    () => events.resyncEpoch,
    (epoch) => {
      if (!epoch) return
      const pid = activeProjectId.value
      if (!pid) return
      void projectsStore.loadProject(pid, true)
      const route = props.route
      if (showsKnowledgeSurface(route)) {
        void loadKnowledge(pid)
      }
      if (showsPlaybookSurface(route)) {
        if (projectsStore.playbooks[pid]) void projectsStore.loadPlaybook(pid, true)
      }
      if (isProjectPlaybookRoute(route)) {
        void projectsStore.loadPlaybook(pid, true)
      }
      if (isProjectKnowledgeRoute(route) && knowledgeFileId.value) {
        if (isBoardDocPath(knowledgeFileId.value)) void loadBoard(pid, knowledgeFileId.value)
        else void loadFile(pid, knowledgeFileId.value)
      }
      if (isProjectIssueRoute(route) && issueId.value) {
        void projectsStore.loadIssue(issueId.value, true)
        void projectsStore.loadIssueChanges(issueId.value, true)
      }
    },
  )

  // Knowledge file reader for `/projects/:id/knowledge/:fileId?`.
  watch(
    () => [props.route.name, projectId.value, knowledgeFileId.value] as const,
    ([, pid, path]) => {
      if (!isProjectKnowledgeRoute(props.route) || !pid || !path) {
        resetFile()
        return
      }
      resetFile()
      if (isBoardDocPath(path)) {
        void loadBoard(pid, path)
        return
      }
      void loadFile(pid, path)
    },
    { immediate: true },
  )

  return {
    // routing
    routeName,
    projectId,
    issueId,
    knowledgeFileId,
    activeProjectId,
    // projects
    projects,
    projectsLoading,
    projectsLoaded,
    projectsError,
    project,
    projectDetail: activeProjectDetail,
    issues,
    issueFilters,
    visibleIssues,
    issueTracks,
    issueDetailTracks,
    activeLeaders,
    issueLeaderOptions,
    updateIssueFilter,
    clearIssueFilters,
    projectLoading,
    projectNotFound,
    projectError,
    loadProjects,
    prefetchProjects,
    openProject,
    openIssue,
    openProjects,
    openSettings,
    openKnowledge,
    openIssuesTab,
    openPlaybookTab,
    openDocsTab,
    openLeader,
    openPendingRequest,
    updateSelectedIssue,
    editSelectedIssue,
    archiveSelectedIssue,
    overrideSelectedIssueOwner,
    retryIssueChanges,
    backToProject,
    createIssueOpen,
    creatingIssue,
    openCreateIssue,
    closeCreateIssue,
    createIssue,
    // agents
    agents,
    agentById,
    ownerOf,
    // issue
    selectedIssue,
    issueTasks,
    issueLoading,
    issueNotFound,
    issueError,
    issueActionBusy,
    issueActionError,
    retryIssueAction,
    issueChanges,
    issueChangesLoading,
    issueChangesError,
    pendingTaskId,
    canCancel,
    canReopen,
    refreshIssue,
    retryProject,
    cancelSelectedIssue,
    reopenSelectedIssue,
    // knowledge
    knowledgeFiles,
    knowledgeLoading,
    knowledgeError,
    fileContent,
    fileLoaded,
    fileLoading,
    fileError,
    fileNotFound,
    board,
    boardLoading,
    boardError,
    boardNotFound,
    reloadKnowledge,
    reloadFile,
    reloadBoard,
    applyKnowledgeFileSaved,
    // project detail helpers (rail / expandable tree)
    issuesOf,
    projectDetailLoaded,
    projectDetailLoading,
    projectDetailError,
    ensureProject,
    ensureIssue,
    issueDetailOf,
    issueLoadingOf,
    issueErrorOf,
    // create/edit project dialog
    createOpen,
    creating,
    openCreate,
    closeCreate,
    createProject,
    editOpen,
    savingEdit,
    openEdit,
    closeEdit,
    updateProject,
    formNodes,
    archiveProject,
    unarchiveProject,
    // playbook
    routeHash,
    playbookContent,
    playbookUpdatedAt,
    playbookLoading,
    playbookError,
    playbookSaving,
    savePlaybook,
    retryPlaybook,
  }
}
