# Repository trial harness (`test/trials/`, ENG-10 / A-5)

可复用的真实试跑（trial）外围 harness：参数化输入/输出路径、隔离临时根（Hub DB / Node 数据 /
workspace / per-agent home）、`manifest.json`、脱敏归档、自动清理。它不驱动任何具体业务流程，
只负责把试跑命令放进隔离环境并留下可复现的证据；给 T1–T3 这类试跑脚本提供统一外壳。

**不调用模型、不启动 Hub、不读取凭据**：本目录的自测只用 fake 本地命令与 `/tmp` 假数据。

## 文件

| 文件 | 作用 |
|---|---|
| `run-trial.mjs` | CLI 入口：创建 0700 临时根 → 运行 `-- <command>` → 写 `manifest.json` + 脱敏归档 → 清理 |
| `lib.mjs` | 路径安全校验、0700 临时根、脱敏、归档、`--keep-temp` 消毒、`assertArchiveClean` |
| `trial-harness.test.mjs` | 自测（成功/失败/中断清理、manifest、0700、脱敏、拒绝正式目录、路径必填、frame-v0 必填路径） |
| `run-tests.sh` | 语法检查（`node --check` / `bash -n`）+ 跑自测 |

自测：`bash test/trials/run-tests.sh`（已接入 `make check` 的 `test-helpers`；需要 Node 24，`make test-helpers` 会先按 `.nvmrc` 校验）。

## 用法

```bash
node test/trials/run-trial.mjs \
  --id t3-attempt4 \
  --out docs/project/trials/evidence/t3-attempt4 \
  --binary bin/agent-groups \
  --model opencode-go/deepseek-v4.1-flash \
  --runtime opencode \
  --input /path/to/input-fixtures \
  -- node test/trials/my-trial-driver.mjs
```

- `--out <dir>` **必填**：归档目录（`manifest.json`、`archive-manifest.json`、脱敏小日志/结果摘要）。
  不允许指向 `~/.agent-groups` / `~/.agent-groups-node` 或它们的祖先/子路径。
- `--tmp-root <dir>` 可选：指定本次临时根（必须不存在，必须严格位于 `/tmp` 或 `--scratch-root` 下）；
  不传时在 `/tmp`（或 `--scratch-root`）下 `mkdtemp` 生成 `ag-trial-*`。
- `--scratch-root <dir>` 可选：自定义 scratch 根（非正式数据目录）；与 `--tmp-root` 互斥使用场景：
  不传 `--tmp-root` 时在其下创建临时根，传 `--tmp-root` 时作为允许根参与校验。
- `--binary <path>`：被测二进制，sha256 写入 manifest。
- `--model` / `--runtime`：也可用 `AG_TRIAL_MODEL` / `AG_TRIAL_RUNTIME`，或由 `result.json` 提供。
- `--input <path>` 可重复：输入路径只记录并传给子进程 `AG_TRIAL_INPUT_DIRS`（不复制进归档）。
- `--cwd <dir>`：子进程工作目录（默认当前目录）。
- `--keep-temp`：保留临时根用于调试；**仍然脱敏**（删除凭据/DB，文本日志脱敏，目录 0700）。
- `--timeout-ms <ms>`：超时杀子进程（`status=failed`，`error=timeout ...`）。
- `--help`。

凭据（如 `OPENCODE_API_KEY`）**只能通过环境变量注入**，脚本不接受 `--api-key` 等参数，不打印、
不写 manifest、不进归档；manifest 只记录 secret 环境变量**名字**（`secret_env_names`）。

### 子进程环境

| 变量 | 值 |
|---|---|
| `AG_TRIAL_ID` | 本次 `--id` |
| `AG_TRIAL_TMP_ROOT` | 本次临时根（0700） |
| `AG_TRIAL_HUB_DATA` | `<tmp>/hub-data`（`hub.db` 等） |
| `AG_TRIAL_NODE_DATA` | `<tmp>/hub-data-node` |
| `AG_TRIAL_WORKSPACE` | `<tmp>/workspace` |
| `AG_TRIAL_AGENT_HOME` | `<tmp>/agent-home` |
| `AG_TRIAL_RESULT_DIR` | `<tmp>/result`（写 `result.json` / 小结果摘要） |
| `AG_TRIAL_LOG_DIR` | `<tmp>/logs`（小日志） |
| `AG_TRIAL_INPUT_DIRS` | 以 `path.delimiter` 连接的 `--input` 列表 |

子进程可选写 `<tmp>/result/result.json`，常用字段：`summary`、`status`/`outcome`/`reason`、
`model`、`runtime`、`token_usage`（如 `{input, output, reasoning, cache_read}`）。
manifest 会脱敏后嵌入结果摘要并提取 `token_usage`。

## 输出与 `manifest.json`

```
<out>/
├── manifest.json           # 0600
├── archive-manifest.json   # 归档文件清单（source_path、sha256、bytes、redactions、truncated、skipped）
└── archive/
    ├── logs/*.log          # 脱敏、按大小截断（默认单文件 64 KiB）
    └── result/*            # 结果摘要，脱敏（默认单文件 256 KiB）
```

`manifest.json` 主要字段（schema_version 1）：

- `trial_id`、`status`（`completed` | `failed` | `interrupted`）、`exit_code`、`signal`、`error`
- `started_at`、`finished_at`、`duration_ms`
- `commit_sha`、`commit_dirty`
- `binary`（`path` / `sha256` / `bytes`）
- `model`、`runtime`
- `command`（cwd + argv）、`inputs`、`params`
- `result`（脱敏后的 `result.json` 摘要）、`result_error`
- `token_usage`（摘要，来自 `result.json`）
- `archive`（归档文件清单/计数/脱敏次数）
- `cleanup`（`retained`、`removed`、`sanitized_on_keep`、`retained_temp_root`）
- `secret_env_names`（只含名字）

归档是**白名单**：只收集 `<tmp>/result/**`、`<tmp>/logs/**` 和 `<tmp>/*.log` 中的小文本文件；
`hub-data/`、`hub-data-node/`、`workspace/`、`agent-home/` 永不复制；`.credentials.yaml`、
`auth.json`、`credentials*`、token/secret 文件、`*.db`/`*.sqlite*`、symlink、二进制文件跳过并记入
`skipped`。文本统一脱敏：环境变量里的 secret 值、`Authorization: Bearer ...`、URL query 里的
`token/api_key/secret/...`、`KEY=value` / JSON `"token": ...` 字段、常见 token 前缀与 JWT。

## 临时根与清理约定

- 临时根及其子目录创建为 **0700**（文件 0600），包含 DB、workspace、agent home；默认位于 `/tmp`
  或显式 `--scratch-root`，使用 `mkdtemp` 随机目录。
- 强校验：必须严格位于 `/tmp` 或 `--scratch-root` 下；路径任何一段为 `.agent-groups` /
  `.agent-groups-node`、或与正式数据目录重叠、或是 home / 根目录 / `/tmp` 本身，一律拒绝；
  已存在的 `--tmp-root` 拒绝（不会复用/删除未知目录）。
- **自动清理**：成功、子进程非零退出、超时、SIGINT/SIGTERM/SIGHUP 中断都会写 manifest/归档并
  删除临时根；子进程进程组会被终止。SIGKILL 无法捕获，此时临时根可能残留（目录权限 0700），
  需手动清理。
- `--keep-temp`：仅显式开关才保留；保留前删除 `.credentials.yaml`/`auth.json`/凭据与 DB 文件，
  文本文件脱敏，超大文件（>4 MiB）删除，权限收紧为 0700/0600；同时归档仍会写脱敏副本。

## 与 `test/eval/frame-v0/` 的关系

`test/eval/frame-v0/` 是历史评测工具，现已同步 ENG-10 的路径要求：`AG_FRAME_EVAL_DIR`（或
`--eval-dir`）与 `AG_FRAME_TMP`（或 `--tmp-root`）均为必填，不再有 `docs/stage5/evals/frame-v0`
或 `/tmp/ag-frame-v0` 隐式默认；临时根做同样安全校验并创建 0700。新试跑请使用 `test/trials/`。

## 已知差距（未在本任务完成）

- T1–T3 的实际驱动脚本（原 `/tmp/ag-trials/t3.mjs`、`/tmp/ag-trials/trial_lib.mjs`）仍不在仓库；
  `/tmp` 里的历史证据/二进制也未归档。后续应把驱动脚本的通用部分迁到 `test/trials/`，并在重跑后
  用 `run-trial.mjs` 归档 manifest + 脱敏日志，而不是伪造历史证据。
- 自测已接入 `make check` 的 `test-helpers`（`make test-helpers` 先按 `.nvmrc` 校验 Node 24，再运行 `test/trials/run-tests.sh`）。
