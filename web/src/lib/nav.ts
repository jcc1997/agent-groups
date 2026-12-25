import type { NavSection } from '../router'

export interface NavItemDefinition {
  id: NavSection
  label: string
  icon: string
  /** Plain vue-router path. */
  path: string
}

/** Primary navigation shared by the desktop sidebar and the mobile tabbar. */
export const navItems: NavItemDefinition[] = [
  { id: 'projects', label: '项目', icon: 'projects', path: '/projects' },
  { id: 'leaders', label: '房间', icon: 'leader', path: '/rooms' },
  { id: 'settings', label: '设置', icon: 'settings', path: '/settings' },
]
