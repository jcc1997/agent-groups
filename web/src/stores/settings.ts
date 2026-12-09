import { ref } from 'vue'
import { defineStore } from 'pinia'
import { getSettings, patchSettings, rotateToken, type RotateTokenResult } from '../api/settings'
import { errorMessage } from '../api/client'
import type { InstanceSettings } from '../api/types'

export const useSettingsStore = defineStore('settings', () => {
  const settings = ref<InstanceSettings | null>(null)
  const loading = ref(false)
  const saving = ref(false)
  const rotating = ref(false)
  const error = ref('')
  const restartRequired = ref(false)

  async function load(): Promise<InstanceSettings | null> {
    loading.value = true
    error.value = ''
    try {
      settings.value = await getSettings()
      return settings.value
    } catch (cause) {
      error.value = errorMessage(cause)
      return null
    } finally {
      loading.value = false
    }
  }

  async function patch(patchBody: Record<string, unknown>): Promise<{ error?: string; restartRequired: boolean }> {
    saving.value = true
    try {
      const result = await patchSettings(patchBody)
      settings.value = result.settings
      restartRequired.value = result.restartRequired
      return { restartRequired: result.restartRequired }
    } catch (cause) {
      return { error: errorMessage(cause), restartRequired: false }
    } finally {
      saving.value = false
    }
  }

  async function rotate(): Promise<{ result?: RotateTokenResult; error?: string }> {
    rotating.value = true
    try {
      return { result: await rotateToken() }
    } catch (cause) {
      return { error: errorMessage(cause) }
    } finally {
      rotating.value = false
    }
  }

  return { settings, loading, saving, rotating, error, restartRequired, load, patch, rotate }
})
