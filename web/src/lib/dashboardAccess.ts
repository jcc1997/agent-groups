import { ref } from 'vue'

/**
 * Dashboard visibility is Boss/CoS only. The browser UI is the Boss surface,
 * so an unknown/older hub (no viewer identity in `/meta`) stays allowed; when
 * `/meta.viewer` reports another role we hide the entry and bounce `/dashboard`.
 */
export const dashboardAccess = ref(true)

export function canViewDashboardRole(role: string | undefined): boolean {
  const normalized = (role ?? '').trim().toLowerCase()
  if (!normalized) return true
  return normalized === 'boss' || normalized === 'cos'
}

export function defaultHomePath(): '/dashboard' | '/rooms' {
  return dashboardAccess.value ? '/dashboard' : '/rooms'
}

export function setDashboardAccess(allowed: boolean): void {
  dashboardAccess.value = allowed
}
