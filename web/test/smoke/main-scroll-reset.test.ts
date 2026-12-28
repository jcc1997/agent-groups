import { defineComponent, h, nextTick } from 'vue'
import { mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter, useRoute } from 'vue-router'
import { describe, expect, it } from 'vitest'
import { useMainScrollReset } from '../../src/composables/useMainScrollReset'

describe('main scroll reset', () => {
  it('keeps .main scrollTop on query/hash-only changes and resets on path/params changes', async () => {
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: '/projects/:id/issues', name: 'project', component: { template: '<div />' } },
        { path: '/projects/:id/issues/:issueId', name: 'project-issue', component: { template: '<div />' } },
        { path: '/rooms/:room', name: 'leader', component: { template: '<div />' } },
      ],
    })
    await router.push('/projects/proj-1/issues')
    await router.isReady()
    mount(
      defineComponent({
        setup() {
          useMainScrollReset(useRoute())
          return () => h('div')
        },
      }),
      { global: { plugins: [router] } },
    )
    const main = document.createElement('main')
    main.className = 'main'
    document.body.appendChild(main)
    main.scrollTop = 180

    // Issue filters and thread query changes must not touch `.main`.
    await router.replace({ query: { status: 'open' } })
    await nextTick()
    expect(main.scrollTop).toBe(180)
    await router.replace({ query: { status: 'accepted', thread: 'msg-1' } })
    await nextTick()
    expect(main.scrollTop).toBe(180)
    await router.replace({ query: { thread: 'msg-2' }, hash: '#msg-2' })
    await nextTick()
    expect(main.scrollTop).toBe(180)

    // Real page switches (path or params) still reset `.main`.
    await router.push('/projects/proj-1/issues/iss-1')
    await nextTick()
    expect(main.scrollTop).toBe(0)
    main.scrollTop = 120
    await router.push('/projects/proj-2/issues')
    await nextTick()
    expect(main.scrollTop).toBe(0)
    main.scrollTop = 70
    await router.push('/rooms/room-1?thread=root-a')
    await nextTick()
    expect(main.scrollTop).toBe(0)
  })
})
