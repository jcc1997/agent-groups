<script setup lang="ts">
import { computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import Button from '../components/ui/Button.vue'
import EmptyState from '../components/ui/EmptyState.vue'
import PageHeader from '../components/ui/PageHeader.vue'

/**
 * Requirement whiteboard (D6 §7.4 /projects/:id/board/:reqId).
 * The boss read API (`GET /api/v1/boards/{requirementId}`) is still landing in
 * hub-backend; this page reserves the route and read-only layout contract.
 */
const route = useRoute()
const router = useRouter()

const projectId = computed(() => String(route.params.id ?? ''))
const requirementId = computed(() => String(route.params.reqId ?? ''))

function backToProject(): void {
  void router.push({ name: 'project', params: { id: projectId.value }, query: { req: requirementId.value } })
}
</script>

<template>
  <section class="board-page" data-testid="board-page" :data-requirement-id="requirementId">
    <PageHeader title="需求白板" sub="范围 / 方案 / 风险 / 待讨论 · 只读（M4）">
      <template #actions>
        <Button size="sm" :on-click="backToProject">返回需求</Button>
      </template>
    </PageHeader>
    <EmptyState
      title="白板接口还在路上"
      description="hub-backend 正在落 GET /api/v1/boards/{requirementId}。接口就绪后这里会渲染各页块内容（只读）；编辑在 M5 评估。"
    >
      <Button size="sm" variant="solid" :on-click="backToProject">返回需求详情</Button>
    </EmptyState>
  </section>
</template>
