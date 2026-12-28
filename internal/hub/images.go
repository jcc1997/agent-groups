package hub

import (
	"errors"
	"fmt"
	"io"
	"net/http"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/token"
)

// handleUploadImage implements POST /api/v1/images (boss token): raw image
// bytes in, one image-pool reference out. Type/limit checks happen in the app
// before anything is written.
func (s *Server) handleUploadImage(w http.ResponseWriter, r *http.Request) {
	limit := s.app.ImageUploadLimit()
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	_ = r.Body.Close()
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, shared.NewError(shared.CodePayloadTooLarge,
				fmt.Sprintf("image exceeds the %d byte limit", limit)).
				WithHint("compress or resize the image before uploading"))
			return
		}
		if isTimeoutError(err) {
			writeError(w, shared.NewError(shared.CodeRequestTimeout, "request body read timed out").WithRetryable())
			return
		}
		writeError(w, shared.BadArg("read request body failed"))
		return
	}
	res, uerr := s.app.UploadImage(r.Context(), shared.BossMemberID, body)
	if uerr != nil {
		writeError(w, uerr)
		return
	}
	writeOK(w, res)
}

// handleGetImage implements GET /api/v1/images/{id}. Unlike the boss API
// routes it accepts boss, agent and node tokens: the node downloads images for
// agent deliveries, and agents may read images from their own rooms. The app
// authorises by room membership (see ImageForRead) and never exposes the Hub
// filesystem path.
func (s *Server) handleGetImage(w http.ResponseWriter, r *http.Request) {
	raw := bearerToken(r)
	if raw == "" {
		writeError(w, shared.NewError(shared.CodeUnauthorized, "missing bearer token"))
		return
	}
	kind, principalID := "", ""
	info, revoked, found, err := s.app.Store().LookupTokenAny(r.Context(), token.Hash(raw))
	if err != nil {
		writeError(w, shared.InternalErr("token lookup failed"))
		return
	}
	switch {
	case found && revoked:
		writeError(w, shared.NewError(shared.CodeTokenRevoked, "token has been revoked"))
		return
	case found:
		kind, principalID = info.Kind, info.AgentID
	default:
		// Node tokens live in the nodes table, not access_tokens.
		node, nerr := s.app.NodeFromToken(r.Context(), raw)
		if nerr != nil {
			writeError(w, shared.NewError(shared.CodeUnauthorized, "invalid token"))
			return
		}
		kind, principalID = token.KindNode, node.ID
	}
	img, path, rerr := s.app.ImageForRead(r.Context(), r.PathValue("id"), kind, principalID)
	if rerr != nil {
		writeError(w, rerr)
		return
	}
	w.Header().Set("Content-Type", img.ContentType)
	w.Header().Set("ETag", `"`+img.SHA256+`"`)
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	http.ServeFile(w, r, path)
}
