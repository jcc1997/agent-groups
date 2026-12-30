import {
  computed,
  getCurrentScope,
  onScopeDispose,
  ref,
  toValue,
  watch,
  type MaybeRefOrGetter,
} from 'vue'
import { boardConflictActual, editBoard, getBoard } from '../api/boards'
import { errorMessage } from '../api/client'
import { getKnowledgeFile, getKnowledgeTree, updateKnowledgeFile } from '../api/knowledge'
import type {
  BoardEditResult,
  BoardOp,
  BoardReadResult,
  KnowledgeFile,
  KnowledgeFileContent,
  KnowledgeFileWriteResult,
} from '../api/types'
import { isBoardDocPath, projectDocKind } from '../lib/projectDocs'
import { isNotFoundError } from '../lib/projectView'
import {
  useEventsStore,
  type BoardActivityEvent,
} from '../stores/events'
import { useUiStore } from '../stores/ui'

export interface ProjectDocumentOptions {
  /** Project id from the project detail route (`''` outside it). */
  projectId: MaybeRefOrGetter<string>
  /** Active project whose knowledge tree is loaded; defaults to `projectId`. */
  treeProjectId?: MaybeRefOrGetter<string>
  /** Current document path from the URL (`''` when no knowledge file is selected). */
  path: MaybeRefOrGetter<string>
  /** Route name/key; navigation re-evaluates the tree surface. */
  routeKey?: MaybeRefOrGetter<string>
  /** True while the current route is the project knowledge/docs route. */
  isKnowledgeRoute: MaybeRefOrGetter<boolean>
  /** True while the current route shows the knowledge surface (tree should load). */
  showsKnowledgeSurface: MaybeRefOrGetter<boolean>
}

/**
 * Document session deep module (C5): the single owner of the project knowledge
 * document lifecycle.
 *
 * It loads the knowledge tree, current markdown/raw file and current board,
 * switches/reset state when the URL path (`path`) changes, saves markdown via
 * `updateKnowledgeFile` and board edits via `editBoard`, tracks load/save
 * errors, and reacts to SSE `knowledge.updated` / `board.updated` events
 * (including own-save echo suppression, coalesced reloads, and never
 * overwriting an unsaved markdown draft).
 *
 * The URL still drives `projectId`/`path`; this module only syncs to them.
 * `DocsPanel`/`BoardView` stay presentational and keep local editing UI state.
 */
export function useProjectDocument(options: ProjectDocumentOptions) {
  const events = useEventsStore()
  const ui = useUiStore()

  const projectId = computed(() => toValue(options.projectId))
  const treeProjectId = computed(() => toValue(options.treeProjectId) || projectId.value)
  const path = computed(() => toValue(options.path))
  const routeKey = computed(() => toValue(options.routeKey) ?? '')
  const isKnowledgeRoute = computed(() => toValue(options.isKnowledgeRoute))
  const showsKnowledgeSurface = computed(() => toValue(options.showsKnowledgeSurface))

  /* --------------------------- loaded document --------------------------- */

  // Knowledge tree.
  const knowledgeFiles = ref<KnowledgeFile[]>([])
  const knowledgeLoading = ref(false)
  const knowledgeError = ref('')
  let knowledgeSeq = 0

  // Current markdown/raw file.
  const fileContent = ref<KnowledgeFileContent | null>(null)
  const fileLoaded = ref(false)
  const fileLoading = ref(false)
  const fileError = ref('')
  const fileNotFound = ref(false)
  let fileSeq = 0

  // Current board.
  const board = ref<BoardReadResult | null>(null)
  const boardLoading = ref(false)
  const boardError = ref('')
  const boardNotFound = ref(false)
  let boardSeq = 0

  // Markdown edit session (one document at a time; reset on path change).
  const editing = ref(false)
  const draft = ref('')
  const saving = ref(false)
  const saveError = ref('')
  const externalUpdatePending = ref(false)
  const dirty = computed(() => editing.value && draft.value !== (fileContent.value?.content ?? ''))

  // Live highlight ids for the board after an external SSE update.
  const boardHighlightIds = ref<string[]>([])
  // Board save feedback for the docs header (feedback 218): idle → saving → saved | error.
  const boardSaveState = ref<'idle' | 'saving' | 'saved' | 'error'>('idle')
  const boardSaveError = ref('')
  let lastSelfEcho: { ids: string[]; revs: Record<string, number>; expires: number } | null = null

  let disposed = false
  if (getCurrentScope()) {
    onScopeDispose(() => {
      disposed = true
    })
  }

  /* ------------------------------- loading -------------------------------- */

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

  async function loadKnowledge(pid = treeProjectId.value): Promise<void> {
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

  async function loadFile(pid = projectId.value, filePath = path.value): Promise<void> {
    if (!pid || !filePath) {
      resetFile()
      return
    }
    const seq = ++fileSeq
    // A background refresh of the open file keeps its current content on
    // screen (no skeleton, no scroll jump); a new path starts from scratch.
    const keepExisting = Boolean(fileContent.value && fileContent.value.path === filePath)
    if (!keepExisting) {
      fileContent.value = null
      fileLoaded.value = false
    }
    fileLoading.value = true
    fileError.value = ''
    fileNotFound.value = false
    try {
      const file = await getKnowledgeFile(pid, filePath)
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

  async function loadBoard(pid = projectId.value, boardPath = path.value): Promise<void> {
    if (!pid || !boardPath || !isBoardDocPath(boardPath)) {
      resetBoard()
      return
    }
    const seq = ++boardSeq
    boardLoading.value = true
    boardError.value = ''
    boardNotFound.value = false
    try {
      const result = await getBoard(pid, boardPath)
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

  /* -------------------------------- editing ------------------------------- */

  function resetEditorState(): void {
    editing.value = false
    draft.value = ''
    saving.value = false
    saveError.value = ''
    externalUpdatePending.value = false
    boardSaveState.value = 'idle'
    boardSaveError.value = ''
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

  function startEdit(): void {
    if (
      projectDocKind(path.value) !== 'markdown' ||
      fileLoading.value ||
      fileError.value ||
      saving.value
    ) {
      return
    }
    draft.value = fileContent.value?.content ?? ''
    editing.value = true
    saveError.value = ''
  }

  function cancelEdit(): void {
    if (saving.value) return
    const pending = externalUpdatePending.value
    editing.value = false
    draft.value = ''
    saveError.value = ''
    externalUpdatePending.value = false
    if (pending) {
      void reloadFile()
      void reloadKnowledge()
    }
  }

  async function saveDoc(): Promise<void> {
    if (projectDocKind(path.value) !== 'markdown' || saving.value) return
    const pid = projectId.value
    const filePath = path.value
    saving.value = true
    saveError.value = ''
    try {
      const result = await updateKnowledgeFile(pid, filePath, draft.value)
      applyKnowledgeFileSaved(result)
      draft.value = result.content
      editing.value = false
      externalUpdatePending.value = false
      ui.toast('文档已保存')
      void reloadKnowledge()
    } catch (cause) {
      saveError.value = errorMessage(cause)
      ui.toast(`保存失败：${saveError.value}`, 'error')
    } finally {
      saving.value = false
    }
  }

  /**
   * Board edits: reload the board before resolving so the editor sees the
   * server projection; CONFLICT reloads the list too (draft stays in
   * BoardView). Own SSE echoes that match the returned changed nodes are
   * skipped so a save neither reloads twice nor re-triggers highlight state.
   */
  async function runBoardOps(ops: BoardOp[]): Promise<BoardEditResult> {
    const pid = projectId.value
    const boardPath = path.value
    boardSaveState.value = 'saving'
    boardSaveError.value = ''
    try {
      const result = await editBoard(pid, boardPath, ops)
      lastSelfEcho = {
        ids: result.changed.map((node) => node.id).sort(),
        revs: Object.fromEntries(result.changed.map((node) => [node.id, node.rev])),
        expires: Date.now() + 2000,
      }
      try {
        await reloadBoard()
      } catch {
        // Reload errors are shown by the board's own error state.
      }
      boardSaveState.value = 'saved'
      return result
    } catch (cause) {
      boardSaveState.value = 'error'
      boardSaveError.value = errorMessage(cause)
      if (boardConflictActual(cause)) {
        try {
          await reloadBoard()
        } catch {
          // Keep the original CONFLICT error (details.actual) for BoardView.
        }
      }
      throw cause
    }
  }

  function isSelfEcho(event: BoardActivityEvent): boolean {
    const guard = lastSelfEcho
    if (!guard || Date.now() > guard.expires) return false
    const ids = [...event.changedIds].sort()
    if (ids.length !== guard.ids.length || ids.some((id, index) => id !== guard.ids[index])) {
      return false
    }
    if (event.changed.length) {
      return event.changed.every((node) => guard.revs[node.id] === node.rev)
    }
    return true
  }

  /* ------------------------------ coalescing ------------------------------ */

  interface CoalescedRunner {
    trigger: () => void
  }

  function coalesced(run: () => void | Promise<void>): CoalescedRunner {
    let scheduled = false
    let running = false
    let pending = false
    const kick = (): void => {
      if (disposed) return
      if (scheduled) return
      scheduled = true
      void Promise.resolve().then(async () => {
        scheduled = false
        if (disposed) return
        running = true
        try {
          await run()
        } catch {
          // Loaders store/report their own errors.
        } finally {
          running = false
          if (pending && !disposed) {
            pending = false
            kick()
          }
        }
      })
    }
    return {
      trigger: () => {
        if (disposed) return
        if (running) {
          pending = true
          return
        }
        kick()
      },
    }
  }

  const scheduleTreeReload = coalesced(() => reloadKnowledge())
  const scheduleFileReload = coalesced(() => reloadFile())
  const scheduleBoardReload = coalesced(() => reloadBoard())

  /* ------------------------------- routing -------------------------------- */

  // Knowledge tree: load whenever the active project or route surface changes;
  // a new project clears the previous tree (and any in-flight load).
  watch(
    () => [treeProjectId.value, routeKey.value] as const,
    ([pid], previous) => {
      const previousPid = previous?.[0] ?? ''
      if (pid !== previousPid) {
        knowledgeSeq += 1
        knowledgeFiles.value = []
        knowledgeError.value = ''
        knowledgeLoading.value = false
      }
      if (!pid) return
      if (showsKnowledgeSurface.value) void loadKnowledge(pid)
    },
    { immediate: true },
  )

  // Current document: URL path/project are the source of truth. Leaving the
  // knowledge route (or selecting no file) resets both file and board state.
  watch(
    () => [routeKey.value, projectId.value, path.value] as const,
    ([, pid, filePath]) => {
      if (!isKnowledgeRoute.value || !pid || !filePath) {
        resetFile()
        return
      }
      resetFile()
      if (isBoardDocPath(filePath)) {
        void loadBoard(pid, filePath)
        return
      }
      void loadFile(pid, filePath)
    },
    { immediate: true },
  )

  // Switching file/project while the panel stays mounted resets the editor.
  watch(
    () => [projectId.value, path.value] as const,
    () => {
      resetEditorState()
    },
  )

  // SSE reconnect catch-up: reload the tree and current document.
  watch(
    () => events.resyncEpoch,
    (epoch) => {
      if (!epoch) return
      const pid = treeProjectId.value
      if (!pid) return
      if (showsKnowledgeSurface.value) void loadKnowledge(pid)
      if (isKnowledgeRoute.value && path.value) {
        if (isBoardDocPath(path.value)) void loadBoard(pid, path.value)
        else void loadFile(pid, path.value)
      }
    },
  )

  /* --------------------------------- SSE ---------------------------------- */

  /** Whether the document panel is mounted (selected file on the docs route). */
  function docPanelMounted(): boolean {
    const pid = projectId.value
    const filePath = path.value
    if (!isKnowledgeRoute.value || !pid || !filePath) return false
    return !(isBoardDocPath(filePath) ? boardNotFound.value : fileNotFound.value)
  }

  watch(
    () => events.boardActivity,
    (event) => {
      if (!event || !docPanelMounted()) return
      if (!isBoardDocPath(path.value)) return
      if (event.projectId !== projectId.value || event.path !== path.value) return
      if (isSelfEcho(event)) {
        lastSelfEcho = null
        return
      }
      boardHighlightIds.value = [...event.changedIds]
      scheduleBoardReload.trigger()
    },
  )

  watch(
    () => events.knowledgeActivity,
    (event) => {
      if (!event || !docPanelMounted()) return
      if (event.projectId !== projectId.value) return
      // Tree metadata (files/sizes) refreshes for the current project only.
      scheduleTreeReload.trigger()
      if (event.path !== path.value || projectDocKind(path.value) !== 'markdown') return
      if (editing.value) {
        // Never overwrite an unsaved draft; tell the user on next edit update.
        externalUpdatePending.value = true
        return
      }
      scheduleFileReload.trigger()
    },
  )

  return {
    // identity (URL remains the source of truth)
    projectId,
    path,
    // tree
    knowledgeFiles,
    knowledgeLoading,
    knowledgeError,
    // current file
    fileContent,
    fileLoaded,
    fileLoading,
    fileError,
    fileNotFound,
    // current board
    board,
    boardLoading,
    boardError,
    boardNotFound,
    // markdown editor session
    editing,
    draft,
    saving,
    saveError,
    externalUpdatePending,
    dirty,
    // board live highlight
    boardHighlightIds,
    // board save status (feedback 218)
    boardSaveState,
    boardSaveError,
    // actions
    reloadKnowledge,
    reloadFile,
    reloadBoard,
    startEdit,
    cancelEdit,
    saveDoc,
    runBoardOps,
  }
}

export type ProjectDocumentSession = ReturnType<typeof useProjectDocument>
