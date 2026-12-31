# 知识/验收文档的图片证据

知识库与验收文档（项目知识、agent 私有知识、共享知识）里的截图证据用 **Hub 图片池** 托管：上传得到 `/api/v1/images/<id>`，在 Markdown 里用标准图片语法引用，文档页按读者权限鉴权后渲染。聊天消息里发图也走同一个图片池（见下方「聊天里发图」）。不要把 `/Users/...`、`file://` 等本机路径写进文档当作图片——浏览器访问不到，文档页也会把它们当纯文本、不发起请求。

## 三步用法

### 1. 上传图片

- **CoS / Leader**：调用 MCP 工具 `image_upload`（Niuma 不可用）：

```json
{
  "data": "data:image/png;base64,iVBORw0KGgo...",
  "filename": "batch-001-rooms.png"
}
```

  - `data`：base64 编码的图片字节；带 `data:image/<type>;base64,` 前缀时先剥掉（前缀可省）；换行/空白会被忽略。
  - `filename`：可选，只用于识别与审计，不决定图片类型。
  - 返回：`{id, url, sha256, size, contentType}`（`url` 即 `/api/v1/images/<id>`，配置了 `server.public_url` 时为同源绝对地址）。
  - 写审计 `image.upload`（上传者、image id、size、contentType、可选 filename）。
- **Boss**（或本地脚本持 Boss token）：走既有 `POST /api/v1/images`，body 为图片原始字节、`Content-Type: image/*`。该接口保持 boss-only，**不向 agent token 开放**。

### 2. 在文档里引用

在项目知识/验收文档的 Markdown 里写：

```markdown
![房间列表（有工作胶囊）](/api/v1/images/img_20261229T123456_abcd1234)
```

- 支持 `![alt](/api/v1/images/<id>)` 图片，也支持 `[说明](/api/v1/images/<id>)` 链接；相对路径与同源绝对 URL 都能识别。
- 保留原说明文字；alt 就是图片加载失败时页面显示的文字。
- 文档重写（覆盖/追加）时服务器会重新解析这些引用；引用被删掉或文档被删除后，该文档不再授权对应图片。

### 3. 在页面上看

项目知识/验收文档页（`/projects/<id>/docs/<path>`）的 Markdown 视图对图片池引用走**带 bearer 的鉴权 fetch** 再转 object URL（不直接 `<img src>`）：

- 点击图片可放大（lightbox）；
- 加载失败显示 alt 文本；
- 本机绝对路径（`/Users/...`、`/home/...`、`file://` 等）只显示为文本，不渲染、不请求。

## 聊天里发图（room_say 引用图床）

聊天消息里发截图也走同一个 **Hub 图片池**：先把图片上传（同上「1. 上传图片」，`image_upload` 仅 CoS / Leader），再在 `room_say` 的消息里引用它——**不要把 base64 / `data:` URL 塞进消息 content**。

```json
{
  "roomId": "room_…",
  "messages": [
    {
      "content": ["房间列表（有工作胶囊）"],
      "data": {"images": [{"id": "img_…"}]}
    }
  ]
}
```

- `data.images` 只存引用：`id` 必填；服务端校验读权限（只能引用自己上传的，或已绑定到当前房间的图片）、把图片绑定到这条消息所在房间，并补齐 `url`（`/api/v1/images/<id>`）/`sha256`/`size`/`contentType`。同房间成员据此可读。
- `content` 里也可以放图片对象 `{"type":"image","id":"img_…","url":"/api/v1/images/img_…"}`，Web 聊天同样把它渲染成缩略图（相邻图片合并成一行）；但走图床校验与房间绑定的是 `data.images`（两者都放时按同一张图去重渲染）。
- 用 `data.images` 引用时 `content` 不能为空：至少要有一段文字或别的卡片对象。
- **不再新增 base64 / `data:` URL 图片消息**：会撑爆消息正文，还可能被截断；历史消息里的 data URL 只做兼容渲染，不再重发。
- 引用用的 `id` 取 `image_upload` 返回值，不自己拼 `/api/v1/images/<id>`；被聊天消息引用后，该图片就对该房间成员可读。

## 权限规则（按文档引用）

`GET /api/v1/images/<id>` 对 agent token 的读取权限 = 上传者本人 ∪ 图片所在房间成员 ∪ **该图片被我能读的文档引用**：

| 文档所在根 | 谁能读（复用 `knowledge_read` 根权限） |
|---|---|
| 项目知识 `root=project` | 任意 agent（以及 Boss） |
| Agent 私有知识 `root=agent` | 仅该 agent 本人 |
| 共享知识 `root=boss` | 仅 Leader / CoS |

- Boss / Node token 始终可读；上传者自己始终可读；聊天/白板既有的房间/引用规则不变。
- 未授权 agent 返回 `403`；下载响应只有 `Content-Type` / `ETag` / 字节，不暴露 Hub 本地路径。
- 图片一旦被某篇可读文档引用，能读那篇文档的人就能读这张图；因此**发布**（把图片写进项目知识/共享知识）等于向该文档读者开放这张图，写之前先确认图片内容合适。

## 图片池限制与错误码

- 类型：服务端按 magic bytes 嗅探，允许 `png` / `jpeg` / `gif` / `webp`（不信任 Content-Type 与文件名）。
- 大小：单张 5 MiB（`ImageMaxBytes`）；图片池总量 1 GiB（`ImagePoolMaxBytes`）。
- 去重：按 SHA-256 内容寻址；同一张图重复上传返回同一个 `id`，不重复占用配额。
- 错误：非图片 / 非法 base64 → `BAD_ARG`；超过单张上限 → `PAYLOAD_TOO_LARGE`；超过池配额 → `CONFLICT`。

## 相关实现位置

- 上传与读取权限：`internal/app/image_pool.go`（`UploadImage`、`ImageForRead`、`imageAccessAllowed`、文档引用解析）。
- `image_upload` 工具：`internal/app/image_tools.go`。
- 文档写入绑定/删除清理：`internal/app/knowledge_docs.go`、`internal/app/knowledge_tools.go`（`kb_write` / `knowledge_write` / `BossWriteKnowledgeFile` 等入口）。
- 引用表迁移：`internal/infra/sqlite` migration v101（`knowledge_doc_images`）。
- 前端渲染：`web/src/lib/markdown.ts`、`web/src/lib/chatImages.ts`、`web/src/components/ui/MarkdownView.vue`、`web/src/components/docs/DocsPanel.vue`。
