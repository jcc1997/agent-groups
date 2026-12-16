<script setup lang="ts">
import { nextTick, ref, watch } from 'vue'
import { useUiStore } from '../../stores/ui'
import Button from './Button.vue'

const ui = useUiStore()
const note = ref('')
const noteError = ref('')

watch(
  () => ui.confirmRequest?.id,
  async () => {
    note.value = ''
    noteError.value = ''
    await nextTick()
    document.querySelector<HTMLElement>('[data-confirm-autofocus]')?.focus()
  },
)

function cancel(): void {
  ui.resolveConfirm({ ok: false })
}

function accept(): void {
  const request = ui.confirmRequest
  if (!request) return
  if (request.note?.required && !note.value.trim()) {
    noteError.value = '请填写说明后再确认。'
    return
  }
  ui.resolveConfirm({ ok: true, note: note.value.trim() || undefined })
}

function onKeydown(event: KeyboardEvent): void {
  if (event.key === 'Escape') {
    event.preventDefault()
    cancel()
  }
}
</script>

<template>
  <Teleport to="body">
    <div
      v-if="ui.confirmRequest"
      class="create-backdrop confirm-backdrop"
      tabindex="-1"
      role="dialog"
      aria-modal="true"
      :aria-label="ui.confirmRequest.title"
      data-testid="confirm-dialog"
      @click.self="cancel"
      @keydown="onKeydown"
    >
      <form class="create-dialog confirm-dialog" @submit.prevent="accept">
        <div class="create-dialog-head">
          <h2 class="confirm-title">{{ ui.confirmRequest.title }}</h2>
          <button type="button" class="create-close" aria-label="关闭" @click="cancel">×</button>
        </div>
        <p v-if="ui.confirmRequest.body" class="confirm-body">{{ ui.confirmRequest.body }}</p>
        <label v-if="ui.confirmRequest.note" class="field confirm-note">
          <span class="field-label">{{ ui.confirmRequest.note.label }}</span>
          <textarea
            v-model="note"
            class="textarea"
            rows="3"
            data-confirm-autofocus
            :data-testid="ui.confirmRequest.noteTestId || 'confirm-note-input'"
            :placeholder="ui.confirmRequest.note.placeholder"
          ></textarea>
          <span v-if="noteError" class="confirm-note-error">{{ noteError }}</span>
        </label>
        <div class="create-actions confirm-actions">
          <Button
            type="button"
            :data-testid="ui.confirmRequest.cancelTestId || 'confirm-cancel'"
            :on-click="cancel"
          >{{ ui.confirmRequest.cancelLabel || '取消' }}</Button>
          <Button
            type="submit"
            variant="solid"
            :data-testid="ui.confirmRequest.confirmTestId || 'confirm-submit'"
            :class="{ 'confirm-danger': ui.confirmRequest.danger }"
          >{{ ui.confirmRequest.confirmLabel || '确认' }}</Button>
        </div>
      </form>
    </div>
  </Teleport>
</template>

<style scoped>
.confirm-backdrop {
  z-index: 150;
}
.confirm-dialog {
  width: min(420px, 100%);
}
.confirm-title {
  font-family: var(--serif);
  font-size: 22px;
  font-weight: 500;
  line-height: 1.25;
}
.confirm-body {
  font-size: 12px;
  line-height: 1.7;
  color: var(--ink-2);
}
.confirm-note {
  margin-top: var(--space-0-5);
}
.confirm-note-error {
  color: var(--red);
  font-size: 10.5px;
}
.confirm-danger {
  background: var(--red);
  border-color: var(--red);
  color: var(--sheet);
}
.confirm-danger:hover {
  background: var(--red);
  border-color: var(--red);
  opacity: .9;
}
</style>
