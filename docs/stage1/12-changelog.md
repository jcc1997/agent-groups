# 产品定义变更记录

## v1.14（2026-12-14，提示词 4 层 + 删除角色模板 + skills hybrid）

- 提示词收敛为：平台介绍 → 角色通用职责（leader/niuma）→ Agent 专属 prompt → Skills → 固定硬规则；
- 删除 `roleTemplate` 角色模板层与 general/dev/qa 选择；开发/QA 分工写进 niuma 专属 prompt；
- 全局设置只保留 leader/niuma 通用职责；平台介绍产品固定只读；
- skills 改为 hybrid：runtime 原生发现优先，无原生能力时 fallback 折进 prompt；当前确认 DSH 原生；
- 详见 `17-agent-configuration.md` v2.0、`22-skills-and-prompt-requirements.md`、`stage4/remediation/prompt-skill-refactor.md`。

## v1.13（2026-12-12，setup 流程重梳理）

- 01–04 保持品牌/角色/房间/注意力教育；
- 05 runtime 检测（单一面板）+ 创建首个 leader：仅名称（refresh 自动生成）、默认 prompt、runtime；其他配置默认；可跳过；
- 06 创建首个项目：名称（默认「我的第一个项目」）+ 自动 git 开关（默认勾选），可跳过；
- 全部可跳过；跳过不产生数据、不阻塞进入产品。

## v1.12（2026-12-12，agent slug id + 展示名）

- 每个 agent（leader/niuma）的 `id` 就是 slug（如 `brave-otter`），全局唯一、不可变，用于 URL/API/目录；
- 展示名独立（如 `Brave Otter`），可修改；创建时名字可留空，系统从 slug 派生；
- 名字生成器沿用 MVP `platform/names.ts` + compadre 词表（移植到 Go），不再用前端硬编码姓氏。

## v1.11（2026-12-12，统一仓库 + 已选 skills 独立）

- skill 仓库统一；leader 之间独立的是“已选 skills”——修改 A 的已选集合不影响 B；
- boss 管理所有 skill 条目，leader 只能管理自己创建的；niuma 从统一仓库选择；
- 原型：Skills 仓库不按 leader 隔离；已选数按全局统计。

## v1.10（2026-12-12，skill 仓库管理与热更）

- Skill 仓库：列表 + 基础搜索 + 点进详情编辑；删除允许，已选该 skill 的 agent 下次启动不再包含；
- 权限：leader 只能编辑自己创建的 skill，boss 可编辑全部；
- niuma 创建后 leader 仍可修改其 skills，并热更（下一次对话生效，不重启 niuma）；
- 原型同步：设置 → Skills 仓库（搜索/详情/增删改，正文为 Markdown 编辑/预览）、创建 leader 默认选中、Leader 配置选择 skills、团队创建/配置 niuma 并热更。

## v1.9（2026-12-12，skill 仓库与配置权）

- 通用 **skill 仓库**：所有 skill 统一存放，人与 leader 共同管理（新增/修改/停用/删除）；
- leader 的已选 skills 由**人**配置；niuma 的已选 skills 由 **leader 创建时**从仓库选择；两者无继承；
- 取消“推荐组合”；创建 leader 时提供默认选中项，由人增删调整；
- 需求方案 [`22-skills-and-prompt-requirements.md`](22-skills-and-prompt-requirements.md) 按此重写并确认，Stage 4 已实现。

## v1.8（2026-12-12，skills 独立配置）

- boss 裁定：leader 与 niuma 的 skills **无继承关系**，各自独立配置；修正 17 §3/§6/§7、团队页说明、验证计划 V-AC-1；
- 新增 [`22-skills-and-prompt-requirements.md`](22-skills-and-prompt-requirements.md) 需求方案（后续 v1.9/v1.11 已按“统一仓库/配置权”重写）。

## v1.7（2026-12-04，搜索与浏览器通知）

- 搜索：PC 居中 dialog / mobile 全屏页；Leader/项目/需求/知识库分组；
- 浏览器通知：权限请求、任何房间新消息提醒、点击进入 room；设置页提供权限状态与模拟入口；
- Stage 1 待 boss 最终验收确认。

## v1.6（2026-12-03，Vue 原型交互补齐）

- 项目：mobile 需求详情路由、需求 tree/卡片、任务 MR/分支/说明、知识库文件树与文件阅读路由、创建项目弹窗；
- Leader：桌面点击只选中、focus 右侧展开；mobile contextbar；创建 leader 弹窗；
- Composer：结构化 mention/page token、粘贴白板引用转 token、thread 回复、@ 成员列表、图片附件；
- 验收：验收卡作为聊天流中的 leader 消息，不再使用页面级大卡；
- 白板：节点稳定 id、左侧 gutter 整行拖拽排序、复制节点引用、会议讨论 @ 白板节点；
- 消息元信息统一为「名字 · 身份 · 时间」；leader 列表摘要改为最后一条消息。

## v1.5（2026-12-03，草稿持久化）

- 明确最终产品要求：草稿按 leader + 房间独立保存，刷新/重进页面仍保留，不同房间不串稿；
- 原型仍不写浏览器持久化，当前用内存级按房间缓存验证切页不丢；刷新重置属于原型限制，不是产品行为。

## v1.4（2026-11-27，结构修正）

- 创建 leader 增加 runtime/模型/角色模板/默认项目/最多下属数/工作语言/权限/头像色/补充说明；
- 项目页：需求卡片可进入详情；知识库文件在页内阅读，不再弹窗；
- 移除顶部全局项目切换，项目切换只在项目页内；
- 原型相应更新并补截图。

## v1.3（2026-11-27，单文件原型）

- 原型合并为单个 HTML 文件（CSS/JS 内联，无外部依赖）；
- 明确 UI 风格只影响展示，不影响信息架构与功能；
- 首次进入引导补齐（品牌 + 教育 + 初始化）。

## v1.2（2026-11-27，房间化 UI）

- 修正：会议/验收也是聊天室，不再作为独立表单页；
- Leader 页 = leader 列表 + 房间切换（直聊/会议/验收）+ 上下文卡 + 同一套聊天；
- 待办不再是页面，而是 leader 列表中的状态；
- 审批改为直聊里的卡片；
- 曾新增 UI 风格候选文档（已收敛删除）。
- 新增 `15-ui-interaction-spec.md`；
- 原型重构为房间化 UI，并补 11 张截图。

## v1.0（2026-11-27，可 review 状态）

- 收敛产品决策：待办 leader 行列表、知会展示、排序、手机底部导航、会议实时文字、验收无评论线程、证据折叠、多项目切换器、创建入口、中英双语、PWA、通知默认开、暗色模式等；
- 剩余待定项移至 `11-open-questions.md` 的「真正待定」；
- 新增可点击原型（旧单文件 HTML，已在 Stage 2 删除）；
- 新增访问页/首次设置/审批三个页面规格；
- 新增原型说明 `13-prototype.md`。

## v0.2（2026-11-27，按 review 修订）

- 产品形态：前 4 个技术性问题不再进入产品文档；开机自启/托盘明确记录为扩展方向；
- token：多标签页同步属于前端 sessionStorage 行为；不设计额外同步机制；
- runtime：平台只有「agent」一层，runtime 是接入层；不检测登录态、不自动重试/降级；
- agent：任意 agent 可选任意 runtime；boss 创建 leader 时选 runtime，leader 配置可指定 niuma 默认 runtime；
- 待办页：按 leader 维度组织，知会不进待办，但只有知会的 leader 也可展示；
- 创建：项目和 leader 由 boss 在 UI 创建；项目/知识库全部可见；
- 手机端与桌面功能完全一致；
- 支持暗色模式、多语言、PWA；浏览器通知默认开启；暂不支持删除历史直聊/验收；
- 确认不做账号/权限/多租户、云端托管、原生 App/小程序。

## v0.1（2026-11-27）

- 首版产品定义草稿；
- 确定产品形态：开源 MIT、自托管、单二进制、macOS+Linux、Web 多端、本地/服务器两种模式；
- 确定访问方式：token + sessionStorage，CLI 打印 URL，平台提供复制/刷新；
- 确定 runtime 支持：DSH / Codex / Claude Code / Pi，用户自行准备，平台检测接入；
- 确定数据目录：`~/.agent-groups`，首版不做升级机制；
- 完成信息架构、核心流程、6 个核心页面规格、组件状态、文案、agent 行为、指标与验收；
- 待 review：见 [11-open-questions.md](11-open-questions.md)。
