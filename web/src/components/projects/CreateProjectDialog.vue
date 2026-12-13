<script setup lang="ts">
import { computed, ref } from 'vue'
import Button from '../ui/Button.vue'
import Field from '../ui/Field.vue'
import Textarea from '../ui/Textarea.vue'
import TextInput from '../ui/TextInput.vue'

const props = defineProps<{
  submitting: boolean
  onClose: () => void
  onSubmit: (value: { name: string; description?: string }) => Promise<string | undefined>
}>()

const name = ref('')
const description = ref('')
const error = ref('')

const canSubmit = computed(() => Boolean(name.value.trim()) && !props.submitting)

async function submit(): Promise<void> {
  if (!canSubmit.value) return
  error.value = ''
  const failure = await props.onSubmit({
    name: name.value.trim(),
    description: description.value.trim() || undefined,
  })
  if (failure) error.value = failure
}
</script>

<template>
  <div class="create-backdrop" @click.self="props.onClose">
    <form class="create-dialog project-dialog" data-testid="projects-create-dialog" @submit.prevent="submit">
      <div class="create-dialog-head">
        <div>
          <div class="kicker">PROJECT</div>
          <h2>新建项目</h2>
        </div>
        <button type="button" class="create-close" aria-label="关闭" @click="props.onClose">×</button>
      </div>
      <Field label="项目名">
        <TextInput
          v-model="name"
          data-testid="project-name-input"
          maxlength="80"
          placeholder="例如：我的第一个项目"
          autocomplete="off"
        />
      </Field>
      <Field label="描述（可选）">
        <Textarea
          v-model="description"
          data-testid="project-description-input"
          rows="3"
          placeholder="一句话说明项目目标（可留空）"
        />
      </Field>
      <p v-if="error" class="dialog-error" role="alert" data-testid="projects-create-error">{{ error }}</p>
      <div class="create-actions">
        <Button type="button" data-testid="project-create-cancel" :on-click="props.onClose">取消</Button>
        <Button type="submit" variant="solid" data-testid="project-create-submit" :disabled="!canSubmit" :loading="props.submitting">
          {{ props.submitting ? '创建中…' : '创建项目' }}
        </Button>
      </div>
    </form>
  </div>
</template>

<style scoped>
.project-dialog :deep(.field) { margin-bottom: var(--space-1); }
.dialog-error { margin: 0; font-size: 11px; color: var(--red); line-height: 1.6; }
</style>
