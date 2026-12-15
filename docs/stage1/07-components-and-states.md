# 组件与状态规范

## 1. 共享组件

| 组件 | 用途 | 关键状态 |
|---|---|---|
| `LeaderRow` | leader 列表行 | 默认 / 选中 / 小状态图标（idle / working / meeting / stopped；`title` + 行 `aria-label`）；最新消息标签 `会议请求` / `知会` / `验收请求` / `审批` |
| `SecretaryEntry` | Leader 列表最顶部固定「秘书」tab → boss room | 默认 / 选中 / 未读 / 未创建（旧实例一次性创建入口） |
| `SitePill` + `SitePanel` | 顶栏 `site: <boss site>`（手机为 `site` 图标按钮）→「在场」面板（role=dialog，列 `Secretary → 全部 leader` 的 site；不列 Boss / niuma） | 默认 / 打开 / 加载中 / 错误 / 长列表滚动 |
| `RoomTabs` | Leader 页房间切换 | Leader 房间 / 验收；无会议 tab；验收关闭 |
| `MeetingRequestCard` | Leader 房间时间线里的 meeting request 卡片 | 待确认 / 确认中 / 已确认（自动跳转）/ 暂不开 / 失败 |
| `MeetingList` / `MeetingRow` | 全局会议列表（待你确认 / 进行中 / 已结束） | 空 / 载入 / 错误 / 各段 / 已关闭只读 |
| `SecretarySettingsSection` | Settings → Secretary | 已创建 / 未创建（一次性创建入口）/ 保存中 / 保存失败 / 运行中 / 已停止 / 重置会话中 |
| `MessageCard` | Leader 房间审批 / 知会消息卡 | 审批 / 知会 |
| `AcceptanceCard` | 验收聊天流卡片 | 待裁决 / 通过 / 打回 |
| `AuthorKindBadge` | 消息作者身份：boss / Secretary（代表 boss）/ leader / niuma | 只读 |
| `OnboardingStep06` | 引导第 06 步：创建秘书（必选） | 默认 / 提交中 / 成功完成态 / 失败（停在本步） |
| `ProjectTree` | 项目 / 需求 / 知识库文件树 | 展开 / 收起 / 选中 |
| `CreateDialog` | 创建 leader / 项目 | 默认 / 校验错误 / 提交中 |
| `AgentStatus` | secretary / leader / niuma 状态 | idle / busy / stalled / offline / sleeping / waking / stopped |
| `EvidenceList` | 验收证据 | 可打开 / 链接失效 / 加载中 |
| `DecisionBlock` | 选项与风险 | 单选 / 已决定 / 已取消 |
| `ConfirmDialog` | 危险操作确认 | 打开 / 确认中 / 失败 |
| `EmptyState` | 空页面 | 有引导 / 无引导 |
| `ErrorBanner` | 连接 / 接口错误 | 重试中 / 已恢复 |
| `TokenField` | 访问 token | 隐藏 / 显示、复制成功 |
| `ComposerToken` | @成员 / 白板节点 | mention / page / 原子删除 / 高亮 |
| `SearchOverlay` | 全局搜索（Cmd+K；不含秘书入口） | PC dialog / mobile 页面 / 分组结果 |
| `ThreadBlock` | 消息线程 | 收起 / 展开 / 懒渲染 |
| `RuntimeBadge` | runtime 状态 | ready / missing / unauthenticated / unsupported / error |
| `PageHeader` | 页面标题 / 操作 | 普通 / sticky |
| `BottomNav` | 手机底部导航 | Leader / 会议 / 项目 / 设置 |

## 2. 通用状态矩阵

每个页面 / 组件至少覆盖：

| 状态 | 定义 | 要求 |
|---|---|---|
| 空 | 没有数据 | 说明为什么空 + 下一步 |
| 载入 | 首次加载 | 骨架屏，不闪白 |
| 刷新 | 后台更新 | 不阻塞当前操作 |
| 错误 | 接口 / 网络失败 | 人话错误 + 重试 |
| 离线 | 连接断开 | 顶部条 + 自动重连 |
| 只读 | 无权限 / 已关闭 | 隐藏操作，保留内容 |
| 危险确认 | 删除 / 关闭 / 刷新 token / 结束会议 | 说明后果；不把纪要等 workflow 期望做成硬前置 |
| 成功反馈 | 操作完成 | 轻量 toast，不打断 |

补充：引导第 06 步的失败态必须停留在本步（无“跳过”）；未创建秘书的旧实例在秘书 tab 与 Settings → Secretary 显示一次性创建入口。

## 3. 交互原则

- **选中/状态不画左边框**：active 使用条目外部左侧 gap indicator；禁止 `border-left` / 左侧 inset 阴影 / 左侧色条；消息卡、线程、引用、设置项同理（详见 visual-system / 15 §1）。

- 一个页面只有一个主操作；
- 危险操作必须说明后果；
- 失败不丢输入；
- 乐观更新要有失败回滚；
- 不自动刷新页面，状态变化用局部更新；
- **不新增“额外审批 / 二次确认”闸门**：没有“会议结束前必须有纪要”的硬校验，没有“删除前必须弹确认”的统一弹窗（由 `secretary-duty` / prompt 承担）；不因 workflow 缺项拒绝操作；
- 错误文案不出现内部错误码 / 堆栈；
- 键盘：**Cmd+K 仍是全局搜索**；Enter 发送 / 确认，Shift+Enter 换行；Esc 关闭弹层；Tab 顺序合理；
- 焦点：弹层打开聚焦首个输入，关闭还原焦点；会议确认后自动跳转落在会议房间（见 15 §15）。

## 4. 响应式

| 断点 | 行为 |
|---|---|
| ≥ 1200px | 桌面 shell：全局左导航 + 主内容；顶栏 `site:` pill |
| 901–1199px | 桌面 shell 收窄；Leader 页 master-detail（左列可收窄）；会议浮层布局 |
| 721–900px | 桌面 shell 收窄；Leader 页页面栈：列表全宽 → 全宽房间 + 顶部 `返回 Leader 列表`（不是列表上方堆叠）；会议浮层布局 |
| ≤ 720px | mobile shell：页面栈、底部 4 tab、contextbar；顶栏 `site` 图标 → 「在场」面板 |

手机与桌面功能完全一致：Leader（含秘书 tab）、会议、Leader 房间 / 验收房间、项目、设置都可操作。

## 5. 可访问性

- 颜色对比度达到 WCAG AA；
- 状态不只靠颜色；Leader / Secretary 列表行状态图标带 `title` 并计入行 `aria-label`，行内不显示英文状态文案；
- 表单有 label；
- 弹层焦点管理；
- 键盘可完成核心流程；
- 触控目标 ≥44px（视觉 32–36，透明 hit slop 补足）；
- 会议自动跳转时对屏幕阅读器播报新页面标题 / 焦点进入会议输入框。

## 6. 通知

- 不做站内通知中心、免打扰；
- 浏览器通知默认开启；任何房间的新消息（本人发送除外）都提醒；
- 通知内容为来源（leader 名 / 会议标题 / 秘书）+ 消息摘要；点击打开对应 room（会议 → `#/meetings/<id>`；boss room → 秘书 tab / `#/secretary`）；
- 未读：Leader 列表未读点、秘书 tab 未读点、会议列表 / 房间未读、审批 / 知会红标签；
- 设置页显示浏览器权限状态，可重新请求；不做通知历史。

## 7. 主题与语言

- 支持暗色模式（跟随系统 / 手动切换）；
- 支持多语言；
- 支持 PWA；
- 浏览器通知默认开启。
