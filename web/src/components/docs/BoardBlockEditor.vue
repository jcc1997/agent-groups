<script setup lang="ts">
import { EditorContent, useEditor } from '@tiptap/vue-3'
import StarterKit from '@tiptap/starter-kit'
import { Markdown } from '@tiptap/markdown'

/**
 * Notion-style WYSIWYG block editor for a markdown board node (feedback
 * 169/170). The node's markdown text is parsed into real headings, lists,
 * quotes, code etc. by Tiptap (ProseMirror) and serialized back to markdown on
 * every change; raw markdown syntax is never shown in edit mode.
 */
const props = withDefaults(
  defineProps<{
    content: string
    nodeId: string
    autofocus?: boolean
  }>(),
  { autofocus: true },
)

const emit = defineEmits<{
  (event: 'change', markdown: string): void
  (event: 'blur', payload: FocusEvent): void
  (event: 'focus', payload: FocusEvent): void
  (event: 'submit'): void
}>()

const editor = useEditor({
  content: props.content ?? '',
  contentType: 'markdown',
  autofocus: props.autofocus ? 'end' : false,
  extensions: [
    StarterKit.configure({
      heading: { levels: [1, 2, 3, 4, 5, 6] },
      link: { openOnClick: false, autolink: true },
    }),
    Markdown.configure({
      markedOptions: { gfm: true, breaks: false },
    }),
  ],
  editorProps: {
    // Cmd/Ctrl+Enter commits and leaves the block instead of letting the
    // hard-break shortcut insert a markdown line break.
    handleKeyDown(_view, event) {
      if ((event.metaKey || event.ctrlKey) && event.key === 'Enter') {
        emit('submit')
        return true
      }
      return false
    },
    attributes: {
      class: 'docs-board-prosemirror',
      'data-testid': 'board-node-editor',
      'aria-label': `编辑节点 ${props.nodeId}`,
      role: 'textbox',
      'aria-multiline': 'true',
      spellcheck: 'false',
    },
  },
  onUpdate: ({ editor: current }) => {
    // Tiptap's markdown serializer ends block documents with blank lines;
    // keep stored node text free of trailing newlines (round-trip fidelity).
    emit('change', current.getMarkdown().replace(/\n+$/, ''))
  },
  onFocus: ({ event }) => {
    emit('focus', event)
  },
  onBlur: ({ event }) => {
    emit('blur', event)
  },
})

function currentMarkdown(): string {
  const instance = editor.value
  if (!instance || instance.isDestroyed) return ''
  return instance.getMarkdown().replace(/\n+$/, '')
}

function setMarkdown(markdown: string): void {
  const instance = editor.value
  if (!instance || instance.isDestroyed) return
  instance.commands.setContent(markdown, { contentType: 'markdown' })
}

function focusEnd(): void {
  editor.value?.commands?.focus('end')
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
