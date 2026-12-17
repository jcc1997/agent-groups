# SubQ slim pilot — 凭据源 / CLI 版本修订（rev2，判分前；保留旧 manifest）

- 原冻结：`manifest.json` sha256 `f444a16f0f5620e0ee4b6acb818db8705fc5c0306d5fed74aba073709a52a5ca`（18:54，6 runs；凭据源写 auth.json）。
- rev2 冻结：`manifest-rev2.json` sha256 `5a8f41405b9300f4d383d2b947013808e0ba67835f46bd23dce99e3c185a62fe`（`manifest-rev2.sha256`）；`rubric-rev2.md` sha `d408fa12156c5d51dfe6db10707e767b4e2abd338a8d62acf1cd62a3414cf369`；旧 `manifest.json`/`rubric.md` **保留原样**。
- 变更原因（发生在任何有效模型输出前）：
  1. attempt 1 `t4-note__C0__r1`（18:49）从 `~/.local/share/opencode/auth.json` 的 `opencode-go.key` 取 key 注入 `OPENCODE_API_KEY` → Agent Groups 内 opencode 报 `provider.auth: This API key has expired`（turn end `no_reply`，无模型输出）。该 auth.json mtime 为 Aug 26，key 已过期。
  2. opencode CLI 运行时为 **v2.6.0**（18:34 仍为 v2.0.32）；有效 OpenCode Go 凭据由 opencode v2.6.0 存在 `~/.local/share/opencode/opencode.db` 表 `credential`：`integration_id=opencode-go, active=1, label="OpenCode Go 2"`（value 为 `{type,key}` JSON）。仅将 active credential 的 key 读入 `OPENCODE_API_KEY` env（不打印/不落盘）后，direct CLI 探针 `PONG` 3s PASS。
  3. 旧 auth.json key 已过期且不再使用；**key 值从不打印、不写日志、不写 manifest/证据**。
- 未变：tasks/fixtures、2 arms、3 tasks、k=1、阈值、judge（lead 另派 DeepSeek blind subagent）、binary d462b52b（HEAD 09215d9）。
- 重试：attempt 1 属明显 infra/auth 失败，按预注册允许补 1 次；旧 attempt 归档 `runs/_void/`；不补跑整批、不换模型；若 attempt 2 仍 auth/env/MCP 失败则停下报 lead。
