# S1 spike · DSH 插件形态验证（独立版本化 + hub 自动安装/更新）

- 日期：2026-12-04
- 环境：macOS arm64；`dsh 0.2.2-rc.5`（`/Users/jinchao.chen/.local/bin/dsh`，Node launcher 24.14.0，本机 Node v24.21.0，pnpm 10.34.5）
- 范围：只验「插件安装 / 版本 / 更新 / 重启」机制，**不启动任何真实模型回合、不使用凭据**；插件能 active 即算通过
- 环境隔离：唯一 `DSH_HOME=/Users/jinchao.chen/Desktop/agent/agent-group/docs/stage2/spike/s1/plugin-form/tmp-dsh-home`（可删可重建）；全程未读写 `~/.dsh`
- 证据目录：`docs/stage2/spike/s1/plugin-form/logs/`（逐条命令原始输出）；测试 bundle：`bundles/`；tarball：`dist/`（`pnpm pack` 生成，可重建）

> 证据口径：结论分「实测」「源码/文档确认」「未验证」三类，未验证的不写成可以。
> 主证据文件：`logs/01-init.log` … `logs/25-agent-hot-swap.log`、`logs/user-dsh-*.txt`。

---

## 0. 结论三栏

### 0.1 能（实测通过）

| # | 结论 | 关键证据 |
|---|---|---|
| 1 | **插件可独立版本化**：bundle 就是普通 npm 包，版本号 = `package.json.version`（semver）；可选 `engines.dsh` 声明兼容的 DSH 版本范围 | v1=`0.1.0` / v2=`0.2.0` 两个 bundle 独立安装、独立升级（`logs/02-add-v1.log`、`logs/11-tarball-v2-over.log`）；`engines.dsh:" >=0.3.0"` 的 v3 被 `add` 预检拒绝（`logs/14-incompatible-refused.log`） |
| 2 | **`dsh plugin --profile <p> add <dir>` 能从零初始化 profile 并安装 bundle**，profile 自动记录依赖 + 有序 bundles 列表 | 首次 `add`/`list` 输出 `dsh: initialized profile probe at …`；profile package.json = `dependencies:{"ag-s1-probe":"link:<abs>"}` + `dsh.profile.bundles:["@deepseek-ai/dsh-base","ag-s1-probe"]`（`logs/01-init.log`、`logs/02-add-v1.log`） |
| 3 | **`add` 已存在的同名包会更新**（新路径 link / 新 tarball 都会替换安装内容），不需要手写 manifest；bundle 列表**不会重复** | 同包换目录：deps 从 `link:…/s1-probe-v1` 变 `link:…/s1-probe-v2`、node_modules 软链同步切换（`logs/05-add-other-path.log`）；tarball v2 覆盖 v1：安装副本 version=0.2.0、`list` 显示 `ag-s1-probe@0.2.0`（`logs/11-tarball-v2-over.log`）；两次操作后 bundles 仍是 `[base, ag-s1-probe]` |
| 4 | **`dsh plugin --profile <p> remove <name>` 能卸载**：依赖删除、bundle 名移出列表、运行中 Host 里的插件被 dispose | `logs/06-remove.log`、`logs/21-remove-inspect.log`：Host 未退出，日志出现 `[ag-s1-probe] disposed version=0.1.0 pid=13547` |
| 5 | **升级不需要重启 DSH Host（base-backed CLI profile 默认开 HMR）**：`remove` + `add` 触发运行中 Host 的 HMR 重组，同一 pid 内 dispose 旧版本、apply 新版本 | link：`disposed 0.1.0` → `active 0.2.0`，pid 均为 13547（`logs/07-add-v2-hot.log`）；tarball：`disposed 0.1.0` → `active 0.2.0`，pid 均为 16766（`logs/13-tarball-readd-v2.log`） |
| 6 | **冷重启同样生效**；SIGTERM 优雅退出会 dispose 插件；Host 启动不会改写 profile 文件 | SIGTERM 后 `disposed`，重启后 `active version=0.2.0`（`logs/03-host-v1.log`、`logs/08-host-v1-restart.log`、`logs/19-host-v2-cold.log`）；profile 内 5 个文件 sha256 启动前后完全一致（`logs/18-*.sha` vs `logs/20-*.sha`，`PROFILE_UNCHANGED`） |
| 7 | **版本兼容门禁可编程**：`engines.dsh` 不满足时 `add` 在装之前拒绝（exit 1、什么都没装）；可用精确版本豁免放行 | `dsh: installation rejected: Plugin ag-s1-probe@0.3.0 is incompatible with dsh 0.2.2-rc.5: requirements {"engines.dsh":">=0.3.0"}` / `dsh: nothing was installed.`（`logs/14-…`）；`allow-version … --accept-risk` 写 `compatibility.json` 后 `add` 成功并启动到 `active version=0.3.0`（`logs/15-exemption-add.log`、`logs/23-host-probe3-exempt.log`） |
| 8 | **升级失败可回滚**：remove 之后 add 被拒，Host 仍存活（只是没插件）；把旧版本 add 回去即热恢复 | `logs/16-failure-drill.log`：remove→disposed；incompatible add exit 1；profile bundles 回到 `[base]`；Host alive；`logs/17-rollback.log` 后 `active version=0.2.0` 同 pid |
| 9 | **隔离性成立**：`~/.dsh` 基线/终态哈希、mtime、sessions 列表、文件数（2266）完全一致（仅快照时间戳不同） | `logs/user-dsh-baseline.txt` vs `logs/user-dsh-final.txt`，`diff` 仅第 1 行时间戳；`logs/user-dsh-diff.txt` 为空（除时间戳） |

### 0.2 不能 / 有代价（实测或源码确认）

| # | 结论 | 说明与证据 |
|---|---|---|
| 1 | **只 `add` 不会让运行中的 Host 换代码** | 同路径重 `add` 是幂等 no-op（`Already up to date`，profile manifest hash 不变，Host 仍 v1，`logs/04-readd-same-path.log`）；换路径 / 换 tarball 的 `add` 只改磁盘安装内容（version 已 0.2.0），运行中 Host 仍执行 v1 代码（`logs/05-…`、`logs/11-…`）。要在不重启的情况下生效，必须让 `dsh.profile.bundles` 变化（remove+add），或直接重启 Host |
| 2 | **profile 的 bundles 列表不记录版本号** | `dsh.profile.bundles` 只有包名（顺序=启用顺序）；版本来源：link 依赖要读目标目录 `package.json`；file/registry 依赖的版本在 `pnpm-lock.yaml` + 安装副本。`dsh plugin --profile <p> list --json` 对 link 显示 `version:"link:…"` 并给 `path`，对 tarball 才显示数字版本（`logs/05-…`、`logs/11-…` 后的 list 输出） |
| 3 | **`remove` 之后 `node_modules/<name>` 软链可能残留** | 实测 remove 后 profile deps=null、bundles=`[base]`，但 `node_modules/ag-s1-probe` 软链还在且能解析出 0.2.0（`logs/21-remove-inspect.log`）→ **检测安装状态不能只看 node_modules**，必须同时看 `dependencies` 与 `dsh.profile.bundles` 成员 |
| 4 | **热升级会打断插件持有的 live agent** | 实测：插件创建的 idle agent，在 remove 触发的 HMR 重组后新插件 `ctx.agents.get(id)` 返回 **false**，`create` 报 `session "s1-agent-probe" already exists`；改用 `ctx.agents.resume({resumeSessionId})` 可重建（status=idle），Host pid 未变（`logs/agent-events.jsonl`、`logs/25-agent-hot-swap.log`）。机制上 agent handle 绑定创建者（插件）的 fiber，插件 unload 时 unregister（`dsh-agent/src/index.ts` 注释：owner 持有 handle，owner 释放即注销）；MVP driver 插件在 dispose 里显式 `handle.dispose()`（`mvp/driver/plugin/index.js:1871-1912`）→ 在飞回合会被中断，需靠 session resume 恢复 |
| 5 | **相对路径 spec 必须以 `./` 或绝对路径开头** | `dsh plugin … add bundles/s1-probe-v1` 会把 `bundles/s1-probe-v1` 当 GitHub 简写：`git ls-remote git+ssh://git@github.com/bundles/s1-probe-v1.git` 失败 exit 1（`logs/02-add-v1.log` 首段失败记录）。MVP launch.ts 用的是绝对 `PLUGIN_DIR`，安全；hub 侧务必用绝对路径 |

### 0.3 未验证（不当作结论）

| # | 项 | 原因 |
|---|---|---|
| 1 | **真实模型回合进行中**升级对 agent 的影响（回合被中断的具体表现、未完成 tool result 的修复） | 按任务边界不启动真实回合；只用 idle agent 验证了「插件 unload → live agent 注销 → session 留存 → resume 成功」 |
| 2 | **HMR 关闭场景**（headless/SDK/ACP bundle 会禁用 hmr）下的行为，`restart-required` / `package-moved` 等结果码 | 这些结果由 in-process plugin-manager service 返回，CLI `dsh plugin` 路径不返回；本轮未构造无 HMR profile |
| 3 | **registry（npm）安装/更新**、`plugin_manager` 的 `listVersions/updateBundle/installBundle` 服务路径 | 网络/registry 场景未测；只用本地 dir link 与本地 tarball（`file:`）两种离线形态 |
| 4 | 多 bundle 时 remove+add 导致的 **bundles 顺序变化 → 补丁层优先级变化** | 文档明确「enabling appends the bundle at the end, which can change configuration precedence」，本轮只有 1 个测试 bundle，未实测多 bundle 冲突 |
| 5 | 并发升级（两个 `dsh plugin` 同时跑）、HMR 重组与安装的竞态、大量插件/agent 下的耗时 | 未做压力/并发验证 |
| 6 | DSH 自身升级后插件的迁移（engines 范围、peer、reactor 行为） | 只验单一 dsh 版本 0.2.2-rc.5 |
| 7 | Linux / Windows / 打包成单文件 hub 后的嵌套调用 | 只有 macOS arm64 本机 |

---

## 1. Q1：profile 如何初始化、插件如何安装

### 1.1 初始化

`dsh plugin --profile <name> list`（或任意 `dsh plugin` 子命令）在 profile 不存在时自动初始化：

```console
$ DSH_HOME=$PWD/tmp-dsh-home dsh plugin --profile probe list
dsh: initialized profile probe at …/tmp-dsh-home/profiles/probe
```

生成的 profile 目录（`profiles/probe/`）：

```text
package.json        {"name":"dsh-profile-probe","private":true,"dependencies":{},"dsh":{"profile":{"bundles":["@deepseek-ai/dsh-base"]}}}
cordis.patch.yml    []（注释 + 空数组占位；用户自己的 patch 层，插件行不写这里）
pnpm-workspace.yaml packages: ['.'] / nodeLinker: hoisted / autoInstallPeers: false
.plugin-manager/    安装诊断日志（logs/operation-*/pnpm.log）
```

同时创建 `<DSH_HOME>/agents-home/`。**profile 就是 `$DSH_HOME/profiles/<name>` 下的一个 pnpm 包**，`dsh plugin --profile p <args>` = 在该目录里执行 `pnpm <args>` + 安装后 reconcile bundle 列表（`dsh/src/plugin.ts`、`dsh-plugin-manager/src/operations.ts`）。

### 1.2 安装（Host-only bundle 三件套）

测试 bundle（`bundles/s1-probe-v1`，与 MVP `driver/plugin` 同形态，只是不依赖平台工具）：

```json
// package.json
{ "name": "ag-s1-probe", "version": "0.1.0", "type": "module", "main": "index.js",
  "exports": { ".": "./index.js" },
  "dsh": { "bundle": { "patch": "./cordis.patch.yml" } } }
```

```yaml
# cordis.patch.yml
- insert:
    - id: ag-s1-probe
      name: ag-s1-probe
      config: {}
```

```console
$ DSH_HOME=$PWD/tmp-dsh-home dsh plugin --profile probe add ./bundles/s1-probe-v1
dependencies:
+ ag-s1-probe link:/…/docs/stage2/spike/s1/plugin-form/bundles/s1-probe-v1
Already up to date
Done in 144ms using pnpm v10.34.5
```

安装后事实（`logs/02-add-v1.log`）：

- profile `dependencies.ag-s1-probe = "link:<绝对路径>"`（本地目录 → pnpm 用 `link:`）；
- `dsh.profile.bundles = ["@deepseek-ai/dsh-base","ag-s1-probe"]`（**按添加顺序追加**，名在同包已存在时不重复）；
- `node_modules/ag-s1-probe -> ../../../../bundles/s1-probe-v1`（符号链接）；
- `pnpm-lock.yaml` importer specifier 记录 link 绝对路径、version 记录相对 link；
- tarball 安装则为 `"ag-s1-probe": "file:/…/dist/ag-s1-probe-0.1.0.tgz"`，`node_modules` 下是真实副本（无软链），lock 有 `version: 0.1.0`。

### 1.3 启动验证（无模型、无凭据）

```console
$ DSH_HOME=$PWD/tmp-dsh-home dsh --profile probe        # base-backed headless Host，无端口/无 UI
[ag-s1-probe] active version=0.1.0 pid=13547 dshHome=/…/tmp-dsh-home
```

- 无需 `DEEPSEEK_API_KEY`、不触发任何模型调用即可让插件 active；
- Host 常驻（本 spike 用 `nohup` 后台 + SIGTERM 控制）；SIGTERM 时插件收到 dispose（`[ag-s1-probe] disposed version=…`）；
- `dsh --profile probe --dump-config` 可见 `# == @deepseek-ai/dsh-base` 层与 `hmr` 行（`disabled: !!js '!ctx.get('profileContext'')'`, `config.root: []`）。

---

## 2. Q2：插件包如何带版本号；`add` 已存在的新版本会不会更新

### 2.1 版本号的载体

| 位置 | 是否记录版本 | 说明 |
|---|---|---|
| 插件 `package.json` 的 `version` | ✅ 唯一权威版本 | 必填；bundle 没有单独的 manifest 版本字段 |
| 插件 `package.json` 的 `engines.dsh` | ✅ 兼容范围 | 如 `">=0.2.0 <0.3.0"`；不满足时**安装前**拒绝。缺省时退回检查 `@deepseek-ai/dsh*` peerDependencies |
| profile `package.json` 的 `dependencies` | link 无版本 / file 有路径 / registry 有 range | link 只含路径；file 含 tgz 路径（文件名带版本但不是语义版本字段） |
| profile `dsh.profile.bundles` | ❌ 只有包名 | 顺序 = 层顺序/启用顺序，**不记版本** |
| `pnpm-lock.yaml` | file/registry 有 `version`；link 无 | 权威安装状态之一 |
| `node_modules/<name>/package.json` | ✅（link 时读穿软链） | 最直接读取方式；但 remove 后可能残留（见 0.2 #3） |

### 2.2 `add` 的更新语义（实测）

| 操作 | 退出码 | 磁盘/清单结果 | 运行中 Host |
|---|---|---|---|
| 同 link 路径、包内版本 0.1.0→0.2.0 后再 `add` 同一路径 | 0（`Already up to date`） | profile 清单无任何变化（sha 相同）；`node_modules/…/package.json` 立即读到 0.2.0（link 读穿） | 无变化，仍跑 0.1.0 代码 |
| `add` 同名包但**不同目录**（v2 路径） | 0 | deps link 切到新路径、软链切换、lock 切换；bundles 无重复 | 无变化（仍跑 0.1.0 代码） |
| 已装 tarball v1，`add` tarball v2 | 0 | deps 变 `file:…0.2.0.tgz`，安装副本 version=0.2.0，`list` 显示 0.2.0 | 无变化（仍跑 0.1.0 代码） |
| `remove` 已装包 | 0 | deps 删除、bundles 移出；node_modules 软链可能残留 | 同 pid 内插件 dispose |
| `remove` + `add` 新版 | 0/0 | 最终状态与直接 add 新版相同；bundles 重新追加（**排到列表末尾**） | **同 pid 热替换**：dispose 旧 → apply 新 |

结论：

1. **`add` 本身支持「同名包更新」**（换路径或换 tarball 都会替换安装内容），不需要手工改 profile 清单，也**不需要为了更新包装状态先 remove**；
2. 但**「装上新版本」≠「运行中新版本」**：想让运行中的 Host 生效，必须让 bundles 列表变化（`remove` + `add`，触发 HMR 重组）或者重启 Host；
3. 对 link 形态，如果 hub 采用「稳定路径 + 原地替换内容」，甚至不需要 `add`，但同样必须用 remove+add / 重启来生效；
4. 版本不兼容（`engines.dsh` 不满足）时 `add` 在 pnpm 之前就拒绝（exit 1，`nothing was installed`），profile 不变，需要换兼容版本或显式 `allow-version` 豁免才能装。

---

## 3. Q3：插件版本与 profile bundles 记录的关系 + hub 版本检查做法

### 3.1 关系

- profile 是两层记录：`dependencies`（pnpm 管的包）+ `dsh.profile.bundles`（**有序包名列表**，决定哪些 bundle 作为 patch 层参与 composition）。**没有任何字段记录「已安装版本」**；版本只能从依赖形态推导：
  - link：版本在 link 目标目录的 `package.json`（改目标文件立即反映到 `node_modules` 读取结果，无需任何命令）；
  - file tarball / registry：版本在安装副本 `node_modules/<name>/package.json`，并镜像到 `pnpm-lock.yaml`；
- **bundles 成员 = 启用状态**，不是安装状态：remove 后 deps 和 bundles 同时清掉；安装后自动追加到末尾（顺序影响补丁层优先级）；
- Host 启动只读 profile，不做安装/升级（实测 profile 文件启动前后 hash 完全一致）。

### 3.2 hub 侧「检查版本 → 需要时更新」的可行做法（实测可支撑）

```text
读取 <DSH_HOME>/profiles/<profile>/package.json
  enabled  = bundles.includes(PLUGIN_NAME)
  declared = dependencies?.[PLUGIN_NAME] != null
installedVersion =
  存在 node_modules/<PLUGIN_NAME>/package.json ? 该 package.json.version（link 会读穿到目标目录）
  : null
desiredVersion = hub 侧插件包 package.json.version（或 pinned manifest）

更新判定：
  !declared || !enabled                 → add <既有 artifact 绝对路径>
  installedVersion !== desiredVersion    → 若 Host 在跑：remove + add <新 artifact 绝对路径>；否则 add 后启动
```

补充工具：`dsh plugin --profile <p> list --json` 可解析（link 返回 `version:"link:…"` + `path`，file/registry 返回数字 `version`）。但注意 **remove 后 node_modules 残留会误导**，所以 `bundles`/`dependencies` 成员检查必须参与判定。

`engines.dsh` 是版本门禁：hub 应把「插件版本 ↔ DSH 版本」的兼容矩阵显式管理，**不要自动批准 `allow-version` 豁免**（CLI 会打风险警告并要求 `--accept-risk`；豁免精确到 `package@version` + `dsh version`，写 profile 的 `compatibility.json`，升级 DSH 后不继承）。

---

## 4. Q4：升级要不要重启 Host；对运行中 agent 的影响

### 4.1 是否需要重启：**在 base-backed CLI profile 下不需要**

原因链（文档 + 实测）：

1. `dsh-base` bundle 插入 `hmr` 行：`disabled: !!js "!ctx.get('profileContext')"`、`config.root: []`；
2. `dsh --profile <p>` 启动时 launcher 提供 `profileContext` → HMR 启用（配置/清单变更可热重组，源码 module watching 默认关闭）；
3. CLI `dsh plugin` 在**另一个进程**里写 profile `package.json`；运行中 Host 的 HMR profile watch 看到清单变化；
4. **只有 `dsh.profile.bundles` 有序列表变化才触发重载**（文档：manifest notifications reload only when the ordered `dsh.profile.bundles` list changes）→ 单一 `add`（bundles 不变）不会重载；`remove`/`add` 会；
5. 实测 remove 后 Host 内插件 dispose、add 后新版本 apply，**进程 pid 全程不变**（link 与 tarball 两种形态都成立）。

因此 hub 的升级路径可以是：**先 remove 再 add**（Host 运行中）→ 同进程热替换；若 Host 未运行则直接 add/remove+add 后启动。冷重启（SIGTERM→启动）也验证可用，可作为 HMR 失败时的兜底。

### 4.2 对已运行 agent 的影响：**升级会打断插件持有的 agent**

实测（probe 插件在 apply 里创建一个 idle agent，然后热替换插件）：

```text
v1 apply → get-before found=false → 重试第 2 次 create 成功 status=idle
remove  → v1 cleanup（不主动 dispose agent）
v2 apply → get-before found=false            ← live agent 已不在 registry
        → create 报 session "s1-agent-probe" already exists   ← 持久化 session 还在
v3 apply → resume({resumeSessionId}) 成功 status=idle        ← 可恢复
Host pid 全程 19319 未变
```

机制（`@deepseek-ai/dsh-agent/src/index.ts` 注释）：`create/resume` 返回的 `AgentHandle` 是「owner 才能销毁」的能力，handle 绑定创建者（插件 ctx）的 fiber；插件 unload 时其 agent 被注销/拆除。MVP driver 插件又在 dispose 里**显式 `handle.dispose()`**（`mvp/driver/plugin/index.js:1871-1912`，`handle.dispose()` 会停 loop、注销、移除 session、展开 scope）。

所以：

- 热升级**不需要重启 Host 进程**，但对 agent 而言等价于一次插件重启：**在飞回合会被中断**，hub socket/ready 状态需要插件重新建立；
- 恢复手段：持久化 session 还在，插件 apply 时带 `AG_SESSION_ID` 走 `ctx.agents.resume({ resumeSessionId })`（MVP driver 已支持该分支；本 spike 用 probe 验证了 resume 能成功）；
- 建议 hub 在升级前 **drain**（等 agent idle 或超时后强制），升级后按 session resume 并把「可能丢失的 tool 结果」交给平台状态核对（MVP 插件已有 `failPendingTools('HUB_DISPOSED', …)` 语义可参考）；
- 若某类插件不支持 resume，或 HMR 报 `restart-required`（超出本 spike 验证范围），则退回「停 Host → 升级 → 起 Host → resume」的冷路径。

---

## 5. Q5：结论、推荐 hub 流程、风险

### 5.1 结论

**DSH 插件可以「独立版本化 + hub 自动安装/更新」。**

- 独立版本化：bundle = npm 包，semver `version` + `engines.dsh`；`dsh plugin --profile p add <dir|tgz>` 幂等安装，profile 记录依赖与有序 bundles；
- 自动安装：hub 首次启动可直接 `add`（先 `list` 初始化）；
- 自动更新：`add` 会更新包内容但**不热生效**；在运行中的 Host 上必须 `remove` + `add`（触发 HMR 同 pid 热替换）或重启 Host；
- 版本检查：profile 不记版本，hub 必须读 `node_modules/<name>/package.json.version`（link 读穿）+ 校验 `dependencies`/`bundles` 成员；
- 兼容门禁：`engines.dsh` 安装前拒绝不兼容版本；豁免必须人工 `--accept-risk`，不适合自动更新；
- 隔离可做到：独立 `DSH_HOME` + profile 即可，`~/.dsh` 全程未变。

### 5.2 推荐 hub 侧流程（伪代码）

```text
准备：插件按版本发不可变 artifact（绝对路径目录或 .tgz），携带 semver + engines.dsh
      hub 保存 desiredVersion 与 artifact 路径；升级串行化（profile 写锁 + 单并发）

ensure(profile, hostRunning):
  1) 读 profile/package.json：declared/enabled
     installedVersion = node_modules/<name>/package.json?.version
  2) 若 !declared || !enabled:
       dsh plugin --profile <p> add <ABS_ARTIFACT>        # 绝对路径，勿用裸相对路径
  3) 否则若 installedVersion !== desiredVersion:
       若 hostRunning: dsh plugin --profile <p> remove <name>
                      dsh plugin --profile <p> add <ABS_ARTIFACT>
       否则:         dsh plugin --profile <p> add <ABS_ARTIFACT>   # 或 remove+add
  4) 校验：
       - profile bundles 中 name 恰好一次、dependencies 指向期望 artifact
       - Host pid 未变（热路径）/ Host 起来（冷路径）
       - 插件自报版本落点（ready marker / plugin log 里 version=desiredVersion）
       - 失败：remove 新版 → add 旧版回滚；HMR 加载失败则重启 Host 兜底
  5) agent 恢复：升级前 drain；升级后按 sessionId 批量 resume，核对平台在飞操作
```

关键实现点：

- **路径必须绝对**（或者 `./` 开头）；`bundles/x` 会被 pnpm 当 GitHub 简写；
- 不要用「node_modules/package.json 存在」判断已装，必须先看 `dependencies` + `bundles` 成员（remove 后软链会残留）；
- 不要只信 `add` 的 exit code（同路径重复 add 是 0 + `Already up to date`），升级后要校验版本；
- 升级前记录当前 pid + 当前版本；升级后验证 **pid 不变且插件版本 marker 更新** 才算热升级成功；
- 兼容矩阵（插件 × DSH 版本）放 hub 侧预检；`engines.dsh` 不满足时**不要**自动 `allow-version`。

### 5.3 风险

| 风险 | 影响 | 缓解 |
|---|---|---|
| profile 不记录插件版本 | 只看 bundles 会误判「已装=最新」 | 每轮启动读 `node_modules/<name>/package.json` 版本 + 校验成员 |
| 同路径重复 `add` 是静默 no-op（exit 0） | 误以为已升级 | 升级后校验版本/pid/插件 marker |
| 裸相对路径被当 GitHub 简写 | 安装直接失败（exit 1，ssh 报错） | 统一绝对路径 |
| `remove` 后 node_modules 软链残留 | 版本探测误报「已安装」 | `dependencies`+`bundles` 双条件判定 |
| remove 与 add 之间插件缺失 | 窗口期 Host 无插件、agent/socket 不可用；add 失败则一直缺 | 快速串行执行 + 失败自动回滚旧 artifact；窗口内不做 agent 操作 |
| 热升级会注销/park 插件持有的 live agent | 在飞回合中断，tool 结果可能丢失 | 升级前 drain；升级后 `resume`；平台侧核对未知操作 |
| remove+add 把 bundle 追加到末尾 | 多 bundle 时补丁层优先级变化（文档确认） | 尽量单插件 bundle；多 bundle 时校验顺序或统一重排 |
| HMR 关闭（headless/SDK/ACP）或 HMR 加载失败 | 不能热生效，需重启；`restart-required` 语义未在本轮实测 | hub 检测 HMR 是否可用；失败/不支持时走「停→升级→起→resume」 |
| `engines.dsh` 不满足 | 安装被拒（exit 1），不能自动升级到该版本 | hub 侧兼容矩阵 + 只升级兼容版本；豁免人工审批 |
| 依赖 pnpm / 网络 / registry | 安装耗时、可能失败（本 spike 用本地 dir/tgz，无网络） | 本地 artifact 优先；超时 + 重试 + 回滚；串行化 |
| 并发 `dsh plugin` 操作 | profile 锁竞争、清单/HMR 竞态未压测 | hub 侧串行安装队列；避免与用户手动 plugin 操作并发 |

---

## 6. 复跑与证据索引

### 6.1 复跑（全部隔离在 `tmp-dsh-home`，可先 `rm -rf tmp-dsh-home` 重建）

```bash
cd docs/stage2/spike/s1/plugin-form
export DSH_HOME=$PWD/tmp-dsh-home            # 全程只用这个
rm -rf "$DSH_HOME" && mkdir -p "$DSH_HOME"
dsh plugin --profile probe list                                   # 01 初始化
dsh plugin --profile probe add ./bundles/s1-probe-v1              # 02 安装 v1（相对路径必须 ./）
S1_PROBE_LOG=$PWD/logs/probe-events.jsonl dsh --profile probe     # 03 启动并验证 active
# 另有：同路径重 add(04) / 换路径 add(05) / remove(06) / add v2 热替换(07) / 冷重启(08)
#      tarball 安装(09-13) / engines 不兼容拒绝(14) / 豁免(15) / 失败回滚(16-17)
#      profile 启动不变性(18-20) / remove 残留(21-22) / probe3 豁免启动(23)
#      agent 生命周期(24-25 + logs/agent-events.jsonl)
```

- `dist/*.tgz` 由 `(cd bundles/s1-probe-v1 && pnpm pack --pack-destination ../../dist)` 生成；`bundles/` 内 v1/v2/v3 是**未改动**的源码版本（实验中的原地升级只在 `run` 过程中对副本做过，已恢复 v1=0.1.0）。
- `tmp-dsh-home/` 为一次性运行目录，不属于交付物，可随时删除重建。

### 6.2 证据文件索引

| 主题 | 文件 |
|---|---|
| profile 初始化 / 安装 v1 | `logs/01-init.log`、`logs/02-add-v1.log` |
| 启动 + 插件 active | `logs/03-host-v1.log`、`logs/probe-events.jsonl` |
| 同路径重 add / 换路径 add | `logs/04-readd-same-path.log`、`logs/05-add-other-path.log` |
| remove / 热升级 / HMR | `logs/06-remove.log`、`logs/07-add-v2-hot.log`、`logs/22-readd.log` |
| 冷重启 | `logs/08-host-v1-restart.log`、`logs/19-host-v2-cold.log` |
| tarball 安装/覆盖/热升级 | `logs/09-tarball-v1.log`、`logs/11-tarball-v2-over.log`、`logs/12-tarball-remove.log`、`logs/13-tarball-readd-v2.log` |
| engines 不兼容 / 豁免 | `logs/14-incompatible-refused.log`、`logs/15-exemption-add.log`、`logs/23-host-probe3-exempt.log` |
| 失败 drill / 回滚 | `logs/16-failure-drill.log`、`logs/17-rollback.log` |
| profile 启动不变性 | `logs/18-profile1-before-boot.sha` vs `logs/20-profile1-after-boot.sha` |
| remove 后残留 | `logs/21-remove-inspect.log` |
| agent 生命周期 / 热替换影响 | `logs/24-host-probe4.log`、`logs/25-agent-hot-swap.log`、`logs/agent-events.jsonl` |
| 用户 `~/.dsh` 隔离 | `logs/user-dsh-baseline.txt`、`logs/user-dsh-final.txt`、`logs/user-dsh-diff.txt` |

### 6.3 用户环境隔离声明

- 全部 `dsh` 调用均显式 `DSH_HOME=docs/stage2/spike/s1/plugin-form/tmp-dsh-home`；
- 未启动/未登录任何真实模型回合，未使用 `~/.dsh/.credentials.yaml`，未向用户 Host（`dsh web`）注入任何东西；
- `~/.dsh` 关键文件 sha256/mtime、`sessions/` 列表、文件总数（2266）与基线完全一致；
- 所有写入仅落在 `docs/stage2/spike/s1/plugin-form/{tmp-dsh-home,logs,dist,work-agent,bundles}`。
