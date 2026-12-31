<script lang="ts">
let modelPickerIdSeq = 0
</script>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { matchesModelQuery, modelSourceBadge, type ModelOption, type ModelSource } from '../../lib/models'

/**
 * Searchable model picker used by CreateLeaderDialog (and reusable for other
 * agent forms). Renders an inline, always-visible candidate list — no popup,
 * no teleport — so it stays inside the dialog flow on 390px screens.
 *
 * - rows: a pinned "runtime 默认" row, filtered candidate rows (click to
 *   select), and a trailing "use as custom value" row when the search text
 *   does not match any candidate id exactly;
 * - submit value is always the raw model id; the friendly label is display
 *   only;
 * - `error` + `retry` surface a failed model-list fetch while keeping the
 *   (possibly stale) candidate list + default/custom entry usable;
 * - `resetKey` (node/runtime switch) clears the search box; refreshing the
 *   `options` list in place keeps the typed search and only re-anchors the
 *   active row when it falls out of bounds.
 */
const props = withDefaults(
  defineProps<{
    options: ModelOption[]
    modelValue?: string
    /** Runtime-level source stamped on candidate rows and the selected chip. */
    source?: ModelSource
    error?: string
    hint?: string
    loading?: boolean
    retrying?: boolean
    /** Changing this resets the search box (node/runtime switch). */
    resetKey?: string
    /** Accessible name for the search box; callers pass their context. */
    inputLabel?: string
  }>(),
  { modelValue: '', source: undefined, error: '', hint: '', loading: false, retrying: false, resetKey: '', inputLabel: '搜索模型' },
)

const emit = defineEmits<{
  (event: 'update:modelValue', value: string): void
  (event: 'retry'): void
}>()

const search = ref('')
const activeIndex = ref(0)
const listboxId = `model-listbox-${++modelPickerIdSeq}`
function optionId(index: number): string {
  return `${listboxId}-option-${index}`
}

const filtered = computed(() =>
  props.options.filter((option) => matchesModelQuery(option.id, option.label, search.value)),
)

/** The search box doubles as the custom-model entry: any text that is not an
 * existing candidate id becomes a "use as custom value" row. */
const customValue = computed(() => search.value.trim())
const customRowValue = computed(() => {
  const value = customValue.value
  if (!value) return ''
  return props.options.some((option) => option.id === value) ? '' : value
})

interface PickerRow {
  key: string
  kind: 'default' | 'option' | 'custom'
  value: string
  label: string
  id?: string
}

const rows = computed<PickerRow[]>(() => {
  const out: PickerRow[] = [{ key: '__default__', kind: 'default', value: '', label: 'runtime 默认' }]
  for (const option of filtered.value) {
    out.push({ key: option.id, kind: 'option', value: option.id, label: option.label, id: option.id })
  }
  if (customRowValue.value) {
    out.push({ key: '__custom__', kind: 'custom', value: customRowValue.value, label: `使用自定义模型 “${customRowValue.value}”` })
  }
  return out
})

/** Only reference an option id that is actually rendered (not during loading). */
const activeOptionId = computed(() =>
  !props.loading && rows.value[activeIndex.value] ? optionId(activeIndex.value) : undefined,
)

const selectedKey = computed(() => {
  if (!props.modelValue) return '__default__'
  if (optionsHave(props.modelValue)) return props.modelValue
  // A custom value typed into the search box highlights its custom row.
  return customRowValue.value && props.modelValue === customRowValue.value ? '__custom__' : props.modelValue
})

function optionsHave(id: string): boolean {
  return props.options.some((option) => option.id === id)
}
const selectedOption = computed(() => props.options.find((option) => option.id === props.modelValue))
const selectedLabel = computed(() => selectedOption.value?.label ?? props.modelValue)

// A node/runtime switch restarts the search. Options refreshing in the
// background (new array reference or new content, same resetKey) must not
// wipe what the user is typing, so this watches `resetKey` only.
let resettingSearch = false
watch(
  () => props.resetKey,
  () => {
    resettingSearch = search.value !== ''
    search.value = ''
    activeIndex.value = 0
  },
)
// Typing makes the first match (or the custom row) the Enter target, so
// searching "hy4" + Enter picks HY4 Flash instead of the pinned default row.
// A reset key change clears the box on purpose and keeps the default row active.
watch(search, () => {
  if (resettingSearch) {
    resettingSearch = false
    return
  }
  activeIndex.value = rows.value.length > 1 ? 1 : 0
})
// Background option refreshes only re-anchor the active row when the current
// index no longer points at a rendered row (e.g. the matched models vanished).
watch(
  () => props.options.map((option) => option.id).join('\n'),
  () => {
    if (activeIndex.value >= rows.value.length) activeIndex.value = 0
  },
)
// Keep the keyboard-active row inside the list when rows shrink.
watch(
  () => rows.value.length,
  (length) => {
    if (activeIndex.value >= length) activeIndex.value = 0
  },
)

function select(value: string): void {
  emit('update:modelValue', value)
}

function move(delta: number): void {
  if (!rows.value.length) return
  activeIndex.value = (activeIndex.value + delta + rows.value.length) % rows.value.length
}

function pickActive(): void {
  const row = rows.value[activeIndex.value]
  if (row) select(row.value)
}

function onSearchKeydown(event: KeyboardEvent): void {
  if (event.key === 'ArrowDown') {
    event.preventDefault()
    move(1)
  } else if (event.key === 'ArrowUp') {
    event.preventDefault()
    move(-1)
  } else if (event.key === 'Enter') {
    // Never submit the surrounding form from the search box.
    event.preventDefault()
    pickActive()
  } else if (event.key === 'Escape') {
    search.value = ''
  }
}
</script>

<template>
  <div class="model-picker" data-testid="model-picker">
    <input
      v-model="search"
      class="input ui-control"
      type="text"
      role="combobox"
      data-testid="model-search-input"
      :aria-label="props.inputLabel"
      aria-autocomplete="list"
      aria-haspopup="listbox"
      aria-expanded="true"
      :aria-controls="listboxId"
      :aria-activedescendant="activeOptionId"
      placeholder="搜索模型（名称或 ID），回车选中的候选"
      autocomplete="off"
      @keydown="onSearchKeydown"
    />
    <p v-if="props.error" class="model-error" data-testid="model-fetch-error" role="alert">{{ props.error }}</p>
    <button
      v-if="props.error"
      type="button"
      class="btn model-retry"
      data-testid="model-retry"
      :disabled="props.retrying"
      @click="emit('retry')"
    >
      {{ props.retrying ? '重试中…' : '重试获取模型列表' }}
    </button>
    <div
      :id="listboxId"
      class="model-list"
      data-testid="model-option-list"
      role="listbox"
      aria-label="模型候选列表"
    >
      <p v-if="props.loading" class="model-note" data-testid="model-loading">正在获取模型列表…</p>
      <template v-else>
        <button
          v-for="(row, index) in rows"
          :id="optionId(index)"
          :key="row.key"
          type="button"
          class="model-option"
          :class="{ 'is-active': index === activeIndex, 'is-selected': selectedKey === row.key }"
          :data-testid="row.kind === 'default' ? 'model-option-default' : row.kind === 'custom' ? 'model-option-custom' : 'model-option'"
          :data-model-id="row.value"
          role="option"
          :aria-selected="selectedKey === row.key"
          @mouseenter="activeIndex = index"
          @click="select(row.value)"
        >
          <span class="model-option-label">{{ row.label }}</span>
          <span v-if="row.kind === 'option'" class="model-option-id">{{ row.id }}</span>
          <span
            v-if="row.kind === 'option' && props.source"
            class="model-badge"
            :class="`model-badge--${props.source}`"
            data-testid="model-source-badge"
          >{{ modelSourceBadge(props.source) }}</span>
        </button>
        <p v-if="filtered.length === 0 && customRowValue === '' && search.trim()" class="model-note">
          没有匹配的候选；可清空搜索查看全部，或输入完整模型 ID 作为自定义值。
        </p>
      </template>
    </div>
    <p v-if="props.hint" class="model-hint">{{ props.hint }}</p>
    <div v-if="props.modelValue" class="model-selected" data-testid="model-selected">
      <div class="model-selected-main">
        <span class="model-selected-label">已选 <b>{{ selectedLabel }}</b></span>
        <span v-if="selectedLabel !== props.modelValue" class="model-selected-id">{{ props.modelValue }}</span>
        <span
          v-if="props.source && selectedOption"
          class="model-badge"
          :class="`model-badge--${props.source}`"
          data-testid="model-source-badge"
        >{{ modelSourceBadge(props.source) }}</span>
      </div>
      <button type="button" class="model-clear" data-testid="model-clear" aria-label="清除已选模型" @click="select('')">×</button>
    </div>
  </div>
</template>

<style scoped>
.model-picker { display: grid; gap: var(--space-1-5); }
.model-list {
  display: grid;
  gap: var(--space-0-5);
  max-height: 176px;
  overflow-y: auto;
  border: 1px solid var(--hair);
  border-radius: var(--radius-lg);
  padding: var(--space-1);
  background: var(--sheet-2);
}
.model-option {
  display: flex;
  align-items: center;
  gap: var(--space-1-5);
  min-width: 0;
  width: 100%;
  text-align: left;
  border: 0;
  background: none;
  border-radius: var(--radius-sm);
  padding: var(--space-1-5) var(--space-2);
  font-size: var(--font-size-md);
  color: var(--ink-2);
  cursor: pointer;
}
.model-option.is-active { background: var(--sheet); color: var(--ink); }
.model-option.is-selected { color: var(--copper-ink); font-weight: var(--font-weight-semibold); }
.model-option-label { flex: 0 1 auto; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.model-option-id {
  flex: 1 1 auto;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--muted);
  font-family: var(--mono);
  font-size: var(--font-size-xs);
}
.model-badge { flex: 0 0 auto; font-size: var(--font-size-2xs); line-height: var(--line-height-relaxed); padding: 0 var(--space-1-5); border: 1px solid currentColor; border-radius: var(--radius-pill); }
.model-badge--probe { color: var(--green); }
.model-badge--catalog { color: var(--amber); }
.model-note { margin: 0; padding: var(--space-1-5) var(--space-2); font-size: var(--font-size-10-5); color: var(--muted); }
.model-error { margin: 0; font-size: var(--font-size-sm); color: var(--red); line-height: var(--line-height-relaxed); }
.model-retry { justify-self: start; }
.model-hint { margin: 0; font-size: var(--font-size-10-5); color: var(--muted); line-height: var(--line-height-relaxed); }
.model-selected {
  display: flex;
  align-items: center;
  gap: var(--space-1-5);
  min-width: 0;
  font-size: var(--font-size-sm);
  color: var(--ink-2);
  border: 1px dashed var(--hair-strong);
  border-radius: var(--radius-lg);
  padding: var(--space-1-5) var(--space-2);
}
/* Feedback 219/#36: the text group wraps inside the chip, while the clear ×
   stays its own right-hand column and is centred on the whole chip height. */
.model-selected-main {
  display: flex;
  flex: 1 1 auto;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-1-5);
  min-width: 0;
}
.model-selected b { font-weight: var(--font-weight-semibold); color: var(--ink); }
.model-selected-label {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.model-selected-id {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--muted);
  font-family: var(--mono);
  font-size: var(--font-size-xs);
}
.model-clear {
  flex: 0 0 auto;
  align-self: center;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  border: 0;
  background: none;
  color: var(--muted);
  font-size: var(--font-size-xl);
  line-height: var(--line-height-1);
  cursor: pointer;
  padding: 0 var(--space-1);
}
.model-clear:hover { color: var(--red); }

/* #125 M13: mobile meta font-size floor (<=720) */
@media (max-width: 720px) {
  .model-note,
  .model-hint {
    font-size: 11px;
  }
}
</style>
