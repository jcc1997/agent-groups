import type { PersonaTemplate, PromptPreview, PromptPreviewLayer } from '../api/types'

/** Sort persona templates by sortOrder then id (mirrors backend ordering). */
export function sortPersonaTemplates(list: readonly PersonaTemplate[]): PersonaTemplate[] {
  return list.slice().sort((a, b) => {
    const order = (a.sortOrder ?? 0) - (b.sortOrder ?? 0)
    if (order !== 0) return order
    return a.id.localeCompare(b.id)
  })
}

/** Enabled leader templates in display order. */
export function leaderTemplatesOf(list: readonly PersonaTemplate[]): PersonaTemplate[] {
  return sortPersonaTemplates(list.filter((t) => (t.role || 'leader') === 'leader' && t.enabled))
}

/**
 * Initial template for a new leader: explicit `defaultLeaderTemplateId` from
 * /meta, otherwise the first builtin leader template (backend default), else
 * the first enabled leader template.
 */
export function pickDefaultLeaderTemplate(
  list: readonly PersonaTemplate[],
  preferredId?: string,
): PersonaTemplate | undefined {
  const enabled = leaderTemplatesOf(list)
  if (!enabled.length) return undefined
  if (preferredId) {
    const hit = enabled.find((t) => t.id === preferredId)
    if (hit) return hit
  }
  return enabled.find((t) => t.builtin) ?? enabled[0]
}

/** True when a template is platform-provided (read-only in the library UI). */
export function isBuiltinTemplate(template: PersonaTemplate): boolean {
  return template.builtin === true || template.createdByKind === 'platform'
}

export function templateOriginLabel(template: PersonaTemplate | undefined): string {
  if (!template) return ''
  return isBuiltinTemplate(template) ? '内置' : '自定义'
}

/** Human label for one prompt layer source (`fixed|template|default|none|custom|...`). */
export function promptSourceLabel(source?: string, templateId?: string): string {
  switch ((source ?? '').toLowerCase()) {
    case 'fixed':
      return '产品固定'
    case 'template':
      return templateId ? `模板回退 · ${templateId}` : '模板回退'
    case 'default':
      return templateId ? `默认人格回退（模板不可用：${templateId}）` : '默认人格回退'
    case 'custom':
      return templateId ? `自定义人格（来源模板 ${templateId}）` : '自定义人格'
    case 'none':
      return '无人物模板'
    case 'prompt':
      return '折入 prompt'
    case 'native':
      return '原生 skills（不折入）'
    default:
      return source || '—'
  }
}

export type PreviewLayerKey = 'commonPrompt' | 'rolePrompt' | 'persona' | 'skills' | 'hardRules'

const PREVIEW_LAYER_KEYS: PreviewLayerKey[] = [
  'commonPrompt',
  'rolePrompt',
  'persona',
  'skills',
  'hardRules',
]

const LEGACY_COMMON_LAYER_KEYS = ['platformIntro', 'collaborationWorkflow']

/** Find a prompt-preview layer by canonical prompt-v10 key. */
export function previewLayer(preview: PromptPreview | null | undefined, key: PreviewLayerKey): PromptPreviewLayer | undefined {
  const direct = preview?.layers?.find((layer) => layer.key === key)
  if (direct) return direct
  if (key === 'commonPrompt') {
    // Legacy payloads split the common prompt into platformIntro/collaborationWorkflow.
    return preview?.layers?.find((layer) => LEGACY_COMMON_LAYER_KEYS.includes(layer.key))
  }
  return undefined
}

export type FixedLayerKey = 'commonPrompt' | 'rolePrompt' | 'hardRules'

export interface FixedLayerDefaults {
  commonPrompt?: string
  cosPrompt?: string
  leaderPrompt?: string
  niumaPrompt?: string
  /** Legacy aliases for commonPrompt (kept for old /meta payloads). */
  platformIntro?: string
  collaborationWorkflow?: string
  hardRules?: string
}

function nonEmpty(value?: string): string {
  return (value ?? '').trim()
}

function legacyCommonText(defaults: FixedLayerDefaults | null | undefined): string {
  return nonEmpty(defaults?.platformIntro) || nonEmpty(defaults?.collaborationWorkflow)
}

/** Per-role prompt text from /meta defaults (cosPrompt / leaderPrompt / niumaPrompt). */
export function rolePromptFromDefaults(
  defaults: FixedLayerDefaults | null | undefined,
  role?: string,
): string {
  switch ((role ?? '').toLowerCase()) {
    case 'cos':
      return nonEmpty(defaults?.cosPrompt)
    case 'leader':
      return nonEmpty(defaults?.leaderPrompt)
    case 'niuma':
      return nonEmpty(defaults?.niumaPrompt)
    default:
      return ''
  }
}

/**
 * Fixed L0/L1 layer texts (prompt-v10): prefer meta.promptDefaults (always
 * available), fall back to a prompt-preview layer. Legacy platformIntro /
 * collaborationWorkflow fields and preview layers stay readable as the
 * common-prompt fallback; rolePrompt prefers the preview's effective role
 * layer, then meta's per-role prompt.
 */
export function fixedLayerText(
  key: FixedLayerKey,
  defaults: FixedLayerDefaults | null | undefined,
  preview?: PromptPreview | null,
  role?: string,
): string {
  if (key === 'commonPrompt') {
    const fromMeta = nonEmpty(defaults?.commonPrompt) || legacyCommonText(defaults)
    return fromMeta || nonEmpty(previewLayer(preview, 'commonPrompt')?.text)
  }
  if (key === 'rolePrompt') {
    const fromPreview = nonEmpty(previewLayer(preview, 'rolePrompt')?.text)
    if (fromPreview) return fromPreview
    return rolePromptFromDefaults(defaults, role) || legacyCommonText(defaults)
  }
  return nonEmpty(defaults?.hardRules) || nonEmpty(previewLayer(preview, 'hardRules')?.text)
}

export const FIXED_LAYER_LABELS: Record<FixedLayerKey, string> = {
  commonPrompt: '共同提示词',
  rolePrompt: '角色提示词',
  hardRules: '硬规则',
}

export { PREVIEW_LAYER_KEYS }
