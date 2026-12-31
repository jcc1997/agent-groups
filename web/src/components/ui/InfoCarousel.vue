<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import Button from './Button.vue'

/**
 * Small reusable explainer carousel: slide content comes only from props,
 * with indicator dots, prev/next buttons and a `current / total` counter.
 * No dependencies; every control is a plain button so it is easy to test.
 */
interface CarouselSlide {
  kicker?: string
  title: string
  body?: string
  points?: string[]
}

const props = withDefaults(
  defineProps<{
    slides: CarouselSlide[]
    initial?: number
    testId?: string
    ariaLabel?: string
  }>(),
  { initial: 0, testId: 'info-carousel', ariaLabel: '说明' },
)

const emit = defineEmits<{ (event: 'update:index', value: number): void }>()

const count = computed(() => props.slides.length)
const index = ref(clampIndex(props.initial))
const current = computed<CarouselSlide | null>(() => props.slides[index.value] ?? null)

function clampIndex(value: number): number {
  if (!props.slides.length) return 0
  if (value < 0) return props.slides.length - 1
  if (value >= props.slides.length) return 0
  return value
}

function goTo(next: number): void {
  if (count.value <= 1) return
  index.value = clampIndex(next)
  emit('update:index', index.value)
}

function prev(): void {
  goTo(index.value - 1)
}

function next(): void {
  goTo(index.value + 1)
}

watch(
  () => props.slides.length,
  () => {
    index.value = clampIndex(index.value)
  },
)
</script>

<template>
  <section class="info-carousel" :data-testid="testId" :aria-label="ariaLabel">
    <div v-if="current" class="info-carousel-slide" data-testid="info-carousel-slide" aria-live="polite">
      <span v-if="current.kicker" class="info-carousel-kicker">{{ current.kicker }}</span>
      <h2 class="info-carousel-title" data-testid="info-carousel-title">{{ current.title }}</h2>
      <p v-if="current.body" class="info-carousel-body" data-testid="info-carousel-body">{{ current.body }}</p>
      <ul v-if="current.points?.length" class="info-carousel-points" data-testid="info-carousel-points">
        <li v-for="point in current.points" :key="point">{{ point }}</li>
      </ul>
    </div>
    <div class="info-carousel-foot">
      <div class="info-carousel-dots" role="tablist" :aria-label="`${ariaLabel}分页`">
        <button
          v-for="(slide, i) in slides"
          :key="`${i}-${slide.title}`"
          type="button"
          class="info-carousel-dot"
          :class="{ 'is-active': i === index }"
          data-testid="info-carousel-dot"
          :data-index="i"
          role="tab"
          :aria-label="`第 ${i + 1} 页：${slide.title}`"
          :aria-selected="i === index ? 'true' : 'false'"
          @click="goTo(i)"
        />
      </div>
      <span class="info-carousel-count mono" data-testid="info-carousel-count">{{ index + 1 }} / {{ count }}</span>
      <div class="info-carousel-actions">
        <Button
          variant="outline"
          size="sm"
          data-testid="info-carousel-prev"
          :disabled="count <= 1"
          @click="prev"
        >
          上一页
        </Button>
        <Button
          variant="outline"
          size="sm"
          data-testid="info-carousel-next"
          :disabled="count <= 1"
          @click="next"
        >
          下一页
        </Button>
      </div>
    </div>
  </section>
</template>

<style scoped>
.info-carousel {
  display: grid;
  gap: var(--space-3);
  padding: var(--space-3-5) var(--space-4);
  border: 1px solid var(--hair);
  border-radius: var(--radius-lg);
  background: var(--sheet);
  min-width: 0;
}

.info-carousel-slide {
  display: grid;
  gap: var(--space-1-5);
  min-height: 78px;
}

.info-carousel-kicker {
  font-family: var(--mono);
  font-size: var(--font-size-2xs);
  letter-spacing: .08em;
  color: var(--muted);
}

.info-carousel-title {
  margin: 0;
  font-family: var(--serif);
  font-size: var(--font-size-17);
  font-weight: var(--font-weight-medium);
  line-height: var(--line-height-1-35);
  color: var(--ink);
}

.info-carousel-body {
  margin: 0;
  font-size: var(--font-size-md);
  line-height: var(--line-height-1-75);
  color: var(--ink-2);
  overflow-wrap: anywhere;
}

.info-carousel-points {
  margin: 0;
  padding-left: var(--space-4);
  display: grid;
  gap: var(--space-1);
  font-size: var(--font-size-sm);
  line-height: var(--line-height-1-65);
  color: var(--ink-2);
}

.info-carousel-foot {
  display: flex;
  align-items: center;
  gap: var(--space-2-5);
  padding-top: var(--space-2);
  border-top: 1px solid var(--hair);
}

.info-carousel-dots {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1-25);
}

.info-carousel-dot {
  width: 7px;
  height: 7px;
  padding: 0;
  border: 0;
  border-radius: var(--radius-circle);
  background: var(--hair-strong);
  cursor: pointer;
  transition: background .15s var(--ease), transform .15s var(--ease);
}

.info-carousel-dot.is-active {
  background: var(--copper);
  transform: scale(1.15);
}

.info-carousel-dot:focus-visible {
  outline: var(--focus-outline);
  outline-offset: 2px;
}

.info-carousel-count {
  font-size: var(--font-size-2xs);
  color: var(--muted);
  letter-spacing: .06em;
}

.info-carousel-actions {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1-5);
  margin-left: auto;
}

@media (max-width: 720px) {
  .info-carousel {
    padding: var(--space-3);
  }

  .info-carousel-title {
    font-size: var(--font-size-15);
  }
}
</style>
