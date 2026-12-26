import { ApiError, api } from './client'
import { asRecord, listOf, pick, pickBool, pickNumber, pickString } from './normalize'
import type {
  PersonaTemplate,
  PersonaTemplateInput,
  PromptPreview,
  PromptPreviewLayer,
} from './types'

/**
 * M9 persona templates + prompt preview (boss token):
 *
 * - GET    /api/v1/persona-templates?role=leader&includeDisabled=1 → {templates:[]}
 * - POST   /api/v1/persona-templates {name, description?, body, role?} → {template}
 * - PATCH  /api/v1/persona-templates/{id} (partial) → {template}
 * - DELETE /api/v1/persona-templates/{id} → {ok:true}
 * - GET    /api/v1/agents/{id}/prompt-preview → PromptPreview
 *
 * Builtin templates are read-only (`builtin:true`, 403 FORBIDDEN on edit/delete).
 * `personaTemplateId` is provenance only: templates never re-link to agents.
 */

export function normalizePersonaTemplate(payload: unknown): PersonaTemplate {
  const record = asRecord(payload)
  const id = pickString(record, 'id', 'templateId', 'template_id') ?? ''
  const role = (pickString(record, 'role') ?? 'leader').toLowerCase()
  return {
    id,
    name: pickString(record, 'name', 'title') ?? id,
    description: pickString(record, 'description', 'desc') ?? '',
    body: pickString(record, 'body', 'prompt', 'content') ?? '',
    role,
    builtin: pickBool(record, 'builtin', 'isBuiltin', 'is_builtin') === true,
    enabled: pickBool(record, 'enabled') ?? true,
    sortOrder: pickNumber(record, 'sortOrder', 'sort_order') ?? 0,
    createdBy: pickString(record, 'createdBy', 'created_by'),
    createdByKind: pickString(record, 'createdByKind', 'created_by_kind'),
    createdAt: pickString(record, 'createdAt', 'created_at'),
    updatedAt: pickString(record, 'updatedAt', 'updated_at'),
  }
}

function templateFromResponse(payload: unknown): PersonaTemplate {
  const record = asRecord(payload)
  return normalizePersonaTemplate(pick(record, 'template') ?? record)
}

export interface ListPersonaTemplatesOptions {
  role?: string
  includeDisabled?: boolean
}

export async function listPersonaTemplates(
  options: ListPersonaTemplatesOptions = {},
): Promise<PersonaTemplate[]> {
  const data = await api.get<unknown>('/persona-templates', {
    query: {
      role: options.role,
      includeDisabled: options.includeDisabled ? '1' : undefined,
    },
  })
  return listOf(data, 'templates', 'items', 'list')
    .map(normalizePersonaTemplate)
    .filter((template) => Boolean(template.id))
}

export interface CreatePersonaTemplateInput {
  name: string
  description?: string
  body: string
  role?: string
}

export async function createPersonaTemplate(input: CreatePersonaTemplateInput): Promise<PersonaTemplate> {
  const body: Record<string, unknown> = {
    name: input.name.trim(),
    body: input.body,
    role: input.role ?? 'leader',
  }
  const description = (input.description ?? '').trim()
  if (description) body.description = description
  return templateFromResponse(await api.post<unknown>('/persona-templates', { body, timeoutMs: 20_000 }))
}

export async function updatePersonaTemplate(
  id: string,
  patch: PersonaTemplateInput,
): Promise<PersonaTemplate> {
  const body: Record<string, unknown> = {}
  if (patch.name !== undefined) body.name = patch.name.trim()
  if (patch.description !== undefined) body.description = patch.description.trim()
  if (patch.body !== undefined) body.body = patch.body
  if (patch.role !== undefined) body.role = patch.role
  if (patch.enabled !== undefined) body.enabled = patch.enabled
  if (patch.sortOrder !== undefined) body.sortOrder = patch.sortOrder
  return templateFromResponse(
    await api.patch<unknown>(`/persona-templates/${encodeURIComponent(id)}`, {
      body,
      timeoutMs: 20_000,
    }),
  )
}

export async function deletePersonaTemplate(id: string): Promise<void> {
  await api.delete<unknown>(`/persona-templates/${encodeURIComponent(id)}`, { timeoutMs: 20_000 })
}

/** True when an older hub does not expose `/api/v1/persona-templates`. */
export function isPersonaTemplatesApiUnavailable(error: unknown): boolean {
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

/** True when the hub refuses an edit because the template is builtin (403). */
export function isPersonaTemplateReadonly(error: unknown): boolean {
  return error instanceof ApiError && (error.code === 'FORBIDDEN' || error.status === 403)
}

function normalizePreviewLayer(raw: unknown, index: number): PromptPreviewLayer {
  const record = asRecord(raw)
  const key = pickString(record, 'key', 'id', 'name') ?? `layer-${index}`
  return {
    key,
    title: pickString(record, 'title', 'label'),
    source: pickString(record, 'source', 'origin'),
    text: pickString(record, 'text', 'content') ?? '',
    templateId: pickString(record, 'templateId', 'template_id', 'personaTemplateId'),
    included: pickBool(record, 'included'),
  }
}

/**
 * Normalize GET /agents/{id}/prompt-preview. Tolerant of a flat payload where
 * the fixed layers are top-level strings (used as fallback if layers are absent).
 */
export function normalizePromptPreview(payload: unknown): PromptPreview {
  const record = asRecord(payload)
  const rawLayers = listOf(record, 'layers')
  let layers = rawLayers.map((item, index) => normalizePreviewLayer(item, index))
  if (!layers.length) {
    const flat: Array<[string, string]> = [
      ['commonPrompt', '共同提示词'],
      ['rolePrompt', '角色提示词'],
      ['persona', '角色人格'],
      ['skills', 'Skills'],
      ['hardRules', '硬规则'],
    ]
    const flatText = (key: string): string | undefined => {
      if (key === 'commonPrompt') {
        return (
          pickString(record, 'commonPrompt', 'common_prompt') ??
          pickString(record, 'platformIntro', 'platform_intro') ??
          pickString(record, 'collaborationWorkflow', 'collaboration_workflow')
        )
      }
      if (key === 'rolePrompt') return pickString(record, 'rolePrompt', 'role_prompt')
      if (key === 'hardRules') return pickString(record, 'hardRules', 'hard_rules')
      return pickString(record, key)
    }
    layers = flat
      .map(([key, title]) => ({ key, title, text: flatText(key) }))
      .filter((item): item is { key: string; title: string; text: string } => item.text !== undefined)
      .map(({ key, title, text }) => ({
        key,
        title,
        source: undefined,
        text,
      }))
  }
  const skillIds = listOf(record, 'skillIds', 'skill_ids')
    .map((item) => (typeof item === 'string' ? item : pickString(item, 'id')))
    .filter((item): item is string => Boolean(item))
  return {
    agentId: pickString(record, 'agentId', 'agent_id') ?? '',
    role: pickString(record, 'role'),
    promptVersion: pickString(record, 'promptVersion', 'prompt_version'),
    commonPrompt: pickString(record, 'commonPrompt', 'common_prompt'),
    rolePrompt: pickString(record, 'rolePrompt', 'role_prompt'),
    personaSource: pickString(record, 'personaSource', 'persona_source'),
    personaTemplateId: pickString(record, 'personaTemplateId', 'persona_template_id'),
    skillMode: pickString(record, 'skillMode', 'skill_mode'),
    skillIds,
    layers,
    text: pickString(record, 'text'),
  }
}

/** GET /api/v1/agents/{id}/prompt-preview: effective prompt layers (M9). */
export async function getPromptPreview(agentId: string): Promise<PromptPreview> {
  const data = await api.get<unknown>(`/agents/${encodeURIComponent(agentId)}/prompt-preview`, {
    timeoutMs: 15_000,
  })
  return normalizePromptPreview(pick(asRecord(data), 'preview') ?? data)
}
