import { ref } from 'vue'
import { defineStore } from 'pinia'
import {
  createProject,
  getProject,
  getRequirement,
  listProjects,
  type CreateProjectInput,
  type ProjectDetail,
  type RequirementDetail,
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

  const requirementDetails = ref<Record<string, RequirementDetail>>({})
  const requirementLoading = ref<Record<string, boolean>>({})
  const requirementError = ref<Record<string, string>>({})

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

  /** Loads every project detail so the list can show requirement counts. */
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

  async function loadRequirement(requirementId: string, force = false): Promise<RequirementDetail | undefined> {
    if (requirementDetails.value[requirementId] && !force) return requirementDetails.value[requirementId]
    requirementLoading.value[requirementId] = true
    requirementError.value[requirementId] = ''
    try {
      const detail = await getRequirement(requirementId)
      requirementDetails.value[requirementId] = detail
      return detail
    } catch (cause) {
      requirementError.value[requirementId] = errorMessage(cause)
      return undefined
    } finally {
      requirementLoading.value[requirementId] = false
    }
  }

  function reset(): void {
    projects.value = []
    loaded.value = false
    error.value = ''
    details.value = {}
    requirementDetails.value = {}
  }

  return {
    projects,
    loading,
    error,
    loaded,
    details,
    detailLoading,
    detailError,
    requirementDetails,
    requirementLoading,
    requirementError,
    byId,
    loadProjects,
    create,
    prefetchDetails,
    loadProject,
    loadRequirement,
    reset,
  }
})
