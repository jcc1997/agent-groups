# OpenCode 常驻接入 spike 脚本（不参与构建）

配套文档：[`docs/stage5/opencode-persistent-spike.md`](../../../docs/stage5/opencode-persistent-spike.md)。

| 脚本 | 作用 | 模型调用 |
|---|---|---|
| `two_turn_probe.py` | 起隔离的 `opencode serve --stdio --port 0`，经 v2 HTTP API + SSE 跑 2 个短 turn，验证同进程/同 session、instructions marker、流式事件、usage、stdin 关闭自退 | 2 个极短免费/Go-free turn |
| `acp_handshake.py` | `opencode acp` 的 stdio JSON-RPC `initialize` 握手与能力打印 | 0 |

用法（默认 scratch `/tmp/ag-opencode-persistent-spike`）：

```bash
python3 test/spike/opencode-persistent/two_turn_probe.py
python3 test/spike/opencode-persistent/acp_handshake.py
# 可选：SPIKE_MODEL=opencode-go/hy4-flash SPIKE_BASE=/tmp/ag-opencode-persistent-spike
```

凭据处理：`two_turn_probe.py` 只读 `~/.local/share/opencode/opencode.db` 的 active `opencode-go` credential（或 `auth.json` 兜底），**仅通过子进程 env `OPENCODE_API_KEY` 注入**，不打印、不写文件；若找不到凭据会提示并照常执行（此时 `opencode-go/*` 会返回 `provider.auth`）。测试完成后 server 由 stdin 关闭退出，脚本会清理子进程组。

实测时间：2026-12-17，opencode v2.6.0，结果见文档 §2。
