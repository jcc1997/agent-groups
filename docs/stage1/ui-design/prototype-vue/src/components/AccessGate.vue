<script setup lang="ts">
import { ref } from 'vue'
const props = defineProps<{ onEnter: (token: string) => void }>()
const token = ref('demo-token')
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
        <h2>输入 token</h2>
        <p>首次启动 CLI 会打印带 token 的访问链接。</p>
        <label class="field">
          <span class="field-label">token</span>
          <input
            v-model="token"
            class="input"
            autocomplete="off"
            autocapitalize="off"
            spellcheck="false"
            data-autofocus
            @keydown.enter="props.onEnter(token)"
          />
        </label>
        <button class="btn btn-solid gate-enter" :disabled="!token.trim()" @click="props.onEnter(token)">进入 Agent Groups</button>
        <p class="gate-hint">演示 token：demo-token</p>
      </div>
    </section>
  </div>
</template>
