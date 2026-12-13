import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import {
  createSkill,
  deleteSkill,
  isSkillsApiUnavailable,
  listSkills,
  updateSkill,
} from '../api/skills'
import { errorMessage } from '../api/client'
import type { Skill, SkillInput } from '../api/types'

/**
 * Shared skill repository store (skills v2 contract §7).
 *
 * One repository for all leaders/niuma; no leader selector and no inheritance.
 * Older hubs may not expose the skills API, so the store degrades.
 * store exposes `available` and the UI degrades with a clear notice.
 */
export const useSkillsStore = defineStore('skills', () => {
  const skills = ref<Skill[]>([])
  const loading = ref(false)
  const loaded = ref(false)
  const error = ref('')
  const available = ref<boolean | null>(null)
  const query = ref('')
  const saving = ref(false)
  const savingId = ref('')
  const deletingId = ref('')

  const byId = computed(() => new Map(skills.value.map((skill) => [skill.id, skill])))
  const enabledSkills = computed(() => skills.value.filter((skill) => skill.enabled))
  const defaultSelection = computed(() =>
    skills.value.filter((skill) => skill.enabled && skill.defaultSelected).map((skill) => skill.id),
  )
  const filtered = computed(() => {
    const needle = query.value.trim().toLowerCase()
    if (!needle) return skills.value
    return skills.value.filter((skill) =>
      [skill.id, skill.name, skill.description, skill.body]
        .join(' ')
        .toLowerCase()
        .includes(needle),
    )
  })

  function upsert(skill: Skill): void {
    const index = skills.value.findIndex((item) => item.id === skill.id)
    if (index >= 0) skills.value.splice(index, 1, skill)
    else skills.value.push(skill)
  }

  async function load(force = false): Promise<Skill[]> {
    if (loaded.value && !force) return skills.value
    loading.value = true
    error.value = ''
    try {
      skills.value = await listSkills({ includeDisabled: true })
      loaded.value = true
      available.value = true
      return skills.value
    } catch (cause) {
      if (isSkillsApiUnavailable(cause)) {
        available.value = false
        error.value =
          'Skills 仓库暂不可用。'
      } else {
        available.value = available.value ?? null
        error.value = errorMessage(cause)
      }
      return skills.value
    } finally {
      loading.value = false
    }
  }

  async function create(input: SkillInput): Promise<Skill | undefined> {
    saving.value = true
    error.value = ''
    try {
      const skill = await createSkill(input)
      upsert(skill)
      available.value = true
      return skill
    } catch (cause) {
      if (isSkillsApiUnavailable(cause)) available.value = false
      error.value = errorMessage(cause)
      return undefined
    } finally {
      saving.value = false
    }
  }

  async function update(id: string, patch: SkillInput): Promise<Skill | undefined> {
    saving.value = true
    savingId.value = id
    error.value = ''
    try {
      const skill = await updateSkill(id, patch)
      if (skill.id !== id) skills.value = skills.value.filter((item) => item.id !== id)
      upsert(skill)
      available.value = true
      return skill
    } catch (cause) {
      if (isSkillsApiUnavailable(cause)) available.value = false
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
      await deleteSkill(id)
      skills.value = skills.value.filter((skill) => skill.id !== id)
      return true
    } catch (cause) {
      if (isSkillsApiUnavailable(cause)) available.value = false
      error.value = errorMessage(cause)
      return false
    } finally {
      deletingId.value = ''
    }
  }

  function labelFor(id: string): string {
    return byId.value.get(id)?.name ?? id
  }

  function isEnabled(id: string): boolean {
    return byId.value.get(id)?.enabled ?? false
  }

  /** Selectable list for leader/niuma checklists (disabled entries shown but not selectable). */
  function selectable(): Skill[] {
    return skills.value.slice().sort((a, b) => {
      if (a.enabled !== b.enabled) return a.enabled ? -1 : 1
      return a.name.localeCompare(b.name)
    })
  }

  function reset(): void {
    skills.value = []
    loaded.value = false
    error.value = ''
    available.value = null
    query.value = ''
  }

  return {
    skills,
    loading,
    loaded,
    error,
    available,
    query,
    saving,
    savingId,
    deletingId,
    byId,
    enabledSkills,
    defaultSelection,
    filtered,
    load,
    create,
    update,
    remove,
    labelFor,
    isEnabled,
    selectable,
    reset,
  }
})
