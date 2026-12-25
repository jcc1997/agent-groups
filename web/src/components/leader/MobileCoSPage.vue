<script setup lang="ts">
import { computed, onMounted } from 'vue'
import type { PageProps } from '../../types'
import { useBossRoom } from '../../composables/useLeaderRoom'
import { useCoSStore } from '../../stores/cos'
import { useSitesStore } from '../../stores/sites'
import { useSkillsStore } from '../../stores/skills'
import BossRoom from '../BossRoom.vue'
import Button from '../ui/Button.vue'
import EmptyState from '../ui/EmptyState.vue'

const props = defineProps<PageProps>()

const cosStore = useCoSStore()
const sites = useSitesStore()
const skills = useSkillsStore()

const {
  bossRoomId,
  messages: bossMessages,
  loading: bossLoading,
  initialised: bossInitialised,
  error: bossError,
  reload: reloadBoss,
  thinking: cosThinking,
  skillOptions: bossSkillOptions,
  send: sendBoss,
  retrySend: retryBossSend,
  deleteMessage: deleteBossMessage,
  cos: cosView,
  hasEarlierMessages: bossHasEarlier,
  loadingEarlier: bossLoadingEarlier,
  loadEarlierMessages: loadEarlierBossMessages,
} = useBossRoom()

const bossSiteText = computed(() => sites.bossSiteText)
const missingCoS = computed(() => cosStore.loaded && cosStore.notCreated)

onMounted(() => {
  void skills.load(true)
  void sites.load()
  void reloadBoss()
})

function retryMessage(localId: string): void {
  void retryBossSend(localId)
}
function openSettings(): void {
  props.onNavigate('/settings/cos')
}
</script>

<template>
  <section class="leader-page mobile-leader-page mobile-cos-page">
    <section class="room boss-room-host">
      <div v-if="missingCoS" class="cos-missing-host" data-testid="cos-missing-page">
        <EmptyState title="还没有 CoS" description="旧实例还没有 CoS；创建后即可使用老板房。">
          <Button variant="solid" data-testid="cos-create" :on-click="openSettings">创建 CoS</Button>
        </EmptyState>
      </div>
      <BossRoom
        v-else-if="cosView"
        :cos="cosView"
        :room-id="bossRoomId"
        :messages="bossMessages"
        :thinking="cosThinking"
        :site-text="bossSiteText"
        :loading="bossLoading && !bossInitialised"
        :error="bossError"
        :skill-options="bossSkillOptions"
        :has-earlier="bossHasEarlier"
        :loading-earlier="bossLoadingEarlier"
        :on-load-earlier="loadEarlierBossMessages"
        :on-retry="reloadBoss"
        :on-retry-message="retryMessage"
        :on-delete-message="deleteBossMessage"
        :on-send="sendBoss"
        :on-open-settings="openSettings"
      />
      <div v-else class="cos-waiting" aria-hidden="true">
        <span class="skeleton-line"></span>
        <span class="skeleton-line short"></span>
      </div>
    </section>
  </section>
</template>

<style scoped>
.cos-missing-host { display: flex; align-items: center; justify-content: center; min-height: 320px; padding: var(--space-5); }
.cos-waiting { display: grid; gap: var(--space-2); padding: var(--space-6) var(--space-4); }
</style>
