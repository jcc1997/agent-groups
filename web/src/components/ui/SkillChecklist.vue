<script setup lang="ts">
import { computed } from 'vue'
import type { Skill } from '../../api/types'
import Checkbox from './Checkbox.vue'
import Tag from '../ui/Tag.vue'

/**
 * Shared-repo skill checklist used by leader config / create leader / create
 * worker / niuma config. Disabled repo entries are visible but not newly
 * selectable; deleted ids still referenced by an agent are shown as missing and
 * are simply skipped by prompt resolution (contract §1/§6).
 */
const props = defineProps<{
  skills: Skill[]
  modelValue: string[]
  onUpdate: (ids: string[]) => void
  /** data-testid prefix, e.g. `leader-skill` → `leader-skill-<id>`. */
  testIdPrefix: string
  disabled?: boolean
  compact?: boolean
  emptyText?: string
}>()

const selected = computed(() => new Set(props.modelValue))

const missing = computed(() =>
  props.modelValue.filter((id) => !props.skills.some((skill) => skill.id === id)),
)

function toggle(id: string): void {
  if (props.disabled) return
  if (selected.value.has(id)) {
    props.onUpdate(props.modelValue.filter((item) => item !== id))
  } else {
    props.onUpdate([...props.modelValue, id])
  }
}

function remove(id: string): void {
  if (props.disabled) return
  props.onUpdate(props.modelValue.filter((item) => item !== id))
}

/** Ownership label shown next to each skill (M9): who created it. */
const ownerLabels: Record<string, string> = {
  platform: '平台自带',
  boss: '老板',
  leader: 'Leader',
  cos: 'CoS',
}

function ownerLabel(skill: Skill): string {
  const kind = skill.createdByKind ?? ''
  return ownerLabels[kind] ?? ''
}
</script>

<template>
  <div
    class="skill-checklist"
    :class="{ 'skill-checklist--compact': props.compact }"
    :data-testid="props.testIdPrefix"
  >
    <div v-if="!props.skills.length && !missing.length" class="skill-checklist-empty" :data-testid="`${props.testIdPrefix}-empty`">
      {{ props.emptyText || '共享技能仓库为空或尚未加载。' }}
    </div>
    <label
      v-for="skill in props.skills"
      :key="skill.id"
      class="skill-row"
      :class="{ 'skill-row--disabled': !skill.enabled }"
      :data-testid="`${props.testIdPrefix}-${skill.id}`"
      :data-skill-id="skill.id"
      :data-enabled="skill.enabled ? 'true' : 'false'"
      :data-created-by-kind="skill.createdByKind || ''"
      :data-default-selected="skill.defaultSelected ? 'true' : 'false'"
    >
      <Checkbox
        :model-value="selected.has(skill.id)"
        :disabled="props.disabled || !skill.enabled"
        @update:model-value="toggle(skill.id)"
      />
      <span class="skill-copy">
        <span class="skill-name">
          {{ skill.name }}
          <span class="skill-id mono">{{ skill.id }}</span>
          <Tag v-if="ownerLabel(skill)" class="skill-flag skill-flag--owner" :data-testid="`${props.testIdPrefix}-owner-${skill.id}`">{{ ownerLabel(skill) }}</Tag>
          <Tag
            v-if="skill.defaultSelected"
            class="skill-flag"
            title="boss 设置的全局默认：仅用于新建 leader 的默认勾选；此处不可修改"
          >新 leader 默认</Tag>
          <Tag v-if="!skill.enabled" class="skill-flag skill-flag--off">已停用</Tag>
        </span>
        <span v-if="skill.description" class="skill-desc">{{ skill.description }}</span>
      </span>
    </label>
    <label
      v-for="id in missing"
      :key="`missing-${id}`"
      class="skill-row skill-row--missing"
      :data-testid="`${props.testIdPrefix}-${id}`"
      :data-skill-id="id"
      data-missing="true"
    >
      <Checkbox :model-value="true" :disabled="props.disabled" @update:model-value="remove(id)" />
      <span class="skill-copy">
        <span class="skill-name">
          <span class="mono">{{ id }}</span>
          <Tag class="skill-flag skill-flag--off">已删除/不可用（将跳过）</Tag>
        </span>
      </span>
    </label>
  </div>
</template>

<style scoped>
.skill-checklist { display: grid; gap: var(--space-1); }
.skill-row {
  display: flex;
  gap: var(--space-2);
  align-items: flex-start;
  padding: var(--space-1-5) var(--space-2);
  border: 1px solid var(--hair);
  border-radius: 6px;
  background: var(--sheet);
  cursor: pointer;
}
.skill-row:hover { border-color: var(--hair-strong); }
.skill-row :deep(.ui-checkbox) { margin-top: 2px; }
.skill-row--disabled { opacity: .62; cursor: not-allowed; }
.skill-row--missing { border-style: dashed; }
.skill-copy { display: grid; gap: 1px; min-width: 0; }
.skill-name { display: inline-flex; align-items: center; gap: var(--space-1-5); font-size: 12px; font-weight: 500; flex-wrap: wrap; }
.skill-id { font-size: 8.5px; color: var(--muted); }
.skill-desc { font-size: 10.5px; color: var(--muted); line-height: 1.5; }
.skill-flag { font-size: 8px; }
.skill-flag--off { color: var(--amber); }
.skill-flag--owner { color: var(--muted); }
.skill-checklist--compact .skill-row { padding: var(--space-1) var(--space-1-5); }
.skill-checklist-empty { font-size: 10.5px; color: var(--muted); line-height: 1.6; }
</style>
