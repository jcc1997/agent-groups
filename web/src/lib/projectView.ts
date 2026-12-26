import { ApiError } from '../api/client'
import type { KnowledgeFile, Issue } from '../api/types'

/**
 * Project / issue / knowledge view helpers (F slice).
 *
 * Pure functions only: pages and leaf components stay free of the prototype's
 * mock models and derive everything from the real boss read APIs
 * (`api/projects.ts`, `api/knowledge.ts`, `api/boards.ts`).
 */

/* -------------------------------------------------------------------------- */
/* Issue lifecycle flags (N14)                                           */
/* -------------------------------------------------------------------------- */

export function issueCanCancel(issue: Pick<Issue, 'status'> | undefined | null): boolean {
  return Boolean(issue) && issue?.status !== 'cancelled'
}

/** Backend allows accepted/closed/cancelled issues to reopen (round + 1). */
export function issueCanReopen(issue: Pick<Issue, 'status'> | undefined | null): boolean {
  return (
    issue?.status === 'accepted' ||
    issue?.status === 'closed' ||
    issue?.status === 'cancelled' ||
    issue?.status === 'canceled'
  )
}

/* -------------------------------------------------------------------------- */
/* Knowledge file tree (flat API list → nested directory tree)                */
/* -------------------------------------------------------------------------- */

export interface KnowledgeTreeNode {
  id: string
  kind: 'folder' | 'file'
  name: string
  /** Folder path or full file path. */
  path: string
  depth: number
  /** Folder: "N 个文件"; files do not show a size in the tree. */
  meta?: string
  file?: KnowledgeFile
  children: KnowledgeTreeNode[]
}

/** Base name of a slash-separated knowledge path. */
export function knowledgeFileName(path: string): string {
  const segments = path.split('/').filter(Boolean)
  return segments[segments.length - 1] ?? path
}

/** Directory part of a knowledge path, '' for root files. */
export function knowledgeFileDir(path: string): string {
  const segments = path.split('/').filter(Boolean)
  return segments.length > 1 ? segments.slice(0, -1).join('/') : ''
}

function countFiles(node: KnowledgeTreeNode): number {
  if (node.kind === 'file') return 1
  return node.children.reduce((total, child) => total + countFiles(child), 0)
}

function sortTree(nodes: KnowledgeTreeNode[]): void {
  for (const node of nodes) {
    if (node.kind !== 'folder') continue
    sortTree(node.children)
    node.meta = `${countFiles(node)} 个文件`
  }
  nodes.sort((a, b) => {
    if (a.kind !== b.kind) return a.kind === 'folder' ? -1 : 1
    return a.name.localeCompare(b.name, 'zh-CN')
  })
}

/**
 * Builds the folder/file tree from the real flat `GET /projects/{id}/knowledge/tree`
 * list. Directories are implicit path segments; empty directories cannot occur
 * in the API so every folder has at least one child.
 */
export function buildKnowledgeTree(files: KnowledgeFile[]): KnowledgeTreeNode[] {
  const roots: KnowledgeTreeNode[] = []
  const folders = new Map<string, KnowledgeTreeNode>()

  const ensureFolder = (segments: string[]): KnowledgeTreeNode => {
    const key = segments.join('/')
    const existing = folders.get(key)
    if (existing) return existing
    const node: KnowledgeTreeNode = {
      id: `dir:${key}`,
      kind: 'folder',
      name: segments[segments.length - 1] ?? key,
      path: key,
      depth: segments.length - 1,
      children: [],
    }
    folders.set(key, node)
    if (segments.length === 1) roots.push(node)
    else ensureFolder(segments.slice(0, -1)).children.push(node)
    return node
  }

  for (const file of files) {
    const segments = file.path.split('/').filter(Boolean)
    if (!segments.length) continue
    const depth = segments.length - 1
    const name = segments[segments.length - 1] ?? file.path
    const parentChildren = depth === 0 ? roots : ensureFolder(segments.slice(0, -1)).children
    parentChildren.push({
      id: `file:${file.path}`,
      kind: 'file',
      name,
      path: file.path,
      depth,
      file,
      children: [],
    })
  }

  sortTree(roots)
  return roots
}

/** Flattens the tree in display order, skipping collapsed folders' children. */
export function flattenKnowledgeTree(
  nodes: KnowledgeTreeNode[],
  isExpanded: (node: KnowledgeTreeNode) => boolean,
): KnowledgeTreeNode[] {
  const out: KnowledgeTreeNode[] = []
  const walk = (items: KnowledgeTreeNode[]): void => {
    for (const node of items) {
      out.push(node)
      if (node.kind === 'folder' && isExpanded(node)) walk(node.children)
    }
  }
  walk(nodes)
  return out
}

/** Case-insensitive path filter used by the knowledge search box. */
export function filterKnowledgeFiles(files: KnowledgeFile[], query: string): KnowledgeFile[] {
  const needle = query.trim().toLowerCase()
  if (!needle) return files
  return files.filter((file) => file.path.toLowerCase().includes(needle))
}

/** Expands the ancestor folders of a selected file path. */
export function knowledgeAncestorFolderPaths(path: string): string[] {
  const segments = path.split('/').filter(Boolean)
  const out: string[] = []
  for (let index = 1; index < segments.length; index += 1) {
    out.push(segments.slice(0, index).join('/'))
  }
  return out
}

/* -------------------------------------------------------------------------- */
/* Top locator copy                                                            */
/* -------------------------------------------------------------------------- */

/**
 * Single top locator text for the project pages (feedback 067):
 * - `/projects` → `项目`
 * - project home → `<项目名>`
 * - Playbook → `<项目名> - Playbook`
 * - docs → `<项目名> - 文档`
 * - issue → `<项目名> - <issue 名>`
 * - settings → `<项目名> - 项目设置`
 */
export function projectLocatorTitle(input: {
  routeName: string
  projectName?: string
  issueTitle?: string
  issueNotFound?: boolean
}): string {
  const name = (input.projectName ?? '').trim() || '项目'
  switch (input.routeName) {
    case 'projects':
      return '项目'
    case 'project':
      return name
    case 'project-playbook':
      return `${name} - Playbook`
    case 'project-knowledge':
      return `${name} - 文档`
    case 'project-issue': {
      const title = (input.issueTitle ?? '').trim() || (input.issueNotFound ? 'issue 不存在' : 'issue')
      return `${name} - ${title}`
    }
    case 'project-settings':
      return `${name} - 项目设置`
    default:
      return name
  }
}

/* -------------------------------------------------------------------------- */
/* API error helpers                                                           */
/* -------------------------------------------------------------------------- */

/** 404 from a real read API (missing knowledge file, missing project, …). */
export function isNotFoundError(error: unknown): boolean {
  if (!(error instanceof ApiError)) return false
  return error.status === 404 || error.code === 'NOT_FOUND'
}
