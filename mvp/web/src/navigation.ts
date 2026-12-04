import { ref } from 'vue'
import type { TodoKind } from './api/types.ts'

// 两个页面用模块级状态 + URL hash 切换，不引入 vue-router。
// 直聊页支持房间深链：#chat?room=<roomId>（待办行点击、刷新后都靠它）。
export type PageKey = 'todos' | 'chat'

export interface RoomIntent {
  id: string
  /** 待办标题等可读标签；只在本次会话内有效，刷新后仅保留 id。 */
  label?: string
  kind?: TodoKind
}

const PAGE_TITLE: Record<PageKey, string> = {
  todos: '待办',
  chat: '直聊',
}

function readHash(): { page: PageKey; room: string | null } {
  if (typeof window === 'undefined') return { page: 'todos', room: null }
  const raw = window.location.hash.replace(/^#\/?/, '')
  const [pathPart, queryPart] = raw.split('?')
  const room = new URLSearchParams(queryPart ?? '').get('room')?.trim() || null
  return { page: pathPart === 'chat' ? 'chat' : 'todos', room }
}

const initial = readHash()
const page = ref<PageKey>(initial.page)
const roomTarget = ref<RoomIntent | null>(initial.room ? { id: initial.room } : null)

/** 深链只带 id；标题等提示从 map 里补回来，避免 hashchange 把 label 冲掉。 */
const roomIntents = new Map<string, RoomIntent>()

function titleFor(next: PageKey): string {
  return `${PAGE_TITLE[next]} · Agent Groups`
}

function setPageTitle(next: PageKey): void {
  if (typeof document === 'undefined') return
  document.title = titleFor(next)
}

function writeHash(hash: string): void {
  if (typeof window === 'undefined') return
  if (window.location.hash !== hash) window.location.hash = hash
}

export function goToPage(next: PageKey): void {
  page.value = next
  roomTarget.value = null
  writeHash(next === 'chat' ? '#chat' : '#todos')
  setPageTitle(next)
}

/** 跳到某个房间页（直聊 / 会议 / 验收都用同一个房间视图）。 */
export function goToRoom(intent: RoomIntent): void {
  const id = intent.id.trim()
  if (!id) return
  const resolved: RoomIntent = { ...intent, id }
  roomIntents.set(id, resolved)
  roomTarget.value = resolved
  page.value = 'chat'
  writeHash(`#chat?room=${encodeURIComponent(id)}`)
  setPageTitle('chat')
}

/** 从房间页回到默认直聊（清掉深链 target）。 */
export function clearRoomTarget(): void {
  roomTarget.value = null
  page.value = 'chat'
  writeHash('#chat')
  setPageTitle('chat')
}

export function syncPageFromHash(): void {
  const parsed = readHash()
  page.value = parsed.page
  roomTarget.value = parsed.room ? roomIntents.get(parsed.room) ?? { id: parsed.room } : null
  setPageTitle(parsed.page)
}

/** 房间加载完成后把房间名写进标签页标题。 */
export function setChatTitle(title: string | null | undefined): void {
  if (typeof document === 'undefined') return
  document.title = title ? `${title} · Agent Groups` : titleFor('chat')
}

export function usePage(): { page: typeof page } {
  return { page }
}

export function useNavigation(): { page: typeof page; roomTarget: typeof roomTarget } {
  return { page, roomTarget }
}
