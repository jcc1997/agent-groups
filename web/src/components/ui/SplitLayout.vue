<script setup lang="ts">
const props = defineProps<{
  variant?: 'directory' | 'leader'
  collapsed?: boolean
  state?: 'closed' | 'narrow' | 'open'
}>()
</script>

<template>
  <div
    :class="[
      props.variant === 'leader' ? 'leader-layout' : 'split-page',
      'ui-split',
      props.state ? 'is-' + props.state : '',
      { collapsed: props.collapsed },
    ]"
  >
    <aside :class="[props.variant === 'leader' ? 'leader-index' : 'split-index', 'ui-split__index']">
      <slot name="index" />
    </aside>
    <div class="ui-split__main"><slot /></div>
  </div>
</template>
