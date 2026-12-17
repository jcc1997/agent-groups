import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import { errorMessage } from '../api/client'
import {
  createPersonaTemplate,
  deletePersonaTemplate,
  isPersonaTemplatesApiUnavailable,
  listPersonaTemplates,
  updatePersonaTemplate,
  type CreatePersonaTemplateInput,
} from '../api/personaTemplates'
import type { PersonaTemplate, PersonaTemplateInput } from '../api/types'

function sortTemplates(list: PersonaTemplate[]): PersonaTemplate[] {
  return list.slice().sort((a, b) => {
    const order = (a.sortOrder ?? 0) - (b.sortOrder ?? 0)
    if (order !== 0) return order
    return a.id.localeCompare(b.id)
  })
}

/**
 * M9 persona template library (shared by template pickers + Settings 06).
 * `templates` includes disabled rows so management can re-enable them; pickers
 * filter down to enabled leader templates themselves.
 */
export const usePersonaTemplatesStore = defineStore('personaTemplates', () => {
  const templates = ref<PersonaTemplate[]>([])
  const loading = ref(false)
  const loaded = ref(false)
  const error = ref('')
  const available = ref<boolean | null>(null)
  const saving = ref(false)
  const savingId = ref('')
  const deletingId = ref('')

  const byId = computed(() => new Map(templates.value.map((item) => [item.id, item])))
  const leaderTemplates = computed(() =>
    sortTemplates(templates.value.filter((item) => (item.role || 'leader') === 'leader')),
  )
  const leaderEnabledTemplates = computed(() =>
    leaderTemplates.value.filter((item) => item.enabled),
  )

  function upsert(template: PersonaTemplate): void {
    const index = templates.value.findIndex((item) => item.id === template.id)
    if (index >= 0) templates.value.splice(index, 1, template)
    else templates.value.push(template)
    templates.value = sortTemplates(templates.value)
  }

  async function load(force = false): Promise<PersonaTemplate[]> {
    if (loaded.value && !force) return templates.value
    loading.value = true
    error.value = ''
    try {
      templates.value = await listPersonaTemplates({ includeDisabled: true })
      loaded.value = true
      available.value = true
      return templates.value
    } catch (cause) {
      if (isPersonaTemplatesApiUnavailable(cause)) {
        available.value = false
        error.value = '人格模板功能暂不可用（hub 尚未提供模板 API）。'
      } else {
        available.value = available.value ?? null
        error.value = errorMessage(cause)
      }
      return templates.value
    } finally {
      loading.value = false
    }
  }

  async function create(input: CreatePersonaTemplateInput): Promise<PersonaTemplate | undefined> {
    saving.value = true
    error.value = ''
    try {
      const template = await createPersonaTemplate(input)
      upsert(template)
      available.value = true
      loaded.value = true
      return template
    } catch (cause) {
      error.value = errorMessage(cause)
      return undefined
    } finally {
      saving.value = false
    }
  }

  async function update(
    id: string,
    patch: PersonaTemplateInput,
  ): Promise<PersonaTemplate | undefined> {
    saving.value = true
    savingId.value = id
    error.value = ''
    try {
      const template = await updatePersonaTemplate(id, patch)
      upsert(template)
      available.value = true
      return template
    } catch (cause) {
      error.value = errorMessage(cause)
      return undefined
    } finally {
      saving.value = false
      savingId.value = ''
    }
  }

  async function remove(id: string): Promise<boolean> {
    deletingId.value = id
    error.value = ''
    try {
      await deletePersonaTemplate(id)
      templates.value = templates.value.filter((item) => item.id !== id)
      return true
    } catch (cause) {
      error.value = errorMessage(cause)
      return false
    } finally {
      deletingId.value = ''
    }
  }

  function reset(): void {
    templates.value = []
    loaded.value = false
    error.value = ''
    available.value = null
  }

  return {
    templates,
    loading,
    loaded,
    error,
    available,
    saving,
    savingId,
    deletingId,
    byId,
    leaderTemplates,
    leaderEnabledTemplates,
    load,
    create,
    update,
    remove,
    reset,
  }
})
