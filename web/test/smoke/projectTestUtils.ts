import { nextTick } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter, type Router } from 'vue-router'
import { vi } from 'vitest'
import DesktopProjectPage from '../../src/components/project/DesktopProjectPage.vue'
import type { ExecutionNode } from '../../src/api/nodes'
import type {
  Agent,
  BoardReadResult,
  Issue,
  IssueChange,
  IssueRelatedDoc,
  Project,
  Task,
} from '../../src/api/types'
import { issueTracksFromPlaybook } from '../../src/lib/issueList'
import { viewRouteFromRouter } from '../../src/router'
import type { Route } from '../../src/types'

export function jsonResponse(status: number, payload: unknown): Response {
  return {
    ok: status >= 200 && status < 300,
    status,
    text: async () => JSON.stringify(payload),
  } as unknown as Response
}

export function issue(id: string, status: string, title = `issue ${id}`, extra: Partial<Issue> = {}): Issue {
  return {
    id,
    projectId: 'proj-1',
    title,
    goal: '目标',
    status,
    acceptanceRound: status === 'accepted' ? 1 : 0,
    ...extra,
  }
}

export function project(overrides: Partial<Project> = {}): Project {
  return {
    id: 'proj-1',
    name: '项目一',
    description: '',
    status: 'active',
    ...overrides,
  }
}

export function agent(overrides: Partial<Agent> = {}): Agent {
  return {
    id: 'leader-1',
    name: 'Leader 一',
    role: 'leader',
    runtime: 'claude',
    status: 'idle',
    statusRaw: 'idle',
    ...overrides,
  }
}

export function node(overrides: Partial<ExecutionNode> = {}): ExecutionNode {
  return {
    id: 'node-1',
    name: '构建机',
    status: 'online',
    version: '1.0.0',
    platform: 'darwin',
    arch: 'arm64',
    compatible: true,
    compatRange: '',
    updateAvailable: false,
    latestVersion: '',
    runtimes: [],
    ...overrides,
  }
}

export interface PlaybookRecord {
  content: string
  updatedAt?: string
}

export interface KnowledgeRecord {
  path: string
  content: string
  bytes?: number
  updatedAt?: string
}

export interface HubOptions {
  projects: Project[]
  issues?: Record<string, Issue[]>
  /** Tasks keyed by issue id (GET /issues/{id} detail). */
  tasks?: Record<string, Task[]>
  /** Change log entries keyed by issue id (GET /issues/{id}/changes). */
  changes?: Record<string, IssueChange[]>
  /** #73 related docs keyed by issue id (GET /issues/{id} + /issues/{id}/docs). */
  relatedDocs?: Record<string, IssueRelatedDoc[]>
  playbooks?: Record<string, PlaybookRecord>
  /** Knowledge files keyed by project id; PUT updates/appends here. */
  knowledge?: Record<string, KnowledgeRecord[]>
  /** Board read models keyed by project id then path. */
  boards?: Record<string, Record<string, BoardReadResult>>
  nodes?: ExecutionNode[]
  agents?: Agent[]
  /** Force one write (POST/PATCH/PUT) to fail with this envelope message. */
  failWrite?: {
    method?: string
    pathMatch?: string
    status?: number
    message: string
    code?: string
    details?: unknown
  }
}

export interface HubCall {
  method: string
  path: string
  url: string
  body: unknown
}

export interface ProjectHub {
  calls: HubCall[]
  fetchMock: ReturnType<typeof vi.fn>
  projects: Project[]
  issues: Record<string, Issue[]>
  tasks: Record<string, Task[]>
  changes: Record<string, IssueChange[]>
  relatedDocs: Record<string, IssueRelatedDoc[]>
  playbooks: Record<string, PlaybookRecord>
  knowledge: Record<string, KnowledgeRecord[]>
  boards: Record<string, Record<string, BoardReadResult>>
  agents: Agent[]
  pushSse: (type: string, data: unknown, id?: string) => void
  writes: () => HubCall[]
}

const encoder = new TextEncoder()

/** In-memory Hub fake covering the project/playbook/read APIs used by the page. */
export function createProjectHub(options: HubOptions): ProjectHub {
  const projects = options.projects.map((item) => ({ ...item }))
  const issues = options.issues ?? {}
  const tasks = options.tasks ?? {}
  const changes = options.changes ?? {}
  const relatedDocs: Record<string, IssueRelatedDoc[]> = {}
  for (const [id, list] of Object.entries(options.relatedDocs ?? {})) {
    relatedDocs[id] = list.map((doc) => ({ ...doc }))
  }
  const playbooks: Record<string, PlaybookRecord> = {}
  for (const [id, record] of Object.entries(options.playbooks ?? {})) {
    playbooks[id] = { ...record }
  }
  const knowledge: Record<string, KnowledgeRecord[]> = {}
  for (const [pid, records] of Object.entries(options.knowledge ?? {})) {
    knowledge[pid] = records.map((record) => ({ ...record }))
  }
  const boards: Record<string, Record<string, BoardReadResult>> = {}
  for (const [pid, map] of Object.entries(options.boards ?? {})) {
    boards[pid] = { ...map }
  }
  const nodes = options.nodes ?? []
  const agents = options.agents ?? []
  const calls: HubCall[] = []
  let nextProject = 1
  let nextIssue = 1
  let nextBoardId = 1
  let clock = 1
  let eventsController: ReadableStreamDefaultController<Uint8Array> | null = null

  function eventsStream(): ReadableStream<Uint8Array> {
    return new ReadableStream<Uint8Array>({
      start(controller) {
        eventsController = controller
      },
    })
  }

  function pushSse(type: string, data: unknown, id = String(clock++)): void {
    eventsController?.enqueue(
      encoder.encode(`id: ${id}\nevent: ${type}\ndata: ${JSON.stringify({ type, data })}\n\n`),
    )
  }

  function writeFailure(method: string, path: string): Response | null {
    const fail = options.failWrite
    if (!fail) return null
    if (fail.method && fail.method.toUpperCase() !== method) return null
    if (fail.pathMatch && !path.includes(fail.pathMatch)) return null
    return jsonResponse(fail.status ?? 400, {
      ok: false,
      error: {
        code: fail.code ?? 'BAD_ARG',
        message: fail.message,
        ...(fail.details !== undefined ? { details: fail.details } : {}),
      },
    })
  }

  function timestamp(): string {
    const second = String(clock++).padStart(2, '0')
    return `2026-12-26T01:00:${second}Z`
  }

  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const rawUrl = String(input)
    const url = new URL(rawUrl, 'http://localhost')
    const path = url.pathname
    const method = (init?.method ?? 'GET').toUpperCase()
    let body: unknown
    if (typeof init?.body === 'string') {
      try {
        body = JSON.parse(init.body)
      } catch {
        body = init.body
      }
    }

    if (path === '/api/v1/events') {
      return { ok: true, status: 200, body: eventsStream() } as unknown as Response
    }

    calls.push({ method, path, url: `${path}${url.search}`, body })
    if (method !== 'GET') {
      const failure = writeFailure(method, path)
      if (failure) return failure
    }

    if (method === 'GET' && path === '/api/v1/projects') {
      return jsonResponse(200, { ok: true, data: { projects } })
    }
    if (method === 'POST' && path === '/api/v1/projects') {
      const data = (body ?? {}) as Record<string, unknown>
      const id = `proj-new-${nextProject++}`
      const created: Project = {
        id,
        name: String(data.name ?? ''),
        description: typeof data.description === 'string' ? data.description : '',
        status: 'active',
        ...(typeof data.repoUrl === 'string' ? { repoUrl: data.repoUrl } : {}),
        ...(typeof data.defaultBranch === 'string' ? { defaultBranch: data.defaultBranch } : {}),
        ...(typeof data.nodeId === 'string' ? { nodeId: data.nodeId } : {}),
        ...(typeof data.directory === 'string' ? { directory: data.directory } : {}),
        createdAt: timestamp(),
        updatedAt: timestamp(),
      }
      projects.unshift(created)
      return jsonResponse(200, { ok: true, data: { project: created } })
    }

    const playbookMatch = /^\/api\/v1\/projects\/([^/]+)\/playbook$/.exec(path)
    if (playbookMatch) {
      const id = decodeURIComponent(playbookMatch[1]!)
      if (method === 'GET') {
        const record = playbooks[id]
        if (!record) {
          return jsonResponse(404, { ok: false, error: { code: 'NOT_FOUND', message: 'project not found' } })
        }
        return jsonResponse(200, {
          ok: true,
          data: { projectId: id, content: record.content, updatedAt: record.updatedAt ?? timestamp() },
        })
      }
      if (method === 'PUT') {
        const data = (body ?? {}) as Record<string, unknown>
        if (typeof data.content !== 'string' || !data.content.trim()) {
          return jsonResponse(400, { ok: false, error: { code: 'BAD_ARG', message: 'content is required' } })
        }
        const updatedAt = timestamp()
        playbooks[id] = { content: data.content, updatedAt }
        return jsonResponse(200, {
          ok: true,
          data: { projectId: id, content: data.content, updatedAt },
        })
      }
    }

    const knowledgeMatch = /^\/api\/v1\/projects\/([^/]+)\/knowledge\/tree$/.exec(path)
    if (knowledgeMatch && method === 'GET') {
      const pid = decodeURIComponent(knowledgeMatch[1]!)
      return jsonResponse(200, {
        ok: true,
        data: {
          projectId: pid,
          files: (knowledge[pid] ?? []).map((record) => ({
            path: record.path,
            bytes: record.bytes ?? record.content.length,
            ...(record.updatedAt ? { modifiedAt: record.updatedAt } : {}),
          })),
        },
      })
    }

    const knowledgeFileMatch = /^\/api\/v1\/projects\/([^/]+)\/knowledge\/file$/.exec(path)
    if (knowledgeFileMatch) {
      const pid = decodeURIComponent(knowledgeFileMatch[1]!)
      if (!projects.some((item) => item.id === pid)) {
        return jsonResponse(404, { ok: false, error: { code: 'NOT_FOUND', message: 'project not found' } })
      }
      const records = knowledge[pid] ?? (knowledge[pid] = [])
      if (method === 'GET') {
        const rel = url.searchParams.get('path') ?? ''
        const found = records.find((record) => record.path === rel)
        if (!found) {
          return jsonResponse(404, { ok: false, error: { code: 'NOT_FOUND', message: 'knowledge file not found' } })
        }
        return jsonResponse(200, {
          ok: true,
          data: {
            path: found.path,
            content: found.content,
            bytes: found.bytes ?? found.content.length,
            ...(found.updatedAt ? { updatedAt: found.updatedAt } : {}),
          },
        })
      }
      if (method === 'PUT') {
        const data = (body ?? {}) as Record<string, unknown>
        const rel = typeof data.path === 'string' ? data.path.trim() : ''
        const content = typeof data.content === 'string' ? data.content : ''
        if (!rel) return jsonResponse(400, { ok: false, error: { code: 'BAD_ARG', message: 'path is required' } })
        if (/\.board\.jsonl$/i.test(rel)) {
          return jsonResponse(400, {
            ok: false,
            error: {
              code: 'BAD_ARG',
              message: `whiteboard files (*.board.jsonl) can only be modified via board_edit or the /projects/{id}/board/ops ops API: ${rel}`,
            },
          })
        }
        if (!/\.(md|markdown)$/i.test(rel)) {
          return jsonResponse(400, {
            ok: false,
            error: { code: 'BAD_ARG', message: `only .md or .markdown knowledge files can be written: ${rel}` },
          })
        }
        if (content.length > 256 * 1024) {
          return jsonResponse(400, { ok: false, error: { code: 'BAD_ARG', message: 'content is too large (max 256KB)' } })
        }
        const updatedAt = timestamp()
        let found = records.find((record) => record.path === rel)
        if (found) {
          found.content = content
          found.bytes = content.length
          found.updatedAt = updatedAt
        } else {
          found = { path: rel, content, bytes: content.length, updatedAt }
          records.push(found)
        }
        return jsonResponse(200, {
          ok: true,
          data: { projectId: pid, path: rel, content, bytes: content.length, updatedAt },
        })
      }
    }

    const boardMatch = /^\/api\/v1\/projects\/([^/]+)\/board$/.exec(path)
    if (boardMatch && method === 'GET') {
      const pid = decodeURIComponent(boardMatch[1]!)
      if (!projects.some((item) => item.id === pid)) {
        return jsonResponse(404, { ok: false, error: { code: 'NOT_FOUND', message: 'project not found' } })
      }
      const rel = url.searchParams.get('path') ?? ''
      const known = boards[pid]?.[rel]
      if (known) return jsonResponse(200, { ok: true, data: known })
      return jsonResponse(200, {
        ok: true,
        data: {
          projectId: pid,
          path: rel,
          nodes: [],
          badLines: [],
          href: `/projects/${encodeURIComponent(pid)}/docs/${rel.split('/').map(encodeURIComponent).join('/')}`,
        },
      })
    }

    const boardOpsMatch = /^\/api\/v1\/projects\/([^/]+)\/board\/ops$/.exec(path)
    if (boardOpsMatch && method === 'POST') {
      const pid = decodeURIComponent(boardOpsMatch[1]!)
      const data = (body ?? {}) as Record<string, unknown>
      const rel = typeof data.path === 'string' ? data.path.trim() : ''
      if (!rel) return jsonResponse(400, { ok: false, error: { code: 'BAD_ARG', message: 'path is required' } })
      const ops = Array.isArray(data.ops) ? (data.ops as Array<Record<string, unknown>>) : []
      if (!ops.length) return jsonResponse(400, { ok: false, error: { code: 'BAD_ARG', message: 'ops is required' } })
      const board: BoardReadResult = boards[pid]?.[rel] ?? {
        projectId: pid,
        path: rel,
        nodes: [],
        badLines: [],
        href: `/projects/${encodeURIComponent(pid)}/docs/${rel.split('/').map(encodeURIComponent).join('/')}`,
      }
      if (!boards[pid]) boards[pid] = {}
      boards[pid]![rel] = board
      const changed: BoardReadResult['nodes'] = []
      const hrefFor = (id: string): string =>
        `/projects/${encodeURIComponent(pid)}/docs/${rel.split('/').map(encodeURIComponent).join('/')}#${id}`
      for (const op of ops) {
        const kind = typeof op.op === 'string' ? op.op : ''
        if (kind === 'update') {
          const id = String(op.id ?? '')
          const index = board.nodes.findIndex((node) => node.id === id)
          if (index < 0) {
            return jsonResponse(404, { ok: false, error: { code: 'NOT_FOUND', message: `board node not found: ${id}` } })
          }
          const current = board.nodes[index]!
          if (Number(op.rev ?? 0) !== current.rev) {
            return jsonResponse(409, {
              ok: false,
              error: { code: 'CONFLICT', message: `node ${id} rev conflict`, details: { actual: { ...current } } },
            })
          }
          const type = typeof op.type === 'string' && op.type ? op.type : current.type
          const next = {
            ...current,
            rev: current.rev + 1,
            type,
            text: typeof op.text === 'string' ? op.text : undefined,
            url: typeof op.url === 'string' ? op.url : undefined,
            href: hrefFor(id),
          }
          if (next.type === 'image' || next.type === 'link') delete next.text
          else delete next.url
          board.nodes[index] = next
          changed.push(next)
        } else if (kind === 'insert') {
          const type = typeof op.type === 'string' ? op.type : ''
          if (!['markdown', 'mermaid', 'image', 'link'].includes(type)) {
            return jsonResponse(400, { ok: false, error: { code: 'BAD_ARG', message: 'invalid node type' } })
          }
          if (op.after && op.before) {
            return jsonResponse(400, { ok: false, error: { code: 'BAD_ARG', message: 'after and before are mutually exclusive' } })
          }
          const id = `n${(nextIssue * 37 + nextBoardId++).toString(16).padStart(4, '0')}`
          const node: BoardReadResult['nodes'][number] = {
            id,
            rev: 1,
            type,
            href: hrefFor(id),
            ...(type === 'markdown' || type === 'mermaid'
              ? { text: typeof op.text === 'string' ? op.text : '' }
              : { url: typeof op.url === 'string' ? op.url : '' }),
          }
          let index = board.nodes.length
          if (op.after) {
            const found = board.nodes.findIndex((item) => item.id === String(op.after))
            if (found < 0) {
              return jsonResponse(404, { ok: false, error: { code: 'NOT_FOUND', message: `board node not found: ${String(op.after)}` } })
            }
            index = found + 1
          } else if (op.before) {
            const found = board.nodes.findIndex((item) => item.id === String(op.before))
            if (found < 0) {
              return jsonResponse(404, { ok: false, error: { code: 'NOT_FOUND', message: `board node not found: ${String(op.before)}` } })
            }
            index = found
          }
          board.nodes.splice(index, 0, node)
          changed.push(node)
        } else if (kind === 'move') {
          const id = String(op.id ?? '')
          const index = board.nodes.findIndex((node) => node.id === id)
          if (index < 0) {
            return jsonResponse(404, { ok: false, error: { code: 'NOT_FOUND', message: `board node not found: ${id}` } })
          }
          const [node] = board.nodes.splice(index, 1)
          let target = board.nodes.length
          if (op.after) {
            const found = board.nodes.findIndex((item) => item.id === String(op.after))
            if (found < 0) return jsonResponse(404, { ok: false, error: { code: 'NOT_FOUND', message: `board node not found: ${String(op.after)}` } })
            target = found + 1
          } else if (op.before) {
            const found = board.nodes.findIndex((item) => item.id === String(op.before))
            if (found < 0) return jsonResponse(404, { ok: false, error: { code: 'NOT_FOUND', message: `board node not found: ${String(op.before)}` } })
            target = found
          }
          board.nodes.splice(target, 0, node!)
          changed.push({ ...node! })
        } else if (kind === 'delete') {
          const id = String(op.id ?? '')
          const index = board.nodes.findIndex((node) => node.id === id)
          if (index < 0) {
            return jsonResponse(404, { ok: false, error: { code: 'NOT_FOUND', message: `board node not found: ${id}` } })
          }
          const current = board.nodes[index]!
          if (Number(op.rev ?? 0) !== current.rev) {
            return jsonResponse(409, {
              ok: false,
              error: { code: 'CONFLICT', message: `node ${id} rev conflict`, details: { actual: { ...current } } },
            })
          }
          board.nodes.splice(index, 1)
          changed.push({ ...current })
        } else {
          return jsonResponse(400, { ok: false, error: { code: 'BAD_ARG', message: `unknown op: ${kind}` } })
        }
      }
      return jsonResponse(200, { ok: true, data: { projectId: pid, path: rel, changed } })
    }

    const createIssueMatch = /^\/api\/v1\/projects\/([^/]+)\/issues$/.exec(path)
    if (createIssueMatch) {
      const id = decodeURIComponent(createIssueMatch[1]!)
      const foundProject = projects.find((item) => item.id === id)
      if (!foundProject) {
        return jsonResponse(404, { ok: false, error: { code: 'NOT_FOUND', message: 'project not found' } })
      }
      if (method === 'GET') {
        return jsonResponse(200, { ok: true, data: { issues: issues[id] ?? [] } })
      }
      if (method === 'POST') {
        const data = (body ?? {}) as Record<string, unknown>
        const list = issues[id] ?? (issues[id] = [])
        const nextNumber =
          Math.max(0, ...list.map((item) => Number(item.number ?? 0) || 0)) + 1
        const created: Issue = {
          id: `iss-new-${nextIssue++}`,
          projectId: id,
          number: nextNumber,
          title: typeof data.title === 'string' ? data.title : '',
          goal: typeof data.goal === 'string' ? data.goal : '',
          frame: typeof data.frame === 'string' ? data.frame : '',
          status: typeof data.status === 'string' && data.status ? data.status : 'draft',
          priority: typeof data.priority === 'string' && data.priority ? data.priority : 'medium',
          track: typeof data.track === 'string' ? data.track : undefined,
          ownerAgentId: typeof data.ownerAgentId === 'string' ? data.ownerAgentId : undefined,
          waitingOnIssueId:
            typeof data.waitingOnIssueId === 'string' ? data.waitingOnIssueId : undefined,
          acceptanceRound: 0,
          taskTotal: 0,
          taskDone: 0,
          createdAt: timestamp(),
          updatedAt: timestamp(),
        }
        list.push(created)
        return jsonResponse(200, { ok: true, data: { issue: created } })
      }
    }

    const projectMatch = /^\/api\/v1\/projects\/([^/]+)$/.exec(path)
    if (projectMatch) {
      const id = decodeURIComponent(projectMatch[1]!)
      const found = projects.find((item) => item.id === id)
      if (method === 'GET') {
        if (!found) {
          return jsonResponse(404, { ok: false, error: { code: 'NOT_FOUND', message: 'project not found' } })
        }
        return jsonResponse(200, {
          ok: true,
          data: { project: found, issues: issues[id] ?? [] },
        })
      }
      if (method === 'PATCH') {
        if (!found) {
          return jsonResponse(404, { ok: false, error: { code: 'NOT_FOUND', message: 'project not found' } })
        }
        const data = (body ?? {}) as Record<string, unknown>
        for (const key of [
          'name',
          'description',
          'repoUrl',
          'defaultBranch',
          'nodeId',
          'directory',
          'status',
        ] as const) {
          if (!Object.prototype.hasOwnProperty.call(data, key)) continue
          const value = data[key]
          if (typeof value !== 'string') continue
          if (key === 'name' || key === 'description' || key === 'status' || value !== '') {
            found[key] = value
          } else {
            delete found[key]
          }
        }
        if (found.status === 'archived') found.archivedAt = timestamp()
        else delete found.archivedAt
        found.updatedAt = timestamp()
        return jsonResponse(200, { ok: true, data: { project: found } })
      }
    }

    const issueChangesMatch = /^\/api\/v1\/issues\/([^/]+)\/changes$/.exec(path)
    if (issueChangesMatch && method === 'GET') {
      const id = decodeURIComponent(issueChangesMatch[1]!)
      const found = Object.values(issues).flat().find((item) => item.id === id)
      if (!found) {
        return jsonResponse(404, { ok: false, error: { code: 'NOT_FOUND', message: 'issue not found' } })
      }
      const rawLimit = Number(url.searchParams.get('limit') ?? '')
      const limit = Number.isFinite(rawLimit) && rawLimit > 0 ? rawLimit : 50
      return jsonResponse(200, {
        ok: true,
        data: { changes: (changes[id] ?? []).slice(0, limit) },
      })
    }

    const issueOwnerMatch = /^\/api\/v1\/issues\/([^/]+)\/owner$/.exec(path)
    if (issueOwnerMatch && method === 'POST') {
      const id = decodeURIComponent(issueOwnerMatch[1]!)
      const found = Object.values(issues).flat().find((item) => item.id === id)
      if (!found) {
        return jsonResponse(404, { ok: false, error: { code: 'NOT_FOUND', message: 'issue not found' } })
      }
      const data = (body ?? {}) as Record<string, unknown>
      if (typeof data.ownerAgentId !== 'string') {
        return jsonResponse(400, { ok: false, error: { code: 'BAD_ARG', message: 'ownerAgentId is required' } })
      }
      const target = data.ownerAgentId.trim()
      const previous = (found.ownerAgentId ?? '').trim()
      let targetName: string | undefined
      if (target) {
        const targetAgent = agents.find((item) => item.id === target)
        if (!targetAgent) {
          return jsonResponse(404, { ok: false, error: { code: 'NOT_FOUND', message: 'owner agent not found' } })
        }
        if ((targetAgent.role ?? '').toLowerCase() !== 'leader' || (targetAgent.statusRaw ?? '').toLowerCase() === 'archived') {
          return jsonResponse(400, {
            ok: false,
            error: { code: 'BAD_ARG', message: 'ownerAgentId must be an active (non-archived) leader' },
          })
        }
        targetName = targetAgent.name
      }
      const reason = typeof data.reason === 'string' ? data.reason.trim() : ''
      const scope = typeof data.scope === 'string' ? data.scope.trim() : ''
      if (!reason || !scope) {
        return jsonResponse(400, { ok: false, error: { code: 'BAD_ARG', message: 'reason and scope are required' } })
      }
      const changed = target !== previous
      if (changed) {
        if (target) {
          found.ownerAgentId = target
          found.ownerName = targetName
          found.ownerStatus = 'active'
        } else {
          delete found.ownerAgentId
          delete found.ownerName
          found.ownerStatus = 'none'
        }
        found.updatedAt = timestamp()
      }
      return jsonResponse(200, {
        ok: true,
        data: {
          issue: found,
          previousOwnerAgentId: previous,
          changed,
          action: 'override',
        },
      })
    }

    const issueCancelMatch = /^\/api\/v1\/issues\/([^/]+)\/cancel$/.exec(path)
    if (issueCancelMatch && method === 'POST') {
      const id = decodeURIComponent(issueCancelMatch[1]!)
      const found = Object.values(issues).flat().find((item) => item.id === id)
      if (!found) {
        return jsonResponse(404, { ok: false, error: { code: 'NOT_FOUND', message: 'issue not found' } })
      }
      if (found.status !== 'cancelled') {
        found.status = 'cancelled'
        found.closedAt = timestamp()
        found.updatedAt = timestamp()
      }
      return jsonResponse(200, { ok: true, data: { issue: found } })
    }

    const issueReopenMatch = /^\/api\/v1\/issues\/([^/]+)\/reopen$/.exec(path)
    if (issueReopenMatch && method === 'POST') {
      const id = decodeURIComponent(issueReopenMatch[1]!)
      const found = Object.values(issues).flat().find((item) => item.id === id)
      if (!found) {
        return jsonResponse(404, { ok: false, error: { code: 'NOT_FOUND', message: 'issue not found' } })
      }
      if (!['accepted', 'closed', 'cancelled'].includes(found.status)) {
        return jsonResponse(409, {
          ok: false,
          error: {
            code: 'CONFLICT',
            message: 'only accepted, closed, or cancelled issues can be reopened',
          },
        })
      }
      found.status = 'open'
      delete found.closedAt
      delete found.archivedAt
      found.updatedAt = timestamp()
      return jsonResponse(200, { ok: true, data: { issue: found } })
    }

    const issueDocsMatch = /^\/api\/v1\/issues\/([^/]+)\/docs$/.exec(path)
    if (issueDocsMatch) {
      const id = decodeURIComponent(issueDocsMatch[1]!)
      const found = Object.values(issues).flat().find((item) => item.id === id)
      if (!found) {
        return jsonResponse(404, { ok: false, error: { code: 'NOT_FOUND', message: 'issue not found' } })
      }
      const list = relatedDocs[id] ?? (relatedDocs[id] = [])
      if (method === 'GET') {
        return jsonResponse(200, { ok: true, data: { issueId: id, docs: list } })
      }
      if (method === 'POST') {
        const data = (body ?? {}) as Record<string, unknown>
        const rel = typeof data.path === 'string' ? data.path : ''
        if (!rel) {
          return jsonResponse(400, { ok: false, error: { code: 'BAD_ARG', message: 'path is required' } })
        }
        const existing = list.find((doc) => doc.path === rel)
        if (existing) {
          return jsonResponse(200, { ok: true, data: { issueId: id, doc: existing, added: false } })
        }
        const base = rel.split('/').filter(Boolean).pop() ?? rel
        const title =
          typeof data.title === 'string' && data.title.trim()
            ? data.title.trim()
            : base.replace(/\.[^.]+$/, '') || base
        const doc: IssueRelatedDoc = {
          issueId: id,
          path: rel,
          title,
          addedBy: 'boss',
          addedAt: timestamp(),
          sortOrder: typeof data.sortOrder === 'number' ? data.sortOrder : 0,
          available: true,
          missing: false,
        }
        list.push(doc)
        return jsonResponse(200, { ok: true, data: { issueId: id, doc, added: true } })
      }
      if (method === 'DELETE') {
        const rel = url.searchParams.get('path') ?? ''
        const index = list.findIndex((doc) => doc.path === rel)
        if (index < 0) {
          return jsonResponse(200, { ok: true, data: { issueId: id, path: rel, removed: false } })
        }
        list.splice(index, 1)
        return jsonResponse(200, { ok: true, data: { issueId: id, path: rel, removed: true } })
      }
    }

    const issueMatch = /^\/api\/v1\/issues\/([^/]+)$/.exec(path)
    if (issueMatch) {
      const id = decodeURIComponent(issueMatch[1]!)
      const found = Object.values(issues).flat().find((item) => item.id === id)
      if (!found) {
        return jsonResponse(404, { ok: false, error: { code: 'NOT_FOUND', message: 'issue not found' } })
      }
      if (method === 'GET') {
        const ownerProject = projects.find((item) => item.id === found.projectId)
        const playbook =
          playbooks[found.projectId]?.content ?? ownerProject?.playbook ?? ''
        const tracks = issueTracksFromPlaybook(playbook)
        return jsonResponse(200, {
          ok: true,
          data: {
            issue: found,
            tasks: tasks[id] ?? [],
            ...(ownerProject ? { project: ownerProject } : {}),
            playbook,
            tracks,
            relatedDocs: relatedDocs[id] ?? [],
          },
        })
      }
      if (method === 'PATCH') {
        const data = (body ?? {}) as Record<string, unknown>
        if (data.archived === true && !['accepted', 'closed', 'cancelled'].includes(found.status)) {
          return jsonResponse(409, {
            ok: false,
            error: { code: 'CONFLICT', message: 'only accepted or cancelled issues can be archived' },
          })
        }
        for (const key of [
          'title',
          'goal',
          'frame',
          'track',
          'priority',
          'waitingOnIssueId',
          'ownerAgentId',
          'status',
        ] as const) {
          if (!Object.prototype.hasOwnProperty.call(data, key)) continue
          const value = data[key]
          if (typeof value !== 'string') continue
          found[key] = value
        }
        if (Object.prototype.hasOwnProperty.call(data, 'archived') && typeof data.archived === 'boolean') {
          if (data.archived) found.archivedAt = timestamp()
          else delete found.archivedAt
        }
        found.updatedAt = timestamp()
        return jsonResponse(200, { ok: true, data: { issue: found } })
      }
    }

    if (method === 'GET' && path === '/api/v1/agents') {
      return jsonResponse(200, { ok: true, data: { agents } })
    }
    if (method === 'GET' && path === '/api/v1/nodes') {
      return jsonResponse(200, { ok: true, data: { nodes } })
    }

    return jsonResponse(200, { ok: true, data: {} })
  })

  vi.stubGlobal('fetch', fetchMock)

  return {
    calls,
    fetchMock,
    projects,
    issues,
    tasks,
    changes,
    relatedDocs,
    playbooks,
    knowledge,
    boards,
    agents,
    pushSse,
    writes: () => calls.filter((call) => call.method !== 'GET'),
  }
}

/** Router-backed mount that keeps route props in sync with onNavigate like App.vue. */
export async function mountProjectPage(initialPath: string, hub: ProjectHub) {
  const page = { template: '<div />' }
  const router: Router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/projects', name: 'projects', component: page },
      { path: '/projects/:id/issues', name: 'project', component: page },
      { path: '/projects/:id/issues/:issueId', name: 'project-issue', component: page },
      { path: '/projects/:id/playbook', name: 'project-playbook', component: page },
      { path: '/projects/:id/docs/:path*', name: 'project-knowledge', component: page },
      { path: '/projects/:id/settings', name: 'project-settings', component: page },
      { path: '/rooms/:room', name: 'leader', component: page },
    ],
  })
  await router.push(initialPath)
  await router.isReady()
  const currentRoute = (): Route => viewRouteFromRouter(router.currentRoute.value)
  let wrapper: ReturnType<typeof mount> | undefined
  const onNavigate = vi.fn(async (path: string) => {
    await router.push(path)
    await nextTick()
    if (wrapper) await wrapper.setProps({ route: currentRoute() })
  })
  wrapper = mount(DesktopProjectPage, {
    props: { route: currentRoute(), onNavigate },
    global: { plugins: [router] },
    attachTo: document.body,
  })
  await flushPromises()
  await nextTick()
  await flushPromises()
  return { wrapper, router, onNavigate }
}

export async function flushSse(times = 30): Promise<void> {
  for (let index = 0; index < times; index += 1) await Promise.resolve()
  await nextTick()
  await flushPromises()
}
