import { nextTick } from 'vue'
import { mount, type VueWrapper } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import type { KnowledgeFile } from '../../src/api/types'
import KnowledgeTree from '../../src/components/project/KnowledgeTree.vue'

const FILES: KnowledgeFile[] = [
  { path: 'root.md', bytes: 10 },
  { path: 'docs/guide.md', bytes: 10 },
  { path: 'docs/nested/deep.md', bytes: 10 },
  { path: 'docs/nested/other.md', bytes: 10 },
]

function mountTree(overrides: { files?: KnowledgeFile[]; selectedPath?: string } = {}) {
  const onSelect = vi.fn()
  const wrapper = mount(KnowledgeTree, {
    props: {
      files: overrides.files ?? FILES,
      selectedPath: overrides.selectedPath ?? 'docs/guide.md',
      onSelect,
    },
    attachTo: document.body,
  })
  return { wrapper, onSelect }
}

function nodeKey(element: Element): string {
  return (
    element.getAttribute('data-file-path') ??
    element.getAttribute('data-folder-path') ??
    ''
  )
}

function activeKey(): string {
  return nodeKey(document.activeElement as Element)
}

function tabStops(wrapper: VueWrapper): Element[] {
  return wrapper.findAll('[role="treeitem"][tabindex="0"]').map((item) => item.element)
}

function focusNode(wrapper: VueWrapper, selector: string): void {
  ;(wrapper.get(selector).element as HTMLElement).focus()
}

async function pressKey(key: string): Promise<void> {
  const target = document.activeElement as HTMLElement
  target.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true }))
  await nextTick()
}

describe('KnowledgeTree ARIA tree semantics and keyboard navigation', () => {
  it('exposes tree/treeitem levels and a single roving tab stop on the selected file', async () => {
    const { wrapper } = mountTree()
    const tree = wrapper.get('[data-testid="knowledge-tree"]')
    expect(tree.attributes('role')).toBe('tree')
    expect(tree.attributes('aria-label')).toBe('知识库文件')

    // 239: no synthetic 根目录 node; top-level folders/files are level 1.
    expect(wrapper.find('[data-testid="knowledge-root"]').exists()).toBe(false)
    const items = wrapper.findAll('[role="treeitem"]')
    expect(items.length).toBeGreaterThan(0)
    for (const item of items) {
      const depth = Number(item.attributes('data-depth'))
      expect(item.attributes('aria-level')).toBe(String(depth + 1))
    }
    expect(wrapper.get('[data-folder-path="docs"]').attributes('aria-level')).toBe('1')
    expect(wrapper.get('[data-folder-path="docs/nested"]').attributes('aria-level')).toBe('2')
    expect(wrapper.get('[data-file-path="docs/nested/deep.md"]').attributes('aria-level')).toBe('3')
    expect(wrapper.get('[data-file-path="root.md"]').attributes('aria-level')).toBe('1')

    expect(tabStops(wrapper)).toHaveLength(1)
    expect(nodeKey(tabStops(wrapper)[0]!)).toBe('docs/guide.md')
    expect(wrapper.get('[data-file-path="docs/guide.md"]').attributes('aria-selected')).toBe('true')
    expect(wrapper.get('[data-folder-path="docs"]').attributes('tabindex')).toBe('-1')

    // Focusing another node moves the single tab stop to it.
    focusNode(wrapper, '[data-folder-path="docs"]')
    await nextTick()
    expect(tabStops(wrapper)).toHaveLength(1)
    expect(nodeKey(tabStops(wrapper)[0]!)).toBe('docs')

    // Selecting another file (prop change) moves the tab stop to it.
    await wrapper.setProps({ selectedPath: 'docs/nested/deep.md' })
    await nextTick()
    expect(tabStops(wrapper)).toHaveLength(1)
    expect(nodeKey(tabStops(wrapper)[0]!)).toBe('docs/nested/deep.md')
  })

  it('supports Up/Down, Left/Right expand/collapse and parent moves, Home/End with roving tabindex', async () => {
    const { wrapper } = mountTree({ selectedPath: '' })
    await nextTick()
    expect(activeKey()).toBe('')
    expect(nodeKey(tabStops(wrapper)[0]!)).toBe('docs')

    focusNode(wrapper, '[data-file-path="docs/guide.md"]')
    await nextTick()
    expect(activeKey()).toBe('docs/guide.md')

    // Left on a file moves focus to its parent folder.
    await pressKey('ArrowLeft')
    expect(activeKey()).toBe('docs')

    // Left on an expanded folder collapses it and keeps focus on the folder.
    await pressKey('ArrowLeft')
    expect(activeKey()).toBe('docs')
    expect(wrapper.get('[data-folder-path="docs"]').attributes('aria-expanded')).toBe('false')
    expect(wrapper.find('[data-folder-path="docs/nested"]').exists()).toBe(false)
    expect(wrapper.find('[data-file-path="docs/guide.md"]').exists()).toBe(false)
    expect(tabStops(wrapper)).toHaveLength(1)
    expect(nodeKey(tabStops(wrapper)[0]!)).toBe('docs')

    // Left on a top-level collapsed folder has no parent; focus stays put.
    await pressKey('ArrowLeft')
    expect(activeKey()).toBe('docs')

    // Up on the first item stays there.
    await pressKey('ArrowUp')
    expect(activeKey()).toBe('docs')

    // Down moves to the next visible node.
    await pressKey('ArrowDown')
    expect(activeKey()).toBe('root.md')
    await pressKey('ArrowUp')
    expect(activeKey()).toBe('docs')

    // Right on a collapsed folder expands it without moving focus.
    await pressKey('ArrowRight')
    expect(activeKey()).toBe('docs')
    expect(wrapper.get('[data-folder-path="docs"]').attributes('aria-expanded')).toBe('true')
    expect(wrapper.find('[data-folder-path="docs/nested"]').exists()).toBe(true)

    // Right on an expanded folder moves to its first child.
    await pressKey('ArrowRight')
    expect(activeKey()).toBe('docs/nested')

    // Down walks the visible flattened nodes in order.
    await pressKey('ArrowDown')
    expect(activeKey()).toBe('docs/nested/deep.md')
    await pressKey('ArrowDown')
    expect(activeKey()).toBe('docs/nested/other.md')
    await pressKey('ArrowDown')
    expect(activeKey()).toBe('docs/guide.md')

    // End jumps to the last visible node; Down stays there.
    await pressKey('End')
    expect(activeKey()).toBe('root.md')
    await pressKey('ArrowDown')
    expect(activeKey()).toBe('root.md')

    // Home jumps to the first visible node; Up stays there.
    await pressKey('Home')
    expect(activeKey()).toBe('docs')
    await pressKey('ArrowUp')
    expect(activeKey()).toBe('docs')

    // Roving tabindex follows the focused node at every step.
    expect(tabStops(wrapper)).toHaveLength(1)
    expect(nodeKey(tabStops(wrapper)[0]!)).toBe('docs')
    await pressKey('End')
    expect(tabStops(wrapper)).toHaveLength(1)
    expect(nodeKey(tabStops(wrapper)[0]!)).toBe('root.md')

    // Left on a top-level file has no parent; focus stays put.
    await pressKey('ArrowLeft')
    expect(activeKey()).toBe('root.md')
  })

  it('keeps a single tab stop and correct levels for 200+ files', async () => {
    const files: KnowledgeFile[] = Array.from({ length: 220 }, (_, index) => ({
      path: `dir-${index % 5}/file-${String(index).padStart(3, '0')}.md`,
      bytes: 10,
    }))
    const { wrapper } = mountTree({ files, selectedPath: 'dir-4/file-219.md' })
    await nextTick()
    const items = wrapper.findAll('[role="treeitem"]')
    expect(items.length).toBeGreaterThan(220)
    for (const item of items) {
      expect(item.attributes('aria-level')).toBe(String(Number(item.attributes('data-depth')) + 1))
    }
    expect(tabStops(wrapper)).toHaveLength(1)
    expect(nodeKey(tabStops(wrapper)[0]!)).toBe('dir-4/file-219.md')
    focusNode(wrapper, '[data-file-path="dir-4/file-219.md"]')
    await pressKey('Home')
    expect(activeKey()).toBe('dir-0')
    await pressKey('End')
    expect(activeKey()).toBe('dir-4/file-219.md')
  })
})
