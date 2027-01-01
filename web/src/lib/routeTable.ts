import type { Route } from '../types'
import { formatIssueRef } from './linkCards'

/**
 * Single route descriptor table (C6).
 *
 * Every piece of knowledge about a view route lives here, keyed by route
 * name: vue-router path pattern, URL building (with parameter encoding),
 * resolved-location parsing, desktop shell metadata (section/view/depth/
 * title/back), the page shell that renders it, category predicates for
 * pages, page-context labels, project top-locator copy and the legacy
 * unnamed-path label fallback.
 *
 * `routes[]`, `routePath`, `routeMeta`, `viewRouteFromRouter`,
 * `RouteContent` dispatch, `pageContext` labels and page category checks are
 * all derived from this table; pages ask semantic predicates instead of
 * comparing route name strings.
 */

export type NavSection = 'dashboard' | 'leaders' | 'projects' | 'settings'
export type RouteView = 'root' | 'detail'
export type RouteName = Route['name']
export type RouteOf<Name extends RouteName> = Extract<Route, { name: Name }>
export type ProjectDetailRoute = Extract<Route, { projectId: string }>
export type LeaderDetailRoute = RouteOf<'leader' | 'leader-config'>

/** Which page container renders the route (`RouteContent.vue`). */
export type PageShell = 'dashboard' | 'leaders' | 'projects' | 'settings' | 'not-found'

export interface RouteMeta {
  section: NavSection
  view: RouteView
  depth: number
  title: string
  /** Plain vue-router path (NOT a hash path). */
  backPath?: string
  backLabel?: string
}

/** Resolved back control for a route (single source of truth for project pages). */
export interface RouteBackTarget {
  /** Destination noun shown under the back arrow (`项目` / `项目列表`). */
  label: string
  /** Verb phrase used for `aria-label` / `title` (`返回项目`). */
  ariaLabel: string
  /** Deterministic parent route (never `history.back()`). */
  to: string
}

export interface PageContextRouteLike {
  name?: string | symbol | null
  path?: string
  fullPath?: string
  params?: Record<string, string | string[] | undefined>
}

export interface PageLabelSources {
  issueTitle?: (projectId: string, issueId: string) => string | undefined
  projectName?: (projectId: string) => string | undefined
  roomTitle?: (roomId: string) => string | undefined
  agentName?: (agentId: string) => string | undefined
  docTitle?: (path: string) => string | undefined
}

/** Params in the shape vue-router uses (`:id`, `:room`, `:path`, ...). */
export type RouteParams = Record<string, string | string[]>

/** Minimal resolved-location shape consumed by `viewRouteFromRouter`. */
export interface RouteLocationInput {
  name?: string | symbol | null
  params: Record<string, string | string[] | undefined>
  query?: Record<string, unknown>
  hash?: string
}

type ProjectSurface = 'root' | 'overview' | 'settings' | 'playbook' | 'knowledge' | 'issue'
type LeaderSurface = 'index' | 'room' | 'config'

export interface ProjectLocatorInput {
  projectName?: string
  issueTitle?: string
  issueNumber?: number
  issueNotFound?: boolean
}

export interface ViewRouteDescriptor<Name extends RouteName> {
  readonly name: Name
  /** vue-router path pattern (also the source for the unnamed-path label regex). */
  readonly pattern: string
  readonly shell: PageShell
  readonly section: NavSection
  readonly view: RouteView
  readonly depth: number
  readonly title: string
  readonly back?: {
    /** Destination noun shown under the back arrow. */
    readonly label: string
    /** Verb phrase for aria-label/title; defaults to `返回` + label. */
    readonly ariaLabel?: string
    path(route: RouteOf<Name>): string
  }
  /** Project-shell surface; routes with a projectId have a non-root surface. */
  readonly projectSurface?: ProjectSurface
  /** Leader-shell surface (`/rooms`, `/rooms/:room`, `/agents/:agent`). */
  readonly leaderSurface?: LeaderSurface
  /** Include this route's pattern in the legacy unnamed-path label fallback. */
  readonly pathLabelFallback?: boolean
  /** Build the plain URL (path + inline query when part of the route). */
  build(route: RouteOf<Name>): string
  /** Map a resolved vue-router location to the view `Route` variant. */
  parse(location: RouteLocationInput): RouteOf<Name>
  /** Lenient decoded-segment recognition for historical/message URLs. */
  matchUrlPath?(segments: string[]): RouteParams | null
  /** Readable page-context label (pageContext.ts). */
  label(route: PageContextRouteLike, sources: PageLabelSources): string
  /** Top locator title inside the project shell. */
  projectLocator?(input: ProjectLocatorInput): string
}

/** `/setup` is a real router view outside `RouteContent` and the `Route` union. */
export const SETUP_ROUTE = {
  name: 'setup',
  path: '/setup',
  title: '初始化',
} as const

export function isSetupRouteName(name: unknown): boolean {
  return name === SETUP_ROUTE.name
}

/* -------------------------------------------------------------------------- */
/* URL builders and page-context label helpers                                 */
/* -------------------------------------------------------------------------- */

function encodePart(value: string): string {
  return encodeURIComponent(value)
}

function projectBasePath(projectId: string): string {
  return `/projects/${encodePart(projectId)}`
}

function projectIssuesPath(projectId: string): string {
  return `${projectBasePath(projectId)}/issues`
}

function roomPath(roomId: string): string {
  return `/rooms/${encodePart(roomId)}`
}

function agentPath(leaderId: string): string {
  return `/agents/${encodePart(leaderId)}`
}

function decodePart(value: string): string {
  try {
    return decodeURIComponent(value)
  } catch {
    return value
  }
}

function paramValue(route: PageContextRouteLike, ...keys: string[]): string {
  for (const key of keys) {
    const raw = route.params?.[key]
    if (Array.isArray(raw)) {
      const joined = raw.filter(Boolean).map(decodePart).join('/')
      if (joined) return joined
    } else if (typeof raw === 'string' && raw) {
      return raw
    }
  }
  return ''
}

function pathOfRoute(route: PageContextRouteLike): string {
  if (route.path) return route.path
  const full = route.fullPath ?? ''
  return full.split(/[?#]/)[0] || '/'
}

function fallbackPathLabel(path: string): string {
  const rawPath = (path || '').split(/[?#]/)[0] || ''
  const segments = rawPath.split('/').filter(Boolean).map(decodePart)
  const last = segments.at(-1)?.trim()
  return last || '页面'
}

function projectIssuePageLabel(route: PageContextRouteLike, sources: PageLabelSources): string {
  const projectId = paramValue(route, 'id', 'projectId')
  const issueId = paramValue(route, 'issueId', 'issue')
  if (!issueId) return fallbackPathLabel(pathOfRoute(route))
  const ref = formatIssueRef(issueId)
  const title = sources.issueTitle?.(projectId, issueId)?.trim()
  if (!title) return ref
  return title.startsWith(ref) ? title : `${ref} ${title}`
}

function projectLocatorName(input: ProjectLocatorInput): string {
  return (input.projectName ?? '').trim() || '项目'
}

function docsPath(path: unknown): string {
  if (Array.isArray(path)) return path.map(String).join('/')
  return typeof path === 'string' ? path : ''
}

function threadQueryValue(query?: Record<string, unknown>): string | undefined {
  const raw = query?.thread
  const value = Array.isArray(raw) ? raw[0] : raw
  return typeof value === 'string' && value ? value : undefined
}

function isProjectSegment(segments: string[]): boolean {
  return segments[0] === 'projects' && Boolean(segments[1])
}

/* -------------------------------------------------------------------------- */
/* Route descriptor table                                                      */
/* -------------------------------------------------------------------------- */

type RouteDescriptorTable = { [Name in RouteName]: ViewRouteDescriptor<Name> }

// Order is significant: more specific patterns come before the catch-all and
// before the lenient project/leader prefixes used by the page-context URL
// matcher. `routes[]` is generated in the same order.
const routeTable: RouteDescriptorTable = {
  dashboard: {
    name: 'dashboard',
    pattern: '/dashboard',
    shell: 'dashboard',
    section: 'dashboard',
    view: 'root',
    depth: 0,
    title: 'Dashboard',
    pathLabelFallback: true,
    build: () => '/dashboard',
    parse: () => ({ name: 'dashboard' }),
    matchUrlPath: (segments) => (segments[0] === 'dashboard' ? {} : null),
    label: () => 'Dashboard',
  },

  'project-issue': {
    name: 'project-issue',
    pattern: '/projects/:id/issues/:issueId',
    shell: 'projects',
    section: 'projects',
    view: 'detail',
    depth: 2,
    title: 'issue',
    back: { label: '项目', ariaLabel: '返回项目', path: (route) => projectIssuesPath(route.projectId) },
    projectSurface: 'issue',
    pathLabelFallback: true,
    build: (route) => `${projectIssuesPath(route.projectId)}/${encodePart(route.issueId)}`,
    parse: (location) => ({
      name: 'project-issue',
      projectId: String(location.params.id),
      issueId: String(location.params.issueId),
    }),
    matchUrlPath: (segments) =>
      isProjectSegment(segments) && segments[2] === 'issues' && segments[3]
        ? { id: segments[1]!, issueId: segments[3] }
        : null,
    label: (route, sources) => projectIssuePageLabel(route, sources),
    projectLocator: (input) => {
      const title = (input.issueTitle ?? '').trim() || (input.issueNotFound ? 'issue 不存在' : 'issue')
      // #N is part of the issue identity; it is only known once the issue loads.
      const leaf = typeof input.issueNumber === 'number' ? `#${input.issueNumber} ${title}` : title
      return `${projectLocatorName(input)} - ${leaf}`
    },
  },

  'project-playbook': {
    name: 'project-playbook',
    pattern: '/projects/:id/playbook',
    shell: 'projects',
    section: 'projects',
    view: 'detail',
    depth: 2,
    title: 'Playbook',
    back: { label: '项目', ariaLabel: '返回项目', path: (route) => projectIssuesPath(route.projectId) },
    projectSurface: 'playbook',
    pathLabelFallback: true,
    build: (route) => `${projectBasePath(route.projectId)}/playbook`,
    parse: (location) => ({
      name: 'project-playbook',
      projectId: String(location.params.id),
    }),
    matchUrlPath: (segments) =>
      isProjectSegment(segments) && segments[2] === 'playbook' ? { id: segments[1]! } : null,
    label: () => 'Playbook',
    projectLocator: (input) => `${projectLocatorName(input)} - Playbook`,
  },

  'project-knowledge': {
    name: 'project-knowledge',
    pattern: '/projects/:id/docs/:path*',
    shell: 'projects',
    section: 'projects',
    view: 'detail',
    depth: 2,
    title: '知识库',
    back: { label: '项目', ariaLabel: '返回项目', path: (route) => projectIssuesPath(route.projectId) },
    projectSurface: 'knowledge',
    pathLabelFallback: true,
    build: (route) => {
      const base = `${projectBasePath(route.projectId)}/docs`
      if (!route.fileId) return base
      const filePath = route.fileId.split('/').map(encodePart).join('/')
      return `${base}/${filePath}`
    },
    parse: (location) => ({
      name: 'project-knowledge',
      projectId: String(location.params.id),
      fileId: docsPath(location.params.path),
    }),
    matchUrlPath: (segments) =>
      isProjectSegment(segments) && segments[2] === 'docs'
        ? { id: segments[1]!, path: segments.slice(3) }
        : null,
    label: () => '文档',
    projectLocator: (input) => `${projectLocatorName(input)} - 文档`,
  },

  'project-settings': {
    name: 'project-settings',
    pattern: '/projects/:id/settings',
    shell: 'projects',
    section: 'projects',
    view: 'detail',
    depth: 2,
    title: '项目设置',
    back: { label: '项目', ariaLabel: '返回项目', path: (route) => projectIssuesPath(route.projectId) },
    projectSurface: 'settings',
    // The legacy unnamed-path label fallback never recognized project settings.
    pathLabelFallback: false,
    build: (route) => `${projectBasePath(route.projectId)}/settings`,
    parse: (location) => ({
      name: 'project-settings',
      projectId: String(location.params.id),
    }),
    matchUrlPath: (segments) =>
      isProjectSegment(segments) && segments[2] === 'settings' ? { id: segments[1]! } : null,
    label: () => '项目设置',
    projectLocator: (input) => `${projectLocatorName(input)} - 项目设置`,
  },

  project: {
    name: 'project',
    pattern: '/projects/:id/issues',
    shell: 'projects',
    section: 'projects',
    view: 'detail',
    depth: 1,
    title: '项目',
    back: { label: '项目列表', ariaLabel: '返回项目列表', path: () => routePath({ name: 'projects' }) },
    projectSurface: 'overview',
    pathLabelFallback: true,
    build: (route) => projectIssuesPath(route.projectId),
    parse: (location) => ({ name: 'project', projectId: String(location.params.id) }),
    matchUrlPath: (segments) => (isProjectSegment(segments) ? { id: segments[1]! } : null),
    label: (route, sources) =>
      sources.projectName?.(paramValue(route, 'id', 'projectId'))?.trim() || '项目',
    projectLocator: (input) => projectLocatorName(input),
  },

  projects: {
    name: 'projects',
    pattern: '/projects',
    shell: 'projects',
    section: 'projects',
    view: 'root',
    depth: 0,
    title: '项目',
    projectSurface: 'root',
    pathLabelFallback: true,
    build: () => '/projects',
    parse: () => ({ name: 'projects' }),
    matchUrlPath: (segments) => (segments[0] === 'projects' ? {} : null),
    label: () => '项目',
    projectLocator: () => '项目',
  },

  settings: {
    name: 'settings',
    pattern: '/settings/:section?',
    shell: 'settings',
    section: 'settings',
    view: 'root',
    depth: 0,
    title: '设置',
    pathLabelFallback: true,
    build: (route) => `/settings${route.section ? `/${route.section}` : ''}`,
    parse: (location) => {
      const section =
        typeof location.params.section === 'string' && location.params.section
          ? location.params.section
          : undefined
      return { name: 'settings', section }
    },
    matchUrlPath: (segments) => {
      if (segments[0] !== 'settings') return null
      const params: RouteParams = {}
      if (segments[1]) params.section = segments[1]
      return params
    },
    label: () => '设置',
  },

  leader: {
    name: 'leader',
    pattern: '/rooms/:room',
    shell: 'leaders',
    section: 'leaders',
    view: 'detail',
    depth: 1,
    title: '房间',
    back: { label: '房间', path: () => routePath({ name: 'leaders' }) },
    leaderSurface: 'room',
    pathLabelFallback: true,
    build: (route) => {
      const base = roomPath(route.leaderId)
      return route.thread ? `${base}?thread=${encodePart(route.thread)}` : base
    },
    parse: (location) => {
      const thread = threadQueryValue(location.query)
      const hash =
        typeof location.hash === 'string' && location.hash ? location.hash : undefined
      return {
        name: 'leader',
        leaderId: String(location.params.room),
        room: 'direct',
        ...(thread ? { thread } : {}),
        ...(hash ? { hash } : {}),
      }
    },
    matchUrlPath: (segments) =>
      segments[0] === 'rooms' && segments[1] ? { room: segments[1] } : null,
    label: (route, sources) => {
      const roomId = paramValue(route, 'room', 'roomId', 'leaderId')
      return sources.roomTitle?.(roomId)?.trim() || '房间'
    },
  },

  leaders: {
    name: 'leaders',
    pattern: '/rooms',
    shell: 'leaders',
    section: 'leaders',
    view: 'root',
    depth: 0,
    title: '房间',
    leaderSurface: 'index',
    pathLabelFallback: true,
    build: () => '/rooms',
    parse: () => ({ name: 'leaders' }),
    matchUrlPath: (segments) => (segments[0] === 'rooms' ? {} : null),
    label: () => '房间',
  },

  'leader-config': {
    name: 'leader-config',
    pattern: '/agents/:agent',
    shell: 'leaders',
    section: 'leaders',
    view: 'detail',
    depth: 2,
    title: 'Leader 配置',
    back: { label: '房间', path: (route) => roomPath(route.leaderId) },
    leaderSurface: 'config',
    pathLabelFallback: true,
    build: (route) => agentPath(route.leaderId),
    parse: (location) => ({
      name: 'leader-config',
      leaderId: String(location.params.agent),
    }),
    matchUrlPath: (segments) =>
      segments[0] === 'agents' && segments[1] ? { agent: segments[1] } : null,
    label: (route, sources) => {
      const agentId = paramValue(route, 'agent', 'leaderId')
      return sources.agentName?.(agentId)?.trim() || 'Leader 配置'
    },
  },

  'not-found': {
    name: 'not-found',
    pattern: '/:pathMatch(.*)*',
    shell: 'not-found',
    section: 'projects',
    view: 'root',
    depth: 0,
    title: '没有这一页',
    pathLabelFallback: false,
    build: () => '/404',
    parse: () => ({ name: 'not-found' }),
    label: (route) => {
      const notFoundPath = pathOfRoute(route)
      return /^\/(?:404)?$/.test(notFoundPath) ? '没有这一页' : fallbackPathLabel(notFoundPath)
    },
  },
}

/* -------------------------------------------------------------------------- */
/* Table lookups and derived entry points                                      */
/* -------------------------------------------------------------------------- */

export function routeDescriptors(): readonly ViewRouteDescriptor<RouteName>[] {
  return Object.values(routeTable) as unknown as ViewRouteDescriptor<RouteName>[]
}

export function isViewRouteName(name: unknown): name is RouteName {
  return typeof name === 'string' && Object.prototype.hasOwnProperty.call(routeTable, name)
}

export function routeDescriptorByName(
  name: unknown,
): ViewRouteDescriptor<RouteName> | undefined {
  if (!isViewRouteName(name)) return undefined
  return routeTable[name] as unknown as ViewRouteDescriptor<RouteName>
}

function descriptorOf(route: Route): ViewRouteDescriptor<RouteName> {
  return routeTable[route.name] as unknown as ViewRouteDescriptor<RouteName>
}

export function routePath(route: Route): string {
  return descriptorOf(route).build(route)
}

export function routeMeta(route: Route): RouteMeta {
  const descriptor = descriptorOf(route)
  const meta: RouteMeta = {
    section: descriptor.section,
    view: descriptor.view,
    depth: descriptor.depth,
    title: descriptor.title,
  }
  if (descriptor.back) {
    meta.backPath = descriptor.back.path(route)
    meta.backLabel = descriptor.back.label
  }
  return meta
}

/**
 * Back control for a route: one label/aria/target pair derived from the route
 * descriptor table. Project pages (and every other route with `back`) consume
 * this instead of hard-coding `返回项目` in the page template.
 */
export function routeBack(route: Route): RouteBackTarget | undefined {
  const descriptor = descriptorOf(route)
  const back = descriptor.back
  if (!back) return undefined
  return {
    label: back.label,
    ariaLabel: back.ariaLabel ?? `返回${back.label}`,
    to: back.path(route as never),
  }
}

export function viewRouteFromLocation(location: RouteLocationInput): Route {
  const descriptor = routeDescriptorByName(location.name)
  return descriptor ? descriptor.parse(location) : { name: 'not-found' }
}

export function isNotFoundRouteName(name: unknown): boolean {
  return routeDescriptorByName(name)?.shell === 'not-found'
}

/* -------------------------------------------------------------------------- */
/* Page shell and category predicates                                          */
/* -------------------------------------------------------------------------- */

export function routeShell(route: Route): PageShell {
  return descriptorOf(route).shell
}

export function isProjectsRootRoute(route: Route): route is RouteOf<'projects'> {
  return descriptorOf(route).projectSurface === 'root'
}

export function isDashboardRoute(route: Route): route is RouteOf<'dashboard'> {
  return descriptorOf(route).shell === 'dashboard'
}

export function isProjectOverviewRoute(route: Route): route is RouteOf<'project'> {
  return descriptorOf(route).projectSurface === 'overview'
}

export function isProjectDetailRoute(route: Route): route is ProjectDetailRoute {
  const surface = descriptorOf(route).projectSurface
  return surface !== undefined && surface !== 'root'
}

export function isProjectIssueRoute(route: Route): route is RouteOf<'project-issue'> {
  return descriptorOf(route).projectSurface === 'issue'
}

export function isProjectPlaybookRoute(route: Route): route is RouteOf<'project-playbook'> {
  return descriptorOf(route).projectSurface === 'playbook'
}

export function isProjectKnowledgeRoute(route: Route): route is RouteOf<'project-knowledge'> {
  return descriptorOf(route).projectSurface === 'knowledge'
}

export function isProjectSettingsRoute(route: Route): route is RouteOf<'project-settings'> {
  return descriptorOf(route).projectSurface === 'settings'
}

export function isRoomsIndexRoute(route: Route): route is RouteOf<'leaders'> {
  return descriptorOf(route).leaderSurface === 'index'
}

export function isRoomRoute(route: Route): route is RouteOf<'leader'> {
  return descriptorOf(route).leaderSurface === 'room'
}

export function isLeaderConfigRoute(route: Route): route is RouteOf<'leader-config'> {
  return descriptorOf(route).leaderSurface === 'config'
}

export function isLeaderDetailRoute(route: Route): route is LeaderDetailRoute {
  const surface = descriptorOf(route).leaderSurface
  return surface === 'room' || surface === 'config'
}

export function isSettingsRoute(route: Route): route is RouteOf<'settings'> {
  return descriptorOf(route).shell === 'settings'
}

export function isNotFoundRoute(route: Route): route is RouteOf<'not-found'> {
  return descriptorOf(route).shell === 'not-found'
}

/* -------------------------------------------------------------------------- */
/* Page-context labels (named routes + legacy unnamed path fallback)           */
/* -------------------------------------------------------------------------- */

interface CompiledPathPattern {
  regex: RegExp
  params: Array<{ name: string; rest: boolean }>
}

const compiledPatterns = new Map<string, CompiledPathPattern>()

function escapeRegExp(value: string): string {
  return value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
}

function compilePathPattern(pattern: string): CompiledPathPattern {
  const parts = pattern.split('/').filter(Boolean)
  let source = '^'
  const params: CompiledPathPattern['params'] = []
  for (const part of parts) {
    if (!part.startsWith(':')) {
      source += `/${escapeRegExp(part)}`
      continue
    }
    let name = part.slice(1)
    const modifier = name.endsWith('*') || name.endsWith('?') ? name.slice(-1) : ''
    if (modifier) name = name.slice(0, -1)
    if (modifier) {
      // `:path*` / `:section?`: optional remainder (matches old label regexes).
      source += '(?:/(.*))?'
      params.push({ name, rest: true })
    } else {
      source += '/([^/]+)'
      params.push({ name, rest: false })
    }
  }
  source += '/?$'
  return { regex: new RegExp(source), params }
}

function matchCompiledPath(
  descriptor: ViewRouteDescriptor<RouteName>,
  path: string,
): RouteParams | null {
  let compiled = compiledPatterns.get(descriptor.name)
  if (!compiled) {
    compiled = compilePathPattern(descriptor.pattern)
    compiledPatterns.set(descriptor.name, compiled)
  }
  const match = compiled.regex.exec(path)
  if (!match) return null
  const params: RouteParams = {}
  compiled.params.forEach((param, index) => {
    const raw = match[index + 1]
    if (raw === undefined) return
    params[param.name] = param.rest
      ? raw.split('/').filter(Boolean).map(decodePart)
      : decodePart(raw)
  })
  return params
}

function unnamedPathLabel(path: string, sources: PageLabelSources): string {
  for (const descriptor of routeDescriptors()) {
    if (!descriptor.pathLabelFallback) continue
    const params = matchCompiledPath(descriptor, path)
    if (!params) continue
    return descriptor.label(
      { name: descriptor.name, path, fullPath: path, params },
      sources,
    )
  }
  return fallbackPathLabel(path)
}

/** Readable page-context label for a named or unnamed route-like object. */
export function viewRouteLabel(
  route: PageContextRouteLike,
  sources: PageLabelSources = {},
): string {
  const name = typeof route.name === 'string' ? route.name : ''
  if (isSetupRouteName(name)) return SETUP_ROUTE.title
  const descriptor = routeDescriptorByName(name)
  if (descriptor) return descriptor.label(route, sources)
  return unnamedPathLabel(pathOfRoute(route), sources)
}

/** Classify a decoded URL path for historical/message links (page context). */
export function matchRouteUrlPath(
  segments: string[],
): { name: RouteName; params: RouteParams } | null {
  for (const descriptor of routeDescriptors()) {
    if (!descriptor.matchUrlPath) continue
    const params = descriptor.matchUrlPath(segments)
    if (params) return { name: descriptor.name, params }
  }
  return null
}

/** Top locator title lookup for the project shell (undefined when not a project route). */
export function projectLocatorTitleForRoute(
  routeName: string,
  input: ProjectLocatorInput,
): string | undefined {
  return routeDescriptorByName(routeName)?.projectLocator?.(input)
}
