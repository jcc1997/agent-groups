<script setup lang="ts">
import { computed, ref } from 'vue'
import type { Skill } from '../../api/types'
import Checkbox from './Checkbox.vue'
import Tag from '../ui/Tag.vue'

/**
 * Shared-repo skill picker used by leader config / create leader / create
 * worker / niuma config. Two columns split the repo by enable state: the left
 * column lists unselected skills, the right column lists selected ones. Only
 * the checkbox toggles selection (clicking the row text does nothing), and a
 * toggled skill moves to the opposite column while keeping the repo order.
 * Disabled repo entries stay visible but not newly selectable; deleted ids
 * still referenced by an agent appear in the selected column as missing and
 * are skipped by prompt resolution (contract §1/§6).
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

const missing = computed(() =>
  props.modelValue.filter((id) => !props.skills.some((skill) => skill.id === id)),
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

/** Left column: repo skills not currently selected (stable repo order). */
const visibleUnselected = computed(() =>
  visibleSkills.value.filter((skill) => !selected.value.has(skill.id)),
)
/** Right column: selected repo skills (stable repo order). */
const visibleSelected = computed(() =>
  visibleSkills.value.filter((skill) => selected.value.has(skill.id)),
)

const isEmpty = computed(() => !props.skills.length && !missing.value.length)
const noMatches = computed(
  () => !isEmpty.value && !visibleSkills.value.length && !visibleMissing.value.length,
)
const repoEmptyText = computed(() => props.emptyText || '共享技能仓库为空或尚未加载。')

function setSelected(id: string, enabled: boolean): void {
  if (props.disabled) return
  const has = selected.value.has(id)
  if (enabled && !has) {
    props.onUpdate([...props.modelValue, id])
  } else if (!enabled && has) {
    props.onUpdate(props.modelValue.filter((item) => item !== id))
  }
}

function remove(id: string): void {
  if (props.disabled) return
  if (!selected.value.has(id)) return
  props.onUpdate(props.modelValue.filter((item) => item !== id))
}

function checkboxLabel(skill: Skill): string {
  return `${selected.value.has(skill.id) ? '取消启用' : '启用'} ${skill.name}`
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
      <div
        v-if="isEmpty"
        class="skill-checklist-empty"
        :data-testid="`${props.testIdPrefix}-empty`"
      >
        {{ repoEmptyText }}
      </div>
      <p
        v-else-if="noMatches"
        class="skill-checklist-empty"
        :data-testid="`${props.testIdPrefix}-no-match`"
      >
        没有匹配的 skill
      </p>
      <div v-else class="skill-lib-cols">
        <section
          class="skill-col skill-col--unselected"
          :data-testid="`${props.testIdPrefix}-unselected`"
          aria-label="未启用的 skill"
        >
          <div class="skill-col-head">
            <span class="skill-col-title">未启用</span>
            <span class="skill-col-count">{{ visibleUnselected.length }}</span>
          </div>
          <div
            class="skill-lib-list"
            role="list"
            :data-testid="`${props.testIdPrefix}-unselected-list`"
          >
            <p
              v-if="!visibleUnselected.length"
              class="skill-col-empty"
              :data-testid="`${props.testIdPrefix}-unselected-empty`"
            >
              没有未启用的 skill
            </p>
            <div
              v-for="skill in visibleUnselected"
              :key="skill.id"
              class="skill-row"
              :class="{ 'skill-row--disabled': !skill.enabled }"
              role="listitem"
              :data-testid="`${props.testIdPrefix}-${skill.id}`"
              :data-skill-id="skill.id"
              :data-enabled="skill.enabled ? 'true' : 'false'"
              :data-created-by-kind="skill.createdByKind || ''"
              :data-default-selected="skill.defaultSelected ? 'true' : 'false'"
            >
              <Checkbox
                :model-value="false"
                :disabled="props.disabled || !skill.enabled"
                :aria-label="checkboxLabel(skill)"
                @update:model-value="(value: boolean) => setSelected(skill.id, value)"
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
                <span v-if="skill.description" class="skill-desc" :title="skill.description">{{ skill.description }}</span>
              </span>
            </div>
          </div>
        </section>

        <section
          class="skill-col skill-col--selected"
          :data-testid="`${props.testIdPrefix}-selected`"
          aria-label="已启用的 skill"
        >
          <div class="skill-col-head">
            <span class="skill-col-title">已启用</span>
            <span class="skill-col-count">{{ visibleSelected.length + visibleMissing.length }}</span>
          </div>
          <div
            class="skill-lib-list"
            role="list"
            :data-testid="`${props.testIdPrefix}-selected-list`"
          >
            <p
              v-if="!visibleSelected.length && !visibleMissing.length"
              class="skill-col-empty"
              :data-testid="`${props.testIdPrefix}-selected-empty`"
            >
              尚未启用任何 skill
            </p>
            <div
              v-for="skill in visibleSelected"
              :key="skill.id"
              class="skill-row"
              :class="{ 'skill-row--disabled': !skill.enabled }"
              role="listitem"
              :data-testid="`${props.testIdPrefix}-${skill.id}`"
              :data-skill-id="skill.id"
              :data-enabled="skill.enabled ? 'true' : 'false'"
              :data-created-by-kind="skill.createdByKind || ''"
              :data-default-selected="skill.defaultSelected ? 'true' : 'false'"
            >
              <Checkbox
                :model-value="true"
                :disabled="props.disabled || !skill.enabled"
                :aria-label="checkboxLabel(skill)"
                @update:model-value="(value: boolean) => setSelected(skill.id, value)"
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
                <span v-if="skill.description" class="skill-desc" :title="skill.description">{{ skill.description }}</span>
              </span>
            </div>
            <div
              v-for="id in visibleMissing"
              :key="`missing-${id}`"
              class="skill-row skill-row--missing"
              role="listitem"
              :data-testid="`${props.testIdPrefix}-${id}`"
              :data-skill-id="id"
              data-missing="true"
            >
              <Checkbox
                :model-value="true"
                :disabled="props.disabled"
                :aria-label="`移除不可用的 skill ${id}`"
                @update:model-value="remove(id)"
              />
              <span class="skill-copy">
                <span class="skill-name">
                  <span class="mono">{{ id }}</span>
                  <Tag class="skill-flag skill-flag--off">已删除/不可用（将跳过）</Tag>
                </span>
              </span>
            </div>
          </div>
        </section>
      </div>
    </div>
  </div>
</template>

<style scoped>
.skill-checklist {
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
}
.skill-lib-search {
  flex: 0 0 auto;
  padding: var(--space-2);
  border-bottom: 1px solid var(--hair);
  background: var(--sheet);
}
.skill-search-input { height: 30px; min-height: 30px; font-size: var(--font-size-11-5); padding: var(--space-1) var(--space-2); }
.skill-lib-cols {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
  min-width: 0;
}
.skill-col {
  display: flex;
  flex-direction: column;
  min-width: 0;
  max-height: 360px;
  min-height: 0;
}
.skill-col--selected {
  border-left: 1px solid var(--hair);
  background: var(--sheet);
}
.skill-col-head {
  flex: 0 0 auto;
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: var(--space-2);
  padding: var(--space-1-5) var(--space-2);
  border-bottom: 1px solid var(--hair);
  background: var(--sheet-2);
}
.skill-col-title { font-size: var(--font-size-10-5); font-weight: var(--font-weight-medium); color: var(--ink-2); }
.skill-col-count {
  font-family: var(--mono);
  font-size: var(--font-size-2xs);
  color: var(--muted);
}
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
  border-radius: var(--radius-md);
  background: transparent;
}
.skill-row:hover { background: var(--sheet); border-color: var(--hair); }
.skill-col--selected .skill-row:hover { background: var(--state-hover-bg); }
.skill-row :deep(.ui-checkbox) { margin-top: var(--space-0-25); }
.skill-row--disabled { opacity: .62; }
.skill-row--missing { border-style: dashed; border-color: var(--hair); }
.skill-copy { display: grid; gap: var(--space-0-5); min-width: 0; }
.skill-name { display: inline-flex; align-items: center; gap: var(--space-1-5); font-size: var(--font-size-md); font-weight: var(--font-weight-medium); flex-wrap: wrap; min-width: 0; }
.skill-id { font-size: var(--font-size-8-5); color: var(--muted); }
.skill-desc {
  font-size: var(--font-size-10-5);
  color: var(--muted);
  line-height: var(--line-height-1-45);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  min-width: 0;
}
.skill-flag { font-size: var(--font-size-8); }
.skill-flag--off { color: var(--amber); }
.skill-flag--owner { color: var(--muted); }
.skill-checklist-empty {
  font-size: var(--font-size-10-5);
  color: var(--muted);
  line-height: var(--line-height-relaxed);
  padding: var(--space-2);
  margin: 0;
}
.skill-col-empty {
  font-size: var(--font-size-10-5);
  color: var(--muted);
  line-height: var(--line-height-relaxed);
  padding: var(--space-1);
  margin: 0;
}

.skill-checklist--compact .skill-col { max-height: 220px; }
.skill-checklist--compact .skill-row { padding: var(--space-1) var(--space-1-5); }

@media (max-width: 720px) {
  .skill-lib-cols { grid-template-columns: minmax(0, 1fr); }
  .skill-col--selected { border-left: 0; border-top: 1px solid var(--hair); }
  .skill-col { max-height: 220px; }
}

/* #125 M13: mobile meta font-size floor (<=720) */
@media (max-width: 720px) {
  .skill-col-title,
  .skill-id,
  .skill-desc,
  .skill-flag,
  .skill-checklist-empty,
  .skill-col-empty {
    font-size: 11px;
  }
}
</style>
