import { ref } from 'vue'
import { defineStore } from 'pinia'
import router from '../router'
import { postUiCommandResult } from '../api/ui'
import {
  createPageRouter,
  type PageNavigationRecord,
  type PageRouterStatus,
} from '../lib/pageRouter'
import { hasUnsaved } from './unsaved'
import { useViewContextStore } from './viewContext'

/** One CoS-driven page flip shown in CoS Chat ("打开了 …", click → return). */
export interface PageFlipEntry {
  id: string
  commandId: string
  action: 'push' | 'replace'
  beforeUrl: string
  afterUrl: string
  status: PageRouterStatus
  /** ISO timestamp used to place the line in the chat timeline. */
  at: string
}

const MAX_PAGE_FLIPS = 50

/**
 * Singleton page_router executor wired to the app router, current memory
 * viewId and Boss API result callback. `events.ts` forwards `ui.navigate`
 * frames here (never through the global event switch).
 *
 * Successful push/replace navigations also append an in-memory flip record so
 * CoS Chat can show "打开了 …" and bring the Boss back to the previous page.
 * The record is Boss-local UI state only: it is never sent to agents, rooms or
 * the Hub.
 */
export const usePageRouterStore = defineStore('pageRouter', () => {
  const viewContext = useViewContextStore()
  const flips = ref<PageFlipEntry[]>([])
  let flipSeq = 0

  function recordFlip(record: PageNavigationRecord): void {
    if (!record.beforeUrl || !record.afterUrl || record.beforeUrl === record.afterUrl) return
    const entry: PageFlipEntry = {
      id: `flip-${++flipSeq}`,
      commandId: record.commandId,
      action: record.action,
      beforeUrl: record.beforeUrl,
      afterUrl: record.afterUrl,
      status: record.status,
      at: new Date().toISOString(),
    }
    flips.value = [...flips.value.slice(-(MAX_PAGE_FLIPS - 1)), entry]
  }

  function clearFlips(): void {
    flips.value = []
    flipSeq = 0
  }

  const executor = createPageRouter({
    router,
    getViewId: () => viewContext.viewId,
    hasUnsaved,
    reportResult: (commandId, body) => postUiCommandResult(commandId, body),
    onNavigate: recordFlip,
  })

  return {
    flips,
    enqueue: executor.enqueue,
    enqueueCommand: executor.enqueueCommand,
    waitForIdle: executor.waitForIdle,
    pendingCount: executor.pendingCount,
    isProcessing: executor.isProcessing,
    clearFlips,
  }
})
