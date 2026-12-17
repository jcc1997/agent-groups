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

export type PreviewLayerKey = 'platformIntro' | 'collaborationWorkflow' | 'persona' | 'skills' | 'hardRules'

const PREVIEW_LAYER_KEYS: PreviewLayerKey[] = [
  'platformIntro',
  'collaborationWorkflow',
  'persona',
  'skills',
  'hardRules',
]

/** Find a prompt-preview layer by canonical key. */
export function previewLayer(preview: PromptPreview | null | undefined, key: PreviewLayerKey): PromptPreviewLayer | undefined {
  return preview?.layers?.find((layer) => layer.key === key)
}

/**
 * Fixed L0/L1 layer texts: prefer meta.promptDefaults (always available), fall
 * back to a prompt-preview layer. Returns empty string when neither is loaded.
 */
export function fixedLayerText(
  key: 'platformIntro' | 'collaborationWorkflow' | 'hardRules',
  defaults: {
    platformIntro?: string
    collaborationWorkflow?: string
    hardRules?: string
  } | null | undefined,
  preview?: PromptPreview | null,
): string {
  const fromMeta = defaults?.[key]
  if (fromMeta && fromMeta.trim()) return fromMeta
  return previewLayer(preview, key)?.text ?? ''
}

export const FIXED_LAYER_LABELS: Record<'platformIntro' | 'collaborationWorkflow' | 'hardRules', string> = {
  platformIntro: '平台介绍',
  collaborationWorkflow: '协作流程',
  hardRules: '硬规则',
}

export { PREVIEW_LAYER_KEYS }
