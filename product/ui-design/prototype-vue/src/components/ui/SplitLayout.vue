<script setup lang="ts">
const props = defineProps<{
  variant?: 'directory' | 'leader'
  collapsed?: boolean
}>()
</script>

<template>
  <div :class="[props.variant === 'leader' ? 'leader-layout' : 'split-page', 'ui-split', { collapsed: props.collapsed }]">
    <aside :class="[props.variant === 'leader' ? 'leader-index' : 'split-index', 'ui-split__index']">
      <slot name="index" />
    </aside>
    <div class="ui-split__main"><slot /></div>
  </div>
</template>
