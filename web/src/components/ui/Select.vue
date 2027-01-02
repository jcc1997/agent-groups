<script lang="ts">
export interface SelectOption {
  value: string | number
  label: string
  disabled?: boolean
}

let selectIdSeq = 0
</script>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'

defineOptions({ inheritAttrs: false })

const props = withDefaults(
  defineProps<{
    modelValue?: string | number | null
    options?: readonly SelectOption[]
    placeholder?: string
    disabled?: boolean
  }>(),
  {
    modelValue: null,
    options: () => [],
    placeholder: '',
    disabled: false,
  },
)

const emit = defineEmits<{
  (event: 'update:modelValue', value: string | number): void
  (event: 'change', value: string | number): void
}>()

const listboxId = `ui-select-listbox-${++selectIdSeq}`

const rootRef = ref<HTMLElement | null>(null)
const menuRef = ref<HTMLElement | null>(null)
const open = ref(false)
const activeIndex = ref(-1)

function sameValue(a: unknown, b: unknown): boolean {
  return String(a ?? '') === String(b ?? '')
}

const selectedIndex = computed(() =>
  props.options.findIndex((option) => sameValue(option.value, props.modelValue)),
)
const selectedOption = computed(() => (selectedIndex.value >= 0 ? props.options[selectedIndex.value] : undefined))
const displayLabel = computed(() => selectedOption.value?.label ?? props.placeholder)

function optionId(index: number): string {
  return `${listboxId}-option-${index}`
}

function isSelected(option: SelectOption): boolean {
  return sameValue(option.value, props.modelValue)
}

function firstEnabledIndex(): number {
  return props.options.findIndex((option) => !option.disabled)
}

function lastEnabledIndex(): number {
  for (let index = props.options.length - 1; index >= 0; index--) {
    if (!props.options[index]?.disabled) return index
  }
  return -1
}

function scrollActiveIntoView(): void {
  const menu = menuRef.value
  const index = activeIndex.value
  if (!menu || index < 0) return
  const item = menu.querySelectorAll<HTMLElement>('[role="option"]')[index]
  item?.scrollIntoView?.({ block: 'nearest' })
}

function openMenu(prefer: 'first' | 'last' = 'first'): void {
  if (props.disabled || !props.options.length) return
  open.value = true
  const current = selectedIndex.value
  if (current >= 0 && !props.options[current]?.disabled) {
    activeIndex.value = current
  } else {
    activeIndex.value = prefer === 'last' ? lastEnabledIndex() : firstEnabledIndex()
  }
  void nextTick(scrollActiveIntoView)
}

function closeMenu(): void {
  open.value = false
  activeIndex.value = -1
}

function toggleMenu(): void {
  if (open.value) closeMenu()
  else openMenu('first')
}

function moveActive(delta: 1 | -1): void {
  const count = props.options.length
  if (!count) return
  let index = activeIndex.value
  for (let step = 0; step < count; step++) {
    index = (index + delta + count) % count
    if (!props.options[index]?.disabled) {
      activeIndex.value = index
      void nextTick(scrollActiveIntoView)
      return
    }
  }
}

function hover(index: number): void {
  if (!props.options[index]?.disabled) activeIndex.value = index
}

function choose(option: SelectOption): void {
  if (option.disabled) return
  closeMenu()
  if (!sameValue(option.value, props.modelValue)) {
    emit('update:modelValue', option.value)
    emit('change', option.value)
  }
}

function chooseActive(): void {
  const option = props.options[activeIndex.value]
  if (option) choose(option)
}

function onKeydown(event: KeyboardEvent): void {
  if (props.disabled) return
  const { key } = event
  if (!open.value) {
    if (key === 'ArrowDown' || key === 'Enter' || key === ' ') {
      event.preventDefault()
      openMenu('first')
    } else if (key === 'ArrowUp') {
      event.preventDefault()
      openMenu('last')
    }
    return
  }
  switch (key) {
    case 'ArrowDown':
      event.preventDefault()
      moveActive(1)
      break
    case 'ArrowUp':
      event.preventDefault()
      moveActive(-1)
      break
    case 'Home':
      event.preventDefault()
      activeIndex.value = firstEnabledIndex()
      void nextTick(scrollActiveIntoView)
      break
    case 'End':
      event.preventDefault()
      activeIndex.value = lastEnabledIndex()
      void nextTick(scrollActiveIntoView)
      break
    case 'Enter':
    case ' ':
      event.preventDefault()
      chooseActive()
      break
    case 'Escape':
      event.preventDefault()
      event.stopPropagation()
      closeMenu()
      break
    case 'Tab':
      closeMenu()
      break
  }
}

function onDocumentMousedown(event: MouseEvent): void {
  if (!open.value) return
  const root = rootRef.value
  const target = event.target
  if (root && target instanceof Node && root.contains(target)) return
  closeMenu()
}

watch(
  () => props.disabled,
  (disabled) => {
    if (disabled) closeMenu()
  },
)

onMounted(() => document.addEventListener('mousedown', onDocumentMousedown))
onBeforeUnmount(() => document.removeEventListener('mousedown', onDocumentMousedown))
</script>

<template>
  <div ref="rootRef" class="ui-select" :class="{ 'ui-select--open': open }">
    <button
      v-bind="$attrs"
      type="button"
      class="ui-control ui-select-trigger"
      role="combobox"
      aria-haspopup="listbox"
      :aria-expanded="open ? 'true' : 'false'"
      :aria-controls="listboxId"
      :aria-activedescendant="open && activeIndex >= 0 ? optionId(activeIndex) : undefined"
      :disabled="props.disabled"
      @click="toggleMenu"
      @keydown="onKeydown"
    >
      <span class="ui-select-value" :class="{ 'is-placeholder': !selectedOption }">{{ displayLabel }}</span>
      <svg
        class="ui-select-chevron"
        width="12"
        height="12"
        viewBox="0 0 24 24"
        fill="none"
        stroke="currentColor"
        stroke-width="1.8"
        stroke-linecap="round"
        stroke-linejoin="round"
        aria-hidden="true"
      >
        <path d="m6 9 6 6 6-6" />
      </svg>
    </button>
    <ul v-if="open" :id="listboxId" ref="menuRef" class="ui-select-menu" role="listbox">
      <li
        v-for="(option, index) in props.options"
        :id="optionId(index)"
        :key="String(option.value)"
        role="option"
        :data-value="String(option.value)"
        :aria-selected="isSelected(option) ? 'true' : 'false'"
        :aria-disabled="option.disabled ? 'true' : undefined"
        class="ui-select-option"
        :class="{
          'is-active': index === activeIndex,
          'is-selected': isSelected(option),
          'is-disabled': option.disabled,
        }"
        @mousedown.prevent
        @mouseenter="hover(index)"
        @click="choose(option)"
      >
        <span class="ui-select-option-label">{{ option.label }}</span>
        <svg
          v-if="isSelected(option)"
          class="ui-select-check"
          width="12"
          height="12"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          stroke-width="2"
          stroke-linecap="round"
          stroke-linejoin="round"
          aria-hidden="true"
        >
          <path d="m5 12.5 4.5 4.5L19 7" />
        </svg>
      </li>
    </ul>
  </div>
</template>

<style scoped>
.ui-select {
  position: relative;
  display: inline-block;
  min-width: 120px;
  max-width: 100%;
  vertical-align: middle;
}
.ui-select-trigger {
  display: inline-flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  width: 100%;
  height: 30px;
  padding: 0 var(--space-2-5);
  border: 1px solid var(--hair-strong);
  border-radius: var(--radius-md);
  background: var(--paper);
  color: var(--ink);
  font-size: var(--font-size-12-5);
  line-height: var(--line-height-1-2);
  text-align: left;
  cursor: pointer;
  transition:
    border-color 0.15s var(--ease),
    background-color 0.15s var(--ease),
    box-shadow 0.15s var(--ease);
}
.ui-select-trigger:hover:not(:disabled) {
  border-color: var(--ink-2);
  background: var(--sheet);
}
.ui-select-trigger:focus-visible {
  outline: none;
  border-color: var(--copper);
  box-shadow: var(--focus-ring);
}
.ui-select-trigger:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}
.ui-select--open .ui-select-trigger {
  border-color: var(--copper);
  background: var(--sheet);
  box-shadow: 0 0 0 3px rgba(160, 78, 44, 0.12);
}
.ui-select-value {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.ui-select-value.is-placeholder {
  color: var(--muted);
}
.ui-select-chevron {
  flex: 0 0 auto;
  color: var(--muted);
  transition: transform 0.16s var(--ease);
}
.ui-select--open .ui-select-chevron {
  transform: rotate(180deg);
  color: var(--copper);
}
.ui-select-menu {
  position: absolute;
  top: calc(100% + 4px);
  left: 0;
  z-index: var(--z-dropdown);
  display: grid;
  gap: var(--space-0-25);
  min-width: 100%;
  max-height: 240px;
  margin: 0;
  padding: var(--space-1);
  overflow: auto;
  list-style: none;
  border: 1px solid var(--hair-strong);
  border-radius: var(--radius-lg);
  background: var(--sheet);
  box-shadow: var(--shadow);
}
.ui-select-option {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  padding: var(--space-1-5) var(--space-2);
  border-radius: var(--radius-sm);
  color: var(--ink-2);
  font-size: var(--font-size-12-5);
  white-space: nowrap;
  cursor: pointer;
}
.ui-select-option.is-active {
  background: var(--sheet-2);
  color: var(--ink);
}
.ui-select-option.is-selected {
  color: var(--copper-ink);
  font-weight: var(--font-weight-medium);
}
.ui-select-option.is-disabled {
  color: var(--muted);
  opacity: 0.55;
  cursor: not-allowed;
}
.ui-select-check {
  flex: 0 0 auto;
  color: var(--copper);
}
/* issue #136 (<=720): the shared Select trigger matches the phone control height. */
@media (max-width: 720px) {
  .ui-select-trigger { height: var(--control-height); }
  /* issue #139 (<=720): trigger + option rows use the 16px phone floor. */
  .ui-select-trigger,
  .ui-select-option { font-size: var(--control-font-size); }
}
</style>
