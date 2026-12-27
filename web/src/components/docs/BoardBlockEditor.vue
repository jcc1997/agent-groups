<script setup lang="ts">
import { onMounted } from 'vue'
import { EditorContent, useEditor, type Editor } from '@tiptap/vue-3'
import StarterKit from '@tiptap/starter-kit'
import { Markdown } from '@tiptap/markdown'
import { Selection, TextSelection } from '@tiptap/pm/state'
import type { Node as ProseMirrorNode } from '@tiptap/pm/model'

/**
 * Notion-style WYSIWYG editor for ONE board block (feedback 179–183).
 *
 * Each `.board.jsonl` line is one block/node. The editor renders a single
 * heading/list item/quote/paragraph exactly like the read view and serializes
 * it back to a single line of markdown. Block-level keys are owned here and
 * reported to BoardView, which owns the board ops:
 * - Enter (also Shift+Enter): at the end it asks for a new block after this
 *   one (lists continue, headings fall back to paragraph); in the middle it
 *   splits the block into `before` (current node) and `after` (new node).
 * - Backspace at the block start: headings/lists/quotes downgrade to a
 *   paragraph first; a paragraph then asks to merge with the previous block.
 * - Paste with newlines: emits the lines so BoardView creates one node each.
 */
const props = withDefaults(
  defineProps<{
    content: string
    nodeId: string
    autofocus?: boolean | 'start' | 'end'
    seedKind?: 'paragraph' | 'bullet' | 'ordered'
  }>(),
  { autofocus: true, seedKind: 'paragraph' },
)

type EnterKind = 'paragraph' | 'bullet' | 'ordered'

const emit = defineEmits<{
  (event: 'change', markdown: string): void
  (event: 'blur', payload: FocusEvent): void
  (event: 'focus', payload: FocusEvent): void
  (event: 'submit'): void
  (event: 'enter-end', payload: { kind: EnterKind }): void
  (event: 'split-block', payload: { before: string; after: string; kind: EnterKind }): void
  (event: 'backspace-start', payload: { markdown: string; empty: boolean }): void
  (event: 'paste-lines', payload: { lines: string[] }): void
}>()

type MarkdownManagerLike = { serialize: (doc: unknown) => string }

function markdownManager(instance: Editor | undefined): MarkdownManagerLike | undefined {
  if (!instance) return undefined
  return (instance.storage as unknown as { markdown?: { manager?: MarkdownManagerLike } }).markdown?.manager
}

function trimMarkdown(markdown: string): string {
  return (markdown ?? '').replace(/\r\n/g, '\n').replace(/\n+$/, '')
}

function serializeDoc(instance: Editor, doc: ProseMirrorNode): string {
  const manager = markdownManager(instance)
  if (!manager) return ''
  try {
    return trimMarkdown(manager.serialize(doc.toJSON()))
  } catch {
    return ''
  }
}

const LIST_TYPES = new Set(['bulletList', 'orderedList', 'listItem'])
const DOWNGRADABLE = new Set(['heading', 'bulletList', 'orderedList', 'blockquote', 'codeBlock'])

function enterKindAt(instance: Editor): EnterKind {
  const { $from } = instance.state.selection
  // Walk from the doc down to the cursor: a list anywhere in the ancestor
  // chain means the next block continues that list.
  for (let depth = 1; depth < $from.depth; depth += 1) {
    const name = $from.node(depth).type.name
    if (LIST_TYPES.has(name)) return name === 'orderedList' ? 'ordered' : 'bullet'
  }
  return 'paragraph'
}

function hasTrailingEmptyParagraph(doc: ProseMirrorNode): boolean {
  if (doc.childCount < 2) return false
  const last = doc.lastChild
  return Boolean(last && last.type.name === 'paragraph' && last.content.size === 0)
}

/** Tiptap's trailing-node plugin appends an empty paragraph after headings,
    lists and quotes; ignore it when judging whether a node is one block. */
function isSingleBlockDoc(doc: ProseMirrorNode): boolean {
  return doc.childCount === 1 || (doc.childCount === 2 && hasTrailingEmptyParagraph(doc))
}

function downgradeToParagraph(instance: Editor): boolean {
  const { state } = instance
  if (!isSingleBlockDoc(state.doc)) return false
  const first = state.doc.firstChild
  if (!first) return false
  let inline = first.content
  if (first.type.name === 'bulletList' || first.type.name === 'orderedList') {
    const item = first.firstChild
    const paragraph = item?.firstChild
    inline = paragraph?.content ?? item?.content ?? inline
  } else if (first.type.name === 'blockquote' || first.type.name === 'codeBlock') {
    const inner = first.firstChild
    inline = inner ? inner.content : first.content
  }
  const paragraphType = state.schema.nodes.paragraph
  if (!paragraphType) return false
  const paragraph = paragraphType.create(null, inline)
  const tr = state.tr.replaceWith(0, state.doc.content.size, paragraph)
  try {
    tr.setSelection(TextSelection.create(tr.doc, 1))
  } catch {
    // An empty paragraph still accepts the default selection.
  }
  instance.view.dispatch(tr)
  return true
}

function handleEnter(instance: Editor): void {
  const { state } = instance
  const { doc, selection } = state
  const kind = enterKindAt(instance)
  // Position-based check: an empty selection is at the block end/start when
  // no text lies after/before the cursor (list wrappers add structural
  // positions, so comparing with Selection.atEnd(doc).from is unreliable).
  const atEnd =
    selection.empty && doc.textBetween(selection.from, doc.content.size, '', '\n') === ''
  const atStart = selection.empty && doc.textBetween(0, selection.from, '', '\n') === ''
  // End of the block (or cursor at the very start): ask for a fresh block
  // right after this one. Shift+Enter is handled here too so a node can never
  // grow a second line.
  if (atEnd || atStart) {
    emit('enter-end', { kind })
    return
  }
  const before = serializeDoc(instance, doc.cut(0, selection.from))
  const after = serializeDoc(instance, doc.cut(selection.to))
  if (!before || !after || before.includes('\n') || after.includes('\n')) {
    // Legacy multi-line node: a half spanning several blocks would keep the
    // old multi-line shape, so fall back to a new block after this one.
    emit('enter-end', { kind })
    return
  }
  emit('split-block', { before, after, kind })
}

function handleBackspace(instance: Editor): boolean {
  const { state } = instance
  const { doc, selection } = state
  if (!selection.empty) return false
  if (doc.textBetween(0, selection.from, '', '\n') !== '') return false
  const first = doc.firstChild
  if (!first) return false
  if (isSingleBlockDoc(doc) && DOWNGRADABLE.has(first.type.name)) {
    return downgradeToParagraph(instance)
  }
  if (first.type.name !== 'paragraph' || !isSingleBlockDoc(doc)) return false
  const markdown = serializeDoc(instance, doc).trim()
  emit('backspace-start', { markdown, empty: markdown === '' })
  return true
}

const seedContent =
  props.seedKind === 'bullet'
    ? '<ul><li><p></p></li></ul>'
    : props.seedKind === 'ordered'
      ? '<ol><li><p></p></li></ol>'
      : (props.content ?? '')

/**
 * Focus the block without scrolling the page (feedback 202). ProseMirror's
 * `view.focus()` uses `preventScroll`, unlike Tiptap's focus command which
 * also runs `scrollIntoView` on the selection and jumps the reading position.
 */
function focusViewWithoutScroll(instance: Editor): void {
  if (typeof requestAnimationFrame !== 'function') return
  requestAnimationFrame(() => {
    if (!instance.isDestroyed && !instance.view.hasFocus()) instance.view.focus()
  })
}

const editor = useEditor({
  content: seedContent,
  contentType: props.seedKind === 'paragraph' ? 'markdown' : 'html',
  autofocus: props.autofocus === false ? false : props.autofocus === 'start' ? 'start' : 'end',
  extensions: [
    StarterKit.configure({
      heading: { levels: [1, 2, 3, 4, 5, 6] },
      link: { openOnClick: false, autolink: true },
      // No trailing empty paragraph: it would add a line to the edit view that
      // the read view does not have, making the block jump on entry (feedback 202).
      trailingNode: false,
    }),
    Markdown.configure({
      markedOptions: { gfm: true, breaks: false },
    }),
  ],
  editorProps: {
    handleKeyDown(_view, event) {
      if (event.isComposing) return false
      if ((event.metaKey || event.ctrlKey) && event.key === 'Enter') {
        event.preventDefault()
        emit('submit')
        return true
      }
      const instance = editor.value
      if (!instance || instance.isDestroyed) return false
      if (event.key === 'Enter') {
        // Enter and Shift+Enter both stay block-level: one line per node.
        event.preventDefault()
        handleEnter(instance)
        return true
      }
      if (
        event.key === 'Backspace' &&
        !event.metaKey &&
        !event.ctrlKey &&
        !event.altKey &&
        !event.shiftKey
      ) {
        if (handleBackspace(instance)) {
          event.preventDefault()
          return true
        }
      }
      return false
    },
    handlePaste(_view, event) {
      const text = event.clipboardData?.getData?.('text/plain') ?? ''
      if (!text || !/[\r\n]/.test(text)) return false
      const lines = text
        .split(/\r?\n/)
        .map((line) => line.trim())
        .filter((line) => line !== '')
      if (!lines.length) return true
      emit('paste-lines', { lines })
      return true
    },
    attributes: {
      class: 'docs-board-prosemirror',
      'data-testid': 'board-node-editor',
      'aria-label': `编辑节点 ${props.nodeId}`,
      role: 'textbox',
      'aria-multiline': 'false',
      spellcheck: 'false',
    },
  },
  onUpdate: ({ editor: current }) => {
    emit('change', trimMarkdown(current.getMarkdown()))
  },
  onFocus: ({ event }) => {
    emit('focus', event)
  },
  onBlur: ({ event }) => {
    emit('blur', event)
  },
})

// The autofocus option above already placed the initial selection. Tiptap's
// delayed autofocus command would re-focus and scroll the selection into view;
// turn it off before that timer fires and focus the view ourselves.
if (props.autofocus !== false) {
  onMounted(() => {
    const instance = editor.value
    if (!instance || instance.isDestroyed) return
    instance.setOptions({ autofocus: false })
    focusViewWithoutScroll(instance)
  })
}

function currentMarkdown(): string {
  const instance = editor.value
  if (!instance || instance.isDestroyed) return ''
  return trimMarkdown(instance.getMarkdown())
}

function setMarkdown(markdown: string): void {
  const instance = editor.value
  if (!instance || instance.isDestroyed) return
  instance.commands.setContent(markdown, { contentType: 'markdown' })
}

function focusEnd(): void {
  const instance = editor.value
  if (!instance || instance.isDestroyed) return
  instance.commands.setTextSelection(Selection.atEnd(instance.state.doc).from)
  focusViewWithoutScroll(instance)
}

defineExpose({
  editor,
  currentMarkdown,
  setMarkdown,
  focusEnd,
  getEditor: () => editor.value,
})
</script>

<template>
  <EditorContent
    v-if="editor"
    class="docs-board-rich-editor"
    :editor="editor"
  />
</template>
