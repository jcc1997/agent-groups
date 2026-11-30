<script setup lang="ts">
import { computed, ref } from 'vue'
import Button from '../ui/Button.vue'

const props = defineProps<{
  acceptance: {
    title: string
    summary: string
    verify: string[]
    evidence: string[]
    limits: string
  }
}>()

const decision = ref<'pending' | 'approved' | 'rejected'>('pending')
const statusLabel = computed(() =>
  decision.value === 'approved' ? '已通过' : decision.value === 'rejected' ? '已打回' : '等待你验收',
)
</script>

<template>
  <div class="msg-card acceptance-card" :class="decision">
    <div class="acceptance-card-head">
      <span class="acceptance-kicker">验收 · 已自验</span>
      <span class="acceptance-status">{{ statusLabel }}</span>
    </div>
    <div class="acceptance-title">{{ props.acceptance.title }}</div>
    <p class="acceptance-summary">{{ props.acceptance.summary }}</p>

    <div class="acceptance-section">
      <div class="acceptance-label">怎么验证</div>
      <ol class="acceptance-list">
        <li v-for="step in props.acceptance.verify" :key="step">{{ step }}</li>
      </ol>
    </div>
    <div class="acceptance-section">
      <div class="acceptance-label">证据</div>
      <ul class="acceptance-list">
        <li v-for="item in props.acceptance.evidence" :key="item">{{ item }}</li>
      </ul>
    </div>
    <div class="acceptance-section">
      <div class="acceptance-label">已知限制</div>
      <p class="acceptance-limits">{{ props.acceptance.limits }}</p>
    </div>

    <div v-if="decision === 'pending'" class="acceptance-actions">
      <Button size="sm" :on-click="() => decision = 'rejected'">打回</Button>
      <Button size="sm" variant="solid" :on-click="() => decision = 'approved'">通过</Button>
    </div>
  </div>
</template>

<style scoped>
.acceptance-card { max-width: 560px; padding: var(--space-3-5) var(--space-4); }
.acceptance-card.approved { border-left-color: var(--green); }
.acceptance-card.rejected { border-left-color: var(--red); }
.acceptance-card-head { display: flex; align-items: center; justify-content: space-between; gap: var(--space-3); }
.acceptance-kicker { font-family: var(--mono); font-size: 8.5px; letter-spacing: .08em; color: var(--copper); }
.acceptance-status { font-family: var(--mono); font-size: 8.5px; color: var(--muted); }
.acceptance-title { font-family: var(--serif); font-size: 20px; line-height: 1.25; margin: var(--space-2) 0 var(--space-1-5); }
.acceptance-summary { margin: 0; font-size: 12px; line-height: 1.7; color: var(--ink-2); }
.acceptance-section { margin-top: var(--space-3); }
.acceptance-label { font-family: var(--mono); font-size: 8.5px; letter-spacing: .08em; color: var(--muted); margin-bottom: var(--space-1); }
.acceptance-list { margin: 0; padding-left: var(--space-4-5); font-size: 12px; line-height: 1.7; }
.acceptance-limits { margin: 0; font-size: 12px; line-height: 1.7; color: var(--ink-2); }
.acceptance-actions { display: flex; justify-content: flex-end; gap: var(--space-1-5); margin-top: var(--space-3); }
@media (max-width: 720px) {
  .acceptance-card { max-width: none; padding: var(--space-3) var(--space-3-5); }
}
</style>
