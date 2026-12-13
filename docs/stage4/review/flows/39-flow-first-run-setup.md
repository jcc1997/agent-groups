# 39 Flow：首次引导与 setup

- 对应提交：2026-12-13 setup 重梳理（Stage 4）
- 入口：首次用 boss token 打开产品（无 leader/project 且 `onboardingCompleted=false`）；设置/直接访问 `/setup` 可重看
- 结果：可选创建首个 leader + 首个项目；写入 `onboarding.completed` 与 `autogit.enabled`；进入 Leader 页（允许空数据）

## 1. 流程

```
01 品牌欢迎 → 02 leader 角色 → 03 房间 → 04 注意力
→ 05 runtime 检测 + 首个 leader（可跳过）
→ 06 首个项目（可跳过）
→ 完成（写 settings）→ Leader 页
```

- 01–04 静态介绍，`setup-next` 推进；
- 05 单一面板展示 runtime 检测 + 最小 leader 表单：名称（可选，refresh 调 `GET /agents/name-suggestion`）、prompt（预填默认）、runtime（仅 ready）；若选 DSH，model/provider 默认从本机 DSH 配置预填（可改），凭据由 runtime 从本机 DSH 继承；创建时提交预览 slug（agent id 与预览一致），随后自动 start；
- 06 项目名（默认「我的第一个项目」）+ 自动 git（默认勾选）；创建后若有 leader，PATCH `defaultProjectId`；
- 顶部 skip / skip-leader / skip-project 都不创建对应数据；
- 完成或任一 skip 最终都 `PATCH /settings {autogit:{enabled}, onboarding:{completed:true}}`，然后 `router.replace(leaders)`；
- App boot 并行 `agents.load()+meta.load()`：`onboardingCompleted=true && agents=0` 不再强制跳 `/setup`。

## 2. 后端接口

| 接口 | 说明 |
|---|---|
| `GET /api/v1/meta` | 新增 `onboardingCompleted`（来自 config.toml `[onboarding]`） |
| `GET /api/v1/agents/name-suggestion` | boss；`{slug,name}`，复用 names 生成器，不写 DB |
| `POST /api/v1/agents` | 已有；name 可空（生成展示名），setup 传 `prompt` |
| `POST /api/v1/projects` | boss；`{name,description?}`，生成项目 id、ensureProjectRepo、写 `project.create` 审计 |
| `PATCH /api/v1/settings` | 保存 `onboarding.completed` 与 `autogit.enabled`（config.toml 原子写） |

## 3. 调用链

| 步骤 | 位置 |
|---|---|
| 名称建议 | `hub.handleNameSuggestion` → `app.SuggestAgentName` → `internal/platform/names` |
| 创建 leader | `hub.handleCreateAgent` → `app.CreateLeader`（name 可空、默认 skills）→ `StartAgent` |
| 创建项目 | `hub.handleCreateProject` → `app.CreateBossProject` → `createProjectRecord`（ensureProjectRepo + store + audit） |
| 默认项目 | 前端 `PATCH /agents/{id}/config {defaultProjectId}`（leader 下一次 start/对话生效；setup 已 start 的 leader 不重启） |
| 完成标记 | 前端 `PATCH /settings`；App boot 读 `/meta` 决定是否跳 setup |

## 4. 跳过语义

| 操作 | 结果 |
|---|---|
| 01–04 顶部 skip | 写 `onboarding.completed=true`，不创建数据，进 Leader 空页 |
| 05 skip-leader | 不创建 leader，进入 06 |
| 06 skip-project | 不创建项目，写完成标记，进入 Leader |
| 全部 skip | agents=0/projects=0，但 setup 不再自动出现（可 `/setup` 重看） |
| 无可用 runtime | leader create 禁用，skip 仍可用 |

## 5. 错误与边界

- 名称建议失败：仍可留空创建（后端生成）或手填；
- 创建 leader 成功但 start 失败：保留已创建数据并显示错误，允许重试；不重复建 leader；
- 项目创建失败：可重试/跳过；不阻塞完成标记；
- settings 保存失败：保留页面并显示错误，不静默跳转；
- 旧安装 `onboardingCompleted` 默认 false，首次升级后仍会看到 setup（可在设置/直接访问重看）；
- setup 不展示 skills/role/model/权限；skills 由 `CreateLeader` 默认 `default_selected`。

## 6. 测试

- `internal/hub/setup_test.go`：name-suggestion、POST projects（repo/审计/400/401）、meta onboarding、settings patch；
- `internal/platform/config/config_test.go`：onboarding/autogit 持久化；
- E2E E1（`01-setup-and-chat.spec.mjs`）：01–04 next → 05 创建 leader → 06 创建项目 → Leader 页；
- 前端 `pnpm typecheck/build`；E2E `18-project-create.spec.mjs` 覆盖 setup 跳过后在项目页手动建项目。
