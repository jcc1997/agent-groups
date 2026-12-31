import { ApiError, api } from './client'
import { asRecord, listOf, pick, pickBool, pickNumber, pickString } from './normalize'
import type { Skill, SkillInput } from './types'

/**
 * Shared skill repository API — skills v2 contract §4 (boss token):
 *
 * - GET    /api/v1/skills?q=&includeDisabled=1 → {skills:[]}
 * - POST   /api/v1/skills {slug,name,description,body,defaultSelected?,enabled?} → {skill}
 * - GET    /api/v1/skills/{id} → {skill}
 * - PATCH  /api/v1/skills/{id} (partial) → {skill}
 * - DELETE /api/v1/skills/{id} → {ok:true}
 *
 */

export function normalizeSkill(payload: unknown): Skill {
  const record = asRecord(payload)
  const id = pickString(record, 'id', 'slug', 'skillId', 'skill_id') ?? ''
  return {
    id,
    slug: pickString(record, 'slug', 'id') ?? id,
    name: pickString(record, 'name', 'title') ?? id,
    description: pickString(record, 'description', 'desc', 'summary') ?? '',
    body: pickString(record, 'body', 'content', 'text') ?? '',
    createdBy: pickString(record, 'createdBy', 'created_by'),
    createdByKind: pickString(record, 'createdByKind', 'created_by_kind'),
    defaultSelected: pickBool(record, 'defaultSelected', 'default_selected') ?? false,
    enabled: pickBool(record, 'enabled') ?? true,
    createdAt: pickString(record, 'createdAt', 'created_at'),
    updatedAt: pickString(record, 'updatedAt', 'updated_at'),
  }
}

function normalizeSkillResponse(payload: unknown): Skill {
  const record = asRecord(payload)
  return normalizeSkill(pick(record, 'skill') ?? record)
}

export interface ListSkillsOptions {
  q?: string
  includeDisabled?: boolean
}

/**
 * One built-in skill's manifest entry (`GET /api/v1/skills/manifest`): the
 * single backend source for built-in titles/descriptions/default roles.
 * The hub returns entries sorted by `order`.
 */
export interface SkillManifestEntry {
  id: string
  title: string
  description: string
  defaultRoles: string[]
  order: number
}

export function normalizeSkillManifest(payload: unknown): SkillManifestEntry[] {
  const entries = listOf(payload, 'skills', 'items', 'list')
  const out: SkillManifestEntry[] = []
  for (const raw of entries) {
    const record = asRecord(raw)
    const id = pickString(record, 'id', 'slug', 'skillId', 'skill_id') ?? ''
    if (!id) continue
    const rolesRaw = record['defaultRoles'] ?? record['default_roles']
    const defaultRoles = Array.isArray(rolesRaw)
      ? rolesRaw
          .map((role) => (typeof role === 'string' ? role.trim().toLowerCase() : ''))
          .filter((role) => Boolean(role))
      : []
    const order = pickNumber(record, 'order') ?? 0
    out.push({
      id,
      title: pickString(record, 'title', 'name') ?? id,
      description: pickString(record, 'description', 'desc', 'summary') ?? '',
      defaultRoles,
      order,
    })
  }
  // The hub already returns entries in `order`; sort defensively (stable).
  return out
    .map((entry, index) => ({ entry, index }))
    .sort((a, b) => a.entry.order - b.entry.order || a.index - b.index)
    .map(({ entry }) => entry)
}

export async function getSkillManifest(): Promise<SkillManifestEntry[]> {
  const data = await api.get<unknown>('/skills/manifest')
  return normalizeSkillManifest(data)
}

export async function listSkills(options: ListSkillsOptions = {}): Promise<Skill[]> {
  const data = await api.get<unknown>('/skills', {
    query: {
      q: options.q,
      includeDisabled: options.includeDisabled ? '1' : undefined,
    },
  })
  return listOf(data, 'skills', 'items', 'list')
    .map(normalizeSkill)
    .filter((skill) => Boolean(skill.id))
}

export async function getSkill(id: string): Promise<Skill> {
  return normalizeSkillResponse(await api.get<unknown>(`/skills/${encodeURIComponent(id)}`))
}

export async function createSkill(input: SkillInput): Promise<Skill> {
  const body: Record<string, unknown> = {
    slug: (input.slug ?? '').trim(),
    name: (input.name ?? '').trim(),
    description: input.description ?? '',
    body: input.body ?? '',
    defaultSelected: input.defaultSelected === true,
    enabled: input.enabled !== false,
  }
  return normalizeSkillResponse(await api.post<unknown>('/skills', { body, timeoutMs: 20_000 }))
}

export async function updateSkill(id: string, patch: SkillInput): Promise<Skill> {
  const body: Record<string, unknown> = {}
  if (patch.slug !== undefined) body.slug = patch.slug.trim()
  if (patch.name !== undefined) body.name = patch.name.trim()
  if (patch.description !== undefined) body.description = patch.description
  if (patch.body !== undefined) body.body = patch.body
  if (patch.defaultSelected !== undefined) body.defaultSelected = patch.defaultSelected
  if (patch.enabled !== undefined) body.enabled = patch.enabled
  return normalizeSkillResponse(
    await api.patch<unknown>(`/skills/${encodeURIComponent(id)}`, { body, timeoutMs: 20_000 }),
  )
}

export async function deleteSkill(id: string): Promise<void> {
  await api.delete<unknown>(`/skills/${encodeURIComponent(id)}`, { timeoutMs: 20_000 })
}

/** True when an older hub does not expose `/api/v1/skills`. */
export function isSkillsApiUnavailable(error: unknown): boolean {
  if (error instanceof ApiError) {
    return (
      error.code === 'NOT_FOUND' ||
      error.code === 'BAD_RESPONSE' ||
      error.status === 404 ||
      error.status === 405 ||
      error.status === 501
    )
  }
  return false
}

/** Test helper: valid slug per contract §4. */
export function isValidSkillSlug(slug: string): boolean {
  return /^[a-z0-9]+(-[a-z0-9]+)*$/.test(slug.trim())
}
