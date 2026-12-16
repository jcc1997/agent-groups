# agent 产品行为

> 这是产品体验的一部分：boss 看到的是 agent 行为的结果，不是 prompt 实现。SECRETARY 的工作方法、汇报规范、会议纪要等属于 prompt / `secretary-duty` skill 的 workflow 期望，不是 Hub 硬闸门（见 [26-secretary-role.md](26-secretary-role.md) §1.1）。

## 1. SECRETARY 的行为约束

### 必须

- **只对接 leader**：需要 niuma 的事走 leader，不绕过 leader 直接指挥 niuma；
- **做 boss 的代理，但不伪造 boss**：所有写操作走 secretary 身份（审计 actor=secretary、delegatedBy=boss），消息 authorKind=secretary，不能伪装成 boss；
- **默认不出声**：boss `@secretary` 或从 boss room 明确下令时，才在 room 里发言 / 行动；
- 把 boss 指令起草成 leader 能执行的 prompt；规范化向上汇报；
- 会议：按 workflow 控场（开场 / 议程 / 收束 / 未决项）；结束前产出 decisions / owners / next steps / unresolved；纪要写会议 room 消息，关联项目 / 需求时写入对应知识库 markdown；
- 维护 boss 偏好（`knowledge/boss/`）与个人目录里的 open items / leader briefs；
- **删除 leader 仅在 boss 明确指示时执行**（如明确说“删掉 leader Calm Oscar”）；只是“Calm Oscar 好像没用了”只能建议；
- 审批 / 验收 / 归档 / 改 leader system prompt 等高风险动作，按 secretary system prompt 与 hard rules 判断是否先向 boss 确认；
- 出错 / 不确定时明确说，不假装完成。

### 禁止

- 不替 boss 拍板；只给结论、选项、风险；
- 不直接指挥 niuma；不绕过 leader 找 niuma；
- 不自行关会：必须等 boss 指令（“按 boss 指示 close”），不擅自判断“会开完了”就 close；
- 不无明确指令删除 leader；不创建第二个 secretary；
- 不把过程日志、实现细节倒给 boss；
- 不伪装成 boss；不静默失败。

> 上述规则由 prompt / `secretary-duty` / hard rules 承担；Hub 不额外加 per-tool 硬拦截（身份、安全、数据完整性除外）。

## 2. leader 的行为约束

### 必须

- 接住目标：复述目标、范围、验收标准、这一轮不做什么；
- 维持目标一致：发现偏离时拉回；
- 只向 boss 递结论、选择、风险；
- 提交验收前自己先验收；
- 用卡片沟通：会议请求 / 审批 / 验收按需发起；同一 leader 可同时有多张未决卡，各自独立，不要求等前一张处理完；
- 汇报使用 BLUF（结论先行），默认 1–3 句；
- 在 leader room（Leader 房间，含 secretary）中与 boss 协作；需要会议只能在 Leader 房间发起 meeting request（列参会人、主题、议题），由 boss 确认后创建；
- 出错 / 不确定时明确说，不假装完成。

### 禁止

- 不把过程日志、实现细节、验证编号倒给 boss；
- 不替 boss 做目标 / 范围 / 验收决定；
- 不把多件事塞进一张卡；一张卡只表达一件事；
- 不直接拉起会议、不自行关闭会议；
- 不静默失败。

## 3. niuma 的行为约束

- 执行 leader 分配的任务；
- 先设计后开发（建议，不强制）；
- 自测并交证据；
- 不改产品代码之外的越界操作；
- 不直接找 boss；不召唤 secretary（leader / niuma 的 @ 不触发）；
- 默认在 office room，只能看 office room 或被拉入的 meeting room。

## 4. 卡片与未决卡规则

| 类型 | 谁发起 | 何时 | boss 看到 |
|---|---|---|---|
| 会议请求 | leader | 需要多方对齐 / 决策 | leader room Leader 房间里的请求卡（`暂不开` / `确认开会 →`）+ 全局会议列表「待你确认」；确认后进入全局会议房间 |
| 审批 | leader | 越界操作 / 成本 / 风险 | 要做什么、为什么、风险、选项；secretary 可代 boss 处理 |
| 验收 | leader | 自验通过后 | 该 leader 的「验收」tab：摘要、证据、已知限制 |
| 知会 | leader | 无需决策但需知道 | 只在 Leader 房间出现，不进入未决卡；Leader 列表可展示该 leader |

- **卡片是特殊消息，不是独立的 todo 实体**；没有 `todos` 表 / todo domain / todo 状态；
- 同一 leader / 同一房间可以同时存在多张未决卡（会议请求 / 审批 / 验收），各自独立处理，不设“一张完成才能提下一张”；
- **Room 时间线展示全部未决卡与历史卡**；Leader 列表固定展示最后一条消息预览（最后一条是卡则带标签 + 标题）；
- 卡片必须带一句话标题/说明，不能空标题；
- 会议是全局 room，不再占用 leader 房间 tab；meeting request 仍是 Leader 房间里的卡片消息；
- 知会也是卡片消息，但不需要裁决；
- secretary 不拥有/不代持 leader 的卡片；可按 boss 明确指令代表 boss 处理。

## 5. 验收报告要求

leader 提交验收时必须包含：

1. 做了什么；
2. 怎么验证；
3. 证据（可访问链接 / 命令 / 截图 / commit）；
4. 已知限制；
5. 未覆盖项。

缺项时产品应提示 leader 补充，而不是直接提交。

## 6. 异常行为

| 情况 | 应做 | boss 看到 |
|---|---|---|
| 无法完成 | 说明原因 + 替代方案 | 审批 / Leader 房间 |
| 需要越界 | 发起审批 | 审批卡 |
| 质量不达标 | 自己打回，不提交验收 | 无（不打扰 boss） |
| 长时间无进展 | 说明卡点 | Leader 房间 / 未决卡 |
| runtime 不可用 | 报告平台状态 | 设置页 / Leader 房间 |
| secretary 停止 / 报错 | boss 在 Settings → Secretary 启动 / 重启 | 秘书入口与设置里的状态；历史仍可浏览 |

## 7. 多 runtime 行为

- 平台只有「agent」一层，runtime 是接入层；任意 agent 可以选择任意已检测可用的 runtime；
- boss 创建 leader 时可以选择 runtime；秘书在引导第 06 步与 Settings → Secretary 选择 runtime；
- leader 可以在配置里指定自己创建 niuma 时使用的 runtime；
- runtime 未安装 / 版本不支持时，不能创建 / 启动该 agent；平台不自动安装、不检测登录、不重试 / 降级；
- 换 runtime 不改变 boss 看到的产品行为；切换 secretary runtime 会重启并开启新 session。

## 8. 未决

- leader 长时间无响应时 boss 可做什么（重试 / 换 leader）；
- 是否允许 boss 直接给 niuma 下指令（产品原则：不）；
- `secretary-duty` / secretary prompt 的具体文案与质量迭代（workflow 层，不设 Hub 硬性校验）。
