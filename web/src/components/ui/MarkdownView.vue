<script setup lang="ts">
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import { enhanceMarkdown } from '../../lib/enhanceMarkdown'
import { renderMarkdown } from '../../lib/markdown'
import { buildMentionTargets } from '../../lib/mentionChips'
import router, { routePath } from '../../router'
import { useAgentsStore } from '../../stores/agents'
import { useCoSStore } from '../../stores/cos'

/**
 * Shared Markdown surface (issue 3). Renders `source` through the safe
 * markdown-it renderer and enhances the mounted DOM (copy buttons and
 * mermaid diagrams). Attributes such as `class` and `data-testid` fall through
 * to the root element, so existing layout selectors keep working.
 */
const props = defineProps<{ source: string; mentions?: readonly string[] | null }>()
defineOptions({ inheritAttrs: true })

const agents = useAgentsStore()
const cosStore = useCoSStore()
const root = ref<HTMLElement | null>(null)
const mentionTargets = computed(() =>
  buildMentionTargets({
    mentions: props.mentions,
    agents: agents.agents,
    cos: cosStore.agent,
  }),
)
const html = computed(() => renderMarkdown(props.source ?? '', { mentions: mentionTargets.value }))

/** Only agents with a real page are routable from a mention chip. */
function mentionPath(agentId: string): string | null {
  const agent = agents.agents.find((item) => item.id === agentId)
  if (agent?.role === 'leader') {
    return routePath({ name: 'leader-config', leaderId: agentId })
  }
  if (agent?.role === 'cos' || (cosStore.agent?.id && cosStore.agent.id === agentId)) {
    return routePath({ name: 'cos' })
  }
  return null
}

function onMarkdownClick(event: MouseEvent): void {
  const target = event.target as HTMLElement | null
  const chip = target?.closest?.<HTMLElement>('[data-testid="mention-chip"]')
  if (!chip || !root.value?.contains(chip)) return
  // A mention chip opens the agent page only; never open a thread or trigger
  // message/room click handlers from the surrounding bubble.
  event.preventDefault()
  event.stopPropagation()
  const agentId = chip.dataset.agentId ?? ''
  if (!agentId || chip.dataset.navigable === 'false') return
  const path = mentionPath(agentId)
  if (!path) return
  void router.push(path)
}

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
  <div ref="root" @click="onMarkdownClick" v-html="html"></div>
</template>
