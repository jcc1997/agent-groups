import type { IssueRelatedDoc } from '../api/types'
import { routePath } from './routeTable'

/**
 * #73 issue related-docs pure helpers: doc link target, broken/missing state
 * and display title fallbacks used by the Issue detail section.
 */

/** Knowledge-doc route for one linked path (`/projects/:id/docs/:path`). */
export function issueRelatedDocHref(projectId: string, path: string): string {
  if (!projectId || !path) return ''
  return routePath({ name: 'project-knowledge', projectId, fileId: path })
}

/** True when the Hub flagged the referenced document as deleted/unreadable. */
export function issueRelatedDocIsBroken(doc: Pick<IssueRelatedDoc, 'available' | 'missing'>): boolean {
  return doc.missing === true || doc.available === false
}

/** Display title: Hub title, else the path's base name (never empty). */
export function issueRelatedDocDisplayTitle(doc: Pick<IssueRelatedDoc, 'title' | 'path'>): string {
  const title = (doc.title ?? '').trim()
  if (title) return title
  const base = doc.path.split('/').filter(Boolean).pop() ?? ''
  return base || doc.path
}

/** True when the Hub refused a related-doc write (read-only viewer). */
export function isIssueDocForbidden(error: unknown): boolean {
  if (!error || typeof error !== 'object') return false
  const candidate = error as { code?: unknown; status?: unknown }
  return candidate.code === 'FORBIDDEN' || candidate.status === 403
}
