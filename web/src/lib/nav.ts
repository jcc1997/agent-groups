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
  { id: 'leaders', label: 'Leader', icon: 'leader', path: '/leaders' },
  { id: 'acceptances', label: '待验收', icon: 'acceptance', path: '/acceptances' },
  { id: 'meetings', label: '会议', icon: 'meetings', path: '/meetings' },
  { id: 'projects', label: '项目', icon: 'projects', path: '/projects' },
  { id: 'settings', label: '设置', icon: 'settings', path: '/settings' },
]
