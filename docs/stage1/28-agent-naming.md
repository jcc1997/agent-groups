# Agent 命名（v1.16 命名补充）

- 日期：2026-12-15
- 状态：已定；随 CR-003 原型/实现一起落地
- 关联：[17-agent-configuration.md](17-agent-configuration.md)、[26-secretary-role.md](26-secretary-role.md)、[screens/secretary.md](screens/secretary.md)、[screens/onboarding.md](screens/onboarding.md)

## 1. 结论

所有 agent（leader / niuma / secretary）都有 **name（展示名）** 和 **id**：

- `id`：小写 slug，`adjective-personname`，如 `brave-alice`；全局唯一、不可变，用于 URL/API/目录。
- `name`：展示名，由 slug 转 title-case 得到，如 `brave-alice` → `Brave Alice`；可人工修改。
- secretary 的 name 默认 **`Old Humpy`**；`Secretary` / 「秘书」是角色/入口标签，不是它的唯一名字。
- secretary 的角色和单例身份仍是 `role=secretary`，**不因 name 变化**；name 只影响展示与消息作者名。

## 2. 名称生成器

只有一个名称生成器，所有需要生成 agent 名字的地方都使用它：

- 创建 leader；
- 创建 niuma；
- setup 的首个 leader 名称建议；
- secretary 名称 refresh；
- 任何后续新增的“创建 agent”入口。

生成规则：

```
随机取一个形容词 + 一个英文人名
→ slug = 形容词-人名（小写、连字符）
→ name = title-case(slug)
```

示例：

| id | name |
|---|---|
| `brave-alice` | `Brave Alice` |
| `calm-oscar` | `Calm Oscar` |
| `old-humpy` | `Old Humpy`（secretary 默认值；也可由生成器产生） |

- 不保证 name 全局唯一；id 唯一；
- 生成器尝试若干次避开当前已占用的 id，耗尽后使用 `agent-<base36>` 兜底；
- 词库由后端 `internal/platform/names` 持有；原型的 `src/lib/agentNames.ts` 镜像同一组词；
- 原型/前端不得再维护另一套命名规则或硬编码姓名。

## 3. 词库

词库为**形容词 + 英文人名**，均为小写、单词、slug-safe：

- 形容词：约 64 个（如 `able`, `brave`, `calm`, `old`, `wise` …）；
- 人名：约 67 个（如 `alice`, `humpy`, `oscar`, `zoe` …）；
- `old` 与 `humpy` 在词库内，因此 `Old Humpy` 是合法生成结果；
- 新增词语只改词库；不在调用点写死昵称、姓氏或动物名；
- 旧 MVP compadre 的动物/名词词库不再作为当前名称来源。

词库真源：

- 生产：[`internal/platform/names/dictionaries.go`](../../internal/platform/names/dictionaries.go)
- 原型：[`ui-design/prototype-vue/src/lib/agentNames.ts`](ui-design/prototype-vue/src/lib/agentNames.ts)

## 4. 交互

- 创建 leader / niuma：名称预填生成值；refresh 重新生成 slug + name；可手工改 name，slug 不变；
- setup 首个 leader：同一规则；名称留空则用生成值；
- Secretary：
  - onboarding 06 显示名称字段，默认 `Old Humpy`，带 refresh；
  - Settings → Secretary 可改名称 / refresh；
  - 改 name 不改变 role、site、token、审计身份；
  - 已有 secretary 消息的作者名按新 name 同步展示（原型/实现）；
- 任何地方都不显示“未命名 agent”或以角色名代替展示名。

## 5. 边界

- name 可人工修改；id/slug 不可改；
- secretary 是全局单例，不因 name 生成新 id/新实例；
- v1 尚未发布，不做旧名称数据迁移；开发数据可重置；
- 图片头像等展示资产仍以 seed/id 稳定派生，不依赖 name；Secretary 使用专属唯一头像资产（seed 固定 `secretary`，不与 leader 共用）。

## 6. 验收

- 创建 leader/niuma 留空名称，得到形容词+人名，id 唯一；
- refresh 会同时换 id/slug 与 name（leader/niuma）；
- secretary 初始 name = `Old Humpy`，可改、可 refresh，role/id 不变；
- 词库中可查到 `old` 与 `humpy`；
- 原型所有名称入口使用同一生成器，无第二套规则。
