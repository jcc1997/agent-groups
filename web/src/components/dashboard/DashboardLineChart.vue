<script setup lang="ts">
import { computed } from 'vue'
import type { DashboardRange } from '../../api/dashboard'
import { chartGeometry, chartTimeLabel, formatTokenTotal } from '../../lib/dashboard'

const props = defineProps<{
  title: string
  points: ReadonlyArray<{ at: string; value: number }>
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

const geometry = computed(() =>
  chartGeometry(
    props.points.map((point) => point.value),
    WIDTH,
    HEIGHT,
    PADDING,
  ),
)
const hasData = computed(() => props.points.length > 0)
const total = computed(() => props.points.reduce((sum, point) => sum + point.value, 0))
const totalLabel = computed(() =>
  props.unit === 'token' ? formatTokenTotal(total.value) : String(Math.round(total.value)),
)
const polyline = computed(() =>
  geometry.value.points
    .map((point) => `${point.x.toFixed(1)},${point.y.toFixed(1)}`)
    .join(' '),
)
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
const first = computed(() => props.points[0])
const last = computed(() => props.points[props.points.length - 1])
const onlyPoint = computed(() =>
  props.points.length === 1 && geometry.value.points.length === 1
    ? geometry.value.points[0]
    : undefined,
)
</script>

<template>
  <figure class="dash-chart" :data-testid="props.testId">
    <figcaption class="dash-chart__head">
      <span class="dash-chart__title">{{ props.title }}</span>
      <span class="dash-chart__total" :title="`合计 ${total}`">{{ totalLabel }}</span>
    </figcaption>
    <p v-if="!hasData" class="dash-chart__empty" :data-testid="`${props.testId}-empty`">
      暂无数据
    </p>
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
        <polyline
          v-if="props.points.length > 1"
          :points="polyline"
          fill="none"
          :stroke="stroke"
          stroke-width="1.8"
          stroke-linejoin="round"
          stroke-linecap="round"
        />
        <circle
          v-else-if="onlyPoint"
          :cx="onlyPoint.x"
          :cy="onlyPoint.y"
          r="3"
          :fill="stroke"
        />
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
  border-radius: 8px;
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
  font-size: 12.5px;
  font-weight: 500;
  color: var(--ink);
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.dash-chart__total {
  flex: 0 0 auto;
  font-family: var(--mono);
  font-size: 11px;
  color: var(--ink-2);
}
.dash-chart__empty {
  display: grid;
  place-items: center;
  min-height: 96px;
  margin: 0;
  font-size: 11px;
  color: var(--muted);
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
  font-size: 9.5px;
  color: var(--muted);
}
.dash-chart__max {
  color: var(--muted);
}
.dash-chart__note {
  margin: 0;
  font-size: 10.5px;
  line-height: 1.5;
  color: var(--muted);
}
</style>
