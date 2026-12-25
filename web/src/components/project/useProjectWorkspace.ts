import { computed, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { errorMessage } from '../../api/client'
import { getKnowledgeFile, getKnowledgeTree } from '../../api/knowledge'
import { cancelIssue, reopenIssue } from '../../api/projects'
import type { Agent, KnowledgeFile, KnowledgeFileContent, Project, Issue, Task } from '../../api/types'
import { isNotFoundError, issueCanCancel, issueCanReopen } from '../../lib/projectView'
import {
  DEFAULT_ISSUE_FILTER,
  filterIssues,
  type IssueFilter,
} from '../../lib/projectFilter'
import { routePath } from '../../router'
import { useAgentsStore } from '../../stores/agents'
import { useEventsStore } from '../../stores/events'
import { useProjectsStore } from '../../stores/projects'
import { useUiStore } from '../../stores/ui'
import type { PageProps } from '../../types'

interface WorkspaceOptions {
  /** Desktop `/projects` shows the first project's overview beside the project rail. */
  rootOverview?: boolean
}

/**
 * Real-data workspace shared by the desktop and mobile project pages (F).
 *
 * Owns the fetch/error/loading state for projects, issues, knowledge
 * files and the issue lifecycle actions; both shells only arrange the
 * prototype layouts around it. No mock data is read here.
 */
export function useProjectWorkspace(props: PageProps, options: WorkspaceOptions = {}) {
  const routerRoute = useRoute()
  const projectsStore = useProjectsStore()
  const agentsStore = useAgentsStore()
  const events = useEventsStore()
  const ui = useUiStore()
  const rootOverview = options.rootOverview === true

  const createOpen = ref(false)
  const creating = ref(false)

  const routeName = computed(() => props.route.name)

  const projectId = computed(() => {
    const route = props.route
    if (
      route.name === 'project' ||
      route.name === 'project-settings' ||
      route.name === 'project-knowledge' ||
      route.name === 'project-issue'
    ) {
      return route.projectId
    }
    return ''
  })
  const issueId = computed(() => (props.route.name === 'project-issue' ? props.route.issueId : ''))
  const knowledgeFileId = computed(() => (props.route.name === 'project-knowledge' ? props.route.fileId : ''))

  const projects = computed<Project[]>(() => projectsStore.projects)
  const projectsLoading = computed(() => projectsStore.loading)
  const projectsLoaded = computed(() => projectsStore.loaded)
  const projectsError = computed(() => projectsStore.error)

  /** Project shown in the pane: route project, or the first project on desktop `/projects`. */
  const activeProjectId = computed(() => {
    if (projectId.value) return projectId.value
    if (rootOverview && props.route.name === 'projects') return projects.value[0]?.id ?? ''
    return ''
  })

  const activeProjectDetail = computed(() => {
    const id = activeProjectId.value
    return id ? projectsStore.details[id] : undefined
  })
  const project = computed<Project | undefined>(() => {
    const id = activeProjectId.value
    if (!id) return undefined
    return activeProjectDetail.value?.project ?? projects.value.find((item) => item.id === id)
  })
  const issues = computed<Issue[]>(() => activeProjectDetail.value?.issues ?? [])
  /** View-only status filter shared by the desktop rail, desktop list and mobile list. */
  const issueFilter = ref<IssueFilter>(DEFAULT_ISSUE_FILTER)
  const filteredIssues = computed<Issue[]>(() =>
    filterIssues(issues.value, issueFilter.value),
  )
  function setIssueFilter(value: IssueFilter): void {
    issueFilter.value = value
  }
  function filteredIssuesOf(id: string): Issue[] {
    return filterIssues(issuesOf(id), issueFilter.value)
  }
  const projectLoading = computed(() => Boolean(activeProjectId.value && projectsStore.detailLoading[activeProjectId.value]))
  const projectError = computed(() => (activeProjectId.value ? projectsStore.detailError[activeProjectId.value] ?? '' : ''))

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
  const issueError = computed(() => (issueId.value ? projectsStore.issueError[issueId.value] ?? '' : ''))
  const issueActionBusy = ref(false)
  const issueActionError = ref('')
  const boardView = ref(false)
  /** Reference-card deep link: `?view=board&page=..&block=..` opens that board target. */
  const boardPageId = computed(() => {
    if (props.route.name !== 'project-issue') return ''
    const value = routerRoute.query.page
    return (Array.isArray(value) ? value[0] : value) ?? ''
  })
  const boardBlockId = computed(() => {
    if (props.route.name !== 'project-issue') return ''
    const value = routerRoute.query.block
    return (Array.isArray(value) ? value[0] : value) ?? ''
  })
  const pendingTaskId = ref('')

  const agents = computed<Agent[]>(() => agentsStore.agents)
  const canCancel = computed(() => issueCanCancel(selectedIssue.value))
  const canReopen = computed(() => issueCanReopen(selectedIssue.value))

  /* ----------------------------- knowledge ------------------------------- */

  const knowledgeFiles = ref<KnowledgeFile[]>([])
  const knowledgeLoading = ref(false)
  const knowledgeError = ref('')
  const fileContent = ref<KnowledgeFileContent | null>(null)
  const fileLoading = ref(false)
  const fileError = ref('')
  const fileNotFound = ref(false)
  let knowledgeSeq = 0
  let fileSeq = 0

  /* ------------------------------- actions -------------------------------- */

  async function loadProjects(force = false): Promise<void> {
    await projectsStore.loadProjects(force)
  }

  function prefetchProjects(): void {
    if (projects.value.length) void projectsStore.prefetchDetails()
  }

  function openProject(id: string): void {
    props.onNavigate(routePath({ name: 'project', projectId: id }))
  }

  function openIssue(id: string, fromProjectId = activeProjectId.value, focusTaskId = ''): void {
    if (!fromProjectId || !id) return
    pendingTaskId.value = focusTaskId
    issueActionError.value = ''
    props.onNavigate(
      routePath({ name: 'project-issue', projectId: fromProjectId, issueId: id }),
    )
  }

  function openBoard(): void {
    boardView.value = true
  }

  function backToIssue(): void {
    boardView.value = false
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

  function openLeader(agentId: string): void {
    if (agentId) props.onNavigate(routePath({ name: 'leader', leaderId: agentId, room: 'direct' }))
  }

  function openCreate(): void {
    createOpen.value = true
  }

  function closeCreate(): void {
    if (creating.value) return
    createOpen.value = false
  }

  async function createProject(input: { name: string; description?: string }): Promise<string | undefined> {
    if (creating.value) return undefined
    creating.value = true
    try {
      const created = await projectsStore.create(input)
      createOpen.value = false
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
    if (issueId.value) jobs.push(projectsStore.loadIssue(issueId.value, true))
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
      body: '取消后 issue 关闭（已取消的 issue 不能重开，只能新建 issue）；原因会写入审计记录。',
      confirmLabel: '取消 issue',
      danger: true,
      note: { label: '取消原因（可选）', placeholder: '例如：issue 方向调整', required: false },
      noteTestId: 'issue-reason-input',
      confirmTestId: 'issue-cancel-confirm',
      cancelTestId: 'issue-cancel-dismiss',
    })
    if (!result.ok) return
    issueActionBusy.value = true
    issueActionError.value = ''
    try {
      await cancelIssue(issue.id, result.note)
      await refreshIssue()
      ui.toast('issue 已取消')
    } catch (cause) {
      issueActionError.value = errorMessage(cause)
      ui.toast(`取消失败：${issueActionError.value}`, 'error')
    } finally {
      issueActionBusy.value = false
    }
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
    issueActionBusy.value = true
    issueActionError.value = ''
    try {
      await reopenIssue(issue.id)
      await refreshIssue()
      ui.toast('issue 已重开，等待新一轮交付/验收')
    } catch (cause) {
      issueActionError.value = errorMessage(cause)
      ui.toast(`重开失败：${issueActionError.value}`, 'error')
    } finally {
      issueActionBusy.value = false
    }
  }

  /* ------------------------------ knowledge ------------------------------- */

  function resetFile(): void {
    fileSeq += 1
    fileContent.value = null
    fileError.value = ''
    fileNotFound.value = false
    fileLoading.value = false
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
    fileLoading.value = true
    fileError.value = ''
    fileNotFound.value = false
    fileContent.value = null
    try {
      const file = await getKnowledgeFile(pid, path)
      if (seq !== fileSeq) return
      fileContent.value = file
    } catch (cause) {
      if (seq !== fileSeq) return
      fileContent.value = null
      if (isNotFoundError(cause)) fileNotFound.value = true
      else fileError.value = errorMessage(cause)
    } finally {
      if (seq === fileSeq) fileLoading.value = false
    }
  }

  function reloadKnowledge(): void {
    void loadKnowledge()
  }

  function reloadFile(): void {
    void loadFile()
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
    ([pid, name], previous) => {
      const previousPid = previous?.[0] ?? ''
      if (name !== 'project-knowledge' && pid !== previousPid) {
        resetFile()
      }
      if (pid !== previousPid) {
        knowledgeSeq += 1
        knowledgeFiles.value = []
        knowledgeError.value = ''
        knowledgeLoading.value = false
      }
      if (!pid) return
      void projectsStore.loadProject(pid)
      void agentsStore.load()
      if (name === 'project' || name === 'project-knowledge' || (name === 'projects' && rootOverview)) {
        void loadKnowledge(pid)
      }
    },
    { immediate: true },
  )

  // Issue detail (tasks) for `/projects/:id/issues/:issueId`.
  watch(
    () => [props.route.name, issueId.value] as const,
    ([name, id]) => {
      issueActionError.value = ''
      issueActionBusy.value = false
      const viewQuery = routerRoute.query.view
      const wantsBoard = Array.isArray(viewQuery) ? viewQuery.includes('board') : viewQuery === 'board'
      boardView.value = name === 'project-issue' && Boolean(id) && wantsBoard
      if (name === 'project-issue' && id) void projectsStore.loadIssue(id)
    },
    { immediate: true },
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
      const name = props.route.name
      if (name === 'project' || name === 'project-knowledge' || (name === 'projects' && rootOverview)) {
        void loadKnowledge(pid)
      }
      if (name === 'project-knowledge' && knowledgeFileId.value) {
        void loadFile(pid, knowledgeFileId.value)
      }
      if (name === 'project-issue' && issueId.value) {
        void projectsStore.loadIssue(issueId.value, true)
      }
    },
  )

  // Knowledge file reader for `/projects/:id/knowledge/:fileId?`.
  watch(
    () => [props.route.name, projectId.value, knowledgeFileId.value] as const,
    ([name, pid, path]) => {
      if (name !== 'project-knowledge' || !pid || !path) {
        resetFile()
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
    issueFilter,
    filteredIssues,
    filteredIssuesOf,
    setIssueFilter,
    projectLoading,
    projectError,
    loadProjects,
    prefetchProjects,
    openProject,
    openIssue,
    openProjects,
    openSettings,
    openKnowledge,
    openLeader,
    openBoard,
    backToIssue,
    backToProject,
    // agents
    agents,
    agentById,
    ownerOf,
    // issue
    selectedIssue,
    issueTasks,
    issueLoading,
    issueError,
    issueActionBusy,
    issueActionError,
    boardView,
    boardPageId,
    boardBlockId,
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
    fileLoading,
    fileError,
    fileNotFound,
    reloadKnowledge,
    reloadFile,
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
    // create dialog
    createOpen,
    creating,
    openCreate,
    closeCreate,
    createProject,
  }
}
