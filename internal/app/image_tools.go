package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"

	"agent-groups/internal/domain/shared"
)

func registerImageTools() {
	registerTool("image_upload",
		"上传图片到 Hub 图片池（仅 CoS/Leader）。入参 data 为 base64 编码的图片字节（可带 data:image/<type>;base64, 前缀），可选 filename；复用既有图片池校验：magic-byte 嗅探 png/jpeg/gif/webp、单张 5MiB、总量 1GiB 配额、sha256 去重；返回 {id,url,sha256,size,contentType} 并写审计 image.upload。上传后的图片可用 /api/v1/images/<id> 嵌入知识文档。",
		`{
		"type":"object",
		"properties":{
			"data":{"type":"string","description":"base64 编码的图片字节；可带 data:image/<type>;base64, 前缀"},
			"filename":{"type":"string","description":"可选文件名（仅用于识别/审计，不决定图片类型）"}
		},"required":["data"],"additionalProperties":false}`, toolImageUpload)
}

func toolImageUpload(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		Data     string `json:"data"`
		Filename string `json:"filename"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	actor, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	if actor.Role != shared.RoleCoS && actor.Role != shared.RoleLeader {
		return nil, shared.ForbiddenTool("image_upload is only allowed for leaders and the cos")
	}
	data, derr := decodeImageUploadData(args.Data)
	if derr != nil {
		return nil, derr
	}
	res, uerr := a.UploadImage(ctx, agentID, data)
	if uerr != nil {
		return nil, uerr
	}
	detail := map[string]any{
		"uploader":    agentID,
		"imageId":     res.ID,
		"size":        res.Size,
		"contentType": res.ContentType,
	}
	if filename := truncateUTF8(strings.TrimSpace(args.Filename), 200); filename != "" {
		detail["filename"] = filename
	}
	a.audit(ctx, a.store, agentID, "image.upload", res.ID, detail)
	return res, nil
}

// decodeImageUploadData decodes the base64 payload accepted by image_upload.
// A data:image/...;base64, prefix is stripped first; whitespace (wrapped
// base64) is ignored and both padded and unpadded encodings are accepted.
func decodeImageUploadData(raw string) ([]byte, *shared.Error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, shared.BadArg("data is required").
			WithHint("pass base64 image bytes, optionally with a data:image/<type>;base64, prefix")
	}
	if strings.HasPrefix(strings.ToLower(s), "data:") {
		comma := strings.Index(s, ",")
		if comma < 0 || !strings.Contains(strings.ToLower(s[:comma]), ";base64") {
			return nil, shared.BadArg("data URL must be base64 encoded").
				WithHint("use data:image/png;base64,<base64>")
		}
		s = s[comma+1:]
	}
	s = strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\n', '\r', '\t':
			return -1
		}
		return r
	}, s)
	if s == "" {
		return nil, shared.BadArg("image data is empty")
	}
	if b, err := base64.StdEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	if b, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(s, "=")); err == nil {
		return b, nil
	}
	return nil, shared.BadArg("data is not valid base64").
		WithHint("pass a base64-encoded image (png/jpeg/gif/webp)")
}
