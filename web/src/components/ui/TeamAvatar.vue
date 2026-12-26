<script setup lang="ts">
import { computed } from 'vue'
import Avatar from './Avatar.vue'

/**
 * Team avatar: a rounded square made of up to four member avatars (Slack /
 * Feishu style). Falls back to a single avatar for one member and to a generic
 * placeholder when a room has no named members yet.
 */
const props = defineProps<{
  /** Team members in display order; only the first four are drawn. */
  members: readonly { id: string; name: string }[]
  /** Fallback display name for zero/one-member rooms (usually the leader). */
  name?: string
  seed?: string | number
  /** Accessible/tooltip label; usually the room name ("小周 的 Office"). */
  title?: string
  /** sm = 24, md = 28, lg = 32 (matches Avatar). */
  size?: 'sm' | 'md' | 'lg'
}>()

const shown = computed(() =>
  (props.members ?? []).filter((member) => member.id || member.name).slice(0, 4),
)
const layout = computed(() => {
  const count = shown.value.length
  if (count === 2) return 'two'
  if (count === 3) return 'three'
  if (count === 4) return 'four'
  return 'single'
})
const classes = computed(() => [
  'team-avatar',
  'ui-team-avatar',
  props.size === 'sm' ? 'ui-team-avatar--sm' : props.size === 'lg' ? 'ui-team-avatar--lg' : 'ui-team-avatar--md',
  `team-avatar--${layout.value}`,
])
const label = computed(() => props.title || props.name || '团队')
</script>

<template>
  <span
    :class="classes"
    data-testid="team-avatar"
    role="img"
    :title="label"
    :aria-label="label"
  >
    <span v-if="shown.length > 1" class="team-avatar-grid" aria-hidden="true">
      <span v-for="member in shown" :key="member.id || member.name" class="team-avatar-cell">
        <Avatar :name="member.name" :seed="member.id || member.name" size="sm" />
      </span>
    </span>
    <Avatar
      v-else-if="shown.length === 1"
      :name="shown[0]!.name"
      :seed="shown[0]!.id || shown[0]!.name"
      size="lg"
      class="team-avatar-single"
    />
    <Avatar
      v-else-if="props.name"
      :name="props.name"
      :seed="props.seed ?? props.name"
      size="lg"
      class="team-avatar-single"
    />
    <span v-else class="team-avatar-empty" aria-hidden="true">团</span>
  </span>
</template>

<style scoped>
.team-avatar {
  display: inline-grid;
  place-items: stretch;
  flex: 0 0 auto;
  overflow: hidden;
  border: 1px solid var(--hair-strong);
  border-radius: 22%;
  background: var(--paper);
  box-sizing: border-box;
}
.ui-team-avatar--sm { width: 24px; height: 24px; }
.ui-team-avatar--md { width: 28px; height: 28px; }
.ui-team-avatar--lg { width: 32px; height: 32px; }

.team-avatar-grid {
  display: grid;
  width: 100%;
  height: 100%;
  gap: 1px;
  background: var(--hair);
}
.team-avatar--two .team-avatar-grid { grid-template-columns: 1fr 1fr; grid-template-rows: 1fr; }
.team-avatar--three .team-avatar-grid,
.team-avatar--four .team-avatar-grid { grid-template-columns: 1fr 1fr; grid-template-rows: 1fr 1fr; }

.team-avatar-cell {
  min-width: 0;
  min-height: 0;
  display: block;
  overflow: hidden;
  background: var(--paper);
}
.team-avatar-cell :deep(.avatar) {
  width: 100%;
  height: 100%;
  border: 0;
  border-radius: 0;
  font-size: 0;
}
.team-avatar-cell :deep(.avatar-img) {
  width: 100%;
  height: 100%;
  border-radius: 0;
  image-rendering: pixelated;
}
.team-avatar-single { width: 100%; height: 100%; border: 0; border-radius: 0; }
.team-avatar-empty {
  display: grid;
  place-items: center;
  width: 100%;
  height: 100%;
  background: var(--sheet-2);
  color: var(--muted);
  font-family: var(--serif);
  font-size: 13px;
  line-height: 1;
}
.ui-team-avatar--sm .team-avatar-empty { font-size: 10px; }
</style>
