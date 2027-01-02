import type { Route } from '../types'
import {
  isProjectIssueRoute,
  isProjectKnowledgeRoute,
  isProjectOverviewRoute,
  isProjectPlaybookRoute,
  isProjectSettingsRoute,
  isProjectsRootRoute,
  projectLocatorTitleForRoute,
  routeBack,
} from './routeTable'

/**
 * The project-area page header as data (see docs/ui/page-header.md).
 *
 * `DesktopProjectPage` owns one persistent `<ProjectHeader>` and hands it a
 * model derived here from the route descriptor table + loaded data. Route
 * switches only change this data; the header DOM is never rebuilt and its
 * geometry (height, back column, title origin) does not depend on the data.
 */

export type ProjectHeaderSurface = 'root' | 'overview' | 'issue' | 'playbook' | 'knowledge' | 'settings'

export interface ProjectHeaderBack {
  /** Destination noun under the back arrow (`项目` / `项目列表`). */
  label: string
  /** Verb phrase for aria-label/title (`返回项目`). */
  ariaLabel: string
  /** Deterministic parent route. */
  to: string
  /** Existing test hook for the back button on this surface. */
  testId: 'project-back' | 'project-back-to-list'
}

export interface ProjectHeaderTitle {
  /** Full title text (also the tooltip). */
  text: string
  /** `data-testid` on the h1 (`projects-title` / `project-title` / `project-locator`). */
  testId: string
  /** Optional entity prefix (`记账本 - `) split from the leaf so the leaf can carry its own test id. */
  prefix?: string
  /** Entity leaf (`#3 实现 issue 详情页`) with its own test id. */
  leaf?: string
  leafTestId?: string
}

export interface ProjectHeaderModel {
  surface: ProjectHeaderSurface
  /** Data for this surface is still loading: keep the same boxes, skip placeholder copy. */
  loading: boolean
  title: ProjectHeaderTitle
  /**
   * Subtitle line. Always rendered (the slot keeps its height even when empty)
   * so the header height never depends on whether a project has a description.
   */
  subtitle: string
  /** Full text for the subtitle tooltip (the line itself is single-line ellipsis). */
  subtitleTitle?: string
  archived: boolean
  back?: ProjectHeaderBack
  actions: {
    /** The project settings menu lives in the header actions slot. */
    settingsMenu: boolean
  }
}

export interface ProjectHeaderData {
  projectName?: string
  projectDescription?: string
  projectArchived?: boolean
  issueNumber?: number
  issueTitle?: string
  issueNotFound?: boolean
  loading?: boolean
}

export function projectHeaderSurface(route: Route): ProjectHeaderSurface {
  if (isProjectsRootRoute(route)) return 'root'
  if (isProjectOverviewRoute(route)) return 'overview'
  if (isProjectIssueRoute(route)) return 'issue'
  if (isProjectPlaybookRoute(route)) return 'playbook'
  if (isProjectKnowledgeRoute(route)) return 'knowledge'
  if (isProjectSettingsRoute(route)) return 'settings'
  return 'root'
}

function projectNameOf(data: ProjectHeaderData): string {
  return (data.projectName ?? '').trim() || '项目'
}

export function deriveProjectHeader(route: Route, data: ProjectHeaderData = {}): ProjectHeaderModel {
  const surface = projectHeaderSurface(route)
  const projectName = projectNameOf(data)
  const loading = data.loading === true
  const locatorText = projectLocatorTitleForRoute(route.name, {
    projectName,
    issueTitle: data.issueTitle,
    issueNumber: data.issueNumber,
    issueNotFound: data.issueNotFound,
  })

  const title: ProjectHeaderTitle = {
    text: locatorText ?? projectName,
    testId: 'project-locator',
  }
  if (surface === 'root') {
    title.testId = 'projects-title'
  } else if (surface === 'overview') {
    title.testId = 'project-title'
  } else if (surface === 'issue') {
    const prefix = `${projectName} - `
    const leaf = title.text.startsWith(prefix) ? title.text.slice(prefix.length) : title.text
    title.prefix = prefix
    title.leaf = leaf
    title.leafTestId = 'issue-title'
  }

  const description = (data.projectDescription ?? '').trim()
  const subtitle = surface === 'overview' && !loading ? description || '还没有说明' : ''

  const resolvedBack = routeBack(route)
  const back: ProjectHeaderBack | undefined = resolvedBack
    ? {
        label: resolvedBack.label,
        ariaLabel: resolvedBack.ariaLabel,
        to: resolvedBack.to,
        testId: surface === 'overview' ? 'project-back-to-list' : 'project-back',
      }
    : undefined

  return {
    surface,
    loading,
    title,
    subtitle,
    subtitleTitle: subtitle ? description || undefined : undefined,
    archived: surface !== 'root' && data.projectArchived === true,
    back,
    actions: { settingsMenu: surface !== 'root' },
  }
}
