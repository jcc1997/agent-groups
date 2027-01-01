<script setup lang="ts">
import { computed } from 'vue'
import type { LeadTimeBucketPoint, LeadTimeRange } from '../../api/dashboard'
import { chartTimeLabel, formatLeadSeconds } from '../../lib/dashboard'
import EmptyState from '../ui/EmptyState.vue'

const props = defineProps<{
  buckets: LeadTimeBucketPoint[]
  range: LeadTimeRange
  testId: string
}>()

const WIDTH = 320
const HEIGHT = 96
const PADDING = 10
const baseline = HEIGHT - PADDING

const hasData = computed(() =>
  props.buckets.some(
    (bucket) => bucket.count > 0 && (bucket.p50Seconds !== null || bucket.p90Seconds !== null),
  ),
)

const maxValue = computed(() => {
  let max = 1
  for (const bucket of props.buckets) {
    for (const value of [bucket.p50Seconds, bucket.p90Seconds]) {
      if (value !== null && value > max) max = value
    }
  }
  return max
})

const maxP90 = computed(() => {
  let max: number | null = null
  for (const bucket of props.buckets) {
    if (bucket.p90Seconds !== null && (max === null || bucket.p90Seconds > max)) {
      max = bucket.p90Seconds
    }
  }
  return max
})

function xFor(index: number): number {
  const n = props.buckets.length
  if (n <= 1) return WIDTH / 2
  return PADDING + ((WIDTH - 2 * PADDING) * index) / (n - 1)
}

function yFor(value: number): number {
  return HEIGHT - PADDING - ((HEIGHT - 2 * PADDING) * value) / maxValue.value
}

type Segment = { key: number; path?: string; dot?: { x: number; y: number } }

function segments(key: 'p50Seconds' | 'p90Seconds'): Segment[] {
  const out: Segment[] = []
  let run: Array<{ x: number; y: number }> = []
  const flush = () => {
    if (run.length > 1) {
      out.push({
        key: out.length,
        path: run.map((point) => `${point.x.toFixed(1)},${point.y.toFixed(1)}`).join(' '),
      })
    } else if (run.length === 1) {
      out.push({ key: out.length, dot: run[0] })
    }
    run = []
  }
  props.buckets.forEach((bucket, index) => {
    const value = bucket[key]
    if (bucket.count === 0 || value === null) {
      flush()
      return
    }
    run.push({ x: xFor(index), y: yFor(value) })
  })
  flush()
  return out
}

const p50Segments = computed(() => segments('p50Seconds'))
const p90Segments = computed(() => segments('p90Seconds'))
const first = computed(() => props.buckets[0])
const last = computed(() => props.buckets[props.buckets.length - 1])
</script>

<template>
  <figure class="leadtrend" :data-testid="props.testId">
    <figcaption class="leadtrend__head">
      <span class="leadtrend__title">趋势</span>
      <span class="leadtrend__legend">
        <span class="leadtrend__legend-item leadtrend__legend-item--p50">P50</span>
        <span class="leadtrend__legend-item leadtrend__legend-item--p90">P90</span>
      </span>
    </figcaption>
    <EmptyState
      v-if="!hasData"
      compact
      class="leadtrend__empty"
      title="暂无趋势"
      description="所选范围内还没有 accepted issue 样本。"
      :data-testid="`${props.testId}-empty`"
    />
    <template v-else>
      <svg
        class="leadtrend__svg"
        :viewBox="`0 0 ${WIDTH} ${HEIGHT}`"
        role="img"
        aria-label="Lead time 趋势"
      >
        <line
          :x1="PADDING"
          :x2="WIDTH - PADDING"
          :y1="baseline"
          :y2="baseline"
          class="leadtrend__axis"
        />
        <template v-for="segment in p90Segments" :key="`p90-${segment.key}`">
          <polyline
            v-if="segment.path"
            :points="segment.path"
            fill="none"
            class="leadtrend__line leadtrend__line--p90"
            stroke-width="1.4"
            stroke-linejoin="round"
            stroke-linecap="round"
          />
          <circle
            v-else-if="segment.dot"
            :cx="segment.dot.x"
            :cy="segment.dot.y"
            r="2.5"
            class="leadtrend__dot leadtrend__dot--p90"
          />
        </template>
        <template v-for="segment in p50Segments" :key="`p50-${segment.key}`">
          <polyline
            v-if="segment.path"
            :points="segment.path"
            fill="none"
            class="leadtrend__line leadtrend__line--p50"
            stroke-width="1.8"
            stroke-linejoin="round"
            stroke-linecap="round"
          />
          <circle
            v-else-if="segment.dot"
            :cx="segment.dot.x"
            :cy="segment.dot.y"
            r="3"
            class="leadtrend__dot leadtrend__dot--p50"
          />
        </template>
      </svg>
      <div class="leadtrend__axis-labels">
        <span>{{ first ? chartTimeLabel(first.at, props.range) : '' }}</span>
        <span class="leadtrend__peak">峰值 P90 {{ formatLeadSeconds(maxP90) }}</span>
        <span>{{ last ? chartTimeLabel(last.at, props.range) : '' }}</span>
      </div>
    </template>
  </figure>
</template>

<style scoped>
.leadtrend {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  margin: 0;
  min-width: 0;
  padding: var(--space-3-5) var(--space-4);
  border: 1px solid var(--hair);
  border-radius: var(--radius-lg);
  background: var(--sheet);
}
.leadtrend__head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: var(--space-2);
  min-width: 0;
}
.leadtrend__title {
  font-size: var(--font-size-12-5);
  font-weight: var(--font-weight-medium);
  color: var(--ink);
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.leadtrend__legend {
  display: inline-flex;
  align-items: center;
  gap: var(--space-2);
  flex: 0 0 auto;
  font-family: var(--mono);
  font-size: var(--font-size-9-5);
  color: var(--muted);
}
.leadtrend__legend-item {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
}
.leadtrend__legend-item::before {
  content: '';
  display: inline-block;
  width: 10px;
  height: 2px;
  border-radius: 1px;
}
.leadtrend__legend-item--p50::before {
  background: var(--copper);
}
.leadtrend__legend-item--p90::before {
  background: var(--ink-2);
}
.leadtrend__empty {
  display: grid;
  place-items: center;
  align-content: center;
  min-height: 96px;
  margin: 0;
}
.leadtrend__svg {
  display: block;
  width: 100%;
  height: auto;
  aspect-ratio: 320 / 96;
  overflow: visible;
}
.leadtrend__axis {
  stroke: var(--hair);
  stroke-width: 1;
}
.leadtrend__line--p50 {
  stroke: var(--copper);
}
.leadtrend__dot--p50 {
  fill: var(--copper);
}
.leadtrend__line--p90 {
  stroke: var(--ink-2);
}
.leadtrend__dot--p90 {
  fill: var(--ink-2);
}
.leadtrend__axis-labels {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: var(--space-2);
  font-family: var(--mono);
  font-size: var(--font-size-9-5);
  color: var(--muted);
}
.leadtrend__peak {
  color: var(--muted);
}
</style>
