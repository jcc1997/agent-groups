# 产品决策与待定项

- 版本：v1.2（2026-12-15，加入 CR-003）
- 说明：v0.2 之前的问题已按默认方案收敛；下面只保留真正需要设计阶段决定的问题。CR-003 的完整理由见 [`../changes/CR-003-secretary-role.md`](../changes/CR-003-secretary-role.md) 与 [26](26-secretary-role.md) / [27](27-site-and-rooms.md)。

## 已定决策（默认方案）

| 编号 | 决策 | 理由 |
|---|---|---|
| D-P01 | 核心对象是 leader：Leader 页 = **秘书 tab + leader 列表 + 房间**，不再分待办 / 聊天两个页面；会议移出为全局「会议」导航 | 所有交互都在房间里；CR-003 |
| D-P02 | 只有知会的 leader 默认展示，不折叠 | 符合「半个 leader 列表」的定位 |
| D-P03 | 多 leader 排序：有待办的在前，类型顺序会议→审批→验收；仅知会后置，按最近消息 | 先处理要拍板的事 |
| D-P04 | Leader 行显示最后一条消息摘要，不显示等待时长 | 让 boss 直接看到房间最新状态 |
| D-P05 | Leader 列表排序：有待办优先，其次最近消息 | 和房间处理顺序一致 |
| D-P06 | 暂不支持删除历史 Leader 房间/验收 | 保持可追溯 |
| D-P07 | 手机导航用底部 tab | 与桌面功能一致，移动端更顺手 |
| D-P08 | 会议为实时文字会议，boss/leader/niuma/secretary 均可发言 | 产品核心是决策，文字最快 |
| D-P09 | 验收卡作为聊天流中的 leader 消息；追问和 thread 与普通聊天一致 | 验收房间也是聊天室 |
| D-P10 | 证据默认折叠，展示前 3 条，可展开全部 | 默认少打扰，证据可查 |
| D-P11 | 打回原因 = 固定分类 + 自由文本 | 可统计、可执行 |
| D-P12 | 项目切换只在项目页内；顶部不放全局项目切换 | Leader 页是跨项目的，顶部切项目会让人困惑 |
| D-P25 | 项目需求可点击进入详情；知识库文件在页内阅读，不用弹窗 | 详情需要稳定 URL 和阅读空间 |
| D-P26 | 创建 leader 支持 runtime/模型/角色模板/默认项目/下属数/权限等配置 | 只有名字和 runtime 不够 |
| D-P13 | 项目/知识库全部可见（指 boss 的项目/知识库 UI）；知识库用文件树，默认全部收起，按需展开。CR-003 的 agent 个人 / boss 偏好目录按 26 §7 权限 | 避免信息过载 |
| D-P14 | boss 创建项目：项目页右上角；创建 leader：Leader 页右上角 | 就近入口 |
| D-P15 | 首发语言：中文 + 英文 | 开源自托管的基本盘 |
| D-P16 | PWA：可安装 + 缓存最近数据可读 | 不承诺完整离线操作 |
| D-P17 | 浏览器通知：任何房间的新消息都提醒；首次需要时请求权限；不做通知中心/免打扰 | 房间消息都需要及时看到，站内不堆通知列表 |
| D-P18 | 暗色模式：跟随系统 + 手动切换 | 常见预期 |
| D-P19 | leader 无响应：显示状态 + 「重试」；不自动换 leader | 用户可判断，平台不替用户换人 |
| D-P20 | agent 状态（空闲/忙碌/无响应）在 Leader 房间头部可见 | 让 boss 理解为什么没回复 |
| D-P21 | 验收通过后停止该 leader 的团队 | 与 MVP 行为一致，释放资源 |
| D-P22 | boss 不直接给 niuma 下指令 | 保持 leader 管理层 |
| D-P23 | 会议/验收是聊天室，不是表单页；审批是 Leader 房间里的卡片；会议是全局 room，可多 leader | 产品交互统一为房间 |
| D-P24 | UI 风格选定「简报台 / The Brief」，亮色纸面 #f8f6f1 | boss 确认视觉合格；规范见 ui-design/visual-system.md |
| D-P27 | Leader 配置页覆盖提示词/Skills/工具权限，原型已实现 | agent 配置是产品核心 |
| D-P28 | 原型补齐搜索/通知/团队/系统设置/附件 | 覆盖 boss 可见的完整操作面 |
| D-P29 | 白板不是会议记录，而是需求级「当前最新决议」；所有会议共享，会议用来完善它；会议结束不锁定；**只有会议关联需求时才显示该需求白板**，无关联需求只讨论、不建会议级白板 | boss 确认产品哲学变更；后续会议可改掉之前结论 |
| D-P30 | 白板多页 = 主题页（范围/方案/风险/待讨论），不是会议页 | 页组织当前知识，不按会议分快照 |

### CR-003 已定（2026-12-15，v1.16）

| 编号 | 决策 | 依据 |
|---|---|---|
| D-P31 | 新增全局唯一 **SECRETARY**（role=secretary，boss 幕僚长）；onboarding 8 步、第 06 步必选创建；Settings → SECRETARY；不可删除 / 无第二个；非后台自动创建；旧实例在秘书 tab / Settings 一次性创建 | CR-003 G |
| D-P32 | 每个 agent 有唯一 `site = currentRoomId`；切 site 仅：发消息 / 强制召回 / 会议创建与关闭的自动出入场 / 显式 `room_enter`；打开、查看、Cmd+K 不切；非房间页面保留上一个 site；无 away | CR-003 A |
| D-P33 | 五种 room kind：boss room（boss+secretary）、leader room（boss+leader+secretary；UI 名「Leader 房间」）、office room（leader+niuma）、meeting room（多 leader，v1 含 boss+secretary，按需 niuma）、acceptance room（boss+leader+secretary；niuma 不可） | CR-003 A/D + lead 补充 |
| D-P34 | 会议从 leader 页移出：全局「会议」导航（待你确认 / 进行中 / 已结束）；leader 只能发 meeting request；boss 确认 → 建 room → 全员自动入场 → boss 前端自动跳 `#/meetings/<id>`；只有 boss / secretary 可 close | CR-003 D/E |
| D-P35 | 会议纪要是 `secretary-duty` workflow 期望，不是 Hub close 硬闸门；删除一次性会议总结 LLM；纪要落 room 消息 + 关联项目 markdown；关闭后历史只读保留 | CR-003 D |
| D-P36 | 知识三层：agent 个人 `knowledge/agents/<id>/`（owner 写、boss 读）、boss 偏好 `knowledge/boss/`（secretary 写、boss + 所有 leader 读）、项目知识；纯 markdown 自由目录；无 `knowledge/secretary/`（secretary 复用 `agents/<secretaryId>/`）；无 `boss_memories` 等 DB 表；无自动 curator | CR-003 F |
| D-P37 | 能力 vs workflow：secretary 能力≈boss，无额外 per-tool 硬权限 / 审批弹窗；规则（明确指令才删、会议纪要、汇报等）在 prompt / skill / hard rules；审计 actor=secretary、delegatedBy=boss；消息 authorKind=secretary | CR-003 B/C |
| D-P38 | UI：Leader 列表顶部固定「秘书」tab（非 Cmd+K）；Cmd+K 仍全局搜索；会议全局导航；site 顶栏 `site:` pill + 「在场」面板 + 房间头；路由 `#/secretary`、`#/leaders/<id>/direct`、`#/meetings` 等 | CR-003 E + screens |
| D-P39 | 会议白板：仅关联需求时显示需求级共享白板（不锁）；无关联需求只讨论、不建会议级白板 | CR-003 D + screens 对齐 |
| D-P40 | 无 away / 外派 / followBoss；secretary site 始终与 boss 相同；远程办事用 `room_read` / `room_say` 不改 site；读写权限看 membership，不看 site | CR-003 A |

## 真正待定（不阻塞原型）

| 编号 | 问题 | 当前倾向 |
|---|---|---|
| O-P01 | 视觉风格/品牌（颜色、字体、插图） | 设计阶段定 |
| O-P02 | 会议是否支持异步（非实时） | 首版实时文字 |
| O-P03 | 多项目切换器是否支持「全部项目」聚合视图 | 先不做 |
| O-P04 | 知会-only leader 的排序是否按最近消息 | 是 |
| O-P05 | 是否显示 agent 运行时长/成本 | 暂不展示 |
| O-P06 | 是否需要导出验收记录/项目报告 | 后续 |
| O-P07 | PWA 缓存范围 | 最近列表/Leader 房间只读 |
| O-P08 | 首发语言是否再加第三种 | 先中英 |
| O-P09 | site 展示具体形态 / 位置 / 短标签 | 已按 screens/secretary.md：顶栏 `site:` pill / 手机「在场」面板 / 房间头；仍可原型微调 |
| O-P10 | boss room 是否在其它 room 列表展示 | 原型阶段定（当前只经秘书 tab 进入） |
| O-P11 | office room 入口位置 | 原型阶段定 |
| O-P12 | 会议是否支持 URL 直达 | 是（`#/meetings/<id>`，screens 已按此） |
| O-P13 | 会议中“找 leader”的触发细节（@ / 点名 / 点击） | 仅 boss / secretary 可触发；细节原型定 |
| O-P14 | 需求白板路径迁到项目下 | 实现阶段；保持 markdown 页，不改成 JSON |
| O-P15 | 验收房间里 secretary 的职责深度 | 成员、可读可发言；无验收待办、不是默认裁决人 |

## 需要 boss 后续确认的（非阻塞）

- 产品最终名称、Logo、品牌语气；
- 是否公开 demo 站点；
- 开源仓库的 README/安装脚本的展示方式。
