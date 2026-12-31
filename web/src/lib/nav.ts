import { routePath, type NavSection } from './routeTable'

export interface NavItemDefinition {
  id: NavSection
  label: string
  icon: string
  /** Plain vue-router path. */
  path: string
}

/** Primary navigation used by the desktop sidebar. */
export const navItems: NavItemDefinition[] = [
  { id: 'dashboard', label: 'Dashboard', icon: 'dashboard', path: routePath({ name: 'dashboard' }) },
  { id: 'projects', label: '项目', icon: 'projects', path: routePath({ name: 'projects' }) },
  { id: 'leaders', label: '房间', icon: 'leader', path: routePath({ name: 'leaders' }) },
  { id: 'settings', label: '设置', icon: 'settings', path: routePath({ name: 'settings' }) },
]
