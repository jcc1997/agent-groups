<script setup lang="ts">
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import { enhanceMarkdown } from '../../lib/enhanceMarkdown'
import { renderMarkdown } from '../../lib/markdown'

/**
 * Shared Markdown surface (issue 3). Renders `source` through the safe
 * markdown-it renderer and enhances the mounted DOM (copy buttons and
 * mermaid diagrams). Attributes such as `class` and `data-testid` fall through
 * to the root element, so existing layout selectors keep working.
 */
const props = defineProps<{ source: string }>()
defineOptions({ inheritAttrs: true })

const root = ref<HTMLElement | null>(null)
const html = computed(() => renderMarkdown(props.source ?? ''))

function enhance(): void {
  if (root.value) void enhanceMarkdown(root.value)
}

onMounted(() => {
  void nextTick(enhance)
})

watch(
  () => props.source,
  () => {
    void nextTick(enhance)
  },
)
</script>

<template>
  <div ref="root" v-html="html"></div>
</template>
