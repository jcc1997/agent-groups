import { effectScope, nextTick, ref } from 'vue'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { boardConflictActual } from '../../src/api/boards'
import type { BoardReadResult } from '../../src/api/types'
import {
  useProjectDocument,
  type ProjectDocumentSession,
} from '../../src/composables/useProjectDocument'
import { useEventsStore } from '../../src/stores/events'
import { useUiStore } from '../../src/stores/ui'
import {
  createProjectHub,
  flushSse,
  project,
  type KnowledgeRecord,
  type ProjectHub,
} from './projectTestUtils'

const PID = 'proj-1'
const GUIDE_PATH = 'docs/guide.md'
const OTHER_PATH = 'docs/other.md'
const BOARD_PATH = 'prd.board.jsonl'
const GUIDE = '# 指南\n\n首版内容\n'
const OTHER = '# 另一份\n\n其他内容\n'

function jsonResponse(status: number, body: unknown): Response {
  return {
    ok: status >= 200 && status < 300,
    status,
    text: async () => JSON.stringify(body),
    json: async () => body,
  } as unknown as Response
}

function boardFixture(): BoardReadResult {
  return {
    projectId: PID,
    path: BOARD_PATH,
    href: `/projects/${PID}/docs/${BOARD_PATH}`,
    nodes: [
      { id: 'n1a0', rev: 1, type: 'markdown', text: '# 背景\n\n- 目标一' },
      { id: 'n2b4', rev: 1, type: 'markdown', text: '## 流程\n\n1. 第一步' },
    ],
    badLines: [],
  }
}

interface HubOptions {
  guide?: string
  other?: string
  board?: BoardReadResult
  extraFiles?: KnowledgeRecord[]
  includeGuide?: boolean
  includeOther?: boolean
  includeBoard?: boolean
}

function docHub(options: HubOptions = {}): ProjectHub {
  const knowledge: KnowledgeRecord[] = []
  if (options.includeGuide !== false) knowledge.push({ path: GUIDE_PATH, content: options.guide ?? GUIDE })
  if (options.includeOther !== false) knowledge.push({ path: OTHER_PATH, content: options.other ?? OTHER })
  if (options.includeBoard !== false) knowledge.push({ path: BOARD_PATH, content: '' })
  knowledge.push(...(options.extraFiles ?? []))
  return createProjectHub({
    projects: [project({ id: PID, name: '文档项目' })],
    knowledge: { [PID]: knowledge },
    boards: { [PID]: { [BOARD_PATH]: options.board ?? boardFixture() } },
    playbooks: { [PID]: { content: '## Track\n' } },
  })
}

interface SessionContext {
  hub: ProjectHub
  session: ProjectDocumentSession
  projectId: ReturnType<typeof ref<string>>
  treeProjectId: ReturnType<typeof ref<string>>
  path: ReturnType<typeof ref<string>>
  routeKey: ReturnType<typeof ref<string>>
  isKnowledgeRoute: ReturnType<typeof ref<boolean>>
  showsKnowledgeSurface: ReturnType<typeof ref<boolean>>
  events: ReturnType<typeof useEventsStore>
  dispose: () => void
}

const scopes: Array<ReturnType<typeof effectScope>> = []

afterEach(() => {
  while (scopes.length) scopes.pop()!.stop()
})

async function createSession(
  options: HubOptions & {
    projectId?: string
    treeProjectId?: string
    path?: string
    routeKey?: string
    isKnowledgeRoute?: boolean
    showsKnowledgeSurface?: boolean
  } = {},
): Promise<SessionContext> {
  const hub = docHub(options)
  const projectId = ref(options.projectId ?? PID)
  const treeProjectId = ref(options.treeProjectId ?? options.projectId ?? PID)
  const path = ref(options.path ?? GUIDE_PATH)
  const routeKey = ref(options.routeKey ?? 'project-knowledge')
  const isKnowledgeRoute = ref(options.isKnowledgeRoute ?? true)
  const showsKnowledgeSurface = ref(options.showsKnowledgeSurface ?? true)
  const events = useEventsStore()
  const scope = effectScope()
  scopes.push(scope)
  const session = scope.run(() =>
    useProjectDocument({
      projectId,
      treeProjectId,
      path,
      routeKey,
      isKnowledgeRoute,
      showsKnowledgeSurface,
    }),
  )!
  await flushSse()
  return {
    hub,
    session,
    projectId,
    treeProjectId,
    path,
    routeKey,
    isKnowledgeRoute,
    showsKnowledgeSurface,
    events,
    dispose: () => scope.stop(),
  }
}

function callsTo(hub: ProjectHub, method: string, path: string): number {
  return hub.calls.filter((call) => call.method === method && call.path === path).length
}

function fileGets(hub: ProjectHub): number {
  return callsTo(hub, 'GET', `/api/v1/projects/${PID}/knowledge/file`)
}

function treeGets(hub: ProjectHub): number {
  return callsTo(hub, 'GET', `/api/v1/projects/${PID}/knowledge/tree`)
}

function boardGets(hub: ProjectHub): number {
  return callsTo(hub, 'GET', `/api/v1/projects/${PID}/board`)
}

describe('useProjectDocument loading and state switches', () => {
  it('loads the knowledge tree and current file from the route context, then switches file/board and resets on leave', async () => {
    const { hub, session, path, routeKey, isKnowledgeRoute } = await createSession()

    expect(session.projectId.value).toBe(PID)
    expect(session.path.value).toBe(GUIDE_PATH)
    expect(treeGets(hub)).toBe(1)
    expect(fileGets(hub)).toBe(1)
    expect(session.knowledgeLoading.value).toBe(false)
    expect(session.knowledgeError.value).toBe('')
    expect(session.knowledgeFiles.value.map((file) => file.path)).toEqual([
      GUIDE_PATH,
      OTHER_PATH,
      BOARD_PATH,
    ])
    expect(session.fileLoaded.value).toBe(true)
    expect(session.fileLoading.value).toBe(false)
    expect(session.fileError.value).toBe('')
    expect(session.fileNotFound.value).toBe(false)
    expect(session.fileContent.value).toMatchObject({
      path: GUIDE_PATH,
      content: GUIDE,
      bytes: GUIDE.length,
    })

    // Switch markdown file: current content is replaced and editing state stays clean.
    path.value = OTHER_PATH
    routeKey.value = 'project-knowledge:other'
    await flushSse()
    expect(session.fileContent.value?.path).toBe(OTHER_PATH)
    expect(session.fileContent.value?.content).toBe(OTHER)
    expect(fileGets(hub)).toBe(2)

    // Switch to a board path: file state clears and the board read model loads.
    path.value = BOARD_PATH
    routeKey.value = 'project-knowledge:board'
    await flushSse()
    expect(session.fileContent.value).toBeNull()
    expect(session.fileLoaded.value).toBe(false)
    expect(session.boardNotFound.value).toBe(false)
    expect(session.boardError.value).toBe('')
    expect(session.boardLoading.value).toBe(false)
    expect(session.board.value?.path).toBe(BOARD_PATH)
    expect(session.board.value?.nodes).toHaveLength(2)
    expect(boardGets(hub)).toBe(1)

    // Leaving the knowledge route resets both the file and board projections.
    path.value = ''
    isKnowledgeRoute.value = false
    routeKey.value = 'project'
    await flushSse()
    expect(session.fileContent.value).toBeNull()
    expect(session.board.value).toBeNull()
    expect(session.fileLoaded.value).toBe(false)
    expect(session.boardLoading.value).toBe(false)
  })

  it('reloads the tree when the active surface or project changes and clears it for a new project', async () => {
    const { hub, session, treeProjectId, routeKey, showsKnowledgeSurface } = await createSession()

    expect(treeGets(hub)).toBe(1)
    expect(session.knowledgeFiles.value).toHaveLength(3)

    // Re-entering a knowledge surface for the same project refreshes metadata.
    showsKnowledgeSurface.value = false
    routeKey.value = 'project-playbook'
    await flushSse()
    showsKnowledgeSurface.value = true
    routeKey.value = 'project'
    await flushSse()
    expect(treeGets(hub)).toBe(2)

    // A different project clears the previous tree before loading its own.
    treeProjectId.value = 'proj-2'
    routeKey.value = 'project-other'
    await flushSse()
    expect(session.knowledgeFiles.value).toEqual([])
    expect(session.knowledgeLoading.value).toBe(false)
    expect(session.knowledgeError.value).toBe('')
  })

  it('records missing files/boards and load errors without throwing, and keeps content on refresh failure', async () => {
    const missing = await createSession({ includeGuide: false, path: 'docs/missing.md' })
    expect(missing.session.fileNotFound.value).toBe(true)
    expect(missing.session.fileContent.value).toBeNull()
    expect(missing.session.fileLoaded.value).toBe(false)
    expect(missing.session.fileLoading.value).toBe(false)
    expect(missing.session.fileError.value).toBe('')

    // 500 on a refresh keeps the previously rendered content and exposes the error.
    const failing = await createSession()
    const base = failing.hub.fetchMock.getMockImplementation()!
    let failNextFileGet = false
    failing.hub.fetchMock.mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (
        failNextFileGet &&
        String(input).includes('/knowledge/file') &&
        (init?.method ?? 'GET') === 'GET'
      ) {
        failNextFileGet = false
        return jsonResponse(500, { ok: false, error: { code: 'INTERNAL', message: 'refresh exploded' } })
      }
      return base(input, init)
    })
    failing.hub.knowledge[PID]!.find((record) => record.path === GUIDE_PATH)!.content = '# 远端新版本\n'
    failNextFileGet = true
    failing.events.applyKnowledgeActivity({ projectId: PID, path: GUIDE_PATH, action: 'write' })
    await flushSse()
    expect(failing.session.fileLoading.value).toBe(false)
    expect(failing.session.fileError.value).toBe('refresh exploded')
    expect(failing.session.fileContent.value?.content).toBe(GUIDE)
    expect(failing.session.fileLoaded.value).toBe(true)

    // A board load failure surfaces as boardError; a 404 as boardNotFound.
    const boardFail = await createSession({ path: BOARD_PATH })
    const boardBase = boardFail.hub.fetchMock.getMockImplementation()!
    boardFail.hub.fetchMock.mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input).includes('/board') && (init?.method ?? 'GET') === 'GET') {
        return jsonResponse(404, { ok: false, error: { code: 'NOT_FOUND', message: 'board missing' } })
      }
      return boardBase(input, init)
    })
    boardFail.path.value = ''
    await nextTick()
    boardFail.path.value = BOARD_PATH
    boardFail.routeKey.value = 'project-knowledge:missing-board'
    await flushSse()
    expect(boardFail.session.boardNotFound.value).toBe(true)
    expect(boardFail.session.board.value).toBeNull()
    expect(boardFail.session.boardLoading.value).toBe(false)
    expect(boardFail.session.boardError.value).toBe('')

    boardFail.hub.fetchMock.mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input).includes('/board') && (init?.method ?? 'GET') === 'GET') {
        return jsonResponse(500, { ok: false, error: { code: 'INTERNAL', message: 'board exploded' } })
      }
      return boardBase(input, init)
    })
    boardFail.path.value = ''
    await nextTick()
    boardFail.path.value = BOARD_PATH
    boardFail.routeKey.value = 'project-knowledge:broken-board'
    await flushSse()
    expect(boardFail.session.boardError.value).toBe('board exploded')
    expect(boardFail.session.boardNotFound.value).toBe(false)
  })
})

describe('useProjectDocument markdown editing and save', () => {
  it('saves through PUT, updates the projection/tree, and keeps the draft on save failure', async () => {
    const { hub, session } = await createSession()
    const ui = useUiStore()
    const toast = vi.spyOn(ui, 'toast')

    session.startEdit()
    expect(session.editing.value).toBe(true)
    expect(session.draft.value).toBe(GUIDE)
    expect(session.dirty.value).toBe(false)

    const next = '# 新指南\n\n保存后的内容\n'
    session.draft.value = next
    expect(session.dirty.value).toBe(true)
    const treeBefore = treeGets(hub)
    await session.saveDoc()
    await flushSse()

    expect(hub.writes()).toContainEqual(
      expect.objectContaining({
        method: 'PUT',
        path: `/api/v1/projects/${PID}/knowledge/file`,
        body: { path: GUIDE_PATH, content: next },
      }),
    )
    expect(session.editing.value).toBe(false)
    expect(session.saving.value).toBe(false)
    expect(session.saveError.value).toBe('')
    expect(session.externalUpdatePending.value).toBe(false)
    expect(session.draft.value).toBe(next)
    expect(session.fileContent.value).toMatchObject({ path: GUIDE_PATH, content: next })
    expect(session.fileLoaded.value).toBe(true)
    expect(treeGets(hub)).toBeGreaterThan(treeBefore)
    expect(toast).toHaveBeenCalledWith('文档已保存')

    // Save failure keeps editing state, draft, and the previous server content.
    const base = hub.fetchMock.getMockImplementation()!
    hub.fetchMock.mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      if ((init?.method ?? 'GET') === 'PUT' && String(input).includes('/knowledge/file')) {
        return jsonResponse(400, {
          ok: false,
          error: { code: 'BAD_ARG', message: 'content is too large (max 256KB)' },
        })
      }
      return base(input, init)
    })
    session.startEdit()
    session.draft.value = '失败草稿'
    await session.saveDoc()
    await flushSse()
    expect(session.editing.value).toBe(true)
    expect(session.saving.value).toBe(false)
    expect(session.saveError.value).toBe('content is too large (max 256KB)')
    expect(session.draft.value).toBe('失败草稿')
    expect(session.fileContent.value?.content).toBe(next)
    expect(toast).toHaveBeenCalledWith('保存失败：content is too large (max 256KB)', 'error')
  })

  it('only starts editing for loaded markdown files and ignores non-markdown docs', async () => {
    const { session, path, routeKey } = await createSession({ path: BOARD_PATH })
    session.startEdit()
    expect(session.editing.value).toBe(false)

    path.value = GUIDE_PATH
    routeKey.value = 'project-knowledge:guide'
    await flushSse()
    session.startEdit()
    expect(session.editing.value).toBe(true)
    session.cancelEdit()
    expect(session.editing.value).toBe(false)
    expect(session.draft.value).toBe('')
  })

  it('never overwrites an unsaved draft on external SSE; cancel shows latest server content and save overrides', async () => {
    const { hub, session, events } = await createSession()
    session.startEdit()
    session.draft.value = '我的本地草稿'

    const guide = hub.knowledge[PID]!.find((record) => record.path === GUIDE_PATH)!
    guide.content = '# 远端版本\n\n远端内容\n'
    const fileBefore = fileGets(hub)
    events.applyKnowledgeActivity({ projectId: PID, path: GUIDE_PATH, action: 'write' })
    await flushSse()
    expect(session.editing.value).toBe(true)
    expect(session.draft.value).toBe('我的本地草稿')
    expect(session.externalUpdatePending.value).toBe(true)
    expect(fileGets(hub)).toBe(fileBefore)

    // Cancel discards the draft and reloads the latest server content.
    session.cancelEdit()
    await flushSse()
    expect(session.editing.value).toBe(false)
    expect(session.draft.value).toBe('')
    expect(session.externalUpdatePending.value).toBe(false)
    expect(session.fileContent.value?.content).toBe('# 远端版本\n\n远端内容\n')
    expect(fileGets(hub)).toBe(fileBefore + 1)

    // Saving while an external update is pending overwrites the remote version.
    session.startEdit()
    session.draft.value = '保存覆盖远端'
    guide.content = '# 再次远端更新\n'
    events.applyKnowledgeActivity({ projectId: PID, path: GUIDE_PATH, action: 'write' })
    await flushSse()
    expect(session.externalUpdatePending.value).toBe(true)
    expect(session.draft.value).toBe('保存覆盖远端')
    await session.saveDoc()
    await flushSse()
    expect(session.editing.value).toBe(false)
    expect(session.externalUpdatePending.value).toBe(false)
    expect(session.fileContent.value?.content).toBe('保存覆盖远端')
    expect(hub.writes().at(-1)?.body).toEqual({
      path: GUIDE_PATH,
      content: '保存覆盖远端',
    })
  })
})

describe('useProjectDocument SSE refresh, self echo and coalescing', () => {
  it('refreshes the tree and current markdown on external updates, ignores other paths/projects, and coalesces bursts', async () => {
    const { hub, session, events } = await createSession()
    const guide = hub.knowledge[PID]!.find((record) => record.path === GUIDE_PATH)!
    const other = hub.knowledge[PID]!.find((record) => record.path === OTHER_PATH)!
    const treeBefore = treeGets(hub)
    const fileBefore = fileGets(hub)

    // Matching path: refresh tree and current document.
    guide.content = '# 服务端更新\n'
    events.applyKnowledgeActivity({ projectId: PID, path: GUIDE_PATH, action: 'write' })
    await flushSse()
    expect(session.fileContent.value?.content).toBe('# 服务端更新\n')
    expect(treeGets(hub)).toBe(treeBefore + 1)
    expect(fileGets(hub)).toBe(fileBefore + 1)

    // Other path: tree only.
    other.content = '# 其他文件更新\n'
    events.applyKnowledgeActivity({ projectId: PID, path: OTHER_PATH, action: 'write' })
    await flushSse()
    expect(session.fileContent.value?.content).toBe('# 服务端更新\n')
    expect(treeGets(hub)).toBe(treeBefore + 2)
    expect(fileGets(hub)).toBe(fileBefore + 1)

    // Other project: ignored entirely.
    events.applyKnowledgeActivity({ projectId: 'proj-2', path: GUIDE_PATH, action: 'write' })
    await flushSse()
    expect(treeGets(hub)).toBe(treeBefore + 2)
    expect(fileGets(hub)).toBe(fileBefore + 1)

    // Burst while a reload is in flight: one running + one pending coalesced reload.
    const base = hub.fetchMock.getMockImplementation()!
    let release!: () => void
    const gate = new Promise<void>((resolve) => {
      release = resolve
    })
    let delayed = false
    hub.fetchMock.mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      const isFileGet =
        String(input).includes('/knowledge/file') && (init?.method ?? 'GET') === 'GET'
      if (isFileGet && !delayed) {
        delayed = true
        const response = await base(input, init)
        await gate
        return response
      }
      return base(input, init)
    })
    const beforeBurst = fileGets(hub)
    guide.content = '# v2\n'
    events.applyKnowledgeActivity({ projectId: PID, path: GUIDE_PATH, action: 'write' })
    await flushSse()
    expect(delayed).toBe(true)
    expect(fileGets(hub)).toBe(beforeBurst + 1)

    guide.content = '# v3\n'
    events.applyKnowledgeActivity({ projectId: PID, path: GUIDE_PATH, action: 'write' })
    guide.content = '# v4\n'
    events.applyKnowledgeActivity({ projectId: PID, path: GUIDE_PATH, action: 'write' })
    await flushSse()
    expect(fileGets(hub)).toBe(beforeBurst + 1)

    release()
    await flushSse()
    await flushSse()
    expect(fileGets(hub)).toBe(beforeBurst + 2)
    expect(session.fileContent.value?.content).toBe('# v4\n')
  })

  it('reloads tree and the open board on resyncEpoch without changing the path', async () => {
    const { hub, session, path, events } = await createSession({ path: BOARD_PATH })
    const board = hub.boards[PID]![BOARD_PATH]!
    board.nodes[0] = { ...board.nodes[0]!, rev: 2, text: '# 重连后内容' }
    const treeBefore = treeGets(hub)
    const boardBefore = boardGets(hub)
    events.resyncEpoch += 1
    await flushSse()
    expect(treeGets(hub)).toBe(treeBefore + 1)
    expect(boardGets(hub)).toBe(boardBefore + 1)
    expect(session.board.value?.nodes[0]?.text).toBe('# 重连后内容')
    expect(path.value).toBe(BOARD_PATH)
  })
})

describe('useProjectDocument board ops, self echo and conflicts', () => {
  it('reloads after board ops, skips self-echo events, highlights external updates and reloads on conflict', async () => {
    const { hub, session, events } = await createSession({ path: BOARD_PATH })
    expect(boardGets(hub)).toBe(1)

    const result = await session.runBoardOps([
      { op: 'update', id: 'n1a0', rev: 1, type: 'markdown', text: '# 更新后的背景' },
    ])
    await flushSse()
    expect(hub.writes().at(-1)?.body).toEqual({
      path: BOARD_PATH,
      ops: [{ op: 'update', id: 'n1a0', rev: 1, type: 'markdown', text: '# 更新后的背景' }],
    })
    expect(result.changed[0]).toMatchObject({ id: 'n1a0', rev: 2, text: '# 更新后的背景' })
    expect(boardGets(hub)).toBe(2)
    expect(session.board.value?.nodes[0]).toMatchObject({ rev: 2, text: '# 更新后的背景' })

    // Own-save SSE echo matching the guard is skipped: no extra reload or highlight.
    const savedNode = hub.boards[PID]![BOARD_PATH]!.nodes[0]!
    events.applyBoardActivity({
      projectId: PID,
      path: BOARD_PATH,
      changed: [savedNode],
      changedIds: ['n1a0'],
      action: 'edit',
      actorId: 'boss',
    })
    await flushSse()
    expect(boardGets(hub)).toBe(2)
    expect(session.boardHighlightIds.value).toEqual([])

    // External board update: highlight changed ids and reload the board.
    const remote = { ...savedNode, rev: 3, text: '# CoS 更新' }
    hub.boards[PID]![BOARD_PATH]!.nodes[0] = remote
    events.applyBoardActivity({
      projectId: PID,
      path: BOARD_PATH,
      changed: [remote],
      changedIds: ['n1a0'],
      action: 'edit',
      actorId: 'cos',
    })
    await flushSse()
    expect(boardGets(hub)).toBe(3)
    expect(session.boardHighlightIds.value).toEqual(['n1a0'])
    expect(session.board.value?.nodes[0]?.text).toBe('# CoS 更新')

    // Another path/project is ignored.
    events.applyBoardActivity({
      projectId: PID,
      path: 'other.board.jsonl',
      changedIds: ['n1a0'],
      changed: [],
      action: 'edit',
    })
    events.applyBoardActivity({
      projectId: 'proj-2',
      path: BOARD_PATH,
      changedIds: ['n1a0'],
      changed: [],
      action: 'edit',
    })
    await flushSse()
    expect(boardGets(hub)).toBe(3)

    // Rev conflict: reload latest board before rethrowing the server CONFLICT error.
    let conflict: unknown
    try {
      await session.runBoardOps([
        { op: 'update', id: 'n1a0', rev: 1, type: 'markdown', text: '过期草稿' },
      ])
    } catch (cause) {
      conflict = cause
    }
    expect(boardConflictActual(conflict)).toMatchObject({
      id: 'n1a0',
      rev: 3,
      text: '# CoS 更新',
    })
    expect(boardGets(hub)).toBe(4)
    expect(session.board.value?.nodes[0]?.text).toBe('# CoS 更新')

    // Non-conflict error: rethrow without reloading.
    const base = hub.fetchMock.getMockImplementation()!
    hub.fetchMock.mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      if ((init?.method ?? 'GET') === 'POST' && String(input).includes('/board/ops')) {
        return jsonResponse(400, { ok: false, error: { code: 'BAD_ARG', message: 'bad op' } })
      }
      return base(input, init)
    })
    await expect(
      session.runBoardOps([{ op: 'delete', id: 'n1a0', rev: 3 }]),
    ).rejects.toThrow('bad op')
    expect(boardGets(hub)).toBe(4)
  })

  it('exposes board save state idle → saving → saved, error on failure, and resets on path switch (feedback 218)', async () => {
    const { hub, session, path } = await createSession({ path: BOARD_PATH })
    expect(session.boardSaveState.value).toBe('idle')
    expect(session.boardSaveError.value).toBe('')

    // Hold the POST open so the in-flight "saving" state is observable.
    const base = hub.fetchMock.getMockImplementation()!
    let release: () => void = () => {}
    const held = new Promise<void>((resolve) => {
      release = resolve
    })
    hub.fetchMock.mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      if ((init?.method ?? 'GET') === 'POST' && String(input).includes('/board/ops')) {
        await held
      }
      return base(input, init)
    })
    const pending = session.runBoardOps([
      { op: 'update', id: 'n1a0', rev: 1, type: 'markdown', text: '# 已保存' },
    ])
    await Promise.resolve()
    expect(session.boardSaveState.value).toBe('saving')
    release()
    await pending
    expect(session.boardSaveState.value).toBe('saved')
    expect(session.boardSaveError.value).toBe('')

    // Failure surfaces the error state and the message.
    hub.fetchMock.mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      if ((init?.method ?? 'GET') === 'POST' && String(input).includes('/board/ops')) {
        return jsonResponse(500, { ok: false, error: { code: 'INTERNAL', message: '模拟保存失败' } })
      }
      return base(input, init)
    })
    await expect(
      session.runBoardOps([{ op: 'update', id: 'n1a0', rev: 2, type: 'markdown', text: '# 失败' }]),
    ).rejects.toThrow('模拟保存失败')
    expect(session.boardSaveState.value).toBe('error')
    expect(session.boardSaveError.value).toContain('模拟保存失败')

    // Switching documents clears the status (no stray "已保存" on another board).
    path.value = GUIDE_PATH
    await flushSse()
    expect(session.boardSaveState.value).toBe('idle')
    expect(session.boardSaveError.value).toBe('')
  })
})
