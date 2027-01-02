<script setup lang="ts">
import { computed } from 'vue'
import { useCoSStore } from '../stores/cos'
import { useCosModelControl } from '../composables/useCosModelControl'
import Button from './ui/Button.vue'
import ModelPicker from './ui/ModelPicker.vue'

/**
 * Global per-page CoS error/offline strip (desktop shell, below
 * ConnectionBanner). Error takes precedence over offline; recovery through SSE
 * `agent.status` or a reload clears it reactively.
 */
const cos = useCoSStore()

const {
  status,
  cosAgent,
  modelOptions,
  modelSource,
  modelError,
  modelHintText,
  modelsRetrying,
  modelPanelOpen,
  selectedModel,
  modelBusy,
  restarting,
  actionError,
  modelResetKey,
  toggleModelPanel,
  restartCos,
  retryCosModels,
  chooseModel,
} = useCosModelControl({ resetKeyPrefix: 'cos' })

const cosId = computed(() => cos.id)
const cosName = computed(() => cos.name || 'CoS')
</script>

<template>
  <div
    v-if="status.state !== 'ok'"
    class="cos-alert-wrap"
    :data-state="status.state"
    data-testid="cos-alert"
    role="alert"
  >
    <div class="cos-alert">
      <div class="cos-alert-copy">
        <p class="cos-alert-message" data-testid="cos-alert-message">{{ status.message }}</p>
        <p v-if="status.detail" class="cos-alert-detail" data-testid="cos-alert-detail">{{ status.detail }}</p>
      </div>
      <div class="cos-alert-actions">
        <Button
          size="sm"
          data-testid="cos-alert-restart"
          :loading="restarting"
          :disabled="!cosId || restarting || modelBusy"
          :on-click="restartCos"
        >{{ restarting ? '正在重启…' : '重启' }}</Button>
        <Button
          size="sm"
          data-testid="cos-alert-change-model"
          :disabled="!cosId || modelBusy || restarting"
          :on-click="toggleModelPanel"
        >{{ modelPanelOpen ? '收起换模型' : '换模型' }}</Button>
      </div>
    </div>
    <p v-if="actionError" class="cos-alert-error" data-testid="cos-alert-error" role="alert">{{ actionError }}</p>
    <div
      v-if="modelPanelOpen"
      class="cos-alert-model"
      data-testid="cos-model-panel"
      role="dialog"
      aria-label="给 CoS 换模型"
    >
      <div class="cos-alert-model-head">
        <span class="cos-alert-model-title">
          给 {{ cosName }} 换模型
          <small>当前：{{ cosAgent?.model || cosAgent?.runtime || '—' }}</small>
        </span>
        <button
          type="button"
          class="cos-alert-model-close"
          aria-label="关闭换模型"
          data-testid="cos-model-close"
          @click="modelPanelOpen = false"
        >×</button>
      </div>
      <p v-if="modelBusy" class="cos-alert-model-busy" data-testid="cos-model-saving">正在应用新模型并重启…</p>
      <ModelPicker
        input-label="搜索 CoS 模型"
        :options="modelOptions"
        :model-value="selectedModel"
        :source="modelSource"
        :error="modelError"
        :hint="modelHintText"
        :retrying="modelsRetrying"
        :reset-key="modelResetKey"
        @update:model-value="chooseModel"
        @retry="retryCosModels"
      />
    </div>
  </div>
</template>

<style scoped>
.cos-alert-wrap {
  position: relative;
  flex: 0 0 auto;
  display: grid;
  gap: var(--space-1-5);
  padding: var(--space-2) var(--space-4);
  border-bottom: 1px solid var(--red);
  background: var(--red-soft);
}
.cos-alert {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
  flex-wrap: wrap;
}
.cos-alert-copy { min-width: 0; display: grid; gap: var(--space-0-5); }
.cos-alert-message { font-size: var(--font-size-md); font-weight: var(--font-weight-semibold); line-height: var(--line-height-base); color: var(--ink); }
.cos-alert-detail { font-size: var(--font-size-10-5); line-height: var(--line-height-base); color: var(--ink-2); overflow-wrap: anywhere; }
.cos-alert-actions { display: flex; align-items: center; gap: var(--space-1-5); flex: 0 0 auto; }
.cos-alert-error { font-size: var(--font-size-sm); line-height: var(--line-height-base); color: var(--red); }
.cos-alert-model {
  position: absolute;
  top: calc(100% + 4px);
  left: var(--space-4);
  z-index: 30;
  width: min(440px, calc(100vw - 32px));
  display: grid;
  gap: var(--space-2);
  padding: var(--space-2-5);
  border: 1px solid var(--hair-strong);
  border-radius: var(--radius-lg);
  background: var(--sheet);
  box-shadow: var(--shadow);
}
.cos-alert-model-head { display: flex; align-items: flex-start; justify-content: space-between; gap: var(--space-2); }
.cos-alert-model-title { display: grid; gap: var(--space-0-5); font-size: var(--font-size-md); font-weight: var(--font-weight-semibold); color: var(--ink); }
.cos-alert-model-title small { font-size: var(--font-size-xs); font-weight: var(--font-weight-regular); color: var(--muted); }
.cos-alert-model-close {
  border: 0;
  background: none;
  color: var(--muted);
  font-size: var(--font-size-15);
  line-height: var(--line-height-1);
  padding: 0 var(--space-1);
  cursor: pointer;
}
.cos-alert-model-close:hover { color: var(--ink); }
.cos-alert-model-busy { font-size: var(--font-size-sm); color: var(--amber); }

/* #125 M13: mobile meta font-size floor (<=720) */
@media (max-width: 720px) {
  .cos-alert-detail {
    font-size: 11px;
  }
}
</style>
