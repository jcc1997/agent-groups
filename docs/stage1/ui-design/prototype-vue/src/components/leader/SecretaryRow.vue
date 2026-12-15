<script setup lang="ts">
import { computed } from 'vue'
import type { Secretary } from '../../types'
import AgentRow from './AgentRow.vue'

const props = defineProps<{
  secretary: Secretary
  unread?: boolean
  active?: boolean
  onClick: () => void
}>()

const presence = computed(() => props.secretary.status === 'busy' ? 'working' : props.secretary.status === 'stalled' || props.secretary.status === 'sleeping' ? 'stopped' : 'idle')
const latestText = computed(() => props.secretary.messages[props.secretary.messages.length - 1]?.text ?? '')
</script>

<template>
  <div class="secretary-pin">
    <AgentRow
      :name="props.secretary.name"
      :slug="props.secretary.id"
      seed="secretary"
      :runtime="props.secretary.runtime"
      :node-id="props.secretary.nodeId"
      :presence="presence"
      :latest-text="latestText"
      :open-cards="[]"
      :unread="props.unread"
      :active="props.active"
      :on-click="props.onClick"
    />
  </div>
</template>
