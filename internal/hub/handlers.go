package hub

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"agent-groups/internal/domain/shared"
)

// ----- agents -----

func (s *Server) handleListAgents(w http.ResponseWriter, r *http.Request) {
	list, err := s.app.ListAgents(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"agents": list})
}

func (s *Server) handleCreateAgent(w http.ResponseWriter, r *http.Request) {
	var in shared.CreateAgentInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	result, err := s.app.CreateLeader(r.Context(), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, result)
}

func (s *Server) handleGetAgent(w http.ResponseWriter, r *http.Request) {
	detail, err := s.app.GetAgentDetail(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, detail)
}

func (s *Server) handleStartAgent(w http.ResponseWriter, r *http.Request) {
	agent, err := s.app.StartAgent(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"agent": agent})
}

func (s *Server) handleStopAgent(w http.ResponseWriter, r *http.Request) {
	agent, err := s.app.StopAgent(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"agent": agent})
}

func (s *Server) handleUpdateAgentConfig(w http.ResponseWriter, r *http.Request) {
	defer func() { _ = r.Body.Close() }()
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeError(w, shared.BadArg("read request body failed"))
		return
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		writeError(w, shared.BadArg("config patch is required"))
		return
	}
	if !json.Valid(raw) {
		writeError(w, shared.BadArg("config patch must be valid JSON"))
		return
	}
	detail, uerr := s.app.UpdateAgentConfig(r.Context(), r.PathValue("id"), raw)
	if uerr != nil {
		writeError(w, uerr)
		return
	}
	writeOK(w, detail)
}

// ----- rooms / messages -----

func (s *Server) handleListRooms(w http.ResponseWriter, r *http.Request) {
	rooms, err := s.app.ListRooms(r.Context(), r.URL.Query().Get("agentId"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"rooms": rooms})
}

func (s *Server) handleGetRoom(w http.ResponseWriter, r *http.Request) {
	detail, err := s.app.GetRoom(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, detail)
}

func (s *Server) handleListMessages(w http.ResponseWriter, r *http.Request) {
	afterSeq := queryInt64(r, "afterSeq", 0)
	limit := queryInt(r, "limit", 50)
	page, err := s.app.ListMessagesPage(r.Context(), r.PathValue("id"),
		r.URL.Query().Get("threadRootId"), afterSeq, limit)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, page)
}

func (s *Server) handlePostMessage(w http.ResponseWriter, r *http.Request) {
	var in shared.BossMessageInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	msg, err := s.app.BossSendMessage(r.Context(), r.PathValue("id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"message": msg})
}

func (s *Server) handleCloseRoom(w http.ResponseWriter, r *http.Request) {
	room, err := s.app.CloseRoom(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"room": room})
}

func (s *Server) handleListTodos(w http.ResponseWriter, r *http.Request) {
	status := r.URL.Query().Get("status")
	if status == "" {
		status = shared.TodoPending
	}
	list, err := s.app.ListTodos(r.Context(), status, r.URL.Query().Get("leaderId"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"todos": list})
}
