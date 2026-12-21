<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import type { PageProps } from '../types'
import { approveAcceptance, listAcceptances, rejectAcceptance, supersedeAcceptance } from '../api/acceptances'
import type { AcceptanceListItem } from '../api/types'
import { errorMessage } from '../api/client'
import { useUiStore } from '../stores/ui'
import Button from './ui/Button.vue'
import EmptyState from './ui/EmptyState.vue'
import ErrorBanner from './ui/ErrorBanner.vue'
import PageHeader from './ui/PageHeader.vue'

/**
 * H1 Boss pending-acceptance queue (`/acceptances`, desktop + mobile).
 *
 * The acceptance UX: every submitted acceptance plus the Boss outcomes —
 * approve, reject (reason required) and supersede (reason required, optional
 * replacement requirement). There is no acceptance room/tab any more: details
 * and evidence live on this card, and approve works even when the submitting
 * leader or the legacy acceptance room row is missing.
 */
const props = defineProps<PageProps>()
const ui = useUiStore()

const items = ref<AcceptanceListItem[]>([])
const loading = ref(false)
const loaded = ref(false)
const error = ref('')
const actionError = ref('')
const busyId = ref('')

const supersedeTarget = ref<AcceptanceListItem | null>(null)
const supersedeReason = ref('')
const supersedeBy = ref('')
const supersedeError = ref('')

const FLAG_META: Record<string, { label: string; hint: string }> = {
  leader_archived: { label: 'Leader 已归档', hint: '提交这次验收的 leader 已归档' },
  leader_missing: { label: 'Leader 缺失', hint: '找不到提交这次验收的 leader' },
  duplicate: { label: '疑似重复', hint: '同一需求还有其它待验收卡' },
  superseded_candidate: { label: '疑似已被替代', hint: '同项目有更新的相似需求，或共享 PR/SHA 的更新验收' },
  stale: { label: '滞留 / 过期', hint: '已等待 ≥24 小时，或需求 / 房间已结束' },
  evidence_missing: { label: '缺少证据', hint: '证据、链接、PR/SHA 与检查记录均为空' },
  evidence_mismatch: { label: '证据重叠', hint: '同一 PR/SHA 也出现在另一个需求的待验收卡' },
}

const staleCount = computed(() => items.value.filter((item) => item.flags.includes('stale')).length)
const flaggedCount = computed(() => items.value.filter((item) => item.flags.length > 0).length)
const subtitle = computed(() => {
  if (!loaded.value) return '读取待 Boss 验收的卡片…'
  const parts = [`共 ${items.value.length} 张待验收`]
  if (staleCount.value) parts.push(`${staleCount.value} 张滞留/过期`)
  if (flaggedCount.value) parts.push(`${flaggedCount.value} 张有标记`)
  return parts.join(' · ')
})

async function load(quiet = false): Promise<void> {
  if (loading.value) return
  loading.value = true
  if (!quiet) error.value = ''
  try {
    items.value = await listAcceptances({ status: 'submitted' })
    loaded.value = true
  } catch (cause) {
    error.value = errorMessage(cause)
    loaded.value = true
  } finally {
    loading.value = false
  }
}

onMounted(() => {
  void load()
})

function flagMeta(flag: string): { label: string; hint: string } {
  return FLAG_META[flag] ?? { label: flag, hint: flag }
}

function flagLabel(flag: string): string {
  return flagMeta(flag).label
}

function flagHint(flag: string): string {
  return flagMeta(flag).hint
}

function formatAge(hours: number): string {
  if (hours >= 24) {
    const days = Math.floor(hours / 24)
    const rest = hours % 24
    return rest ? `${days} 天 ${rest} 小时` : `${days} 天`
  }
  if (hours >= 1) return `${hours} 小时`
  return '不足 1 小时'
}

function formatTime(iso: string): string {
  if (!iso) return '—'
  const date = new Date(iso)
  if (Number.isNaN(date.getTime())) return iso
  return date.toLocaleString('zh-CN', { month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hour12: false })
}

function leaderNote(item: AcceptanceListItem): string {
  if (item.leaderStatus === 'archived') return '（已归档）'
  if (item.leaderStatus === 'missing') return '（缺失）'
  return ''
}

function isImageUrl(item: AcceptanceListItem, url: string): boolean {
  return item.images.includes(url)
}

function displayUrl(url: string): string {
  return url.replace(/^https?:\/\//i, '').replace(/\/$/, '')
}

async function approveItem(item: AcceptanceListItem): Promise<void> {
  if (busyId.value) return
  const result = await ui.confirm({
    title: '通过这次验收？',
    body: `将通过「${item.requirementTitle || item.requirementId}」：需求标记为已验收并关闭，尚未完成的关联任务会收敛为 done。`,
    confirmLabel: '通过',
    note: {
      label: '说明（可选）',
      placeholder: '可以补充一句给 leader 的说明',
      required: false,
    },
    confirmTestId: 'acceptance-queue-confirm-approve',
    noteTestId: 'acceptance-queue-approve-note',
  })
  if (!result.ok) return
  busyId.value = item.id
  actionError.value = ''
  try {
    await approveAcceptance(item.id, (result.note ?? '').trim() || undefined)
    ui.toast('已通过验收，需求已关闭')
    await load(true)
  } catch (cause) {
    actionError.value = `通过失败：${errorMessage(cause)}`
    ui.toast(`通过失败：${errorMessage(cause)}`, 'error')
  } finally {
    busyId.value = ''
  }
}

async function rejectItem(item: AcceptanceListItem): Promise<void> {
  if (busyId.value) return
  const result = await ui.confirm({
    title: '打回这次验收？',
    body: `打回后 Leader 会收到原因；旧验收记为 rejected，需求回到可继续状态（已通过/已取消等终态保持不变）。`,
    confirmLabel: '打回',
    danger: true,
    note: {
      label: '打回原因（必填）',
      placeholder: '写明需要修改什么，leader 会收到这条原因',
      required: true,
    },
    confirmTestId: 'acceptance-queue-confirm-reject',
    noteTestId: 'acceptance-queue-reason',
  })
  if (!result.ok) return
  const reason = (result.note ?? '').trim()
  if (!reason) return
  busyId.value = item.id
  actionError.value = ''
  try {
    await rejectAcceptance(item.id, reason)
    ui.toast('已打回验收，leader 会收到原因')
    await load(true)
  } catch (cause) {
    actionError.value = `打回失败：${errorMessage(cause)}`
    ui.toast(`打回失败：${errorMessage(cause)}`, 'error')
  } finally {
    busyId.value = ''
  }
}

// The queue is an inbox: the acceptance card itself lives in the leader room
// conversation stream, which is where approve/reject can also be done.
function openConversation(item: AcceptanceListItem): void {
  if (!item.leaderId) return
  props.onNavigate(`/leaders/${encodeURIComponent(item.leaderId)}/direct`)
}

function openSupersede(item: AcceptanceListItem): void {
  if (busyId.value) return
  actionError.value = ''
  supersedeTarget.value = item
  supersedeReason.value = ''
  supersedeBy.value = item.supersedeCandidates.length === 1 ? item.supersedeCandidates[0] : ''
  supersedeError.value = ''
}

function closeSupersede(): void {
  if (busyId.value) return
  supersedeTarget.value = null
  supersedeError.value = ''
}

function pickCandidate(id: string): void {
  supersedeBy.value = id
}

async function submitSupersede(): Promise<void> {
  const target = supersedeTarget.value
  if (!target || busyId.value) return
  const reason = supersedeReason.value.trim()
  if (!reason) {
    supersedeError.value = '请填写替代原因。'
    return
  }
  busyId.value = target.id
  supersedeError.value = ''
  try {
    await supersedeAcceptance(target.id, reason, supersedeBy.value.trim() || undefined)
    supersedeTarget.value = null
    ui.toast('已标记为已替代')
    await load(true)
  } catch (cause) {
    supersedeError.value = errorMessage(cause)
  } finally {
    busyId.value = ''
  }
}
</script>

<template>
  <section class="acceptances-page" data-testid="acceptances-page">
    <PageHeader title="待验收" :sub="subtitle">
      <template #actions>
        <Button
          variant="outline"
          size="sm"
          data-testid="acceptance-queue-refresh"
          :loading="loading"
          :on-click="() => load()"
        >刷新</Button>
      </template>
    </PageHeader>

    <ErrorBanner
      v-if="error"
      :message="error"
      hint="请确认 hub 正在运行，并检查 /api/v1/acceptances 是否可用。"
      :on-retry="() => load()"
      :retrying="loading"
      test-id="acceptance-queue-load-error"
    />

    <p v-if="actionError" class="queue-action-error" role="alert" data-testid="acceptance-queue-action-error">
      {{ actionError }}
    </p>

    <div v-if="loading && !loaded" class="queue-loading" data-testid="acceptance-queue-loading" aria-hidden="true">
      <div v-for="index in 3" :key="index" class="queue-skeleton"></div>
    </div>

    <EmptyState
      v-else-if="loaded && !error && items.length === 0"
      title="没有待验收的卡片"
      description="leader 提交验收后会出现在这里；已通过 / 打回 / 撤回 / 替代的卡片不再列出。"
    />

    <div v-else-if="items.length" class="acceptance-queue" data-testid="acceptance-queue">
      <article
        v-for="item in items"
        :key="item.id"
        class="acceptance-queue-item"
        data-testid="acceptance-queue-item"
        :data-acceptance-id="item.id"
        :data-requirement-id="item.requirementId"
        :data-leader-id="item.leaderId"
        :data-room-id="item.roomId"
        :data-flags="item.flags.join(',')"
      >
        <header class="queue-item-head">
          <div class="queue-item-heading">
            <div class="queue-kicker mono">
              需求 {{ item.requirementId }}
              <span>· 第 {{ item.round }} 轮</span>
              <span v-if="item.projectName">· {{ item.projectName }}</span>
            </div>
            <h2 class="queue-title">{{ item.requirementTitle || '未命名需求' }}</h2>
            <p
              v-if="item.requirementIds && item.requirementIds.length > 1"
              class="queue-linked-requirements mono"
              data-testid="acceptance-queue-requirement-ids"
            >
              关联 {{ item.requirementIds.length }} 个需求：
              {{ (item.requirementTitles?.length ? item.requirementTitles : item.requirementIds).join(' / ') }}
            </p>
          </div>
          <div v-if="item.flags.length" class="queue-flags">
            <span
              v-for="flag in item.flags"
              :key="flag"
              class="queue-flag"
              :class="`queue-flag--${flag}`"
              :data-testid="`acceptance-queue-flag-${flag}`"
              :title="flagHint(flag)"
            >{{ flagLabel(flag) }}</span>
          </div>
        </header>

        <p v-if="item.summary" class="queue-summary">{{ item.summary }}</p>

        <dl class="queue-meta">
          <div class="queue-meta-row">
            <dt>Leader</dt>
            <dd data-testid="acceptance-queue-leader">
              {{ item.leaderName || item.leaderId }}
              <span v-if="leaderNote(item)" class="queue-leader-note">{{ leaderNote(item) }}</span>
            </dd>
          </div>
          <div class="queue-meta-row">
            <dt>提交</dt>
            <dd>
              <span :title="item.submittedAt">{{ formatTime(item.submittedAt) }}</span>
              <span class="queue-age" data-testid="acceptance-queue-age">· 已等待 {{ formatAge(item.ageHours) }}</span>
            </dd>
          </div>
          <div v-if="item.branch" class="queue-meta-row">
            <dt>分支</dt>
            <dd class="mono">{{ item.branch }}</dd>
          </div>
          <div v-if="item.howVerified" class="queue-meta-row">
            <dt>怎么验证</dt>
            <dd class="queue-multiline">{{ item.howVerified }}</dd>
          </div>
          <div v-if="item.knownLimits" class="queue-meta-row">
            <dt>已知限制</dt>
            <dd class="queue-multiline">{{ item.knownLimits }}</dd>
          </div>
        </dl>

        <div v-if="item.evidence.length" class="queue-section">
          <div class="queue-label">证据</div>
          <ul class="queue-evidence" data-testid="acceptance-queue-evidence">
            <li v-for="(line, index) in item.evidence" :key="index">{{ line }}</li>
          </ul>
        </div>

        <div v-if="item.urls.length" class="queue-section" data-testid="acceptance-queue-links">
          <div class="queue-label">链接 / 图片</div>
          <div class="queue-links">
            <template v-for="url in item.urls" :key="url">
              <a
                v-if="!isImageUrl(item, url)"
                :href="url"
                target="_blank"
                rel="noopener noreferrer"
                class="queue-link"
                data-testid="acceptance-queue-link"
              >{{ displayUrl(url) }}</a>
              <figure v-else class="queue-image">
                <a :href="url" target="_blank" rel="noopener noreferrer">
                  <img
                    :src="url"
                    :alt="`验收图片 ${displayUrl(url)}`"
                    loading="lazy"
                    data-testid="acceptance-queue-image"
                  />
                </a>
              </figure>
            </template>
          </div>
        </div>

        <div v-if="item.prs.length || item.shas.length || item.checks.length" class="queue-section queue-derived">
          <template v-if="item.prs.length">
            <div class="queue-chip-row">
              <span class="queue-label">PR / MR</span>
              <span v-for="pr in item.prs" :key="pr" class="queue-chip" data-testid="acceptance-queue-pr">{{ pr }}</span>
            </div>
          </template>
          <template v-if="item.shas.length">
            <div class="queue-chip-row">
              <span class="queue-label">SHA</span>
              <span v-for="sha in item.shas" :key="sha" class="queue-chip mono" data-testid="acceptance-queue-sha">{{ sha }}</span>
            </div>
          </template>
          <template v-if="item.checks.length">
            <div class="queue-chip-row">
              <span class="queue-label">检查</span>
              <span v-for="check in item.checks" :key="check" class="queue-chip queue-chip--check" data-testid="acceptance-queue-check">{{ check }}</span>
            </div>
          </template>
        </div>

        <footer class="queue-actions">
          <Button
            v-if="item.leaderId"
            size="sm"
            variant="quiet"
            data-testid="acceptance-queue-open-room"
            :on-click="() => openConversation(item)"
          >去对话流</Button>
          <Button
            size="sm"
            variant="solid"
            data-testid="acceptance-queue-approve"
            :disabled="busyId === item.id"
            :on-click="() => approveItem(item)"
          >通过</Button>
          <Button
            size="sm"
            data-testid="acceptance-queue-reject"
            :disabled="busyId === item.id"
            :on-click="() => rejectItem(item)"
          >打回</Button>
          <Button
            size="sm"
            variant="quiet"
            data-testid="acceptance-queue-supersede"
            :disabled="busyId === item.id"
            :on-click="() => openSupersede(item)"
          >标记已替代</Button>
        </footer>
      </article>
    </div>

    <Teleport to="body">
      <div
        v-if="supersedeTarget"
        class="create-backdrop confirm-backdrop queue-supersede-backdrop"
        tabindex="-1"
        role="dialog"
        aria-modal="true"
        aria-label="标记验收为已替代"
        data-testid="acceptance-supersede-dialog"
        @click.self="closeSupersede"
        @keydown.esc="closeSupersede"
      >
        <form class="create-dialog confirm-dialog queue-supersede-dialog" @submit.prevent="submitSupersede">
          <div class="create-dialog-head">
            <h2 class="queue-dialog-title">标记已替代</h2>
            <button type="button" class="create-close" aria-label="关闭" data-testid="acceptance-supersede-close" @click="closeSupersede">×</button>
          </div>
          <p class="queue-dialog-body">
            把「{{ supersedeTarget.requirementTitle || supersedeTarget.requirementId }}」的待验收卡收尾为已替代；旧需求会关闭，新需求不会被改动。
          </p>
          <label class="field queue-dialog-field">
            <span class="field-label">替代原因（必填）</span>
            <textarea
              v-model="supersedeReason"
              class="textarea"
              rows="3"
              data-testid="acceptance-supersede-reason"
              placeholder="例如：由新的图片池需求替代，旧提交不再验收"
            ></textarea>
          </label>
          <label class="field queue-dialog-field">
            <span class="field-label">替代需求 ID（可选）</span>
            <input
              v-model="supersedeBy"
              class="input"
              type="text"
              data-testid="acceptance-supersede-by"
              list="acceptance-supersede-candidates"
              placeholder="留空表示只标记替代，不指向新需求"
              autocomplete="off"
            />
          </label>
          <datalist id="acceptance-supersede-candidates">
            <option v-for="candidate in supersedeTarget.supersedeCandidates" :key="candidate" :value="candidate"></option>
          </datalist>
          <div v-if="supersedeTarget.supersedeCandidates.length" class="queue-candidate-row">
            <span class="field-label">候选需求</span>
            <button
              v-for="candidate in supersedeTarget.supersedeCandidates"
              :key="candidate"
              type="button"
              class="queue-candidate"
              data-testid="acceptance-supersede-candidate"
              @click="pickCandidate(candidate)"
            >{{ candidate }}</button>
          </div>
          <p v-if="supersedeError" class="queue-dialog-error" role="alert" data-testid="acceptance-supersede-error">{{ supersedeError }}</p>
          <div class="create-actions confirm-actions">
            <Button type="button" data-testid="acceptance-supersede-cancel" :on-click="closeSupersede">取消</Button>
            <Button
              type="submit"
              variant="solid"
              data-testid="acceptance-supersede-submit"
              :loading="Boolean(busyId && supersedeTarget && busyId === supersedeTarget.id)"
            >确认替代</Button>
          </div>
        </form>
      </div>
    </Teleport>
  </section>
</template>

<style scoped>
.acceptances-page {
  width: 100%;
  max-width: 980px;
  margin: 0 auto;
  padding: var(--space-5) var(--space-6) var(--space-6);
}
.queue-action-error {
  margin: 0 0 var(--space-3);
  padding: var(--space-2) var(--space-3);
  border: 1px solid var(--red);
  border-radius: 6px;
  background: var(--red-soft);
  color: var(--red);
  font-size: 12px;
}
.queue-loading {
  display: grid;
  gap: var(--space-3);
}
.queue-skeleton {
  height: 140px;
  border: 1px solid var(--hair);
  border-radius: 10px;
  background: var(--sheet);
}
.acceptance-queue {
  display: grid;
  gap: var(--space-3-5);
}
.acceptance-queue-item {
  border: 1px solid var(--hair);
  border-radius: 10px;
  background: var(--sheet);
  padding: var(--space-4);
  box-shadow: 0 1px 2px rgba(31, 24, 18, .04);
}
.queue-item-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--space-3);
}
.queue-item-heading { min-width: 0; }
.queue-kicker {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-1);
  font-size: 10px;
  color: var(--muted);
}
.queue-title {
  margin: var(--space-1) 0 0;
  font-family: var(--serif);
  font-weight: 500;
  font-size: 20px;
  line-height: 1.3;
  overflow-wrap: anywhere;
}
.queue-linked-requirements {
  margin: var(--space-1) 0 0;
  font-size: 10px;
  color: var(--muted);
  overflow-wrap: anywhere;
}
.queue-flags {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: var(--space-1);
  max-width: 46%;
}
.queue-flag {
  display: inline-flex;
  align-items: center;
  border: 1px solid var(--hair-strong);
  border-radius: 999px;
  padding: 1px 7px;
  font-size: 10px;
  line-height: 1.7;
  color: var(--ink-2);
  background: var(--paper);
  white-space: nowrap;
  cursor: help;
}
.queue-flag--leader_archived,
.queue-flag--leader_missing {
  border-color: var(--red);
  color: var(--red);
  background: var(--red-soft);
}
.queue-flag--stale,
.queue-flag--duplicate,
.queue-flag--superseded_candidate {
  border-color: var(--copper);
  color: var(--copper);
  background: var(--copper-soft, var(--paper));
}
.queue-flag--evidence_missing,
.queue-flag--evidence_mismatch {
  border-color: #9a6a00;
  color: #7a5200;
}
.queue-summary {
  margin: var(--space-2) 0 0;
  font-size: 13px;
  line-height: 1.7;
  color: var(--ink);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.queue-meta {
  display: grid;
  gap: var(--space-1);
  margin: var(--space-3) 0 0;
}
.queue-meta-row {
  display: grid;
  grid-template-columns: 72px minmax(0, 1fr);
  gap: var(--space-2);
  align-items: baseline;
  font-size: 12px;
  line-height: 1.65;
}
.queue-meta-row dt {
  color: var(--muted);
  font-family: var(--mono);
  font-size: 9.5px;
  letter-spacing: .04em;
}
.queue-meta-row dd { margin: 0; min-width: 0; overflow-wrap: anywhere; }
.queue-leader-note { color: var(--red); }
.queue-age { color: var(--muted); }
.queue-multiline { white-space: pre-wrap; }
.queue-section { margin-top: var(--space-3); }
.queue-label {
  display: inline-block;
  margin-bottom: var(--space-1);
  font-family: var(--mono);
  font-size: 9.5px;
  letter-spacing: .05em;
  color: var(--muted);
}
.queue-evidence {
  margin: 0;
  padding-left: var(--space-4);
  font-size: 12px;
  line-height: 1.7;
  color: var(--ink-2);
  overflow-wrap: anywhere;
}
.queue-links {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  gap: var(--space-2);
}
.queue-link {
  display: inline-flex;
  max-width: 100%;
  border: 1px solid var(--hair);
  border-radius: 6px;
  padding: 2px 8px;
  background: var(--paper);
  color: var(--copper);
  font-size: 11.5px;
  text-decoration: underline;
  text-underline-offset: 2px;
  overflow-wrap: anywhere;
}
.queue-image {
  margin: 0;
  border: 1px solid var(--hair);
  border-radius: 8px;
  overflow: hidden;
  background: var(--paper);
  max-width: 220px;
}
.queue-image img {
  display: block;
  width: 100%;
  height: auto;
  max-height: 150px;
  object-fit: cover;
}
.queue-derived { display: grid; gap: var(--space-1-5); }
.queue-chip-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-1);
}
.queue-chip-row .queue-label { margin: 0 var(--space-1) 0 0; }
.queue-chip {
  display: inline-flex;
  max-width: 100%;
  border: 1px solid var(--hair);
  border-radius: 5px;
  padding: 1px 6px;
  background: var(--paper);
  font-size: 10.5px;
  line-height: 1.7;
  color: var(--ink-2);
  overflow-wrap: anywhere;
}
.queue-chip--check { border-color: var(--hair-strong); }
.queue-actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: var(--space-2);
  margin-top: var(--space-3-5);
  padding-top: var(--space-3);
  border-top: 1px solid var(--hair);
}
.queue-supersede-backdrop { z-index: 160; }
.queue-supersede-dialog {
  width: min(480px, 100%);
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}
.queue-dialog-title {
  font-family: var(--serif);
  font-size: 22px;
  font-weight: 500;
  line-height: 1.25;
}
.queue-dialog-body {
  margin: 0;
  font-size: 12px;
  line-height: 1.7;
  color: var(--ink-2);
}
.queue-dialog-field { display: block; }
.queue-candidate-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-1);
}
.queue-candidate-row .field-label { margin: 0 var(--space-1) 0 0; }
.queue-candidate {
  border: 1px solid var(--copper);
  border-radius: 999px;
  padding: 1px 8px;
  background: var(--paper);
  color: var(--copper);
  font-size: 10.5px;
  cursor: pointer;
}
.queue-dialog-error {
  margin: 0;
  color: var(--red);
  font-size: 11px;
}
@media (max-width: 720px) {
  .acceptances-page {
    padding: var(--space-3) var(--space-3) var(--space-5);
  }
  .acceptance-queue-item { padding: var(--space-3); }
  .queue-item-head { flex-direction: column; }
  .queue-flags { max-width: none; justify-content: flex-start; }
  .queue-meta-row { grid-template-columns: 62px minmax(0, 1fr); }
  .queue-actions { justify-content: stretch; }
  .queue-actions :deep(.btn) { flex: 1 1 auto; }
  .queue-supersede-dialog { width: 100%; }
}
</style>
