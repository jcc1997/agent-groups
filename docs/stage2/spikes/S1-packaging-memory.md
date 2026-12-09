# S1：hub 运行时 / 单二进制 / 运行内存对比（ADR-0001 证据）

- 日期：2026-12-04
- 状态：完成；**数据供 boss 决策，不代替决策**
- 决策结果：2026-12-07 boss 已定 **Go**（生效条件：S2 真机跑通 adapter 链路），见 ADR-0001
- 对应：`docs/stage2/decisions/ADR-0001-hub-runtime.md`
- 契约：`docs/stage2/spike/s1/CONTRACT.md`（Node / Go 两边行为一致的最小 hub）
- 原始数据：`docs/stage2/spike/s1/artifacts/bench-results.json`

## 一、结论速览（实测数据）

| 指标 | Node 24（SEA） | Go 1.27 | 差值 |
|---|---:|---:|---:|
| 单二进制 macOS arm64 | 116 MB | 9.9 MB | Node ≈ 12× |
| 单二进制 Linux amd64 | 118 MB | 10.4 MB | Node ≈ 11× |
| 空闲 RSS | 42.2 MB | 13.6 MB | Node 高 28.6 MB |
| 3 agents RSS | 46.5 MB | 14.4 MB | Node 高 32.1 MB |
| 10 SSE RSS | 48.9 MB | 12.8 MB | Node 高 36.1 MB |
| 1000 条消息后 RSS | 59.3 MB | 20.5 MB | Node 高 38.8 MB |
| 混合峰值 RSS | 62.3 MB | 21.1 MB | Node 高 41.2 MB |
| 启动 spawn→READY | 36–59 ms（冷启动 182 ms） | 10–24 ms | Go 快 |
| 空闲 CPU | 0% | 0% | 持平 |
| macOS 签名 | ad-hoc 可运行；Developer ID/公证未验（无账号） | 同左 | 持平 |

一轮完整数据（同一台机器、同一批场景，`ps -o rss=`，hub 进程 only）：

| hub | scenario | hub RSS MB | peak MB | stub 合计 MB | startup ms | binary MB |
|---|---|---:|---:|---:|---:|---:|
| node | idle | 42.2 | - | 0 | 182 | 116 |
| node | 1-agent | 45.4 | - | 63.7 | 46 | 116 |
| node | 3-agents | 46.5 | - | 165.0 | 40 | 116 |
| node | 10-sse | 48.9 | - | 0 | 36 | 116 |
| node | 1000-messages | 59.3 | - | 0 | 49 | 116 |
| node | peak(3a+10sse+1000msg) | 62.3 | 62.3 | 164.2 | 36 | 116 |
| go | idle | 13.6 | - | 0 | 24 | 9.9 |
| go | 1-agent | 13.2 | - | 63.8 | 17 | 9.9 |
| go | 3-agents | 14.4 | - | 191.5 | 17 | 9.9 |
| go | 10-sse | 12.8 | - | 0 | 11 | 9.9 |
| go | 1000-messages | 20.5 | - | 0 | 19 | 9.9 |
| go | peak(3a+10sse+1000msg) | 19.5 | 21.1 | 162.9 | 10 | 9.9 |

> `stub 合计` 是 bench 拉起的 Node stub agent（~64MB/个，模拟 DSH Host 子进程）的内存，两边相同，未计入 hub RSS。

## 二、方法与环境

- 机器：macOS arm64（M4 Pro / 24GB）。
- 运行时：官方 Node v24.22.3（SEA 构建）；Go 1.27.1（CGO_ENABLED=0，`modernc.org/sqlite`）；Docker（node:24-bookworm-slim、debian:bookworm-slim）。
- 最小 hub 契约：HTTP（health / messages GET+POST / SSE / 嵌入静态资源）+ SQLite WAL + unix socket JSONL + SIGTERM 优雅退出（详见 `CONTRACT.md`）。
- 内存口径：`ps -o rss= -p <pid>`，KB → MB；每个场景重启一个全新 hub + 全新 data-dir；SSE/stub 在 hub 外部。
- 场景：idle / 1 agent / 3 agents / 10 SSE / 1000 条消息 / 混合峰值（每 100ms 采样取最大）。
- 复现：`cd docs/stage2/spike/s1 && node bench/bench.mjs --hubs=node,go`。

## 三、单二进制验证

### Node SEA

- 必须用**官方 Node 构建**：PATH 上的 `node` 是 DSH 桌面壳内置运行时，`--experimental-sea-config` 静默不产出 blob；官方 v24.22.3 正常。
- macOS 步骤：`node --experimental-sea-config` → `codesign --remove-signature` → `postject`（必须带 `--macho-segment-name NODE_SEA`，否则段错误）→ `codesign --sign -`。
- 已验证：`node:sqlite`（WAL 文件生成）、HTTP/SSE、unix socket、嵌入 assets、SIGTERM 优雅退出；从 `/tmp` 运行不依赖外部文件。
- Linux amd64：在 `node:24-bookworm-slim` 容器内构建产物，容器内运行验证 health / messages / 静态页通过（产物 118MB）。
- 冷启动 182ms（首次 exec），warm 36–59ms；空闲 RSS 42.2MB。

### Go

- `CGO_ENABLED=0` 静态编译，`go:embed` 嵌入静态资源；一次交叉编译出 darwin/arm64 + linux/amd64；Linux 产物 `statically linked`，Docker 内运行验证通过。
- 启动 median 20.8ms（10 次 fresh data-dir，min 17.6 / max 24.8）；空闲 RSS 13.4–13.7MB；SIGTERM 10/10 退出码 0。
- 与 Node 行为一致性抽查：15 个 HTTP 用例（status / content-type / body，ts 归一化）+ SSE 首两帧逐字节一致。
- 已知坑：`modernc.org/sqlite` 的 VSZ 可达数百 GB（RSS 正常，别用 VSZ 判断）；SSE 慢客户端缓冲满会丢帧（本次场景未触发）；SQLite 单连接（对齐 `node:sqlite` 语义）。

### 前端嵌入

两种方案都把 web dist 嵌入二进制（Node SEA assets / Go `go:embed`），从 `/tmp` 运行、无外部 assets 目录时 `/` 和 `/assets/app.js` 正常返回。升级时前端与 hub 原子一致。

## 四、DSH 插件形态（可独立版本化 / 自动更新）

证据：`docs/stage2/spike/s1/plugin-form/NOTES.md`（全部在隔离 DSH_HOME 内，`~/.dsh` 未动）。

1. **可独立版本化**：bundle 本质是 npm 包，版本来自 `package.json.version`（可加 `engines.dsh`）。profile 只记录依赖 spec + bundles 顺序，**不记录实际版本**；hub 必须额外读 `node_modules/<name>/package.json` 校验版本。
2. **更新机制**：同路径重复 `add` 是幂等 no-op（exit 0 "Already up to date"）；换新路径/tarball 会替换内容，但**运行中 Host 不换代码**；运行中生效需 `remove` + `add`（触发 HMR 同 pid 热替换，实测 pid 不变）或重启 Host。
3. **推荐 hub 流程**：绝对路径、不可变 artifact（每版本独立目录/tgz）→ 启动/周期检查（bundles 成员 + node_modules 版本 vs 期望）→ 缺失则 add、版本不符则 remove+add → 校验 pid 不变 + 插件自报版本 → 失败回滚旧 artifact（HMR 失败则重启兜底）。
4. **升级影响**：升级本身不需要重启 Host；但插件 unload 会注销其创建的 live agent（`ctx.agents.resume()` 可恢复），在飞回合会断 → 升级前 drain、升级后 resume。
5. **风险**：profile 无版本字段；add 静默 no-op；remove 窗口期无插件；remove+add 后 bundle 追加到末尾（多 bundle 时补丁层优先级变化）；`engines` 不兼容需人工 `allow-version`（不适合自动批准）；依赖 pnpm/网络。
6. **未验证**：真实模型回合中断表现、HMR 关闭/restart-required 路径、registry 更新、并发压测。

**结论**：DSH 插件不能移出 Host（steer 只能插件内调用），但可以**薄化 + 独立版本化 + 由 hub 自动安装/更新**。这个形态与 Node/Go 选择无关；两种 hub 都要实现同一套插件版本检查/更新流程。

## 五、对 ADR-0001 的输入（事实，不是决策）

- 两边都能产出单二进制并在 macOS + Linux 运行；Node 产物约为 Go 的 11–12 倍（116MB vs 9.9MB）。
- 运行内存：Node hub 比 Go hub 高约 **28.6MB（空闲）～41.2MB（混合峰值）**；内存随消息量增长，Go 更平缓。
- 把 hub 放回系统总账：每个 agent 是独立的 DSH Host 进程（Node，本机 stub 实测约 64MB/个，真实 DSH 可能更高）。hub 的内存差 ≈ 0.4–0.6 个 agent 进程；agent 越多，hub 差值占比越小。
- Node 侧的额外成本：必须用官方 Node、注入后重签名、每个平台单独构建；Go 侧的成本：产品代码重写、双语言（hub Go + 插件 JS）、Go 资产生成为零。
- **决策权在 boss**：按 ADR-0001 的比较优先级（运行内存 > 单二进制可行性 > 升级/插件形态 > 体积/启动 > 签名成本）拍板。本次不预设结论。

## 六、范围说明 / 未覆盖

- S1 只测 hub 进程本身；真实 DSH 拉起/恢复/steer/审批属于 adapter 链路，放 S2。
- 未做 Developer ID 签名/公证（无账号），发布前补；未验证升级替换与回滚（S3）。
- 最小 hub 不是产品：SQLite 驱动不同（内置 vs modernc）、SSE 慢客户端策略不同；这些差异已记录，不改变内存/打包结论的量级。
- 未验证数天级稳定性、真实多 agent 长跑。

## 七、复现

```bash
cd docs/stage2/spike/s1
# Node SEA（macOS）
bash node-hub/build-sea.sh darwin
# Node SEA（Linux amd64，容器构建）
bash node-hub/build-sea.sh linux
# Go 双平台
bash go-hub/build.sh
# 内存/启动/体积对比
node bench/bench.mjs --hubs=node,go
# 插件形态验证
cat plugin-form/NOTES.md
```

## 八、文件

- 契约：`docs/stage2/spike/s1/CONTRACT.md`
- Node hub：`docs/stage2/spike/s1/node-hub/`（`hub.js`、`build-sea.sh`）
- Go hub：`docs/stage2/spike/s1/go-hub/`（`main.go`、`build.sh`、`smoke.sh`、`NOTES.md`）
- 基准：`docs/stage2/spike/s1/bench/bench.mjs`、`docs/stage2/spike/s1/artifacts/bench-results.json`
- 插件形态：`docs/stage2/spike/s1/plugin-form/NOTES.md`
- 产物（gitignore）：`docs/stage2/spike/s1/artifacts/hub-*`
