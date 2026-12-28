<script setup lang="ts">
defineProps<{
  label: string
}>()
</script>

<template>
  <div class="message-date-divider" data-testid="message-date-divider" role="separator">
    <span>{{ label }}</span>
  </div>
</template>
