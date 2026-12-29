# 验收记录 Chrome 扩展（MV3）

配合 `scripts/acceptance-feedback/server.mjs` 本地助手使用：在验收预览页面里一键截图、选元素、写说明，或录一段带页面操作时间线的多步快照。

## 加载扩展

1. 打开 Chrome：`chrome://extensions`
2. 打开右上角「开发者模式」
3. 点「加载已解压的扩展程序」
4. 选择目录：`scripts/acceptance-feedback/extension/`
5. 建议把扩展固定到工具栏，方便点击图标兜底打开快照面板

## 权限说明

- `host_permissions: ["<all_urls>"]`：页面内快捷键触发 `chrome.tabs.captureVisibleTab`（未点工具栏图标时 Chrome 也要求全站主机权限），以及工具栏点击兜底注入 content script。内部验收工具使用。
- `activeTab` / `scripting`：工具栏图标点击时向当前标签页发消息；页面尚未注入 content script 时补注入。
- `storage`：仅用于可选的本地助手地址覆盖（默认固定 `http://127.0.0.1:4178`，一般不用改）。
- 自动注入的 content script 只匹配预览站点 `https://43-153-79-19.sslip.io/*` 和本地测试地址 `http://127.0.0.1/*`、`http://localhost/*`。

## 快捷键

- 先按 `Command + B`，1 秒内再按 `P`：打开**快照**底部浮窗。
- 先按 `Command + B`，1 秒内再按 `V`：打开**录制**底部浮窗并立即开始录制页面操作。
- 按住或松开 Command 再按第二下都可以；大小写都识别；输入法组合中不会触发。
- 点击扩展工具栏图标：在当前标签页打开/聚焦快照面板（兜底）。
- 浮窗内：
  - `Enter` 或 `Command/Ctrl + Enter`：快照模式发送；录制模式 `Add` 一条快照
  - `Shift + Enter`：换行
  - `Esc`：取消选元素；没有在选元素时关闭面板（录制有内容会先确认放弃）

## 快照模式（`⌘B P` / 工具栏图标）

1. 打开浮窗，默认优先级 `P1`，可按需切 `P0` / `P1` / `P2`。
2. 可选：点「选元素」→ 鼠标悬停页面元素（高亮框 + 标签）→ 点击选中。选中后可点「清除」。
3. 在文本框写问题描述（也可只选元素或直接发送）。
4. 按 `Enter` 或点「发送」。
5. 扩展自动隐藏浮窗/高亮后截当前视口 PNG，并按选中元素位置裁剪元素截图；保留下有选中文字时一并带上。保存成功顶部 toast `已保存 #001` 并关闭。

## 录制模式（`⌘B V`）

1. 打开即开始录制页面操作（`click` / `input` / `change` / `scroll` / `url` / `mutation`），浮窗标题显示条数和计时。
2. 操作页面；需要留证据时展开说明，可选「选元素」，按 `Enter` / 点 `Add` 增加一条快照（带视口截图、元素裁剪、DOM 快照和页面状态）。Add 后清空文字/选中元素，录制继续。
3. 可连续 Add 多条快照。浮窗里的点击、输入、悬停不会进入 `events`；选元素操作本身也不算页面事件。
4. 点右上角「发送」（显示当前条数）打包保存。若输入框还有未 Add 的文字或已选元素，会先自动作为最后一条 Add；没有任何可发送内容时会提示「先 Add 至少一条快照再发送」。
5. 保存失败（助手未连接/校验失败等）会保留所有已 Add 条目、事件、文字和选中元素，可修正后重试。成功 toast `已保存 #001`，清空录制并关闭。

说明：
- SPA 路由切换（pushState / hash / 同文档跳转）保持同一次录制。
- 整页刷新/同源跳转会通过 `sessionStorage`（扩展专属 key）尽量保存录制状态并在新页面恢复浮窗继续录制；如果快照内容过大超过浏览器 `sessionStorage` 配额，则该次录制不做刷新恢复（见限制）。
- 关闭有未发送内容的录制浮窗会 `confirm` 确认放弃并清空。

## 输出位置

本地助手默认监听 `http://127.0.0.1:4178`，把记录写到 `.dev/acceptance-feedback/`（可用 `FEEDBACK_OUT_DIR` 覆盖）：

- `reports/NNN.txt`：给人看的可读版
- `reports/NNN.json`：结构化元数据与相对文件路径（不含 base64 图片和 DOM 正文）
- `shots/NNN.png`、`shots/NNN-element.png`、`shots/NNN-001.png` ...：截图与元素裁剪
- `snapshots/NNN.html`、`snapshots/NNN-001.html` ...：DOM 快照备查
- `findings.md`：总索引

## 启动本地助手

```bash
node scripts/acceptance-feedback/server.mjs
```

未启动或连接失败时，面板/浮窗会显示错误并保留当前内容，启动助手后直接重试即可。

## 采集范围与限制

- 不采集 cookie、localStorage、网络请求；密码输入值统一记为 `••••`（元素信息中的密码 `value` 也打码）。
- 视口截图由 `chrome.tabs.captureVisibleTab` 获取；隐藏浮窗/高亮后等待两帧 + 约 50ms 再截图，后台会做约 2 次/秒节流并在触发频率限制时短暂重试。
- 元素截图是从视口截图中按元素 rect 和截图缩放裁剪，只包含元素在视口内的可见部分；元素小于 1px、不在视口内或解码失败时跳过 `screenshots.element`。
- DOM 快照 `<!doctype html>` + `documentElement.outerHTML`，上限约 800,000 字符（超长截断并附注释标记）；选中元素的 `outerHTML` 上限 20,000 字符；`visibleText` 限 20,000 字符；输入事件值限 500 字符；`events` 上限 5000 条。
- 输入事件按元素约 400ms 合并，scroll 约 200ms 节流，mutation 约 300ms 合并（最多 5 个 target selector）。
- 大 payload（JSON 超过约 6MB）：content script 按约 2MB 分片通过后台转发组装后 POST，避免单条扩展消息上限；普通大小直接由后台 `fetch` POST 到 `/api/reports`。
- 刷新恢复使用 `sessionStorage`，受浏览器配额限制（常见 5MB 左右）：如果录制里包含多张大截图/大 DOM，会打印警告并放弃该次录制的刷新恢复，但当前页面内录制和发送不受影响。跨源跳转不保留（sessionStorage 按源隔离）。
- 截图前会短暂隐藏浮窗（约 100ms~1s，取决于截图节流）；期间不可操作浮窗。
- 调试备用：如果本地助手临时跑在其他端口，可在扩展 Service Worker 控制台执行 `chrome.storage.local.set({ helperBaseUrl: 'http://127.0.0.1:4179' })`，恢复默认则 `chrome.storage.local.remove('helperBaseUrl')`。正常使用保持默认 `http://127.0.0.1:4178`。
