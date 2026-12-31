package app

import (
	"fmt"
	"strings"

	"agent-groups/internal/domain/shared"
)

// ImageDataURLWarningCode is the machine-readable warning code room_say
// attaches when a message content image part embeds a base64 `data:` URL
// instead of a Hub image pool reference.
const ImageDataURLWarningCode = "IMAGE_DATA_URL"

// isDataURL reports whether raw is a `data:` URL (case-insensitive). Only the
// scheme is checked: the payload size is the caller's problem, and anything
// starting with data: is an inline image the Hub image pool should host.
func isDataURL(raw string) bool {
	s := strings.TrimSpace(raw)
	return len(s) >= len("data:") && strings.EqualFold(s[:len("data:")], "data:")
}

// imageDataURLRefs lists the content image parts (as "messages[i].content[j]")
// that embed a `data:` URL. The Hub image pool is the supported way to send
// images (upload with image_upload / POST /api/v1/images, then reference
// {type:"image", id, url:"/api/v1/images/<id>"}). This is advisory only: the
// message is still sent, and legacy messages that already carry data: URLs
// keep rendering untouched.
func imageDataURLRefs(msgs []shared.Message) []string {
	var hits []string
	for i, msg := range msgs {
		for j, part := range msg.Content {
			if part.Type != shared.ContentTypeImage || part.Image == nil {
				continue
			}
			if isDataURL(part.Image.URL) {
				hits = append(hits, fmt.Sprintf("messages[%d].content[%d]", i, j))
			}
		}
	}
	return hits
}

// imageDataURLAdvisory is the human-facing warning text for a room_say
// response that embeds an inline base64 image.
func imageDataURLAdvisory(hits []string) string {
	return fmt.Sprintf(
		"room_say 的 image content 带了 data: URL（base64 内联图片）：%s。请改用 Hub 图片池：先 image_upload 上传（CoS/Leader；Niuma 请让 Leader/CoS 代传）或 POST /api/v1/images（Boss），再在 content 里用 {\"type\":\"image\",\"id\":\"img_…\",\"url\":\"/api/v1/images/<id>\"} 引用；本条已照常发出，历史 data URL 消息不受影响。",
		strings.Join(hits, ", "),
	)
}
