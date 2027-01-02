<script setup lang="ts">
import { computed } from 'vue'
import type { DashboardRange } from '../../api/dashboard'
import { chartGeometry, chartTimeLabel, formatTokenTotal } from '../../lib/dashboard'
import EmptyState from '../ui/EmptyState.vue'

const props = defineProps<{
  title: string
  /** `value: null` is a gap (no data): nothing is drawn and it adds nothing to totals. */
  points: ReadonlyArray<{ at: string; value: number | null }>
  range: DashboardRange
  testId: string
  tone?: 'copper' | 'green' | 'ink'
  unit?: 'count' | 'token'
  /** Optional caption under the chart (e.g. data start / missing done time). */
  note?: string
}>()

const WIDTH = 320
const HEIGHT = 96
const PADDING = 10

// Gaps scale as 0 for the y-axis but are never drawn.
const geometry = computed(() =>
  chartGeometry(
    props.points.map((point) => point.value ?? 0),
    WIDTH,
    HEIGHT,
    PADDING,
  ),
)
const hasData = computed(() => props.points.some((point) => point.value !== null))
const total = computed(() =>
  props.points.reduce((sum, point) => sum + (point.value ?? 0), 0),
)
const totalLabel = computed(() =>
  props.unit === 'token' ? formatTokenTotal(total.value) : String(Math.round(total.value)),
)
// Split into runs of consecutive real values: a gap breaks the line instead of
// bridging it. A run of one real value is drawn as a dot.
const segments = computed(() => {
  const out: Array<{ key: number; path?: string; dot?: { x: number; y: number } }> = []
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
  props.points.forEach((point, index) => {
    if (point.value === null) flush()
    else run.push(geometry.value.points[index]!)
  })
  flush()
  return out
})
const baseline = HEIGHT - PADDING
const stroke = computed(() =>
  props.tone === 'green'
    ? 'var(--green)'
    : props.tone === 'ink'
      ? 'var(--ink-2)'
      : 'var(--copper)',
)
const maxLabel = computed(() =>
  props.unit === 'token' ? formatTokenTotal(geometry.value.max) : String(Math.round(geometry.value.max)),
)
// Axis labels use the first and last bucket of the range, gaps included, so the
// selected range always reads as complete.
const first = computed(() => props.points[0])
const last = computed(() => props.points[props.points.length - 1])
</script>

<template>
  <figure class="dash-chart" :data-testid="props.testId">
    <figcaption class="dash-chart__head">
      <span class="dash-chart__title">{{ props.title }}</span>
      <span class="dash-chart__total" :title="`合计 ${total}`">{{ totalLabel }}</span>
    </figcaption>
    <EmptyState
      v-if="!hasData"
      compact
      class="dash-chart__empty"
      title="暂无数据"
      :data-testid="`${props.testId}-empty`"
    />
    <template v-else>
      <svg
        class="dash-chart__svg"
        :viewBox="`0 0 ${WIDTH} ${HEIGHT}`"
        role="img"
        :aria-label="props.title"
      >
        <line
          :x1="PADDING"
          :x2="WIDTH - PADDING"
          :y1="baseline"
          :y2="baseline"
          class="dash-chart__axis"
        />
        <template v-for="segment in segments" :key="segment.key">
          <polyline
            v-if="segment.path"
            :points="segment.path"
            fill="none"
            :stroke="stroke"
            stroke-width="1.8"
            stroke-linejoin="round"
            stroke-linecap="round"
          />
          <circle
            v-else-if="segment.dot"
            :cx="segment.dot.x"
            :cy="segment.dot.y"
            r="3"
            :fill="stroke"
          />
        </template>
      </svg>
      <div class="dash-chart__axis-labels">
        <span>{{ first ? chartTimeLabel(first.at, props.range) : '' }}</span>
        <span class="dash-chart__max">峰值 {{ maxLabel }}</span>
        <span>{{ last ? chartTimeLabel(last.at, props.range) : '' }}</span>
      </div>
    </template>
    <p v-if="props.note" class="dash-chart__note" :data-testid="`${props.testId}-note`">
      {{ props.note }}
    </p>
  </figure>
</template>

<style scoped>
.dash-chart {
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
.dash-chart__head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: var(--space-2);
  min-width: 0;
}
.dash-chart__title {
  font-size: var(--font-size-12-5);
  font-weight: var(--font-weight-medium);
  color: var(--ink);
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.dash-chart__total {
  flex: 0 0 auto;
  font-family: var(--mono);
  font-size: var(--font-size-sm);
  color: var(--ink-2);
}
.dash-chart__empty {
  display: grid;
  place-items: center;
  align-content: center;
  min-height: 96px;
  margin: 0;
}
.dash-chart__svg {
  display: block;
  width: 100%;
  height: auto;
  aspect-ratio: 320 / 96;
  overflow: visible;
}
.dash-chart__axis {
  stroke: var(--hair);
  stroke-width: 1;
}
.dash-chart__axis-labels {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: var(--space-2);
  font-family: var(--mono);
  font-size: var(--font-size-9-5);
  color: var(--muted);
}
.dash-chart__max {
  color: var(--muted);
}
.dash-chart__note {
  margin: 0;
  font-size: var(--font-size-10-5);
  line-height: var(--line-height-base);
  color: var(--muted);
}

/* #125 M13: mobile meta font-size floor (<=720) */
@media (max-width: 720px) {
  .dash-chart__axis-labels,
  .dash-chart__note {
    font-size: 11px;
  }
}
</style>
