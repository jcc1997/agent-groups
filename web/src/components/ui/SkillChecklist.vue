<script setup lang="ts">
import { computed, ref } from 'vue'
import type { Skill } from '../../api/types'
import Checkbox from './Checkbox.vue'
import Tag from '../ui/Tag.vue'

/**
 * Shared-repo skill picker used by leader config / create leader / create
 * worker / niuma config. Left column is the searchable skill library (each row
 * still owns its checkbox); right column shows the currently selected skill's
 * details. Disabled repo entries stay visible but not newly selectable;
 * deleted ids still referenced by an agent are shown as missing and are
 * skipped by prompt resolution (contract §1/§6).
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
const query = ref('')
const activeId = ref('')

const missing = computed(() =>
  props.modelValue.filter((id) => !props.skills.some((skill) => skill.id === id)),
)

/** The skill currently shown in the right column; falls back to the first row. */
const currentId = computed(() => {
  const ids = [...props.skills.map((skill) => skill.id), ...missing.value]
  if (activeId.value && ids.includes(activeId.value)) return activeId.value
  return ids[0] ?? ''
})

const currentSkill = computed(() => props.skills.find((skill) => skill.id === currentId.value))
const currentMissing = computed(
  () => !currentSkill.value && Boolean(currentId.value) && missing.value.includes(currentId.value),
)

function matches(skill: Skill): boolean {
  const needle = query.value.trim().toLowerCase()
  if (!needle) return true
  return [skill.name, skill.id, skill.description]
    .join(' ')
    .toLowerCase()
    .includes(needle)
}

const visibleSkills = computed(() => props.skills.filter(matches))
const visibleMissing = computed(() => {
  const needle = query.value.trim().toLowerCase()
  if (!needle) return missing.value
  return missing.value.filter((id) => id.toLowerCase().includes(needle))
})

const isEmpty = computed(() => !props.skills.length && !missing.value.length)
const noMatches = computed(
  () => !isEmpty.value && !visibleSkills.value.length && !visibleMissing.value.length,
)

function select(id: string): void {
  activeId.value = id
}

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
    <div class="skill-lib">
      <div class="skill-lib-search">
        <input
          v-model="query"
          class="input ui-control skill-search-input"
          type="search"
          :data-testid="`${props.testIdPrefix}-search`"
          placeholder="搜索 skill"
          aria-label="搜索 skill"
          autocomplete="off"
        />
      </div>
      <div class="skill-lib-list" role="list">
        <div
          v-if="isEmpty"
          class="skill-checklist-empty"
          :data-testid="`${props.testIdPrefix}-empty`"
        >
          {{ props.emptyText || '共享技能仓库为空或尚未加载。' }}
        </div>
        <p
          v-else-if="noMatches"
          class="skill-checklist-empty"
          :data-testid="`${props.testIdPrefix}-no-match`"
        >
          没有匹配的 skill
        </p>
        <template v-else>
          <label
            v-for="skill in visibleSkills"
            :key="skill.id"
            class="skill-row"
            :class="{ 'skill-row--disabled': !skill.enabled, 'skill-row--active': currentId === skill.id }"
            :data-testid="`${props.testIdPrefix}-${skill.id}`"
            :data-skill-id="skill.id"
            :data-enabled="skill.enabled ? 'true' : 'false'"
            :data-created-by-kind="skill.createdByKind || ''"
            :data-default-selected="skill.defaultSelected ? 'true' : 'false'"
            :aria-current="currentId === skill.id ? 'true' : undefined"
            @click="select(skill.id)"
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
            </span>
          </label>
          <label
            v-for="id in visibleMissing"
            :key="`missing-${id}`"
            class="skill-row skill-row--missing"
            :class="{ 'skill-row--active': currentId === id }"
            :data-testid="`${props.testIdPrefix}-${id}`"
            :data-skill-id="id"
            data-missing="true"
            :aria-current="currentId === id ? 'true' : undefined"
            @click="select(id)"
          >
            <Checkbox :model-value="true" :disabled="props.disabled" @update:model-value="remove(id)" />
            <span class="skill-copy">
              <span class="skill-name">
                <span class="mono">{{ id }}</span>
                <Tag class="skill-flag skill-flag--off">已删除/不可用（将跳过）</Tag>
              </span>
            </span>
          </label>
        </template>
      </div>
    </div>

    <div class="skill-detail" :data-testid="`${props.testIdPrefix}-detail`">
      <template v-if="currentSkill">
        <div class="skill-detail-head">
          <span class="skill-detail-name">{{ currentSkill.name }}</span>
          <span class="skill-detail-id mono">{{ currentSkill.id }}</span>
        </div>
        <div class="skill-detail-flags">
          <Tag v-if="ownerLabel(currentSkill)" class="skill-flag skill-flag--owner">{{ ownerLabel(currentSkill) }}</Tag>
          <Tag v-if="currentSkill.defaultSelected" class="skill-flag">新 leader 默认</Tag>
          <Tag v-if="!currentSkill.enabled" class="skill-flag skill-flag--off">已停用</Tag>
        </div>
        <p v-if="currentSkill.description" class="skill-detail-desc">{{ currentSkill.description }}</p>
        <pre v-if="currentSkill.body" class="skill-detail-body">{{ currentSkill.body }}</pre>
      </template>
      <template v-else-if="currentMissing">
        <div class="skill-detail-head">
          <span class="skill-detail-name mono">{{ currentId }}</span>
        </div>
        <div class="skill-detail-flags">
          <Tag class="skill-flag skill-flag--off">已删除/不可用（将跳过）</Tag>
        </div>
      </template>
      <p v-else class="skill-detail-empty">
        {{ isEmpty ? (props.emptyText || '共享技能仓库为空或尚未加载。') : '选择左侧的 skill 查看详情' }}
      </p>
    </div>
  </div>
</template>

<style scoped>
.skill-checklist {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1.1fr);
  min-width: 0;
  border: 1px solid var(--hair);
  border-radius: var(--settings-radius, 10px);
  background: var(--sheet-2);
  overflow: hidden;
}
.skill-lib {
  display: flex;
  flex-direction: column;
  min-width: 0;
  max-height: 360px;
}
.skill-lib-search {
  flex: 0 0 auto;
  padding: var(--space-2);
  border-bottom: 1px solid var(--hair);
  background: var(--sheet);
}
.skill-search-input { height: 30px; min-height: 30px; font-size: 11.5px; padding: var(--space-1) var(--space-2); }
.skill-lib-list {
  flex: 1 1 auto;
  min-height: 0;
  overflow-y: auto;
  padding: var(--space-1-5);
  display: grid;
  gap: var(--space-1);
  align-content: start;
}
.skill-row {
  display: flex;
  gap: var(--space-2);
  align-items: flex-start;
  min-width: 0;
  padding: var(--space-1-5) var(--space-2);
  border: 1px solid transparent;
  border-radius: 6px;
  background: transparent;
  cursor: pointer;
}
.skill-row:hover { background: var(--sheet); border-color: var(--hair); }
.skill-row--active { background: var(--sheet); border-color: var(--hair-strong); }
.skill-row :deep(.ui-checkbox) { margin-top: 1px; }
.skill-row--disabled { opacity: .62; cursor: not-allowed; }
.skill-row--missing { border-style: dashed; }
.skill-copy { display: grid; gap: 1px; min-width: 0; }
.skill-name { display: inline-flex; align-items: center; gap: var(--space-1-5); font-size: 12px; font-weight: 500; flex-wrap: wrap; min-width: 0; }
.skill-id { font-size: 8.5px; color: var(--muted); }
.skill-flag { font-size: 8px; }
.skill-flag--off { color: var(--amber); }
.skill-flag--owner { color: var(--muted); }
.skill-checklist-empty { font-size: 10.5px; color: var(--muted); line-height: 1.6; padding: var(--space-1); margin: 0; }

.skill-detail {
  min-width: 0;
  max-height: 360px;
  overflow-y: auto;
  padding: var(--space-3) var(--space-3-5);
  border-left: 1px solid var(--hair);
  background: var(--sheet);
  display: grid;
  gap: var(--space-1-5);
  align-content: start;
}
.skill-detail-head { display: flex; align-items: baseline; gap: var(--space-2); flex-wrap: wrap; }
.skill-detail-name { font-size: 13px; font-weight: 500; color: var(--ink); }
.skill-detail-id { font-size: 8.5px; color: var(--muted); }
.skill-detail-flags { display: flex; align-items: center; gap: var(--space-1); flex-wrap: wrap; }
.skill-detail-desc { margin: 0; font-size: 11.5px; line-height: 1.6; color: var(--ink-2); }
.skill-detail-body {
  margin: 0;
  padding-top: var(--space-2);
  border-top: 1px solid var(--hair);
  font-family: var(--sans);
  font-size: 11px;
  line-height: 1.65;
  color: var(--ink-2);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.skill-detail-empty { margin: 0; font-size: 11px; line-height: 1.6; color: var(--muted); }

.skill-checklist--compact .skill-lib,
.skill-checklist--compact .skill-detail { max-height: 220px; }
.skill-checklist--compact .skill-detail { padding: var(--space-2) var(--space-2-5); }
.skill-checklist--compact .skill-row { padding: var(--space-1) var(--space-1-5); }

@media (max-width: 720px) {
  .skill-checklist { grid-template-columns: minmax(0, 1fr); }
  .skill-detail { border-left: 0; border-top: 1px solid var(--hair); max-height: 220px; }
}
</style>
