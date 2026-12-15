<script setup lang="ts">
import type { ComposerPayload, Leader, Secretary } from '../../types'
import BossRoom from '../BossRoom.vue'

const props = defineProps<{
  leaders: Leader[]
  secretary: Secretary
  secretaryThinking: boolean
  bossSiteText: string
  onBossRoomSend: (payload: ComposerPayload) => void
}>()
</script>

<template>
  <section class="leader-page mobile-leader-page mobile-secretary-page">
    <section class="room boss-room-host">
      <BossRoom
        :secretary="props.secretary"
        :messages="props.secretary.messages"
        :thinking="props.secretaryThinking"
        :site-text="props.bossSiteText"
        :on-send="props.onBossRoomSend"
      />
    </section>
  </section>
</template>
