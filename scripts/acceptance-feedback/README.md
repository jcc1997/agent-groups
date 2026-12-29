# 验收反馈助手（infra）

验收预览时用的本地反馈记录工具：Chrome 扩展在页面上截图、选元素、写说明或录制操作，`server.mjs` 在本机收集并落盘，供 Leader / Boss 回看。属于本仓库 Infra 工具，不是 Hub 产品功能。

## 启动

```bash
node scripts/acceptance-feedback/server.mjs
# 或指定输出目录 / 端口
FEEDBACK_OUT_DIR=.dev/acceptance-feedback PORT=4178 node scripts/acceptance-feedback/server.mjs
```

默认监听 `127.0.0.1:4178`，输出到仓库根目录 `.dev/acceptance-feedback/`（本地忽略目录，不提交）。数据格式见 [CONTRACT.md](CONTRACT.md)，Chrome 扩展加载与快捷键见 [EXTENSION-README.md](EXTENSION-README.md)。

## 目录

- `server.mjs`：本地 HTTP 助手（静态页 + `/api/issues` + `/api/reports`）
- `index.html`：浏览器查看页
- `extension/`：Chrome MV3 扩展（`chrome://extensions` → 开发者模式 → 加载已解压 → 选本目录）
- `CONTRACT.md`：`/api/reports` 接口与落盘格式契约
- `EXTENSION-README.md`：扩展使用说明
