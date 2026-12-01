<script setup lang="ts">
import type { KnowledgeFile } from '../../lib/knowledge'

const props = defineProps<{ file: KnowledgeFile }>()
</script>

<template>
  <article class="knowledge-file">
    <header class="knowledge-file-head">
      <div class="kicker">{{ props.file.meta }}</div>
      <h2>{{ props.file.name }}</h2>
    </header>
    <div class="knowledge-file-body" v-html="props.file.html"></div>
  </article>
</template>
