# UI 基础组件

原型内的共享视觉组件放这里。页面只传数据/回调，不重写样式；视觉 token 与基础类仍以
[`src/styles/app.css`](../../styles/app.css) 为准，组件新增的状态和尺寸在
[`src/styles/ui-kit.css`](../../styles/ui-kit.css)。

## 约定

- 组件统一用 **props 回调**（`onClick` / `onSelect` / `onUpdate` / `onSend`），不用 `emit`；便于直接复制到 `web/`（Vue 3.5 同栈）；
- 组件内部复用 app.css 里的既有类（`.btn`、`.icon-btn`、`.avatar`、`.tag`、`.field`、
  `.page-head`、`.leader-layout`、`.split-page`、`.msg`、`.composer`、`.def-row` ...），
  避免复制整套旧样式；
- 新样式只写进 `ui-kit.css`，并且只用现有 CSS variables。

## 组件

| 组件 | 用途 / API |
|---|---|
| `Button.vue` | `variant: solid \| outline \| quiet`、`size: sm \| md`、`block`、`onClick`。一个视图最多一个 solid。 |
| `IconButton.vue` | `label` / `title` / `onClick`，slot 放 `<Icon name="..." />`。 |
| `Avatar.vue` | `name`、`size: sm \| md \| lg`（默认 md，28px；sm 24px）。 |
| `Tag.vue` | slot 文案；`alert` 打开红色告警态。 |
| `Field.vue` | `label`、`hint`，默认 slot 放 `.input` / `.select` / `.textarea`。 |
| `PageHeader.vue` | `title`、`sub`、`kicker`、`variant: page \| board`；`#actions` 放按钮。 |
| `SplitLayout.vue` | `variant: directory \| leader`、`collapsed`；`#index` 放左目录，默认 slot 放右内容。 |
| `ListRow.vue` | `variant: leader \| setting`、`active`、`onClick`；`#leading` 放头像，设置行还可用 `#trailing`。 |
| `SectionHeader.vue` | `num`、`title`、`layout: inline \| stacked`；不传 description，标题下不写说明副标。 |
| `EmptyState.vue` | `title`、`description`；默认 slot 放下一步动作。 |
| `Composer.vue` | `modelValue`、`onUpdate(value)`、`onSend()`、`placeholder`、`sendLabel`。 |
| `MessageBubble.vue` | `name`、`text`、`role`、`tone: leader \| boss`、`variant: timeline \| compact`；默认 slot 放消息卡。 |
| `StatusDot.vue` | `status: busy \| idle \| off \| stalled`（`stalled` 归为 off），`label`。 |
| `Tabs.vue` | `items: { id, label }[]`、`modelValue`、`onSelect`、`variant: line \| segmented`。 |

## 示例

```vue
<PageHeader title="Leader" :sub="`${leaders.length} 个 leader`">
  <template #actions><Button>＋ 创建 leader</Button></template>
</PageHeader>

<SplitLayout variant="leader" :collapsed="collapsed">
  <template #index>
    <ListRow
      v-for="item in leaders"
      :key="item.id"
      variant="leader"
      :active="item.id === selectedId"
      :on-click="() => select(item)"
    >
      <template #leading><Avatar :name="item.name" /></template>
      <span class="leader-name">{{ item.name }}</span>
      <Tag v-if="item.pending" :alert="!!item.alert">{{ item.tag }}</Tag>
    </ListRow>
  </template>
  <Room ... />
</SplitLayout>

<Composer :model-value="draft" :on-update="(v) => draft = v" :on-send="send" />
```

设置/配置页复用同一个 `SplitLayout`（`variant="directory"`），左目录放 `.split-link`，
右内容用 `SectionHeader` + `Field` / `ListRow` 组成。

- **选中/状态禁止使用左侧 border**：active 统一用条目外部 gap indicator；禁止 `border-left` / 左侧 inset 阴影 / 左侧色条；卡片、线程、引用、设置项同理。
