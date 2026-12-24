import { computed, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { errorMessage } from '../../api/client'
import { getKnowledgeFile, getKnowledgeTree } from '../../api/knowledge'
import { cancelRequirement, reopenRequirement } from '../../api/projects'
import type { Agent, KnowledgeFile, KnowledgeFileContent, Project, Requirement, Task } from '../../api/types'
import { isNotFoundError, requirementCanCancel, requirementCanReopen } from '../../lib/projectView'
import {
  DEFAULT_REQUIREMENT_FILTER,
  filterRequirements,
  type RequirementFilter,
} from '../../lib/projectFilter'
import { routePath } from '../../router'
import { useAgentsStore } from '../../stores/agents'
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
 * Owns the fetch/error/loading state for projects, requirements, knowledge
 * files and the requirement lifecycle actions; both shells only arrange the
 * prototype layouts around it. No mock data is read here.
 */
export function useProjectWorkspace(props: PageProps, options: WorkspaceOptions = {}) {
  const routerRoute = useRoute()
  const projectsStore = useProjectsStore()
  const agentsStore = useAgentsStore()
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
      route.name === 'project-requirement'
    ) {
      return route.projectId
    }
    return ''
  })
  const requirementId = computed(() => (props.route.name === 'project-requirement' ? props.route.requirementId : ''))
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
  const requirements = computed<Requirement[]>(() => activeProjectDetail.value?.requirements ?? [])
  /** View-only status filter shared by the desktop rail, desktop list and mobile list. */
  const requirementFilter = ref<RequirementFilter>(DEFAULT_REQUIREMENT_FILTER)
  const filteredRequirements = computed<Requirement[]>(() =>
    filterRequirements(requirements.value, requirementFilter.value),
  )
  function setRequirementFilter(value: RequirementFilter): void {
    requirementFilter.value = value
  }
  function filteredRequirementsOf(id: string): Requirement[] {
    return filterRequirements(requirementsOf(id), requirementFilter.value)
  }
  const projectLoading = computed(() => Boolean(activeProjectId.value && projectsStore.detailLoading[activeProjectId.value]))
  const projectError = computed(() => (activeProjectId.value ? projectsStore.detailError[activeProjectId.value] ?? '' : ''))

  const requirementDetail = computed(() => (requirementId.value ? projectsStore.requirementDetails[requirementId.value] : undefined))
  const selectedRequirement = computed<Requirement | undefined>(() => {
    const id = requirementId.value
    if (!id) return undefined
    const fromDetail = requirementDetail.value?.requirement
    if (fromDetail && (!fromDetail.projectId || fromDetail.projectId === projectId.value)) return fromDetail
    return requirements.value.find((item) => item.id === id)
  })
  const requirementTasks = computed<Task[]>(() => requirementDetail.value?.tasks ?? [])
  const requirementLoading = computed(() => Boolean(requirementId.value && projectsStore.requirementLoading[requirementId.value]))
  const requirementError = computed(() => (requirementId.value ? projectsStore.requirementError[requirementId.value] ?? '' : ''))
  const requirementActionBusy = ref(false)
  const requirementActionError = ref('')
  const boardView = ref(false)
  /** Reference-card deep link: `?view=board&page=..&block=..` opens that board target. */
  const boardPageId = computed(() => {
    if (props.route.name !== 'project-requirement') return ''
    const value = routerRoute.query.page
    return (Array.isArray(value) ? value[0] : value) ?? ''
  })
  const boardBlockId = computed(() => {
    if (props.route.name !== 'project-requirement') return ''
    const value = routerRoute.query.block
    return (Array.isArray(value) ? value[0] : value) ?? ''
  })
  const pendingTaskId = ref('')

  const agents = computed<Agent[]>(() => agentsStore.agents)
  const canCancel = computed(() => requirementCanCancel(selectedRequirement.value))
  const canReopen = computed(() => requirementCanReopen(selectedRequirement.value))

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

  function openRequirement(reqId: string, fromProjectId = activeProjectId.value, focusTaskId = ''): void {
    if (!fromProjectId || !reqId) return
    pendingTaskId.value = focusTaskId
    requirementActionError.value = ''
    props.onNavigate(
      routePath({ name: 'project-requirement', projectId: fromProjectId, requirementId: reqId }),
    )
  }

  function openBoard(): void {
    boardView.value = true
  }

  function backToRequirement(): void {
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

  function ownerOf(requirement: Requirement): Agent | undefined {
    return agentById(requirement.ownerAgentId)
  }

  /* ------------------------- project / requirement ----------------------- */

  function requirementsOf(id: string): Requirement[] {
    return projectsStore.details[id]?.requirements ?? []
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

  function ensureRequirement(id: string, force = false): Promise<unknown> {
    if (!id) return Promise.resolve(undefined)
    return projectsStore.loadRequirement(id, force)
  }

  function requirementDetailOf(id: string) {
    return id ? projectsStore.requirementDetails[id] : undefined
  }

  function requirementLoadingOf(id: string): boolean {
    return Boolean(id && projectsStore.requirementLoading[id])
  }

  function requirementErrorOf(id: string): string {
    return id ? projectsStore.requirementError[id] ?? '' : ''
  }

  async function refreshRequirement(): Promise<void> {
    const jobs: Promise<unknown>[] = []
    if (projectId.value) jobs.push(projectsStore.loadProject(projectId.value, true))
    if (requirementId.value) jobs.push(projectsStore.loadRequirement(requirementId.value, true))
    await Promise.all(jobs)
  }

  async function retryProject(): Promise<void> {
    const id = activeProjectId.value
    if (!id) return
    await Promise.all([projectsStore.loadProject(id, true), loadKnowledge(id)])
  }

  async function cancelSelectedRequirement(): Promise<void> {
    const requirement = selectedRequirement.value
    if (!requirement || requirementActionBusy.value) return
    const result = await ui.confirm({
      title: '取消需求？',
      body: '取消后需求关闭（已取消的需求不能重开，只能新建需求）；原因会写入审计记录。',
      confirmLabel: '取消需求',
      danger: true,
      note: { label: '取消原因（可选）', placeholder: '例如：需求方向调整', required: false },
      noteTestId: 'requirement-reason-input',
      confirmTestId: 'requirement-cancel-confirm',
      cancelTestId: 'requirement-cancel-dismiss',
    })
    if (!result.ok) return
    requirementActionBusy.value = true
    requirementActionError.value = ''
    try {
      await cancelRequirement(requirement.id, result.note)
      await refreshRequirement()
      ui.toast('需求已取消')
    } catch (cause) {
      requirementActionError.value = errorMessage(cause)
      ui.toast(`取消失败：${requirementActionError.value}`, 'error')
    } finally {
      requirementActionBusy.value = false
    }
  }

  async function reopenSelectedRequirement(): Promise<void> {
    const requirement = selectedRequirement.value
    if (!requirement || requirementActionBusy.value) return
    const result = await ui.confirm({
      title: '重开需求？',
      body: '重开会开启新一轮验收（验收轮次 +1），需求回到进行中；任务与知识库保留。',
      confirmLabel: '重开需求',
      confirmTestId: 'requirement-reopen-confirm',
      cancelTestId: 'requirement-reopen-dismiss',
    })
    if (!result.ok) return
    requirementActionBusy.value = true
    requirementActionError.value = ''
    try {
      await reopenRequirement(requirement.id)
      await refreshRequirement()
      ui.toast('需求已重开，等待新一轮交付/验收')
    } catch (cause) {
      requirementActionError.value = errorMessage(cause)
      ui.toast(`重开失败：${requirementActionError.value}`, 'error')
    } finally {
      requirementActionBusy.value = false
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

  // Requirement detail (tasks) for `/projects/:id/requirement/:reqId`.
  watch(
    () => [props.route.name, requirementId.value] as const,
    ([name, reqId]) => {
      requirementActionError.value = ''
      requirementActionBusy.value = false
      const viewQuery = routerRoute.query.view
      const wantsBoard = Array.isArray(viewQuery) ? viewQuery.includes('board') : viewQuery === 'board'
      boardView.value = name === 'project-requirement' && Boolean(reqId) && wantsBoard
      if (name === 'project-requirement' && reqId) void projectsStore.loadRequirement(reqId)
    },
    { immediate: true },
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
    requirementId,
    knowledgeFileId,
    activeProjectId,
    // projects
    projects,
    projectsLoading,
    projectsLoaded,
    projectsError,
    project,
    projectDetail: activeProjectDetail,
    requirements,
    requirementFilter,
    filteredRequirements,
    filteredRequirementsOf,
    setRequirementFilter,
    projectLoading,
    projectError,
    loadProjects,
    prefetchProjects,
    openProject,
    openRequirement,
    openProjects,
    openSettings,
    openKnowledge,
    openLeader,
    openBoard,
    backToRequirement,
    backToProject,
    // agents
    agents,
    agentById,
    ownerOf,
    // requirement
    selectedRequirement,
    requirementTasks,
    requirementLoading,
    requirementError,
    requirementActionBusy,
    requirementActionError,
    boardView,
    boardPageId,
    boardBlockId,
    pendingTaskId,
    canCancel,
    canReopen,
    refreshRequirement,
    retryProject,
    cancelSelectedRequirement,
    reopenSelectedRequirement,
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
    requirementsOf,
    projectDetailLoaded,
    projectDetailLoading,
    projectDetailError,
    ensureProject,
    ensureRequirement,
    requirementDetailOf,
    requirementLoadingOf,
    requirementErrorOf,
    // create dialog
    createOpen,
    creating,
    openCreate,
    closeCreate,
    createProject,
  }
}
