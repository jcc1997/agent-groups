import { ref } from 'vue'
import { defineStore } from 'pinia'
import { getSettings, rotateToken, type RotateTokenResult } from '../api/settings'
import { errorMessage } from '../api/client'
import type { SettingsInfo } from '../api/types'

export const useSettingsStore = defineStore('settings', () => {
  const settings = ref<SettingsInfo | null>(null)
  const loading = ref(false)
  const error = ref('')
  const rotating = ref(false)

  async function load(): Promise<SettingsInfo | null> {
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

  return { settings, loading, error, rotating, load, rotate }
})
