<script setup lang="ts">
import { computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import Button from '../components/ui/Button.vue'
import EmptyState from '../components/ui/EmptyState.vue'
import PageHeader from '../components/ui/PageHeader.vue'

const route = useRoute()
const router = useRouter()

const title = computed(() => String(route.meta.title ?? '即将交付'))
const milestone = computed(() => String(route.meta.milestone ?? 'M4'))
const description = computed(
  () => String(route.meta.placeholder ?? '这个页面会在后续里程碑交付。'),
)

function goLeaders(): void {
  void router.push({ name: 'leaders' })
}
</script>

<template>
  <section class="placeholder-page" data-testid="placeholder-page">
    <PageHeader :title="title" :sub="`${milestone} 里程碑`" />
    <EmptyState :title="`${title}还在路上`" :description="description">
      <Button variant="solid" size="sm" :on-click="goLeaders">回到 Leader 直聊</Button>
      <Button size="sm" :on-click="() => router.push({ name: 'settings' })">查看设置</Button>
    </EmptyState>
    <p class="placeholder-foot mono">当前版本聚焦 M1–M3：初始化、直聊、审批/知会、验收。</p>
  </section>
</template>
