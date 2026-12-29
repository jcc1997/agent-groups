package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/infra/files"
	"agent-groups/internal/platform/id"
	"agent-groups/internal/platform/token"
)

// Hub image pool (LEAD images issue): content-addressed files under
// <dataDir>/images, referenced from messages as data.images. Message rows only
// store references; legacy base64 messages stay untouched and readable (their
// data is never re-validated on read, only on write).

const (
	// ImageMaxBytes is the per-file limit (5 MiB).
	ImageMaxBytes int64 = 5 << 20
	// ImagePoolMaxBytes is the default total pool quota (1 GiB).
	ImagePoolMaxBytes int64 = 1 << 30
)

var imageTypeExt = map[string]string{
	"image/png":  ".png",
	"image/jpeg": ".jpg",
	"image/gif":  ".gif",
	"image/webp": ".webp",
}

// sniffImageType recognises the allowed image types from magic bytes; the
// client Content-Type header is never trusted.
func sniffImageType(data []byte) (string, bool) {
	switch {
	case len(data) >= 8 && string(data[:8]) == "\x89PNG\r\n\x1a\n":
		return "image/png", true
	case len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff:
		return "image/jpeg", true
	case len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a"):
		return "image/gif", true
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "image/webp", true
	}
	return "", false
}

func (a *App) imageMaxBytes() int64 {
	if a.imageFileLimit > 0 {
		return a.imageFileLimit
	}
	return ImageMaxBytes
}

func (a *App) imagePoolMaxBytes() int64 {
	if a.imageTotalLimit > 0 {
		return a.imageTotalLimit
	}
	return ImagePoolMaxBytes
}

// imageFilePath is the Hub-local content path; it is never exposed to clients.
func (a *App) imageFilePath(sha256 string) string {
	return filepath.Join(a.dataDir, "images", sha256[:2], sha256)
}

// imageURL is the download path stored in message references: absolute when
// server.public_url is configured (the delivery envelope needs an absolute Hub
// address), relative otherwise.
func (a *App) imageURL(imageID string) string {
	path := "/api/v1/images/" + imageID
	if base := strings.TrimRight(strings.TrimSpace(a.publicURL), "/"); base != "" {
		return base + path
	}
	return path
}

// ImageUploadLimit is the per-file size limit enforced by UploadImage (the
// HTTP handler caps the request body with it).
func (a *App) ImageUploadLimit() int64 { return a.imageMaxBytes() }

func imageUploadResult(a *App, img shared.Image) shared.ImageUploadResult {
	return shared.ImageUploadResult{
		ID: img.ID, URL: a.imageURL(img.ID), SHA256: img.SHA256, Size: img.Size, ContentType: img.ContentType,
	}
}

// UploadImage stores raw image bytes in the pool (sha256 dedupe) and returns the
// reference the web client puts in message data. Limits are enforced before any
// file is written, so a rejected upload leaves no residue.
func (a *App) UploadImage(ctx context.Context, uploaderID string, data []byte) (shared.ImageUploadResult, error) {
	// Serialize uploads so the quota check and the file/row write are one
	// decision (the pool is a single-writer local resource).
	a.imageMu.Lock()
	defer a.imageMu.Unlock()
	if len(data) == 0 {
		return shared.ImageUploadResult{}, shared.BadArg("image body is empty")
	}
	if int64(len(data)) > a.imageMaxBytes() {
		return shared.ImageUploadResult{}, shared.NewError(shared.CodePayloadTooLarge,
			fmt.Sprintf("image is %d bytes, limit is %d", len(data), a.imageMaxBytes())).
			WithHint("compress or resize the image before uploading")
	}
	contentType, ok := sniffImageType(data)
	if !ok {
		return shared.ImageUploadResult{}, shared.BadArg("unsupported image type").
			WithHint("allowed types: png, jpeg, gif, webp")
	}
	sum := sha256.Sum256(data)
	sha := hex.EncodeToString(sum[:])
	if existing, found, err := a.store.GetImageBySHA(ctx, sha); err != nil {
		return shared.ImageUploadResult{}, internal(err)
	} else if found {
		// The row wins; make sure its content file still exists (a manual
		// deletion must not turn the dedupe hit into a broken download).
		if _, serr := os.Stat(a.imageFilePath(sha)); serr != nil {
			if werr := writeFileAtomic(a.imageFilePath(sha), data); werr != nil {
				return shared.ImageUploadResult{}, internal(werr)
			}
		}
		return imageUploadResult(a, existing), nil
	}
	used, err := a.store.ImagePoolBytes(ctx)
	if err != nil {
		return shared.ImageUploadResult{}, internal(err)
	}
	if used+int64(len(data)) > a.imagePoolMaxBytes() {
		return shared.ImageUploadResult{}, shared.Conflict("image pool quota exceeded").
			WithHint(fmt.Sprintf("pool holds %d of %d bytes; delete or shrink old images", used, a.imagePoolMaxBytes()))
	}
	path := a.imageFilePath(sha)
	if err := writeFileAtomic(path, data); err != nil {
		return shared.ImageUploadResult{}, internal(err)
	}
	img := shared.Image{
		ID:          id.New("img"),
		SHA256:      sha,
		Size:        int64(len(data)),
		ContentType: contentType,
		CreatedBy:   uploaderID,
		CreatedAt:   nowString(),
	}
	if err := a.store.InsertImage(ctx, img); err != nil {
		if isUniqueViolation(err) {
			// Concurrent identical upload: the other writer's row wins and the
			// content-addressed file is shared.
			if existing, found, gerr := a.store.GetImageBySHA(ctx, sha); gerr == nil && found {
				return imageUploadResult(a, existing), nil
			}
		}
		_ = os.Remove(path)
		return shared.ImageUploadResult{}, internal(err)
	}
	return imageUploadResult(a, img), nil
}

// ImageForRead authorises a download and returns the row plus its Hub-local
// file path. Boss and nodes (trusted infrastructure that runs agents) can read
// any pool image; an agent can read images it uploaded, that a message in one
// of its rooms references, or that a knowledge document it may read embeds.
func (a *App) ImageForRead(ctx context.Context, imageID, principalKind, principalID string) (shared.Image, string, error) {
	img, found, err := a.store.GetImage(ctx, imageID)
	if err != nil {
		return shared.Image{}, "", internal(err)
	}
	if !found {
		return shared.Image{}, "", mapNotFound("image not found")
	}
	if perr := imageAccessAllowed(ctx, a.store, img, principalKind, principalID); perr != nil {
		return shared.Image{}, "", perr
	}
	path := a.imageFilePath(img.SHA256)
	if _, err := os.Stat(path); err != nil {
		return shared.Image{}, "", internal(fmt.Errorf("image content missing for %s: %w", img.ID, err))
	}
	return img, path, nil
}

// imageAccessAllowed applies the image read rule shared by downloads and
// reference-card validation: boss/node are trusted infrastructure; an agent may
// read images it uploaded, images bound to one of its rooms, or images embedded
// in a knowledge document it may read.
func imageAccessAllowed(ctx context.Context, q ports.Queries, img shared.Image, principalKind, principalID string) *shared.Error {
	switch principalKind {
	case token.KindBoss, token.KindNode:
		// Hub operator / node infrastructure: full read.
	case token.KindAgent:
		allowed := img.CreatedBy == principalID
		if !allowed && img.RoomID != "" {
			_, member, merr := q.GetRoomMemberByAgent(ctx, img.RoomID, principalID)
			if merr != nil {
				return internal(merr)
			}
			allowed = member
		}
		if !allowed {
			docAllowed, derr := imageDocReferenceAllowed(ctx, q, img.ID, principalID)
			if derr != nil {
				return derr
			}
			allowed = docAllowed
		}
		if !allowed {
			return shared.Forbidden("agent cannot read this image")
		}
	default:
		return shared.Forbidden("token kind not allowed")
	}
	return nil
}

// imageDocReferenceAllowed reports whether imageID is embedded in a knowledge
// document that agentID may read, reusing the knowledge_read root rules.
func imageDocReferenceAllowed(ctx context.Context, q ports.Queries, imageID, agentID string) (bool, *shared.Error) {
	refs, err := q.ListImageDocRefs(ctx, imageID)
	if err != nil {
		return false, internal(err)
	}
	if len(refs) == 0 {
		return false, nil
	}
	agent, found, err := q.GetAgent(ctx, agentID)
	if err != nil {
		return false, internal(err)
	}
	if !found {
		return false, nil
	}
	for _, ref := range refs {
		if knowledgeDocReadableByAgent(ctx, q, agent, ref) {
			return true, nil
		}
	}
	return false, nil
}

// knowledgeDocReadableByAgent mirrors knowledge_read's root permission: project
// knowledge is readable by any agent, agent-root docs only by their owner, and
// the shared (boss) root only by leaders and the cos.
func knowledgeDocReadableByAgent(ctx context.Context, q ports.Queries, agent shared.Agent, ref shared.ImageDocRef) bool {
	switch ref.Root {
	case "project":
		if strings.TrimSpace(ref.ProjectID) == "" {
			return false
		}
		if _, found, err := q.GetProject(ctx, ref.ProjectID); err != nil || !found {
			return false
		}
		return knowledgeRootAllowed(agent, "project", false) == nil
	case "agent":
		return ref.AgentID != "" && ref.AgentID == agent.ID && knowledgeRootAllowed(agent, "agent", false) == nil
	case "boss":
		return knowledgeRootAllowed(agent, "boss", false) == nil
	}
	return false
}

// ----- knowledge document -> image references -----

// markdownLinkDestRe captures the destination of a markdown link or image:
// [text](dest), ![alt](dest), with an optional <dest> form and optional title.
var markdownLinkDestRe = regexp.MustCompile(`\]\(\s*(?:<([^>]*)>|([^)\s]+))(?:\s+[^)]*)?\)`)

// extractKnowledgeImageIDs returns the deduped image ids referenced by markdown
// links in content. Only /api/v1/images/<id> destinations count: relative to
// the Hub origin or an absolute URL whose origin matches publicURL (foreign
// hosts are ignored).
func extractKnowledgeImageIDs(content, publicURL string) []string {
	if content == "" || !strings.Contains(content, "/api/v1/images/") {
		return nil
	}
	matches := markdownLinkDestRe.FindAllStringSubmatch(content, -1)
	var ids []string
	seen := map[string]bool{}
	for _, m := range matches {
		dest := m[1]
		if dest == "" {
			dest = m[2]
		}
		id, ok := imageIDFromLinkDest(dest, publicURL)
		if !ok || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	return ids
}

// imageIDFromLinkDest extracts an image id from a relative /api/v1/images/<id>
// destination or an absolute same-origin URL (matching publicURL's scheme, host
// and base path).
func imageIDFromLinkDest(dest, publicURL string) (string, bool) {
	dest = strings.TrimSpace(dest)
	if dest == "" {
		return "", false
	}
	u, err := url.Parse(dest)
	if err != nil {
		return "", false
	}
	const suffix = "/api/v1/images/"
	if u.IsAbs() || u.Host != "" {
		base := strings.TrimRight(strings.TrimSpace(publicURL), "/")
		if base == "" {
			return "", false
		}
		bu, berr := url.Parse(base)
		if berr != nil || bu.Scheme == "" || bu.Host == "" {
			return "", false
		}
		if !strings.EqualFold(u.Scheme, bu.Scheme) || !strings.EqualFold(u.Host, bu.Host) {
			return "", false
		}
		prefix := strings.TrimRight(bu.Path, "/") + suffix
		if !strings.HasPrefix(u.Path, prefix) {
			return "", false
		}
		return cleanImageID(strings.TrimPrefix(u.Path, prefix))
	}
	trimmed := strings.TrimPrefix(u.Path, "/")
	const bare = "api/v1/images/"
	if !strings.HasPrefix(trimmed, bare) {
		return "", false
	}
	return cleanImageID(strings.TrimPrefix(trimmed, bare))
}

func cleanImageID(rest string) (string, bool) {
	id := strings.TrimSpace(rest)
	if i := strings.IndexAny(id, "/?#"); i >= 0 {
		id = id[:i]
	}
	if id == "" {
		return "", false
	}
	return id, true
}

// replaceKnowledgeDocImageRefs parses Hub image references out of content and
// replaces the stored (document -> image) bindings for one knowledge document.
// Only ids that exist in the image pool are recorded; DB failures are logged
// (the document write itself already succeeded, matching refreshKnowledgeIndex).
func (a *App) replaceKnowledgeDocImageRefs(ctx context.Context, root files.DocRoot, rel, content string) {
	if a.store == nil {
		return
	}
	ids := extractKnowledgeImageIDs(content, a.publicURL)
	valid := make([]string, 0, len(ids))
	for _, id := range ids {
		_, found, err := a.store.GetImage(ctx, id)
		if err != nil {
			a.log.Warn("knowledge doc image ref lookup failed", "imageId", id, "error", err)
			return
		}
		if found {
			valid = append(valid, id)
		}
	}
	if err := a.store.WithTx(ctx, func(q ports.Queries) error {
		return q.ReplaceImageDocRefs(ctx, root.Kind, root.ProjectID, root.AgentID, rel, valid)
	}); err != nil {
		a.log.Warn("knowledge doc image refs update failed", "root", root.Kind, "path", rel, "error", err)
	}
}

// clearKnowledgeDocImageRefs removes the stored image bindings for a deleted
// knowledge document.
func (a *App) clearKnowledgeDocImageRefs(ctx context.Context, root files.DocRoot, rel string) {
	if a.store == nil {
		return
	}
	if err := a.store.DeleteImageDocRefs(ctx, root.Kind, root.ProjectID, root.AgentID, rel); err != nil {
		a.log.Warn("knowledge doc image refs delete failed", "root", root.Kind, "path", rel, "error", err)
	}
}

// actorImagePrincipal maps a message actor to the image access principal kind:
// Boss is trusted infrastructure, every other actor is an agent bound to its
// own id.
func actorImagePrincipal(actor actorInfo) (string, string) {
	if actor.Role == shared.RoleBoss {
		return token.KindBoss, actor.ID
	}
	return token.KindAgent, actor.ID
}

// imageRoomReferenceAllowed rejects a reference to an image already bound to a
// different room: the target room could not download it and would only show a
// broken image. Unbound images and same-room references are allowed (after the
// caller has passed imageAccessAllowed).
func imageRoomReferenceAllowed(img shared.Image, roomID string) *shared.Error {
	if img.RoomID != "" && img.RoomID != roomID {
		return shared.Forbidden("image is bound to another room")
	}
	return nil
}

// normalizeMessageImages validates data.images against the pool and rewrites
// each entry with the authoritative url/sha256/size/contentType. It returns the
// referenced image ids so the caller can bind them to the new message.
//
// Every referenced image must pass the same access rule as image downloads and
// file reference cards: an agent may only reference an image it uploaded or
// that is already bound to one of its rooms, and a bound image may only be
// referenced from its own room. Without this an agent could bind another
// uploader's unbound image to its own room and read it.
//
// Choice for old data: compatibility read, no migration. Rows written before
// the pool keep their base64 strings in data.images; this function only runs on
// new writes, so old messages stay readable and are never rewritten.
func (a *App) normalizeMessageImages(ctx context.Context, q ports.Queries, actor actorInfo, roomID string, data json.RawMessage) (json.RawMessage, []string, error) {
	if len(data) == 0 {
		return data, nil, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, nil, shared.BadArg("message data must be a JSON object")
	}
	rawImages, ok := fields["images"]
	if !ok {
		return data, nil, nil
	}
	var entries []json.RawMessage
	if err := json.Unmarshal(rawImages, &entries); err != nil {
		return nil, nil, shared.BadArg("images must be an array")
	}
	refs := make([]shared.ImageRef, 0, len(entries))
	ids := make([]string, 0, len(entries))
	for _, entry := range entries {
		var probe struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(entry, &probe); err != nil || strings.TrimSpace(probe.ID) == "" {
			return nil, nil, shared.BadArg("images entries must be objects with an id").
				WithHint(`upload via POST /api/v1/images and send {"id":"img_..."}; legacy base64 images stay readable but cannot be sent again`)
		}
		img, found, err := q.GetImage(ctx, probe.ID)
		if err != nil {
			return nil, nil, internal(err)
		}
		if !found {
			return nil, nil, mapNotFound("image not found: " + probe.ID)
		}
		principalKind, principalID := actorImagePrincipal(actor)
		if perr := imageAccessAllowed(ctx, q, img, principalKind, principalID); perr != nil {
			return nil, nil, perr
		}
		if perr := imageRoomReferenceAllowed(img, roomID); perr != nil {
			return nil, nil, perr
		}
		refs = append(refs, shared.ImageRef{
			ID: img.ID, URL: a.imageURL(img.ID), SHA256: img.SHA256, Size: img.Size, ContentType: img.ContentType,
		})
		ids = append(ids, img.ID)
	}
	encoded, err := json.Marshal(refs)
	if err != nil {
		return nil, nil, internal(err)
	}
	fields["images"] = encoded
	out, err := json.Marshal(fields)
	if err != nil {
		return nil, nil, internal(err)
	}
	return out, ids, nil
}

// bindImageReferences records the first message reference of each image (in the
// same transaction as the message insert) so reads can check room membership.
func (a *App) bindImageReferences(ctx context.Context, q ports.Queries, ids []string, roomID, messageID string) error {
	for _, imageID := range ids {
		if err := q.SetImageReference(ctx, imageID, roomID, messageID); err != nil {
			return err
		}
	}
	return nil
}

// writeFileAtomic writes data to path (0700 dirs, 0600 file) via a temp file and
// rename so a crash never leaves a torn image behind.
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create image dir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".upload-*")
	if err != nil {
		return fmt.Errorf("create image temp: %w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write image: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close image: %w", err)
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		return fmt.Errorf("chmod image: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("rename image: %w", err)
	}
	return nil
}
