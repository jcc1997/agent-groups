<script setup lang="ts">
const props = defineProps<{
  alert?: boolean
}>()
</script>

<template>
  <span class="tag ui-tag" :class="{ alert: props.alert }"><slot /></span>
</template>
