# 产品级验证计划（v1.1）

- 状态：初稿（2026-12-15 增加 CR-003：SECRETARY / site / 会议 / 知识）
- 目的：把「技术 spike 通过」升级为「产品行为通过」；每项有操作、证据、通过标准
- 环境：真实 hub + 至少两个 runtime；浏览器 Chrome/Safari；桌面 1440、手机 390

## 1. 白板：需求级共享 + 多页

### V-WB-1 跨会议共享

- 操作：需求 R 下开会议 A 修改「范围」页；结束 A；开会议 B，打开同一白板；
- 预期：B 看到 A 的最新内容；不是会议快照；会议结束不锁定；
- 证据：两场会议截图 + 页面版本号/更新时间。

### V-WB-2 后会议覆盖前会议

- 操作：会议 A 写“范围包含跨零点”；会议 B 改成“不包含”；
- 预期：白板显示 B 的最新结论；不保留“按会议分页”的假历史；
- 证据：变更前后 diff/版本记录。

### V-WB-3 页切换

- 操作：范围/方案/风险/待讨论四页切换；
- 预期：内容、块数、Mermaid 正确；页 URL/状态可恢复；
- 证据：四页截图 + 每页块数。

### V-WB-4 页局部写

- 操作：agent 只改方案页一个块；范围/风险页不变；
- 预期：只有目标页目标块 diff；其他页文件 0 行变化；
- 证据：git diff / 文件哈希。

### V-WB-5 自动同步

- 操作：boss 打开白板；另一会议/agent 修改一个块；
- 预期：页面自动更新；无全局“重新加载”横幅；正在编辑的块内提示“此块有更新”；
- 证据：录屏/前后截图 + 网络事件。

### V-WB-6 引用

- 操作：复制 `[[白板#p2#^b5]]` 到聊天；点击引用；
- 预期：跳到方案页并高亮目标块；页/块不存在时提示失效；
- 证据：聊天截图 + 跳转截图。

### V-WB-7 Mermaid

- 操作：新建/编辑 mermaid 块；
- 预期：真实渲染 SVG；语法错误行内提示；保存后仍是 mermaid 代码块；
- 证据：截图 + markdown 原文。

### V-WB-8 权限边界

- 操作：boss 尝试添加/删除块、改页、编辑表格/mermaid；
- 预期：UI 不暴露这些入口；只能简单文本、切页、复制引用；
- 证据：界面检查。

## 2. Agent 配置

### V-AC-1 skill 仓库与已选 skills

- 操作：人在仓库列表搜索并点开编辑/删除 skill；创建 leader 时默认选中项可增删；leader 创建 niuma 时选择该 niuma 的 skills；创建后 leader 再改该 niuma 的 skills；
- 预期：leader 的已选 skills 由人决定、niuma 的由 leader 决定；两者互不继承；没有推荐组合；删除后 agent 下次启动不再包含；niuma 的修改热更（下一次对话生效，不重启）；仓库编辑只影响下一次对话。

### V-AC-2 生效

- 操作：改提示词/权限保存；
- 预期：对下一次对话生效；运行中会话不重启；有“下一次生效”提示。

### V-AC-3 审计

- 操作：连续改两次配置；
- 预期：审计有 who/when/fields；可查看/回滚。

### V-AC-4 niuma 限制

- 操作：创建超过 max_niuma 的 niuma；
- 预期：被拒绝并提示上限；归档前任务需转交。

## 3. 系统能力

### V-SYS-1 平台托管 git

- 操作：首次引导启用 git → 创建需求/白板/配置变更 → 查看提交；关闭开关 → 再改数据；
- 预期：平台自动 commit；WAL/锁文件未进仓库；关闭后停止新 commit；失败不阻塞业务；用户可 checkout 恢复。

### V-SYS-2 token

- 操作：刷新 token；
- 预期：旧链接失效；新链接可用；sessionStorage 更新。

### V-SYS-3 崩溃恢复

- 操作：kill hub/agent；
- 预期：重启后状态恢复；未完成消息标失败；不重复/不丢。

## 4. i18n / 可访问性

- 中英文切换后**所有页面**文案完整；
- 键盘完成核心流程；
- 屏幕阅读器读出标题/房间/消息；
- 44px 触控目标；
- reduced-motion 无动画；
- 通知权限拒绝后不重复请求。

## 5. CR-003：SECRETARY / site / 会议 / 知识

### V-SEC-1 引导第 06 步创建秘书

- 操作：清空数据，走 8 步引导；走到 06 不创建直接找“跳过”；再创建秘书；再分别测试「无可用 runtime」「创建失败」；
- 预期：01–04 介绍 → 05 节点 → **06 必选创建秘书（无跳过）** → 07 可选 leader → 08 可选项目；06 成功后才出现唯一 secretary、boss room；已存在的 leader room 加入 secretary；无 runtime / 失败停在 06 并可重试；介绍页「跳过」只到 05；
- 证据：8 步截图 + 失败停留截图 + 创建后 Leader 列表 / boss room 截图。

### V-SEC-2 Settings → Secretary

- 操作：改 runtime / model / provider / system prompt / skills（增删 `secretary-duty`）/ 停止 / 启动 / 重启 / 重置会话 / 查看 site / 执行节点；
- 预期：全局唯一，只一个秘书；无新建 / 删除 / 创建第二个入口；修改提示词 / skills / model 下一次运行生效；切换 runtime 重启并提示新 session；重置会话后个人 / 项目知识文件仍在；site 只读显示 = boss site；
- 证据：设置页各状态截图 + 重启前后 session 标识 + 知识文件检查。

### V-SEC-3 秘书入口 / Cmd+K

- 操作：打开 Leader 列表；点顶部秘书 tab；按 Cmd+K 搜索；看列表排序 / 搜索；
- 预期：秘书 tab 在 Leader 列表最顶部、不是 leader row、不参与排序 / 搜索、有未读点；点击打开 boss room（`#/secretary`）；Cmd+K 仍为全局搜索、不出现秘书入口；手机底部 4 tab 且秘书入口在列表顶部；
- 证据：桌面 / 手机截图 + 搜索截图。

### V-SEC-4 site 规则

- 操作：打开 boss room / leader room / 会议列表 / 验收房间但不发消息；在 leader room 发消息；在 boss room 发消息；切换到项目 / 设置页；刷新；boss 在 leader room 发消息；会议 `@` 成员； secretary 远程 `room_say`；
- 预期：只看 / 打开 / 搜索不切 site；非房间页保留上一 site；刷新 / 重连恢复原 site；发消息只切发送者；boss 在 leader room 发消息强制召回 leader；会议中仅 boss / secretary 的 @ 强制召回当前会议成员（不拉非成员）；secretary 远程办事不改 site；无 away 状态；
- 证据：site 面板 / 顶栏 / 房间头前后截图 + 记录。

### V-SEC-5 会议全流程（多 leader）

- 操作：leader A 在 Leader 房间发起 meeting request（加 leader B）；boss 在请求卡确认；观察自动跳转与全员 site；结束会议；查看已结束列表与历史；另测「暂不开」、创建失败、leader 试图 close；
- 预期：request 只在 leader room 卡片与会议列表「待你确认」；leader 不能直接开会 / 关会；boss 确认后创建 meeting room（v1 含 boss + secretary）、全员自动入场（记 preMeetingSiteId）、boss 自动跳 `#/meetings/<id>`；多 leader 同会；结束仅 boss / secretary 可触发；关闭后仍在会成员回 preMeetingSiteId、此前已被强制召回者保留当前 site；会议只读保留在「已结束」；无“必须写纪要才能关会”的拒绝；无一次性总结 LLM；
- 证据：录屏 + 列表 / 房间 / site 前后截图。

### V-SEC-6 会议 @ 与纪要

- 操作：会议中 boss / secretary @ 会议成员；leader @ 另一 leader / secretary；检查会议纪要落点；
- 预期：只有 boss / secretary 的 @ 触发强制召回且只拉当前会议成员；leader 的 @ 不触发；secretary 按 `secretary-duty` 产出 decisions / owners / next steps / unresolved（workflow，非硬校验）；纪要可在 room 历史查看；关联需求 / 项目时写入对应知识库 markdown；
- 证据：消息截图 + 知识文件 / 纪要截图。

### V-SEC-7 验收房间

- 操作：leader 提交验收 → 打开验收房 → secretary 发言 / 读取 → boss 通过 / 打回 → 检查 site 与回退；niuma 尝试进入；
- 预期：验收房成员为 boss + 该 leader + secretary；secretary 可读可发言、无验收待办、不是默认裁决人；niuma 不可；打开不切 site，发消息才切；关闭 / 回退沿用原流程回该 leader 的 Leader 房间；深链回落后不可再进入；
- 证据：验收房成员 / site 截图 + 关闭后回退截图。

### V-SEC-8 知识 / 记忆三层

- 操作：检查数据目录；secretary 写 `knowledge/boss/`；各 agent 写自己的 `knowledge/agents/<id>/`；leader 读 boss 偏好；boss 读个人目录；检查 DB / 旧表；
- 预期：`knowledge/agents/<agentId>/`（owner 写、boss 读）、`knowledge/boss/`（secretary 写、boss + 所有 leader 读）、项目知识 `projects/<projectId>/knowledge/`；无 `knowledge/secretary/`；无 `boss_memories` / `open_items` / `leader_briefs` 表；open items / leader briefs 是 secretary 个人目录自由文档；无自动 curator；需求白板仍是 markdown 页；
- 证据：目录树 + 文件内容 + DB 表清单（无记忆表）。

### V-SEC-9 审计与身份

- 操作：让 secretary 代表 boss 改配置 / 处理审批 / 写知识；查审计与消息；
- 预期：审计 actor=secretary、delegatedBy=boss、目标 / 动作 / 结果 / 来源 room / message；高风险操作有 boss 原始指令引用；room 消息 authorKind=secretary，UI 显示 `Secretary（代表 boss）`；不出现 secretary 伪装 boss；
- 证据：审计记录 + 消息截图。

### V-SEC-10 边界 / 不做项

- 操作：检查设置与 UI；搜索是否仍能搜索；只读关会限制；无秘书的旧实例；
- 预期：无“新建 / 删除 secretary / 创建第二个”；旧实例在秘书 tab / Settings 提供一次性创建入口（走同一流程）；无 away / 外派；无额外审批弹窗；无“无纪要不能关会”硬闸门；无一次性会议总结 LLM / 重新生成纪要按钮；无 per-tool secretary 硬权限裁剪；
- 证据：界面检查 + 旧数据一次性创建截图。

## 6. 通过标准

- 每项有截图/录屏/日志证据；
- 失败项记录：复现步骤、期望、实际、严重级别；
- P0 失败不发布；P1 有明确修复计划；
- 验证记录保存到 `mvp/docs/validation/`。
