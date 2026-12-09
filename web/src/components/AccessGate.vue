<script setup lang="ts">
import { ref } from 'vue'
import { useSessionStore } from '../stores/session'

const session = useSessionStore()
const token = ref('')
const submitting = ref(false)

async function enter(): Promise<void> {
  if (!token.value.trim() || submitting.value) return
  submitting.value = true
  try {
    const ok = await session.submitToken(token.value)
    if (!ok) {
      // Error copy is owned by the session store; keep the input so the user can paste again.
    }
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <div class="gate">
    <section class="gate-cover">
      <div class="brand">
        <span class="brand-mark" aria-hidden="true">
          <svg width="22" height="22" viewBox="0 0 28 28" fill="none">
            <path d="M7.5 5.5h-3v17h3M20.5 5.5h3v17h-3" stroke="currentColor" stroke-width="1.4" />
            <circle cx="10.8" cy="14" r="1.25" fill="currentColor" />
            <circle cx="14" cy="14" r="1.6" fill="currentColor" />
            <circle cx="17.2" cy="14" r="1.25" fill="currentColor" />
          </svg>
        </span>
        <span class="brand-name">Agent Groups</span>
      </div>
      <div class="gate-copy">
        <div class="kicker">自托管 · 单机</div>
        <h1>把一支 AI 团队<br />放在一张桌子上</h1>
        <p>你给目标和判断，leader 接住细节，niuma 执行，所有交互都发生在房间里。</p>
      </div>
      <div class="gate-facts"><span>MIT</span><span>数据在本地</span><span>多 runtime</span></div>
    </section>

    <section class="gate-panel">
      <div class="gate-form">
        <div class="kicker">访问</div>
        <h2>需要访问 token</h2>
        <p>使用启动时打印的访问链接，或粘贴 token。</p>
        <label class="field">
          <span class="field-label">token</span>
          <input
            v-model="token"
            class="input"
            data-testid="gate-token-input"
            autocomplete="off"
            autocapitalize="off"
            spellcheck="false"
            :disabled="submitting"
            @keydown.enter.prevent="enter"
          />
        </label>
        <p v-if="session.gateError" class="gate-error" data-testid="gate-error" role="alert">
          {{ session.gateError }}
        </p>
        <button
          class="btn btn-solid gate-enter"
          type="button"
          data-testid="gate-enter"
          :disabled="!token.trim() || submitting"
          @click="enter"
        >
          {{ submitting ? '验证中…' : '进入 Agent Groups' }}
        </button>
        <p class="gate-hint">首次 URL 会带 token；丢失后重新获取访问链接。</p>
      </div>
    </section>
  </div>
</template>
