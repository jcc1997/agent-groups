import { describe, expect, it } from 'vitest'
import { normalizePromptDefaults } from '../../src/api/meta'
import { normalizePromptPreview } from '../../src/api/personaTemplates'
import {
  FIXED_LAYER_LABELS,
  PREVIEW_LAYER_KEYS,
  fixedLayerText,
  previewLayer,
  rolePromptFromDefaults,
} from '../../src/lib/personaTemplates'
import type { PromptPreview } from '../../src/api/types'

function previewWith(layers: PromptPreview['layers']): PromptPreview {
  return { agentId: 'agent-1', layers }
}

describe('prompt-v10 prompt defaults normalizer', () => {
  it('reads common/role prompt fields from /meta promptDefaults', () => {
    const defaults = normalizePromptDefaults({
      commonPrompt: '共同提示词正文',
      cosPrompt: 'CoS 角色提示词',
      leaderPrompt: 'Leader 角色提示词',
      niumaPrompt: 'Niuma 角色提示词',
      platformIntro: '共同提示词正文',
      collaborationWorkflow: '共同提示词正文',
      hardRules: '硬规则正文',
      defaultCoSPersona: '默认 CoS 人格',
      defaultNiumaPersona: '默认 Niuma 人格',
      defaultLeaderTemplateId: 'leader-design-veteran',
      promptVersion: 'prompt-v10',
    })
    expect(defaults).toEqual({
      commonPrompt: '共同提示词正文',
      cosPrompt: 'CoS 角色提示词',
      leaderPrompt: 'Leader 角色提示词',
      niumaPrompt: 'Niuma 角色提示词',
      platformIntro: '共同提示词正文',
      collaborationWorkflow: '共同提示词正文',
      hardRules: '硬规则正文',
      defaultCoSPersona: '默认 CoS 人格',
      defaultNiumaPersona: '默认 Niuma 人格',
      defaultLeaderTemplateId: 'leader-design-veteran',
      promptVersion: 'prompt-v10',
    })
  })

  it('reads snake_case payloads too', () => {
    const defaults = normalizePromptDefaults({
      common_prompt: '共同',
      cos_prompt: 'CoS',
      leader_prompt: 'Leader',
      niuma_prompt: 'Niuma',
      hard_rules: '硬规则',
    })
    expect(defaults).toMatchObject({
      commonPrompt: '共同',
      cosPrompt: 'CoS',
      leaderPrompt: 'Leader',
      niumaPrompt: 'Niuma',
      hardRules: '硬规则',
    })
  })

  it('falls back to legacy platformIntro/collaborationWorkflow when commonPrompt is absent', () => {
    expect(
      normalizePromptDefaults({
        platformIntro: '旧平台介绍',
        collaborationWorkflow: '旧协作流程',
        hardRules: '硬规则',
      }),
    ).toMatchObject({
      commonPrompt: '旧平台介绍',
      platformIntro: '旧平台介绍',
      collaborationWorkflow: '旧协作流程',
      hardRules: '硬规则',
    })
    expect(normalizePromptDefaults({ collaborationWorkflow: '旧协作流程' })).toMatchObject({
      commonPrompt: '旧协作流程',
    })
    expect(normalizePromptDefaults({})).toBeUndefined()
  })
})

describe('prompt-v10 preview layer helpers', () => {
  it('exposes the new layer keys and fixed-layer labels', () => {
    expect(PREVIEW_LAYER_KEYS).toEqual([
      'commonPrompt',
      'rolePrompt',
      'persona',
      'skills',
      'hardRules',
    ])
    expect(FIXED_LAYER_LABELS).toEqual({
      commonPrompt: '共同提示词',
      rolePrompt: '角色提示词',
      hardRules: '硬规则',
    })
  })

  it('finds prompt-v10 layers and falls back to legacy preview layer keys', () => {
    const preview = previewWith([
      { key: 'commonPrompt', source: 'fixed', text: '共同正文' },
      { key: 'rolePrompt', source: 'fixed', text: 'Leader 角色正文' },
      { key: 'persona', source: 'template', text: '人格正文' },
      { key: 'skills', source: 'prompt', text: 'Skills 正文' },
      { key: 'hardRules', source: 'fixed', text: '硬规则正文' },
    ])
    for (const key of PREVIEW_LAYER_KEYS) {
      expect(previewLayer(preview, key)?.key).toBe(key)
    }
    expect(previewLayer(preview, 'rolePrompt')?.text).toBe('Leader 角色正文')
    expect(previewLayer(preview, 'persona')?.text).toBe('人格正文')

    const legacyPreview = previewWith([
      { key: 'platformIntro', source: 'fixed', text: '旧平台介绍' },
      { key: 'collaborationWorkflow', source: 'fixed', text: '旧协作流程' },
      { key: 'persona', source: 'default', text: '旧人格' },
      { key: 'hardRules', source: 'fixed', text: '旧硬规则' },
    ])
    expect(previewLayer(legacyPreview, 'commonPrompt')?.text).toBe('旧平台介绍')
    expect(previewLayer(legacyPreview, 'rolePrompt')).toBeUndefined()
    expect(previewLayer(legacyPreview, 'persona')?.text).toBe('旧人格')
  })

  it('fixedLayerText prefers new fields, reads preview rolePrompt, and keeps legacy fallbacks', () => {
    const defaults = {
      commonPrompt: '共同',
      cosPrompt: 'CoS 角色',
      leaderPrompt: 'Leader 角色',
      niumaPrompt: 'Niuma 角色',
      platformIntro: '旧平台',
      collaborationWorkflow: '旧协作',
      hardRules: '硬规则',
    }
    const preview = previewWith([
      { key: 'commonPrompt', source: 'fixed', text: '预览共同' },
      { key: 'rolePrompt', source: 'fixed', text: '预览角色' },
      { key: 'hardRules', source: 'fixed', text: '预览硬规则' },
    ])

    expect(fixedLayerText('commonPrompt', defaults, preview)).toBe('共同')
    expect(fixedLayerText('rolePrompt', defaults, preview, 'leader')).toBe('预览角色')
    expect(fixedLayerText('rolePrompt', defaults, null, 'leader')).toBe('Leader 角色')
    expect(fixedLayerText('rolePrompt', defaults, previewWith([]), 'cos')).toBe('CoS 角色')
    expect(fixedLayerText('rolePrompt', defaults, previewWith([]), 'niuma')).toBe('Niuma 角色')
    expect(fixedLayerText('hardRules', defaults, preview)).toBe('硬规则')

    // New preview layers are readable when meta defaults are unavailable.
    expect(fixedLayerText('commonPrompt', undefined, preview)).toBe('预览共同')
    expect(fixedLayerText('rolePrompt', undefined, preview, 'leader')).toBe('预览角色')
    expect(fixedLayerText('hardRules', undefined, preview)).toBe('预览硬规则')

    // Legacy payloads: old meta aliases and old preview layers still render.
    const legacyDefaults = { platformIntro: '旧平台', collaborationWorkflow: '旧协作', hardRules: '旧硬规则' }
    const legacyPreview = previewWith([
      { key: 'platformIntro', source: 'fixed', text: '旧层平台' },
      { key: 'hardRules', source: 'fixed', text: '旧层硬规则' },
    ])
    expect(fixedLayerText('commonPrompt', legacyDefaults, null)).toBe('旧平台')
    expect(fixedLayerText('commonPrompt', undefined, legacyPreview)).toBe('旧层平台')
    expect(fixedLayerText('rolePrompt', legacyDefaults, null, 'cos')).toBe('旧平台')
    expect(fixedLayerText('hardRules', undefined, legacyPreview)).toBe('旧层硬规则')
    expect(rolePromptFromDefaults(legacyDefaults, 'leader')).toBe('')
    expect(rolePromptFromDefaults(defaults, 'niuma')).toBe('Niuma 角色')
  })

  it('normalizePromptPreview keeps prompt-v10 layers and maps flat legacy payloads', () => {
    const preview = normalizePromptPreview({
      agentId: 'agent-1',
      role: 'leader',
      promptVersion: 'prompt-v10',
      commonPrompt: '共同正文',
      rolePrompt: 'Leader 角色正文',
      layers: [
        { key: 'commonPrompt', title: '共同提示词', source: 'fixed', included: true, text: '共同正文' },
        { key: 'rolePrompt', title: '角色提示词', source: 'fixed', included: true, text: 'Leader 角色正文' },
        { key: 'persona', source: 'template', included: true, text: '人格正文' },
      ],
    })
    expect(preview.layers.map((layer) => layer.key)).toEqual(['commonPrompt', 'rolePrompt', 'persona'])
    expect(preview.commonPrompt).toBe('共同正文')
    expect(preview.rolePrompt).toBe('Leader 角色正文')

    const flatLegacy = normalizePromptPreview({
      agentId: 'agent-1',
      platformIntro: '旧平台',
      collaborationWorkflow: '旧协作',
      hardRules: '旧硬规则',
    })
    expect(flatLegacy.layers.map((layer) => layer.key)).toEqual(['commonPrompt', 'hardRules'])
    expect(flatLegacy.layers[0].text).toBe('旧平台')
    expect(flatLegacy.layers[1].text).toBe('旧硬规则')
  })
})
