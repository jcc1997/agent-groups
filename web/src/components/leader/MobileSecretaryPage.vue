<script setup lang="ts">
import { computed, onMounted } from 'vue'
import type { PageProps } from '../../types'
import { useBossRoom } from '../../composables/useLeaderRoom'
import { useSecretaryStore } from '../../stores/secretary'
import { useSitesStore } from '../../stores/sites'
import { useSkillsStore } from '../../stores/skills'
import BossRoom from '../BossRoom.vue'
import Button from '../ui/Button.vue'
import EmptyState from '../ui/EmptyState.vue'

const props = defineProps<PageProps>()

const secretaryStore = useSecretaryStore()
const sites = useSitesStore()
const skills = useSkillsStore()

const {
  messages: bossMessages,
  loading: bossLoading,
  initialised: bossInitialised,
  error: bossError,
  reload: reloadBoss,
  thinking: secretaryThinking,
  skillOptions: bossSkillOptions,
  send: sendBoss,
  retrySend: retryBossSend,
  secretary: secretaryView,
  hasEarlierMessages: bossHasEarlier,
  loadingEarlier: bossLoadingEarlier,
  loadEarlierMessages: loadEarlierBossMessages,
} = useBossRoom()

const bossSiteText = computed(() => sites.bossSiteText)
const missingSecretary = computed(() => secretaryStore.loaded && secretaryStore.notCreated)

onMounted(() => {
  void skills.load(true)
  void sites.load()
  void reloadBoss()
})

function retryMessage(localId: string): void {
  void retryBossSend(localId)
}
function openSettings(): void {
  props.onNavigate('/settings/secretary')
}
</script>

<template>
  <section class="leader-page mobile-leader-page mobile-secretary-page">
    <section class="room boss-room-host">
      <div v-if="missingSecretary" class="secretary-missing-host" data-testid="secretary-missing-page">
        <EmptyState title="还没有秘书" description="旧实例还没有 Secretary；创建后即可使用老板房。">
          <Button variant="solid" data-testid="secretary-create" :on-click="openSettings">创建秘书</Button>
        </EmptyState>
      </div>
      <BossRoom
        v-else-if="secretaryView"
        :secretary="secretaryView"
        :messages="bossMessages"
        :thinking="secretaryThinking"
        :site-text="bossSiteText"
        :loading="bossLoading && !bossInitialised"
        :error="bossError"
        :skill-options="bossSkillOptions"
        :has-earlier="bossHasEarlier"
        :loading-earlier="bossLoadingEarlier"
        :on-load-earlier="loadEarlierBossMessages"
        :on-retry="reloadBoss"
        :on-retry-message="retryMessage"
        :on-send="sendBoss"
        :on-open-settings="openSettings"
      />
      <div v-else class="secretary-waiting" aria-hidden="true">
        <span class="skeleton-line"></span>
        <span class="skeleton-line short"></span>
      </div>
    </section>
  </section>
</template>

<style scoped>
.secretary-missing-host { display: flex; align-items: center; justify-content: center; min-height: 320px; padding: var(--space-5); }
.secretary-waiting { display: grid; gap: var(--space-2); padding: var(--space-6) var(--space-4); }
</style>
