import type { CreateProjectInput } from '../api/projects'
import type { Project, ProjectPatch } from '../api/types'

/** Location choice in the create/edit project form (mutually exclusive). */
export type ProjectLocationMode = 'none' | 'repo' | 'node'

export interface ProjectFormValue {
  name: string
  description: string
  mode: ProjectLocationMode
  repoUrl: string
  defaultBranch: string
  nodeId: string
  directory: string
}

export function projectLocationMode(project: Pick<Project, 'repoUrl' | 'defaultBranch' | 'nodeId' | 'directory'> | undefined): ProjectLocationMode {
  if (!project) return 'none'
  if ((project.repoUrl ?? '').trim() || (project.defaultBranch ?? '').trim()) return 'repo'
  if ((project.nodeId ?? '').trim() || (project.directory ?? '').trim()) return 'node'
  return 'none'
}

export function initialProjectForm(project?: Project): ProjectFormValue {
  const mode = projectLocationMode(project)
  return {
    name: project?.name ?? '',
    description: project?.description ?? '',
    mode,
    repoUrl: project?.repoUrl ?? '',
    defaultBranch: project?.defaultBranch ?? '',
    nodeId: project?.nodeId ?? '',
    directory: project?.directory ?? '',
  }
}

/** Validate the form before submitting; returns a friendly inline message. */
export function validateProjectForm(value: ProjectFormValue): string | undefined {
  if (!value.name.trim()) return '请填写项目名'
  if (value.mode === 'repo' && !value.repoUrl.trim()) return '请填写 Git 仓库地址'
  if (value.mode === 'node') {
    if (!value.nodeId.trim()) return '请选择机器'
    if (!value.directory.trim()) return '请填写机器上的目录'
  }
  return undefined
}

/** POST payload: only the selected location mode's fields are included. */
export function projectCreateInput(value: ProjectFormValue): CreateProjectInput {
  const name = value.name.trim()
  const description = value.description.trim()
  const input: CreateProjectInput = { name }
  if (description) input.description = description
  if (value.mode === 'repo') {
    input.repoUrl = value.repoUrl.trim()
    const branch = value.defaultBranch.trim()
    if (branch) input.defaultBranch = branch
  } else if (value.mode === 'node') {
    input.nodeId = value.nodeId.trim()
    input.directory = value.directory.trim()
  }
  return input
}

/**
 * PATCH payload for the edit form: location fields for both modes are sent so
 * switching modes clears the other group and "还没有" clears everything.
 */
export function projectEditPatch(value: ProjectFormValue): ProjectPatch {
  const patch: ProjectPatch = {
    name: value.name.trim(),
    description: value.description.trim(),
    repoUrl: '',
    defaultBranch: '',
    nodeId: '',
    directory: '',
  }
  if (value.mode === 'repo') {
    patch.repoUrl = value.repoUrl.trim()
    patch.defaultBranch = value.defaultBranch.trim()
  } else if (value.mode === 'node') {
    patch.nodeId = value.nodeId.trim()
    patch.directory = value.directory.trim()
  }
  return patch
}
