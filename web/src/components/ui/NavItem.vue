<script setup lang="ts">
import Icon from '../Icon.vue'
import UnreadPill from './UnreadPill.vue'

const props = defineProps<{
  label: string
  icon?: string
  active?: boolean
  unread?: boolean
  testId?: string
  onClick: () => void
}>()
</script>

<template>
  <div class="nav-item" :class="{ active: props.active }">
    <button type="button" class="nav-item-main" :data-testid="props.testId" :aria-current="props.active ? 'page' : undefined" @click="props.onClick">
      <Icon v-if="props.icon" :name="props.icon" :size="16" />
      <span>{{ props.label }}</span>
      <UnreadPill v-if="props.unread" class="nav-unread" :test-id="props.testId ? props.testId + '-unread' : undefined" />
    </button>
    <slot />
  </div>
</template>

<style scoped>
.nav-unread { margin-left: auto; }
</style>
