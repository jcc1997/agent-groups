<script setup lang="ts">
const props = defineProps<{ name: string; size?: number }>()
</script>

<template>
  <svg
    :width="props.size || 16"
    :height="props.size || 16"
    viewBox="0 0 24 24"
    :data-icon="props.name"
    fill="none"
    stroke="currentColor"
    stroke-width="1.5"
    stroke-linecap="round"
    stroke-linejoin="round"
    aria-hidden="true"
  >
    <template v-if="props.name === 'leader'"><circle cx="9" cy="8" r="3" /><path d="M3.8 19c.5-3.1 2.6-4.8 5.2-4.8s4.7 1.7 5.2 4.8" /><path d="M15.5 6.6a2.6 2.6 0 0 1 0 5" /><path d="M17.2 14.7c1.7.5 2.7 2 3 4.3" /></template>
    <template v-else-if="props.name === 'projects'"><path d="M3.5 7.5A1.5 1.5 0 0 1 5 6h4l1.8 2H19a1.5 1.5 0 0 1 1.5 1.5v7A1.5 1.5 0 0 1 19 18H5a1.5 1.5 0 0 1-1.5-1.5v-9Z" /></template>
    <template v-else-if="props.name === 'folder'"><path d="M3.5 7.5A1.5 1.5 0 0 1 5 6h4l1.8 2H19a1.5 1.5 0 0 1 1.5 1.5v7A1.5 1.5 0 0 1 19 18H5a1.5 1.5 0 0 1-1.5-1.5v-9Z" /></template>
    <template v-else-if="props.name === 'folder-open'"><path d="M3.5 17.5V7.5A1.5 1.5 0 0 1 5 6h4l1.8 2H18a1.5 1.5 0 0 1 1.5 1.5V11" /><path d="M3.5 11h17.2l-2.2 6.1a1.5 1.5 0 0 1-1.4.9H5.5a1.5 1.5 0 0 1-1.4-1.05L3.5 11Z" /></template>
    <template v-else-if="props.name === 'settings'"><path d="M4 7h8M17.5 7H20M4 17h4.5M14 17h6" /><circle cx="14.75" cy="7" r="2.25" /><circle cx="11.25" cy="17" r="2.25" /></template>
    <template v-else-if="props.name === 'search'"><circle cx="10.5" cy="10.5" r="6.5" /><path d="m15.3 15.3 5 5" /></template>
    <template v-else-if="props.name === 'moon'"><path d="M20 14.5A8 8 0 0 1 9.5 4a8.5 8.5 0 1 0 10.5 10.5Z" /></template>
    <template v-else-if="props.name === 'sun'"><circle cx="12" cy="12" r="4" /><path d="M12 2.5v2M12 19.5v2M2.5 12h2M19.5 12h2M5.2 5.2l1.4 1.4M17.4 17.4l1.4 1.4M18.8 5.2l-1.4 1.4M6.6 17.4l-1.4 1.4" /></template>
    <template v-else-if="props.name === 'arrow-left'"><path d="M19 12H5M11 6l-6 6 6 6" /></template>
    <template v-else-if="props.name === 'arrow-up'"><path d="M12 19V5M6 11l6-6 6 6" /></template>
    <template v-else-if="props.name === 'grip'"><circle cx="9" cy="6" r="1.2" fill="currentColor" /><circle cx="15" cy="6" r="1.2" fill="currentColor" /><circle cx="9" cy="12" r="1.2" fill="currentColor" /><circle cx="15" cy="12" r="1.2" fill="currentColor" /><circle cx="9" cy="18" r="1.2" fill="currentColor" /><circle cx="15" cy="18" r="1.2" fill="currentColor" /></template>
    <template v-else-if="props.name === 'link'"><path d="M9.5 14.5 14.5 9.5" /><path d="M7.5 17.5H7a3.5 3.5 0 0 1 0-7h2M17 6.5h-.5a3.5 3.5 0 0 1 0 7h-2" /></template>
    <template v-else-if="props.name === 'file'"><path d="M6 3.5h7l5 5v12H6z" /><path d="M13 3.5v5h5" /></template>
    <template v-else-if="props.name === 'chevron-right'"><path d="m9 6 6 6-6 6" /></template>
    <template v-else-if="props.name === 'chevron-left'"><path d="m15 6-6 6 6 6" /></template>
    <template v-else-if="props.name === 'plus'"><path d="M12 5v14M5 12h14" /></template>
    <template v-else-if="props.name === 'check'"><path d="m5 12.5 4.5 4.5L19 7" /></template>
    <template v-else-if="props.name === 'close'"><path d="M6 6l12 12M18 6 6 18" /></template>
    <template v-else-if="props.name === 'refresh'"><path d="M20 12a8 8 0 1 1-2.4-5.7" /><path d="M20 4.5V10h-5.5" /></template>
    <template v-else-if="props.name === 'power'"><path d="M12 3.5v8" /><path d="M6.6 6.9a8 8 0 1 0 10.8 0" /></template>
    <template v-else-if="props.name === 'copy'"><rect x="8.5" y="8.5" width="11" height="11" rx="2" /><path d="M15.5 8.5v-3a2 2 0 0 0-2-2h-8a2 2 0 0 0-2 2v8a2 2 0 0 0 2 2h3" /></template>
    <template v-else-if="props.name === 'warning'"><path d="M12 3.5 21 19H3z" /><path d="M12 9.5v4.5M12 17h.01" /></template>
    <template v-else-if="props.name === 'board'"><rect x="3.5" y="4.5" width="17" height="15" rx="1.5" /><path d="M3.5 9h17M9 9v10.5" /></template>
    <template v-else-if="props.name === 'book'"><path d="M4 5.5A2.5 2.5 0 0 1 6.5 3H20v15H6.5A2.5 2.5 0 0 0 4 20.5z" /><path d="M4 18.5V5.5M8 7.5h8M8 11h6" /></template>
    <template v-else-if="props.name === 'external'"><path d="M14 4h6v6" /><path d="M20 4 10 14" /><path d="M18 14v4.5A1.5 1.5 0 0 1 16.5 20h-11A1.5 1.5 0 0 1 4 18.5v-11A1.5 1.5 0 0 1 5.5 6H10" /></template>
    <template v-else-if="props.name === 'spinner'"><circle cx="12" cy="12" r="8" opacity=".25" /><path d="M20 12a8 8 0 0 0-8-8" /></template>
    <template v-else-if="props.name === 'logout'"><path d="M14 5.5H6.5A1.5 1.5 0 0 0 5 7v10a1.5 1.5 0 0 0 1.5 1.5H14" /><path d="M17 8.5l3.5 3.5L17 15.5M20 12H10" /></template>

    <template v-else><circle cx="12" cy="12" r="8" /></template>
  </svg>
</template>
