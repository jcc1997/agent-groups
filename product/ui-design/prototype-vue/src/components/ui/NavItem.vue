<script setup lang="ts">
import Icon from '../Icon.vue'

const props = defineProps<{
  label: string
  icon?: string
  active?: boolean
  onClick: () => void
}>()
</script>

<template>
  <div class="nav-item" :class="{ active: props.active }">
    <button type="button" class="nav-item-main" @click="props.onClick">
      <Icon v-if="props.icon" :name="props.icon" :size="16" />
      <span>{{ props.label }}</span>
    </button>
    <slot />
  </div>
</template>
