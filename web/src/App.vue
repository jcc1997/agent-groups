<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import AccessGate from './components/AccessGate.vue'
import BootSplash from './components/shell/BootSplash.vue'
import AppShell from './components/shell/AppShell.vue'
import ConfirmHost from './components/ui/ConfirmHost.vue'
import ToastHost from './components/ui/ToastHost.vue'
import { onUnauthorized } from './api/client'
import { useSessionStore } from './stores/session'
import { useUiStore } from './stores/ui'
import { useAgentsStore } from './stores/agents'
import { useMetaStore } from './stores/meta'
import { useTodosStore } from './stores/todos'
import { useEventsStore } from './stores/events'
import { useRoomsStore } from './stores/rooms'

const router = useRouter()
const route = useRoute()
const session = useSessionStore()
const ui = useUiStore()
const agents = useAgentsStore()
const meta = useMetaStore()
const todos = useTodosStore()
const events = useEventsStore()
const rooms = useRoomsStore()

let unsubscribe: (() => void) | null = null
let booted = false

const gateVisible = computed(
  () => session.phase === 'gate' || (session.phase === 'verifying' && session.verifySource === 'gate'),
)
const splashVisible = computed(
  () => session.phase === 'boot' || (session.phase === 'verifying' && session.verifySource === 'boot'),
)
const isSetupRoute = computed(() => route.name === 'setup')

function resetAppState(): void {
  booted = false
  events.reset()
  agents.reset()
  todos.reset()
  rooms.reset()
}

/** Runs once the access token is verified (fresh boot, gate submit, rotate). */
async function bootAuthenticated(): Promise<void> {
  if (booted) return
  booted = true
  ui.applyTheme()
  const [list] = await Promise.all([agents.load(), meta.load()])
  void todos.load()
  events.start()
  const current = router.currentRoute.value
  // Onboarding completed → an empty instance still lands on the (empty) Leader
  // page instead of being forced back to setup (task-32/33).
  const onboardingCompleted = meta.meta?.onboardingCompleted === true
  if (!list.length && !onboardingCompleted && current.name !== 'setup') {
    await router.replace({ name: 'setup' })
  }
}

onMounted(async () => {
  ui.applyTheme()
  unsubscribe = onUnauthorized((error) => {
    resetAppState()
    session.handleUnauthorized(error)
  })
  await session.bootstrap()
})

watch(
  () => session.phase,
  (phase) => {
    if (phase === 'ready') void bootAuthenticated()
    if (phase === 'gate') booted = false
  },
)

onBeforeUnmount(() => {
  unsubscribe?.()
  events.stop()
})
</script>

<template>
  <div id="app-root" data-testid="app-root">
    <BootSplash v-if="splashVisible" />
    <AccessGate v-else-if="gateVisible" />
    <AppShell v-else-if="!isSetupRoute" />
    <router-view v-else />
    <ConfirmHost />
    <ToastHost />
  </div>
</template>
