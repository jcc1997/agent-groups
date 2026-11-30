<script setup lang="ts">
import Icon from './Icon.vue'
import Avatar from './ui/Avatar.vue'

const props = defineProps<{
  title: string
  subtitle?: string
  backLabel?: string
  avatarName?: string
  avatarSeed?: string
  onBack: () => void
  onConfig?: () => void
}>()
</script>

<template>
  <div class="contextbar">
    <button
      type="button"
      class="contextbar-back"
      :title="'返回 ' + (props.backLabel || '上一页')"
      :aria-label="'返回 ' + (props.backLabel || '上一页')"
      @click="props.onBack"
    >
      <Icon name="arrow-left" :size="18" />
    </button>
    <Avatar
      v-if="props.avatarName"
      :name="props.avatarName"
      :seed="props.avatarSeed || props.avatarName"
      size="sm"
      class="contextbar-avatar"
    />
    <div class="contextbar-copy">
      <span class="contextbar-title">{{ props.title }}</span>
      <span v-if="props.subtitle" class="contextbar-sub">{{ props.subtitle }}</span>
    </div>
    <button
      v-if="props.onConfig"
      type="button"
      class="contextbar-action"
      title="Leader 配置"
      aria-label="Leader 配置"
      @click="props.onConfig"
    ><Icon name="settings" :size="17" /></button>
  </div>
</template>
