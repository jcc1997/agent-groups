# UI 与交互规范

- 状态：v1.16（2026-12-15，CR-003 更新）
- 目标：把「产品怎么用」细化到实现前可评审的程度；所有界面、状态、交互、反馈都在这里或逐屏文档中有定义。
- 读法：§1–§14 是通用规范与既有页面；**§15 是 CR-003 交互要求汇总**（SECRETARY / 会议 / site / 知识 / 引导 / Settings）。逐屏细节见 [`screens/secretary.md`](screens/secretary.md)、[`screens/meetings.md`](screens/meetings.md)、[`screens/meeting-room.md`](screens/meeting-room.md)、[`screens/settings.md`](screens/settings.md)、[`screens/onboarding.md`](screens/onboarding.md)。

## 1. 全局原则

1. 一个页面一个主任务；
2. 一个卡片一个主操作；
3. 默认折叠细节，按需展开；
4. 危险操作必须说明后果；
5. 失败不丢输入，可重试；
6. 状态不只靠颜色：文本 / 图标 + `title` / `aria-label` 双编码（Leader / Secretary 列表行用小状态图标，状态计入行 `aria-label`，行内不显示英文状态文案）；
7. 不用装饰性动效；
8. 手机与桌面功能一致，只改变布局；
9. **不设 workflow 硬闸门**：不以「没有纪要」拒绝关会、不在删除前强制弹确认、不新增审批弹窗（见 §15.13）。
10. **禁止单侧 border 作为选中/状态 UI**：统一使用左侧 gap indicator（导航 / Leader 列表既有样式）；卡片/消息/线程/设置项/会议卡不得用 `border-left`、`border-top` 等任意单侧边框或左侧 inset 阴影表示 active 或状态。结构性分隔保留为中性 1px hairline，不得加粗/改色（Tab 下划线例外）。

## 2. 导航

- 一级：**Leader / 会议 / 项目 / 设置**（桌面左导航；手机底部 4 tab）；
- **Leader 默认首页**；Leader 列表最顶部固定「秘书」tab（所有 leader 之前）→ boss room；
- Leader 页桌面 >900：列表 + 房间 master-detail；点击 leader 行 / Secretary 行只更新选中与 URL，列表保持展开（右侧窄栏），不展开右侧；点击/focus 右侧房间才展开（左侧列表收成 64px 图标栏；宽度动画）；收起只改变横向宽度：保留 `Leaders 04` 标题块（含两条 1px hairline），标题与全部 leader 行纵向位置不变；图标栏在 avatar 下方显示 name、行右上角显示状态图标（不移动 / 缩放 avatar；0.32s，进入前半程隐藏后半程淡入，展开前半程保持 opacity 1 后半程淡出）；点击 Secretary 行 URL 为 `#/secretary`，列表同样保持展开、不收起；
- Leader 页 721–900：页面栈；列表视图全宽（秘书 tab + leader 列表）；点击 leader / Secretary → 全宽房间，顶部 `返回 Leader 列表`；不做列表与房间上下堆叠 / 64px rail；
- 桌面左导航可拖拽调宽（默认 208px，56–320px，<104px 收起为图标，方向键 ±16px）；
- 顶部：连接状态、搜索、主题、设置；不设全局项目切换；
- **Cmd+K 仍是全局搜索**（PC 居中 dialog / mobile 全屏页）；不是秘书入口；
- 手机：底部 4 tab（Leader / 会议 / 项目 / 设置）；顶部搜索进入全屏搜索页；
- 深链：
  - `#/secretary`（boss room / 秘书 tab）
  - `#/leaders/<leaderId>/direct`、`#/leaders/<leaderId>/acceptance`
  - `#/meetings`、`#/meetings/<meetingId>`
  - `#/projects/<projectId>`
- 返回：浏览器 / 手机返回保持上一页；验收关闭后回该 leader 的 Leader 房间；会议关闭后仍可留在只读房间或回会议列表。

## 3. 房间交互

### Leader 列表

- **秘书 tab**：固定最顶部，不是 leader row，不参与排序 / 搜索 / 未读汇总到 leader 数字；有未读点；手机同样在顶部；
- 点击选中 leader；最新消息 / 卡片标签；选中态高亮；
- 手机：点选进入详情，返回列表；
- 有未决卡的在前；同组按最近消息；列表固定最新消息预览，room 时间线展示全部未决卡。

### 房间切换

- tab：**Leader 房间（leader room）/ 验收（acceptance room）**；**没有会议 tab**；
- 验收进行中显示圆点；关闭后 tab 消失；
- 草稿按 leader + 房间独立保存：切换房间、离开页面、刷新浏览器都不丢；
- 验收关闭后深链回落该 leader 的 Leader 房间。
- 身份头：Leader 房间（含验收房）与老板房头部 / 手机 contextbar **不放头像**；老板房头部只保留 `<name>` + 一个 `Secretary` Tag + `site:`（`随行` 等状态 Tag 已移除）；列表行、聊天消息、在场面板、设置、引导、会议成员行仍有头像（列表行与聊天消息 32px）；

### 聊天

- Enter 发送，Shift+Enter 换行；
- 乐观显示，失败标红 + 重试；
- 新消息自动滚到底，除非用户正在向上翻；
- 消息支持文本、系统卡片、结论卡片、图片附件；作者显示 `名字 · 身份 · 时间`；
- **secretary 消息**：独立 author 样式（`Secretary` + `代表 boss`），不能显示成 boss；
- 输入框支持结构化 token：@成员、@白板节点、skill；粘贴整段 `[[白板#页#^块]]` 且节点在当前页 token source 中时转 token，句子中夹引用暂不转换；
- `@` 打开成员提及候选（竖排：成员名 + 角色 / 描述；含 `@secretary`）；可滚动、hover / active；↑↓ 选择、Enter 确认、Esc 关闭；**只有 boss 的 `@secretary` 才触发 secretary**，leader / niuma 的 @ 只是提及（不响应）；
- `/` 或在词首输入 `/skill` 打开 skill 候选（同一款竖排候选：skill id / 名称 + description）；候选按房间取已选 skills（Leader 房间 / 验收房 = 该 leader，老板房 = secretary，会议 = 参会者并集）；↑↓ 选择、Enter 确认、Esc 关闭；选中插入 `/skill-id` token；
- 两种候选共用同一竖排浮层（锚定在 composer 上方、可滚动、不裁剪），`@` 行 = 成员名 + 角色 / 描述，skill 行 = skill id + 描述；适用于 Leader 房间、老板房、会议讨论、验收房；
- 消息支持 thread：展开已有 thread 自动进入线程回复；长按消息体约 480ms 发起 thread；长按头像可 @ 人；
- 会议室 / 验收室 / 老板房共用同一套聊天组件与输入框。
- **消息最大宽度**：消息文本 / 气泡 `max-width` 约为消息列宽的 72–78%，不铺满整列；boss 消息右对齐且沿用同一比例；leader room / boss room / meeting room / acceptance room 所有聊天一致（卡片保留更窄上限，且不超过消息列宽）。

### 房间内容

- **boss room**：boss + secretary 持久聊天；无房间 tab；
- **Leader 房间（leader room）**：boss + leader + secretary 聊天；审批 / 知会作为消息卡；**meeting request 作为消息卡**（`暂不开` / `确认开会 →`）；
- **meeting room**：讨论 + 关联需求时的需求白板（无关联需求只讨论）；会议关闭后只读；
- **验收（acceptance room）**：首条 leader 消息即验收卡，包含摘要 / 证据 / 通过 / 打回；
- **审批**：Leader 房间时间线中的消息卡，同意 / 拒绝；
- 卡片操作后状态更新；会议关闭仅 boss / secretary，leader 不显示关闭操作。

## 4. 通用交互模式

| 模式 | 规则 |
|---|---|
| 弹层 | 用于确认、审批详情、创建、在场面板；Esc / 点遮罩关闭（危险确认除外）；focus trap |
| Toast | 仅用于成功 / 轻提示；2.5s 自动消失；错误不放 toast，放行内错误 |
| 二次确认 | 验收通过、刷新 token、删除类、重置会话、结束会议（轻量确认 `结束会议？`，**不校验纪要 / 结论字段**）；见 §15.6、§15.13 |
| 空状态 | 一句话说明 + 一个下一步按钮 |
| 载入 | 骨架屏；超过 300ms 才显示 |
| 错误 | 行内错误 + 重试；不显示堆栈 / 错误码 |
| 离线 | 顶部条 + 自动重连；输入保留 |
| 乐观更新 | 发送消息 / 切换状态立即显示；失败回滚 |
| 键盘 | Tab 顺序合理；Esc 关弹层；Enter 发送 / 确认；**Cmd+K 全局搜索** |
| 焦点 | 弹层打开聚焦首个输入；关闭还原焦点；自动跳转后聚焦新页面主标题 / 输入框 |

## 5. 状态覆盖矩阵

| 页面 | 空 | 载入 | 错误 | 离线 | 只读 / 关闭 | 成功反馈 |
|---|---|---|---|---|---|---|
| 访问页 | 无 token | 校验中 | token 失效 | — | — | 进入 |
| 首次引导 | — | 检测 / 创建中 | 检测失败 / 创建失败 | — | 06 必选不可跳过 | 完成 |
| Leader 页 | 无 leader | 骨架 | 加载失败 | 顶部条 | 房间关闭 | 处理完成 |
| 秘书 tab / boss room | 未创建（旧实例，一次性创建） | 骨架 | 加载失败 | 顶部条 | 房间不存在 | 已读 / 已发送 |
| Leader 房间 | 无对话 | 骨架 | 发送失败 | 顶部条 | — | 已发送 |
| 会议请求卡 | — | 确认中 | 确认失败 | 顶部条 | 已确认 / 已暂不开 | 已创建并跳转 |
| 全局会议列表 | 无会议 | 骨架 | 加载失败 | 顶部条 | 已结束段 | — |
| 会议房间 | 无会议 | 载入 | 加载失败 | 顶部条 | 已结束只读 | 已结束 |
| 验收房间 | 无验收 | 载入 | 证据失效 | 顶部条 | 已裁决 | 已通过 / 打回 |
| 审批卡 | 无审批 | 载入 | 提交失败 | 顶部条 | 已处理 | 已同意 / 拒绝 |
| 项目 | 无项目 | 骨架 | 加载失败 | 顶部条 | 只读 | 已创建 |
| 需求详情 | 无需求 | 载入 | 加载失败 | 顶部条 | 只读 | 返回项目 |
| 知识库文件 | 无文件 | 载入 | 加载失败 | 顶部条 | 只读 | 返回项目 |
| 创建 leader | 默认 | 检测 runtime | 提交失败 | — | — | 已创建 |
| 设置 | — | 检测中 | 检测失败 | — | — | 已保存 |
| Settings → Secretary | 未创建（一次性创建入口） | 载入 | 保存失败 / 创建失败 | — | 已停止 | 已保存 / 已启动 / 已重置 |
| 引导第 06 步 | — | 检测中 / 创建中 | 无 runtime / 创建失败 | — | 不可跳过 | 完成态 → 下一步 |

## 6. 浏览器通知

- 不做顶部通知按钮、通知中心、免打扰；
- 启用浏览器通知：任何房间收到新消息（本人发送的除外）都产生通知；
- 通知内容：来源（leader 名 / 会议标题 / 秘书）+ 消息摘要，不带内部细节；
- 点击通知：聚焦窗口并进入对应 room（会议 → `#/meetings/<id>`；boss room → `#/secretary` / 秘书 tab；验收 → `#/leaders/<id>/acceptance`）；
- 首次需要通知时请求浏览器权限；拒绝后设置页显示权限状态，可重新请求；
- 未读：Leader 列表未读点、秘书 tab 未读点、会议列表 / 会议房间未读、审批 / 知会红标签；审批未处理时 [审批] 保留，知会读过后消失。

## 7. 主题 / 语言 / PWA

- 暗色：跟随系统 + 手动；
- 语言：中文 / 英文；
- PWA：可安装、缓存最近数据只读；
- 主题 / 语言切换即时生效，不刷新页面。

## 8. 响应式

| 断点 | 布局 |
|---|---|
| ≥ 1200 | 桌面 shell：侧栏 + 主内容；顶栏 `site: <boss site>` pill |
| 901–1199 | 桌面 shell 收窄；Leader 页 master-detail（左列可收窄）；会议浮层 |
| 721–900 | 桌面 shell 收窄；Leader 页页面栈：列表全宽 → 点击 leader / Secretary 全宽房间 + 顶部 `返回 Leader 列表`（不做列表上方堆叠 / 64px rail）；会议浮层 |
| ≤ 720 | 底部 4 tab；列表→详情；单列；顶栏 `site` 图标 → 「在场」面板 |

手机端不隐藏任何功能；只调整布局和层级。会议列表三段在手机为纵向卡片；会议请求卡占满宽度。

## 9. 可访问性

- 对比度 WCAG AA；
- 状态不只靠颜色；列表行状态图标带 `title`，状态计入行 `aria-label`；行内不显示英文状态文案；
- 所有操作可键盘完成；
- 表单有 label；
- 弹层焦点管理（SitePanel / 搜索 / 创建弹层 / 提及菜单）；
- 触控目标 ≥44px；视觉可 32–36，透明 hit slop 补足；
- 自动跳转（会议确认后）对屏幕阅读器播报新页面标题并把焦点放到会议房间；
- 动效可被 `prefers-reduced-motion` 关闭。

## 10. 原型映射

| 规范 | 原型位置 |
|---|---|
| Leader 列表 / 房间 | Leader → 列表 + Leader 房间 / 验收 |
| 秘书 tab / boss room | Leader → 列表顶部「秘书」→ `#/secretary`（[`screens/secretary.md`](screens/secretary.md)） |
| 会议列表 | 全局「会议」→ `#/meetings`（[`screens/meetings.md`](screens/meetings.md)） |
| 会议房间 | 会议 → `#/meetings/<id>`（[`screens/meeting-room.md`](screens/meeting-room.md)） |
| 验收房间 | Leader → 验收 tab |
| 审批卡 | Leader → Calm Oscar 的 Leader 房间 |
| 首次引导（8 步） | 首次进入全屏流程（[`screens/onboarding.md`](screens/onboarding.md)） |
| 访问 / token | 访问 gate / 设置 |
| 项目 | 项目 tab |
| 需求详情 | 项目 → 需求（mobile 路由；PC 右侧面板） |
| 知识库文件 | 项目 → 知识库树 → 文件 |
| 需求白板 | 需求详情 → 打开白板 / 会议 → 白板（仅关联需求） |
| 搜索 | 顶部搜索 / ⌘K；PC dialog / mobile 页面 |
| 创建弹窗 | Leader / 项目页右上角 |
| 设置 / Secretary | 设置 tab → Secretary section |
| site 展示 | 顶栏 `site:` pill / 手机 site 图标 → 「在场」面板；房间头 `site:` |

## 11. 创建 leader

- 字段：名字、执行节点、runtime、模型、专属 prompt、默认项目、最多下属数、工作语言、权限、头像色；
- runtime 不可用不可选；
- 高级项可展开，默认值可用；
- 成功后自动选中新 leader；
- 新 leader 的 leader room 自动包含 secretary。

## 12. 需求决议白板

- 白板属于需求，不属于会议；所有会议共享同一块板；
- 多页：范围 / 方案 / 风险 / 待讨论；页是主题，不是会议；
- **只有会议关联需求时才在会议房间显示该需求的白板**；无关联需求的多 leader 会议只显示讨论，不建会议级白板；
- PC 讨论是屏幕底部居中悬浮窗，手机白板/讨论 tab；
- boss 只切页 + 简单文本编辑；结构/页由 leader/niuma 维护；
- 会议结束不锁定；需求关闭/归档才只读；
- 保存中/失败状态；远程更新自动同步，不弹全局重载确认。

## 13. 搜索 / 团队 / 系统

- 搜索：顶部搜索入口 / ⌘K；PC 居中 dialog，mobile 全屏搜索页；范围是 leader、项目、需求、知识库文件；即时过滤并跳转；**不包含秘书入口**，不搜索浏览器通知；
- 团队：Leader 配置 → 团队；niuma 列表、创建/配置/启停；继承 leader 配置；
- 系统：运行状态、版本检查、PWA；浏览器通知单独在设置「通知」；不做通知中心 / 诊断模块；
- Settings → Secretary 是独立 section，不在 Agents 普通列表里。

## 14. 验收

- 每个页面至少覆盖空 / 载入 / 错误 / 正常；
- 每个操作有成功 / 失败反馈；
- 手机与桌面功能一致；
- 所有文案符合 `08-content-and-copy.md`；
- 原型可点击走通主流程。

## 15. 交互要求汇总（CR-003）

> 本节是 SECRETARY / 会议 / site / 引导 / Settings 的实现与验收口径；与 screens 文档冲突时以 screens 的视觉细节为准，状态与规则以本节与 26 / 27 为准。

### 15.1 导航与入口

| 入口 | 位置 | 行为 | 快捷键 / 菜单 |
|---|---|---|---|
| 秘书 | Leader 列表最顶部固定 tab（所有 leader 之前） | 打开 `#/secretary`（boss room）；有未读点 | 无快捷键；**不是 Cmd+K**；不参与 leader 排序 / 搜索 |
| 会议 | 一级导航「会议」（与 Leader / 项目 / 设置同级；手机底部 tab） | 打开 `#/meetings` 会议列表 | — |
| 会议房间 | 会议列表行 / 会议通知 | `#/meetings/<meetingId>` | — |
| 全局搜索 | 顶部搜索 / Cmd+K | 打开搜索 dialog / 全屏页；**不切 site** | `Cmd+K`（Ctrl+K）；`Esc` 关闭；焦点回搜索触发点 |
| site 面板 | 桌面顶栏 `site: <boss site>` pill / 手机顶栏 `site` 图标 | 打开「在场」面板（dialog）列 Secretary → 全部 leader 的 site（不列 Boss / niuma 行） | Enter / Space 打开；Esc 关闭；焦点回触发点 |
| Settings → Secretary | 设置页独立 section | 配置唯一秘书；旧实例未创建时显示一次性创建入口 | — |

- 桌面左导航高亮：Leader 页与 boss room 高亮 Leader；会议页高亮 会议；site 面板不改变当前导航高亮。
- 点击搜索结果的 leader / 项目 / 需求 / 知识库 → 跳转，不切 site；不会打开秘书 tab。
- 所有可点行 / tab / 按钮的触控目标 ≥44px（移动端），桌面整行可点、图标按钮 32–36px 视觉 + hit slop；不得用 hover 才暴露关键操作。

### 15.2 秘书 tab / boss room

**入口与结构**

- Leader 列表顶部固定「秘书」tab → boss room（`#/secretary`）；桌面 / 手机都在顶部；
- boss room 是普通聊天室：头部 `Secretary` / `boss room` + 成员（boss + secretary）+ `site:` 行；**没有** Leader 房间 / 验收房间 tab；
- 消息 author 样式：`Secretary`，副标 `代表 boss`；boss 的消息仍是 boss 样式；
- 空：`这里是你和秘书的收件箱。交代任务，或等秘书汇报。`；旧实例未创建秘书：不显示空 boss room，显示一次性「创建秘书」入口（见 §15.8 / §15.9）。

**控制与状态**

| 状态 | 表现 |
|---|---|
| 未创建（旧实例） | 秘书 tab 显示一次性创建引导；点击进入创建流程（与 06 同）；创建成功后才出现 boss room |
| 载入 | 骨架屏 |
| 空 | 空状态文案 + 输入框可直接发 |
| 未读 | 秘书 tab 未读点；进入 / 滚动读完清除；对应消息未读态 |
| 发送中 / 失败 | 乐观显示；失败标红 + 重试；输入保留 |
| secretary 已停止 / error | 房间头部状态条 + `去设置` 链接（Settings → Secretary）；仍可看历史，输入可保留 |
| 离线 | 顶部条 + 自动重连；输入保留 |

**交互**

- 进入秘书 tab / boss room **不切 site**；boss 在 boss room 发第一条消息才把 boss site 切到 boss room，secretary 立即跟随；
- 输入框：Enter 发送，Shift+Enter 换行；`@secretary` 可提及；`/` 或 `/skill` 打开 secretary 已选 skills 的竖排候选；发送后消息立即显示，secretary 回复显示 `Secretary（代表 boss）`；
- 无快捷指令：老板房不显示快捷 prompt chips；输入区只有输入框 + 发送，用户直接输入；
- 秘书不主动刷屏：只有 boss @secretary 或 boss 在 boss room 明确下令时才回复 / 行动；
- 通知：boss room 新消息产生浏览器通知（本人发送除外）；点击进入 `#/secretary`；
- 不新增“秘书专用 room tab”，不把 boss room 放进 leader 列表排序。

### 15.3 房间内的 secretary 与 @

- secretary 是 leader room / meeting room / acceptance room 的正式成员；消息使用独立 author 样式（`Secretary` / `代表 boss`）；
- composer 输入 `@` → 成员提及候选（竖排浮层，行 = 成员名 + 角色 / 描述）：列出当前 room 成员（含 `@secretary`）；↑↓ 移动、Enter 选中、Esc 关闭、继续输入过滤；选中后成为 token，退格整体删除；
- composer 输入 `/` 或在词首输入 `/skill` → skill 候选（同一竖排浮层，行 = skill id + description）：列出当前 room 可用 skills；↑↓ 移动、Enter 选中、Esc 关闭、继续输入过滤；选中插入 `/skill-id` token，退格整体删除；Leader 房间 / 验收房按 leader 的已选 skills、老板房按 secretary 的已选 skills、会议按参会者已选 skills 并集；
- **只有 boss 的 `@secretary` 触发 secretary**；leader / niuma 的 @secretary 可显示为提及但不触发回复；
- 在 leader room 里：boss 发任何消息 → 强制召回 leader 到该 leader room（§15.7）；boss @secretary → secretary 在该 room 回应；
- meeting room 里：只有 boss / secretary 的 `@` 可强制召回当前会议成员到 meeting room；不能拉非成员；
- 发消息成功后：自己的 site 切到该 room（例如 leader 在 office room 发言 → leader site 变 office room；boss 在 meeting room 发言 → boss site 已是 meeting room）；secretary 的 site 始终随 boss；
- 键盘：Enter 发送 / Shift+Enter 换行；@ / skill 候选打开时 ↑↓ 移动、Enter 选中、Esc 关闭并还原焦点到输入框；发送后焦点留在输入框；
- 点击消息 @ 头像：同 @ 提及（长按头像可 @ 人，沿用既有交互）。

### 15.4 会议请求 / 确认 / 自动跳转

**谁发起**

- leader 只能在自己的 Leader 房间（leader room）发起 meeting request：列出参会人（可多个 leader，按需 niuma）、主题、议题；**不能直接拉起会议**；
- 请求卡片出现在该 leader room 时间线，并出现在全局会议列表「待你确认」段；请求卡本身只是一条特殊消息。

**卡片**

| 项 | 规则 |
|---|---|
| 展示 | 标题（如 `<leader> 想开个会`）、主题、参会人、议题；待确认态 |
| 操作 | `暂不开`（次按钮）/ `确认开会 →`（主按钮）；**仅 boss 可操作**；leader 只能看到请求状态 |
| 命中区 | 两个按钮均 ≥44px 触控目标；主按钮在前/右；键盘 Tab 可达，Enter / Space 激活 |
| 确认中 | 按钮 disabled + loading；不重复提交 |
| 成功 | 创建 room → 全员自动入场 → boss 前端自动跳 `#/meetings/<id>`；卡片状态变为已确认（或随房间跳转消失） |
| 失败 | 留在 leader room，卡片内错误 + 重试；不创建 room、不自动入场、不跳转 |
| `暂不开` | 关闭 / 暂缓该请求，不创建 room、不切 site、不跳转；从「待你确认」移除；leader 可稍后再发起；操作有轻量反馈 |
| 过期 / 已处理 | 卡片变为只读结果态，不再显示可操作按钮 |

**确认后的转场（必须一致）**

1. `确认开会 →` 成功 → 创建 meeting room（v1 固定含 boss + secretary + 被邀请 leader，按需 niuma）；
2. **所有会议成员自动进入** meeting room：各自 `preMeetingSiteId` = 进入前 site，site = meeting room；
3. **boss 前端自动跳转** `#/meetings/<id>`；焦点进入会议房间（标题 / 输入框），屏幕阅读器播报；
4. 会议出现在全局会议列表「进行中」；leader 页不出现会议 tab；
5. 创建失败 → 不跳转、不自动入场、site 不变；
6. 确认 / 暂不开本身不算发消息，不单独切 site（只有创建成功的全员入场会切）。

**键盘 / 焦点**

- 卡片可用 Tab 到两个按钮；Enter 激活当前焦点按钮；不设全局快捷键；
- 确认期间不要因焦点丢失重复触发；失败后错误信息可被焦点读到（`aria-describedby`）；
- 自动跳转不弹确认；跳转后浏览器返回仍可回 leader room（不重复建会）。

### 15.5 全局会议列表与会议房间

**会议列表（`#/meetings`）**

- 一级导航「会议」；手机底部 tab；
- 三段（顺序固定）：
  1. `待你确认`：pending meeting request 卡片；显示发起 leader、主题、参会人；按钮「去 Leader 房间确认 →」→ 跳 `#/leaders/<leaderId>/direct`（**不切 site**，确认仍在 leader room 卡片上）；
  2. `进行中`：open 会议行：标题、参与人、状态、创建时间、关联项目（可选）；整行可点 → `#/meetings/<id>`；
  3. `已结束`：closed 会议；整行可点 → 只读会议房间；
- 空 / 载入 / 错误 / 离线：整页或分段空状态（`还没有会议。leader 可以在 Leader 房间里发起会议请求。`）；骨架；错误 + 重试；顶部条；
- 未读：有新消息的会议行显示未读点；进入会议房间清除；
- 无分页 / 筛选基线（原型可加轻筛选，不改变三段顺序与字段）；
- 键盘：Tab 遍历行；Enter 打开；列表返回保持原段与滚动位置。

**会议房间（`#/meetings/<meetingId>`）**

- 头部：标题、状态（进行中 / 已结束）、参与人、`site:` 行；
- 主体：讨论时间线 + 输入框；**关联需求时**显示该需求共享白板（切页 / 节点 / 引用沿用既有白板交互）；无关联需求只有讨论；
- 进行中：所有会议成员（含 secretary）可发言；composer 支持 @成员、@白板节点、图片、thread；只有 boss / secretary 的 @ 触发强制召回；
- 已结束：`会议已结束，历史仅供查看` 横幅；composer 禁用 / 隐藏；白板不锁；**不出现** 发起新会议入口（不能嵌套会议 / 不复用已关闭 room）；
- `结束会议` 操作：**仅 boss 可见可用**（房间头部按钮或 ⋯ 菜单）；leader 无此操作；secretary 通过工具按 boss 指令 close；
- 无独立“会议上下文卡”、无一次性总结按钮 / 重新生成纪要入口（纪要由 secretary 按 skill 产出为普通 room 消息）；
- 焦点：进入房间聚焦主标题 / 输入框；关闭后焦点到「会议已结束」提示；离开回列表保持段与位置。

### 15.6 会议关闭

| 步骤 | 规则 |
|---|---|
| 入口 | 会议房间头部 `结束会议`（仅 boss）；或 secretary（按 boss 指令）调用 close；leader 无入口 |
| 前置 | **不以纪要 / decisions / owners 为条件**；不弹“审批”等额外审批弹窗 |
| 点击后 | 出现轻量确认（`结束会议？`，role=alertdialog：`取消` / `确认结束`）；确认后按钮 disabled + loading；可键盘 Enter 触发；错误有行内提示 / toast |
| 成功 | 房间原地变为只读 + `会议已结束` 横幅（原型行为）；出现在「已结束」；成员仍可查历史；不自动跳回原 site 房间 |
| site | 关闭时仍在 meeting room 的成员 → 回各自 `preMeetingSiteId`；已被强制召回离开的成员 → 保留当前 site；secretary 始终跟随 boss |
| 失败 | 会议保持进行中；按钮恢复可点；错误提示；不切 site |
| 重复操作 | 已关闭不可再次 close；幂等无报错 |
| 关闭后 | 不再接收新消息；不可重开；需要新会 → 新建 meeting room；不从 leader 页删历史 |

### 15.7 site 展示与切换（state boundaries）

**展示（以 [`screens/secretary.md`](screens/secretary.md) §5 为准）**

- 桌面顶栏：`site: <boss site>` pill；手机顶栏：`site` 图标按钮；
- 点击 → 「在场」面板（`SitePanel`，`role=dialog`；手机为全屏浮层）：只列 `Secretary → 全部 leader`（不列 `你（Boss）` 行、不列 niuma 行），每行 `site: <label>`；无页脚说明；
- 房间头：`site: <boss site>`；
- `siteLabel()` 短串（用 leader 展示名原样拼）：`boss room` / `Brave Alice room` / `Brave Alice office room` / `meeting room · <会议标题>` / `acceptance room · Quiet Hana`（中文释义附后）；
- 面板打开 / 关闭不切 site；Esc / 遮罩关闭；焦点进入首行、关闭回触发按钮；手机为全屏浮层。

**切换边界（必须一致）**

| 事件 | site 是否变 | 说明 |
|---|---|---|
| 打开秘书 tab / boss room / 任意 room / 会议列表 / 验收房间 | 否 | 只看不切 |
| 点击 leader / 搜索 / Cmd+K / 关闭页面 / 刷新 | 否 | 刷新 / 重连按服务端 site 恢复 |
| 在项目 / 设置 / Leader 列表等非房间页面停留 | 否 | 保留上一个 room 的 site，不出现“无 room” |
| 在某个 room 发消息 | 是：发送者 → 该 room | 只改发送者；secretary 跟随 boss |
| boss 在 leader room 发任何消息 | 是：boss → leader room；leader → 该 leader room（强制召回）；secretary 跟随 boss | 即使 leader 原在 office / 别处 |
| boss / secretary 在 meeting room `@` 当前会议成员 | 是：被 @ 成员 → meeting room | 仅 boss / secretary 可触发；不拉非成员 |
| boss / secretary “找” leader | 是：被找 leader → 被找的 room | 仅 boss / secretary 可触发 |
| boss 找 secretary（@ 或明确召唤） | 否（已同 site） | secretary 始终与 boss 同 site；召唤使其在该 room 发言 |
| 确认 / 暂不开 meeting request | 否（确认本身） | 创建成功按会议入场规则切 |
| 创建会议成功 | 是：全体成员 → meeting room（记录 preMeetingSiteId） | boss 前端自动跳转 |
| 关闭会议 | 是：仍在 meeting room 的成员 → preMeetingSiteId；已被召回离开者保留当前 site | 不把已被召回者拉回 |
| 验收房间关闭（通过 / 打回） | 是（沿用原流程） | 仍在验收房的 boss / leader → 该 leader 的 Leader 房间；secretary 跟随 boss |
| 显式 `room_enter` | 是：该 agent → 目标 room | 须有 membership；secretary 不单独 `room_enter` |
| secretary 远程 `room_read` / `room_say` | 否 | 不改任何人 site；目标 leader 可被“找”召回 |
| 读 backlog / 读历史 / 读知识库 | 否 | — |

- site 变化即时反映在顶栏 pill、在场面板、房间头；**不弹 toast、不自动跳页**（唯一自动跳页是会议创建成功后的 boss 自动跳转）；
- 不出现 away / 外派 / followBoss / 离开中 / 跟随中 标签或状态；secretary 的 site 永远显示为 boss 所在 room。

### 15.8 Settings → Secretary

**入口**

- 设置页 → Secretary section；不在 Agents 普通列表；唯一实例，**无「新建 / 创建第二个 / 删除」入口**；
- 旧实例未创建：本区与秘书 tab 均显示一次性「创建秘书」入口 → 同一创建流程（runtime / model / system prompt 默认 / skills 默认含 secretary-duty）→ 成功后进入正常配置态。

**字段 / 控件**

| 配置 | 控件 | 状态 / 规则 |
|---|---|---|
| runtime | 下拉（仅可用 runtime） | 切换 → 重启 + 新 session；有提示；保存前确认 |
| model | 下拉 / 输入（依 runtime 能力） | runtime 不可用时禁用 |
| provider | 输入（runtime 需要时） | 选填 / 必填按 runtime |
| system prompt | 多行文本框 | 保存后“下一次运行生效”提示；错误保留输入 |
| skills | 与 leader 相同的多选列表 | 默认选中 `secretary-duty`；可增删；保存后下一次 start 生效 |
| 状态 / 启停 | 状态 + `启动` / `停止` / `重启` | 状态：running / idle / sleeping / stopped / error；操作中 disabled + loading；失败提示 |
| 重置会话 | 按钮（二次确认） | 说明：开启新 session；个人 / 项目知识保留；确认后 loading + 成功反馈 |
| site | 只读展示 | 始终 = boss site；打开本页不改 site |
| 执行节点 | Node 选择（M6 后） | 默认本地 / 自动；启动后是否可改按 25 |

**状态**

- 空 / 未创建：一次性创建入口（不出现空表单）；
- 载入：骨架 / loading；错误：行内 + 重试；
- 保存中：按钮 disabled；保存失败：保留编辑 + 错误，不静默丢；
- 保存成功：轻量 toast；修改只在下一次运行生效（非立即重启）；
- runtime 不可用：不可启动 / 创建，显示原因；runtime 切换时提示新 session；
- 已停止：状态条 + 启动入口；boss 仍可浏览历史；
- 键盘：Tab 顺序合理；下拉 / 复选框原生可键盘操作；保存按钮 Enter 可达；不把 Enter 当“发送”。

### 15.9 onboarding 第 06 步（8 步）

- 进度：`01–08` 指示；01–04 介绍 → 05 接入节点 → **06 创建秘书（必选）** → 07 首个 leader（可选） → 08 首个项目（可选）；
- 顶部「跳过」只跳过介绍并到 05；**06 没有「跳过此步」**；05 / 07 / 08 有「跳过此步」；
- 06 字段：runtime（可用项，预选默认）、model、system prompt 默认值、skills 默认 `secretary-duty`；预填默认，可改；错误行内提示；
- 06 无可用 runtime：不能继续；提示回 05 或「重新检测」；无跳过；
- 06 创建中：主按钮 disabled + loading；成功：显示完成态（唯一 secretary、boss room 已建），再「继续」到 07；失败：停在本步，行内错误 + 重试，不进入下一步；
- 键盘：Tab 顺序；Enter 触发当前主按钮；步骤切换后焦点到新步骤标题；错误用 `aria-describedby`；
- 手机：单列、全屏、步骤可滚动；按钮 sticky 底部；触控目标 ≥44px；
- 创建成功后：boss room 已建立、secretary 加入已存在的 leader room、后续 leader room 自动包含；boss 初始 site = boss room；06 完成 → 07 → 08 → 引导结束进入 Leader 页，默认选中秘书 tab（boss room）。

### 15.10 键盘、焦点与可访问性

| 场景 | 按键 | 行为 |
|---|---|---|
| 全局搜索 | `Cmd+K`（Win: `Ctrl+K`） | 打开搜索；`Esc` 关闭；焦点回触发点；**不触发秘书** |
| 发送消息 | `Enter` | 发送；`Shift+Enter` 换行 |
| 成员提及 | `@` | 打开竖排候选（名称 + 角色 / 描述）；`↑/↓` 移动、`Enter` 选中、`Esc` 关闭 |
| Skill 候选 | `/` 或 `/skill` | 打开同款竖排候选（skill id + description）；`↑/↓` 移动、`Enter` 选中、`Esc` 关闭；选中插入 `/skill-id` token |
| 弹层 / 面板 | `Esc` | 关闭（SitePanel、搜索、创建）；焦点还原 |
| 列表 / 卡片 | `Tab` / `Shift+Tab` | 可达所有操作；`Enter` / `Space` 激活 |
| 会议自动跳转 | — | 焦点到会议房间标题 / 输入框；屏幕阅读器播报页面标题；不新增确认步骤 |
| 会议关闭 | — | 仅 boss UI 可操作；无快捷键；loading 时不可重复 |
| 引导 | `Enter`（主按钮） | 下一步 / 创建 / 完成；`上一步` 可返回 |

- 所有状态不只靠颜色：Leader / Secretary 列表行状态用小状态图标（`title`，并计入行 `aria-label`；行内不显示英文状态文案）；未读点有 `aria-label`，已结束有文字，创建失败有文案；
- 菜单 / 弹层 focus trap；关闭后焦点归还触发元素；
- 动效 `prefers-reduced-motion` 关闭；自动跳转不做拖尾动画。

### 15.11 响应式 / 手机

- 721–900：Leader 页为页面栈，列表视图全宽；点击 leader / Secretary → 全宽房间，顶部 `返回 Leader 列表`；桌面 >900 保持 master-detail + 宽度动画；
- 手机底部 4 tab：Leader / 会议 / 项目 / 设置；
- 秘书 tab 在手机 Leader 列表顶部；点击进入 boss room 详情，contextbar 返回；
- 手机会议列表：三段纵向排列；请求卡 `暂不开` / `确认开会 →` 全宽可点；确认后同样自动跳转 `#/meetings/<id>`；
- 手机 site：顶栏 `site` 图标 → 全屏「在场」面板，列 `Secretary → 全部 leader`（不列 Boss / niuma 行）；房间头 `site:` 行；
- 手机会议房间：讨论 / 白板 tabs（沿用白板交互），composer 在底部；关闭入口仍在头部，仅 boss 可见；
- 手机 Settings → Secretary：单列设置卡片，按钮 ≥44px；引导 06 单列、无横向滚动；
- 不隐藏任何功能（关闭会议、site 面板、会议请求、@ 提及、`/` `/skill` 候选均在手机可用；候选浮层贴 composer 上方、可滚动）。

### 15.12 受影响功能的状态清单

| 功能 | 空 | 载入 | 错误 | 禁用 | 未读 | 关闭 |
|---|---|---|---|---|---|---|
| 秘书 tab / boss room | 未创建（旧实例） | 骨架 | 加载失败 + 重试 | 未创建 / 已停止 | 有未读点 | 不关闭 |
| 引导 06 | — | 检测 / 创建中 | 无 runtime / 创建失败 | 提交中 / 无 runtime | — | 必选不可跳过 |
| 会议请求卡 | — | 确认中 | 确认失败 + 重试 | 已确认 / 已暂不开 | — | 已确认 |
| 会议列表 | 无会议 | 骨架 | 加载失败 + 重试 | — | 有未读点 | 已结束段 |
| 会议房间 | 无会议 | 载入 | 加载失败 | 已结束只读 | 房间未读 | 已结束 |
| 验收房间 | 无验收 | 载入 | 证据失效 | 已裁决 | 未读 | 已裁决 |
| Settings → Secretary | 未创建（一次性创建） | 载入 | 保存 / 创建失败 | 保存中 / runtime 不可用 | — | — |

### 15.13 不做（边界）

- 不做“没有纪要 / 结论不能结束会议”的硬闸门；
- 不做“删除前必须弹确认”的统一弹窗；由 `secretary-duty` / prompt 承担；
- 不做额外审批 / 二次确认弹窗（secretary 代表 boss 处理时）；
- 不做 away / 外派 / followBoss 状态与“秘书离开”提示；
- 不做 Cmd+K 秘书入口；不在 leader 页放会议 tab；不做单 leader 会议专属逻辑；
- 不做独立的一次性会议总结 LLM 调用或“重新生成纪要”按钮；
- 不做“新建第二个 secretary / 删除 secretary”入口；不做自动创建 secretary；
- 不做 per-tool 的 secretary 专属 / 禁用硬权限；
- 不做通知中心 / 免打扰；不新增“秘书专用 room tab”。
- 不做老板房快捷指令 / 快捷 prompt chips（输入区只有输入框 + 发送）。
