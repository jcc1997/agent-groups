# 验收记录扩展 ↔ 本地助手接口契约（v1）

Base URL: `http://127.0.0.1:4178`

既有接口 `/health`、`/api/issues`、`/export.md`、`/shots/<file>` 和既有网页工具数据（`data/`）**保持不变**。本契约新增 `/api/reports` 与新的落盘目录。

## POST /api/reports

Request: `Content-Type: application/json`，上限 200MB。

```jsonc
{
  "kind": "snapshot" | "recording",
  "priority": "P0" | "P1" | "P2",          // 缺省/非法时按 P1
  "createdAt": "2026-12-26T08:50:00.000Z", // 缺省用服务端当前时间
  "url": "https://43-153-79-19.sslip.io:9000/...",
  "title": "页面标题",
  "text": "用户输入的文字",                 // snapshot 必填或至少截图/dom；recording 可空
  "pageState": {
    "viewport": { "width": 1440, "height": 900 },
    "scroll": { "x": 0, "y": 420 },
    "devicePixelRatio": 1,
    "userAgent": "...",
    "selectionText": "用户划选的文字（可选）",
    "visibleText": "可见文字（限长，可选）",
    "env": "walk" | "done" | "other"       // 可选，服务端不依赖
  },
  "selectedElement": {                     // 可选；结构由扩展提供，服务端原样保存
    "selector": "...", "tag": "...", "text": "...", "outerHTML": "...",
    "rect": { "x": 0, "y": 0, "width": 100, "height": 30 },
    "styles": { "...": "..." }, "ancestors": ["..."], "attributes": { "...": "..." }
  },
  "domHtml": "<!doctype html>...",         // snapshot 整页 DOM 快照
  "screenshots": {                         // data URL: data:image/png;base64,...
    "viewport": "data:image/png;base64,...",
    "element": "data:image/png;base64,..." // 可选
  },

  // recording 额外字段：
  "durationMs": 12345,
  "entries": [
    {
      "index": 1,                          // 1-based
      "timeMs": 1500,                      // 距录制开始偏移
      "priority": "P0" | "P1" | "P2",
      "url": "...",
      "title": "...",
      "text": "...",
      "pageState": { /* 同上 */ },
      "selectedElement": { /* 可选 */ },
      "domHtml": "<!doctype html>...",
      "screenshots": { "viewport": "...", "element": "..." }
    }
  ],
  "events": [
    // 以下为建议结构；服务端原样保存/可视化，不要求固定 schema 外字段
    { "timeMs": 123, "type": "click", "selector": "...", "text": "...", "x": 10, "y": 20 },
    { "timeMs": 200, "type": "input", "selector": "...", "value": "..." },
    { "timeMs": 300, "type": "scroll", "x": 0, "y": 420 },
    { "timeMs": 400, "type": "url", "url": "https://..." },
    { "timeMs": 500, "type": "mutation", "count": 2, "targets": ["..."] }
  ]
}
```

服务端校验：
- `kind` 只接受 `snapshot` / `recording`。
- `snapshot`：`text`、`screenshots.viewport`、`domHtml` 至少有一项非空。
- `recording`：`entries` 必须是数组且至少 1 条（条目至少包含 `text` / `screenshots.viewport` / `domHtml` 之一；扩展通常总会带截图+DOM）。`events` 必须是数组（可为空）。
- 截图 data URL 支持 `png|jpeg|jpg|webp|gif`；单张解码后上限 20MB；超大/非法返回 400（或 413），不要写半截文件。
- 编号 `001`、`002`… 从既有 `reports/*.json` 最大值 +1，三位补零；不重排、不复用已删除编号。
- 所有输出路径固定在自己的目录内，拒绝路径穿越；先写临时文件/或收集校验完再写，出错清理。

## POST success response

```json
{
  "ok": true,
  "id": "001",
  "num": 1,
  "files": {
    "txt": "reports/001.txt",
    "json": "reports/001.json"
  }
}
```

错误：HTTP 400/413/500 + `{ "ok": false, "error": "..." }`。

## 输出文件（默认根目录 = 仓库内忽略目录 `.dev/acceptance-feedback/`，可用 env `FEEDBACK_OUT_DIR` 覆盖）

```
.dev/acceptance-feedback/
  reports/
    001.txt
    001.json
  shots/
    001.png                 // snapshot 视口截图
    001-element.png         // snapshot 选中元素裁剪（如有）
    001-001.png             // recording 第 1 条视口截图
    001-001-element.png     // 第 1 条选中元素裁剪（如有）
    001-002.png ...
  snapshots/
    001.html                // snapshot DOM 快照
    001-001.html            // recording 第 1 条 DOM 快照
    001-002.html ...
  findings.md               // 所有 reports 的总索引（每次保存重写）
```

`reports/001.json`：结构化记录，**不包含** base64 内联图片和 domHtml 原文，改为文件相对路径：
- 顶层保留 `id,num,kind,priority,createdAt,url,title,text,pageState,selectedElement,files{txt,json,dom,screenshots[]}`；
- recording 额外 `durationMs,entries[],events[]`；每个 entry 包含元数据 + `files{dom,screenshots[]}`；
- events 原样保存。

`reports/001.txt`：给人和 Leader 看的可读版：
- 头部：`# 验收问题 001`、类型、优先级、时间、URL、标题；
- snapshot：输入文字、选中文字、选中元素（selector / text / 简短 html）、截图路径、DOM 快照路径、页面状态（viewport/scroll 等）；
- recording：录制时长、条目数；逐条快照（时间偏移、优先级、URL、文字、选中元素、截图/DOM 路径）；页面操作时间线（每条 `[+123ms] type ...`）；
- 不把整页 HTML 塞进 txt。
- `snapshots/*.html` 只是备查侧文件；定位问题时优先看截图、选中元素、选择器、文字和 events，不要整页读取/倾倒 DOM。

`findings.md`：标题、更新时间、共几条；每条一行/一小段（编号、时间、类型、优先级、URL、文字摘要）。

## 本地测试

- 不要占用正在跑的 4178 端口；测试用 `PORT=4179 FEEDBACK_OUT_DIR=/tmp/<temp> node server.mjs` 起临时实例。
- 用 curl/Node 真实 POST snapshot + recording（带小 PNG data URL）验证：txt/json/html/png 文件落盘、findings.md 更新、编号递增、校验失败不落盘、既有 `/api/issues` 仍正常（可在临时实例或旧数据隔离目录测试）。
