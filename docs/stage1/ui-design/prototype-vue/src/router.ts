import type { BoardViewKind, Route, RoomKind } from './types'

const rooms: RoomKind[] = ['direct', 'acceptance']
const boardViews: BoardViewKind[] = ['board', 'chat']

export type NavSection = 'leaders' | 'meetings' | 'projects' | 'settings'
export type RouteView = 'root' | 'detail'

/**
 * Navigation metadata for the two shells:
 * - desktop keeps the global left nav and a master/detail layout;
 * - mobile only gives the app tabbar to root pages, details are a page stack.
 */
export interface RouteMeta {
  section: NavSection
  view: RouteView
  depth: number
  title: string
  backPath?: string
  backLabel?: string
}

export function parseRoute(hash = location.hash): Route {
  const path = (hash || '#/leaders').replace(/^#\/?/, '')
  const parts = path.split('/').filter(Boolean)
  if (parts[0] === 'leaders') {
    if (parts[1] && parts[2] === 'config') return { name: 'leader-config', leaderId: parts[1] }
    if (parts[1]) {
      const room = (rooms.includes(parts[2] as RoomKind) ? parts[2] : 'direct') as RoomKind
      return { name: 'leader', leaderId: parts[1], room }
    }
    return { name: 'leaders' }
  }
  if (parts[0] === 'secretary') return { name: 'secretary' }
  if (parts[0] === 'meetings') {
    if (parts[1]) {
      const boardView = boardViews.includes(parts[2] as BoardViewKind) ? (parts[2] as BoardViewKind) : 'board'
      return { name: 'meeting', meetingId: parts[1], boardView }
    }
    return { name: 'meetings' }
  }
  if (parts[0] === 'projects') {
    if (parts[1] && parts[2] === 'settings') return { name: 'project-settings', projectId: parts[1] }
    if (parts[1] && parts[2] === 'knowledge' && parts[3]) return { name: 'project-knowledge', projectId: parts[1], fileId: parts[3] }
    if (parts[1] && parts[2] === 'requirement' && parts[3]) return { name: 'project-requirement', projectId: parts[1], requirementId: parts[3] }
    if (parts[1]) return { name: 'project', projectId: parts[1] }
    return { name: 'projects' }
  }
  if (parts[0] === 'settings') return { name: 'settings', section: parts[1] }
  return { name: 'leaders' }
}

export function routePath(route: Route): string {
  switch (route.name) {
    case 'leaders': return '#/leaders'
    case 'leader': return `#/leaders/${route.leaderId}/${route.room}`
    case 'leader-config': return `#/leaders/${route.leaderId}/config`
    case 'secretary': return '#/secretary'
    case 'meetings': return '#/meetings'
    case 'meeting': return route.boardView === 'chat'
      ? `#/meetings/${route.meetingId}/chat`
      : `#/meetings/${route.meetingId}`
    case 'projects': return '#/projects'
    case 'project': return `#/projects/${route.projectId}`
    case 'project-settings': return `#/projects/${route.projectId}/settings`
    case 'project-knowledge': return `#/projects/${route.projectId}/knowledge/${route.fileId}`
    case 'project-requirement': return `#/projects/${route.projectId}/requirement/${route.requirementId}`
    case 'settings': return `#/settings${route.section ? '/' + route.section : ''}`
  }
}

export function navigate(route: Route | string) {
  const path = typeof route === 'string' ? route : routePath(route)
  if (location.hash === path) return
  location.hash = path
}

export function routeMeta(route: Route): RouteMeta {
  switch (route.name) {
    case 'leaders':
      return { section: 'leaders', view: 'root', depth: 0, title: 'Leader' }
    case 'leader':
      return {
        section: 'leaders',
        view: 'detail',
        depth: 1,
        title: 'Leader',
        backPath: '#/leaders',
        backLabel: 'Leader 列表',
      }
    case 'leader-config':
      return {
        section: 'leaders',
        view: 'detail',
        depth: 2,
        title: 'Leader 配置',
        backPath: `#/leaders/${route.leaderId}/direct`,
        backLabel: 'Leader 房间',
      }
    case 'secretary':
      return {
        section: 'leaders',
        view: 'detail',
        depth: 1,
        title: 'Secretary',
        backPath: '#/leaders',
        backLabel: 'Leader 列表',
      }
    case 'meetings':
      return { section: 'meetings', view: 'root', depth: 0, title: '会议' }
    case 'meeting':
      return {
        section: 'meetings',
        view: 'detail',
        depth: 1,
        title: '会议',
        backPath: '#/meetings',
        backLabel: '会议列表',
      }
    case 'projects':
      return { section: 'projects', view: 'root', depth: 0, title: '项目' }
    case 'project':
      return {
        section: 'projects',
        view: 'detail',
        depth: 1,
        title: '项目',
        backPath: '#/projects',
        backLabel: '项目列表',
      }
    case 'project-settings':
      return {
        section: 'projects',
        view: 'detail',
        depth: 2,
        title: '项目设置',
        backPath: `#/projects/${route.projectId}`,
        backLabel: '项目',
      }
    case 'project-knowledge':
      return {
        section: 'projects',
        view: 'detail',
        depth: 2,
        title: '知识库',
        backPath: `#/projects/${route.projectId}`,
        backLabel: '项目',
      }
    case 'project-requirement':
      return {
        section: 'projects',
        view: 'detail',
        depth: 2,
        title: '需求',
        backPath: `#/projects/${route.projectId}`,
        backLabel: '项目',
      }
    case 'settings':
      return { section: 'settings', view: 'root', depth: 0, title: '设置' }
  }
}
