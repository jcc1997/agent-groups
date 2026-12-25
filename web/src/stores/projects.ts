import { ref } from 'vue'
import { defineStore } from 'pinia'
import {
  createProject,
  getProject,
  getIssue,
  listProjects,
  type CreateProjectInput,
  type ProjectDetail,
  type IssueDetail,
} from '../api/projects'
import { errorMessage } from '../api/client'
import type { Project } from '../api/types'

export const useProjectsStore = defineStore('projects', () => {
  const projects = ref<Project[]>([])
  const loading = ref(false)
  const error = ref('')
  const loaded = ref(false)

  const details = ref<Record<string, ProjectDetail>>({})
  const detailLoading = ref<Record<string, boolean>>({})
  const detailError = ref<Record<string, string>>({})

  const issueDetails = ref<Record<string, IssueDetail>>({})
  const issueLoading = ref<Record<string, boolean>>({})
  const issueError = ref<Record<string, string>>({})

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

  /** POST /projects then prepends the new project to the list. */
  async function create(input: CreateProjectInput): Promise<Project> {
    const project = await createProject(input)
    projects.value = [project, ...projects.value.filter((item) => item.id !== project.id)]
    loaded.value = true
    return project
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
    try {
      const detail = await getProject(projectId)
      details.value[projectId] = detail
      const index = projects.value.findIndex((project) => project.id === detail.project.id)
      if (index >= 0) projects.value[index] = detail.project
      else if (detail.project.id) projects.value.push(detail.project)
      return detail
    } catch (cause) {
      detailError.value[projectId] = errorMessage(cause)
      return undefined
    } finally {
      detailLoading.value[projectId] = false
    }
  }

  async function loadIssue(issueId: string, force = false): Promise<IssueDetail | undefined> {
    if (issueDetails.value[issueId] && !force) return issueDetails.value[issueId]
    issueLoading.value[issueId] = true
    issueError.value[issueId] = ''
    try {
      const detail = await getIssue(issueId)
      issueDetails.value[issueId] = detail
      return detail
    } catch (cause) {
      issueError.value[issueId] = errorMessage(cause)
      return undefined
    } finally {
      issueLoading.value[issueId] = false
    }
  }

  function reset(): void {
    projects.value = []
    loaded.value = false
    error.value = ''
    details.value = {}
    issueDetails.value = {}
  }

  return {
    projects,
    loading,
    error,
    loaded,
    details,
    detailLoading,
    detailError,
    issueDetails,
    issueLoading,
    issueError,
    byId,
    loadProjects,
    create,
    prefetchDetails,
    loadProject,
    loadIssue,
    reset,
  }
})
