package shared

// Image is one file in the Hub image pool (content-addressed by SHA-256).
// RoomID/MessageID record the first message that referenced the image; they
// drive read permission (a room member may read images referenced in that
// room) and stay empty until the image is referenced. Filesystem paths are
// deliberately absent: the pool path is a Hub implementation detail.
type Image struct {
	ID          string `json:"id"`
	SHA256      string `json:"sha256"`
	Size        int64  `json:"size"`
	ContentType string `json:"contentType"`
	CreatedBy   string `json:"createdBy,omitempty"`
	RoomID      string `json:"roomId,omitempty"`
	MessageID   string `json:"messageId,omitempty"`
	CreatedAt   string `json:"createdAt"`
}

// ImageRef is one entry of a message's data.images. URL is the Hub download
// path (absolute when server.public_url is configured); SHA256/Size/
// ContentType are authoritative values filled by the server from the pool row.
type ImageRef struct {
	ID          string `json:"id"`
	URL         string `json:"url,omitempty"`
	SHA256      string `json:"sha256,omitempty"`
	Size        int64  `json:"size,omitempty"`
	ContentType string `json:"contentType,omitempty"`
}

// ImageUploadResult is the POST /api/v1/images payload.
type ImageUploadResult struct {
	ID          string `json:"id"`
	URL         string `json:"url"`
	SHA256      string `json:"sha256"`
	Size        int64  `json:"size"`
	ContentType string `json:"contentType"`
}

// ImageDocRef is one knowledge-document -> image reference recorded when a doc
// is written. Root mirrors the knowledge_read roots: project (ProjectID set),
// agent (AgentID = the owning agent), boss. It lets an agent read an image that
// a document it may read embeds.
type ImageDocRef struct {
	Root      string `json:"root"`
	ProjectID string `json:"projectId,omitempty"`
	AgentID   string `json:"agentId,omitempty"`
	DocPath   string `json:"docPath"`
	ImageID   string `json:"imageId"`
}
