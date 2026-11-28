import type { Route, RoomKind } from './types'

const rooms: RoomKind[] = ['direct', 'meeting', 'acceptance']

export function parseRoute(hash = location.hash): Route {
  const path = (hash || '#/leaders').replace(/^#\/?/, '')
  const parts = path.split('/').filter(Boolean)
  if (parts[0] === 'leaders') {
    if (parts[1] && parts[2] === 'config') return { name: 'leader-config', leaderId: parts[1] }
    if (parts[1]) return { name: 'leader', leaderId: parts[1], room: (rooms.includes(parts[2] as RoomKind) ? parts[2] : 'direct') as RoomKind }
    return { name: 'leaders' }
  }
  if (parts[0] === 'projects') {
    if (parts[1] && parts[2] === 'settings') return { name: 'project-settings', projectId: parts[1] }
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
    case 'projects': return '#/projects'
    case 'project': return `#/projects/${route.projectId}`
    case 'project-settings': return `#/projects/${route.projectId}/settings`
    case 'settings': return `#/settings${route.section ? '/' + route.section : ''}`
  }
}

export function navigate(route: Route | string) {
  const path = typeof route === 'string' ? route : routePath(route)
  if (location.hash === path) return
  location.hash = path
}
