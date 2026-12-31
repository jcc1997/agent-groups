import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import { getMeta } from '../api/meta'
import { errorMessage } from '../api/client'
import type { MetaInfo, RuntimeInfo } from '../api/types'

export const useMetaStore = defineStore('meta', () => {
  const meta = ref<MetaInfo | null>(null)
  const loading = ref(false)
  const error = ref('')
  const loaded = ref(false)

  const runtimes = computed<RuntimeInfo[]>(() => meta.value?.runtimes ?? [])
  const readyRuntimeCount = computed(() => runtimes.value.filter((runtime) => runtime.state === 'ready').length)
  const version = computed(() => meta.value?.version ?? '')
  const dataDir = computed(() => meta.value?.dataDir ?? '')
  /**
   * B4 gate: `onboarding.completed && no cos`. An existing instance in
   * this state keeps `onboardingCompleted=false` but must NOT be sent back to
   * /setup — it creates the cos once from /leaders (or Settings).
   */
  const needsCoS = computed(() => meta.value?.needsCoS === true)
  /** Dashboard gate: Boss/CoS only; empty when an older hub has no viewer. */
  const viewerRole = computed(() => {
    const viewer = meta.value?.viewer
    const role = (viewer?.role ?? '').trim().toLowerCase()
    if (role) return role
    const kind = (viewer?.kind ?? '').trim().toLowerCase()
    if (kind === 'boss') return 'boss'
    if (kind === 'cos') return 'cos'
    return ''
  })

  async function load(force = false): Promise<MetaInfo | null> {
    if (loaded.value && !force && meta.value) return meta.value
    loading.value = true
    error.value = ''
    try {
      meta.value = await getMeta()
      loaded.value = true
      return meta.value
    } catch (cause) {
      error.value = errorMessage(cause)
      return null
    } finally {
      loading.value = false
    }
  }

  function reset(): void {
    meta.value = null
    loaded.value = false
    error.value = ''
  }

  return { meta, loading, error, loaded, runtimes, readyRuntimeCount, version, dataDir, needsCoS, viewerRole, load, reset }
})
