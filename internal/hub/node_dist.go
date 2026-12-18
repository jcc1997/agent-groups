package hub

import (
	"net/http"
	"os"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodedist"
)

// handleNodeDistDownload serves GET /api/v1/node-dist/{version}/{platform}.
//
// Security boundary:
//   - requires a valid, non-revoked node bearer token (the node token from
//     node join / heartbeat / WS; a boss or agent token is rejected as 401);
//   - only files explicitly listed in the scanned manifest for that exact
//     version+platform are served (no directory listing, no unlisted files,
//     no traversal or symlinked artifacts — nodedist.Resolve enforces it).
//
// The node verifies sha256 + size from its node.update frame against the
// manifest before installing, so a corrupted/truncated download is rejected.
func (s *Server) handleNodeDistDownload(w http.ResponseWriter, r *http.Request) {
	raw := bearerToken(r)
	if raw == "" {
		writeError(w, shared.NewError(shared.CodeUnauthorized, "missing node token"))
		return
	}
	if _, err := s.app.NodeFromToken(r.Context(), raw); err != nil {
		writeError(w, err)
		return
	}
	versionLabel := r.PathValue("version")
	platform := r.PathValue("platform")
	_, artifact, path, ok := nodedist.Resolve(s.dataDir, versionLabel, platform)
	if !ok {
		writeError(w, shared.NotFound("node distribution not found"))
		return
	}
	f, err := os.Open(path)
	if err != nil {
		writeError(w, shared.NotFound("node distribution not found"))
		return
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		writeError(w, shared.InternalErr("node distribution unreadable"))
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+artifact.File+`"`)
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, artifact.File, info.ModTime(), f)
}
