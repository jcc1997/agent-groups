<script setup lang="ts">
import { ref, watch } from 'vue'
import { useModalFocus } from '../../composables/useModalFocus'
import { useUiStore } from '../../stores/ui'
import Button from './Button.vue'

const ui = useUiStore()
const note = ref('')
const noteError = ref('')
const dialogRef = ref<HTMLFormElement | null>(null)

function cancel(): void {
  ui.resolveConfirm({ ok: false })
}

function dismiss(): void {
  ui.confirmRequest?.onDismiss?.()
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

const { dialogAttrs } = useModalFocus({
  container: dialogRef,
  titleId: 'confirm-dialog-title',
  open: () => ui.confirmRequest !== null,
  focusKey: () => ui.confirmRequest?.id,
  onEscape: dismiss,
  initialFocus: '[data-confirm-autofocus]',
  describedById: () => (ui.confirmRequest?.body ? 'confirm-dialog-body' : undefined),
})

watch(
  () => ui.confirmRequest?.id,
  () => {
    note.value = ''
    noteError.value = ''
  },
)
</script>

<template>
  <Teleport to="body">
    <div
      v-if="ui.confirmRequest"
      class="create-backdrop confirm-backdrop"
      tabindex="-1"
      data-testid="confirm-dialog"
      @click.self="dismiss"
    >
      <form
        ref="dialogRef"
        v-bind="dialogAttrs"
        class="create-dialog confirm-dialog"
        tabindex="-1"
        @submit.prevent="accept"
      >
        <div class="create-dialog-head">
          <h2 id="confirm-dialog-title" class="confirm-title">{{ ui.confirmRequest.title }}</h2>
          <button type="button" class="create-close" aria-label="关闭" @click="dismiss">×</button>
        </div>
        <p v-if="ui.confirmRequest.body" id="confirm-dialog-body" class="confirm-body">{{ ui.confirmRequest.body }}</p>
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
  z-index: var(--z-modal);
}
.confirm-dialog {
  width: min(420px, 100%);
}
.confirm-title {
  font-family: var(--serif);
  font-size: var(--font-size-22);
  font-weight: var(--font-weight-medium);
  line-height: var(--line-height-1-25);
}
.confirm-body {
  font-size: var(--font-size-md);
  line-height: var(--line-height-loose);
  color: var(--ink-2);
}
.confirm-note {
  margin-top: var(--space-0-5);
}
.confirm-note-error {
  color: var(--red);
  font-size: var(--font-size-10-5);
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

/* #125 M13: mobile meta font-size floor (<=720) */
@media (max-width: 720px) {
  .confirm-note-error {
    font-size: 11px;
  }
}
</style>
