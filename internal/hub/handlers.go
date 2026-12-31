package hub

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"

	"agent-groups/internal/app"
	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/shared"
)

func firstNonEmptyString(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// ----- agents -----

func (s *Server) handleListAgents(w http.ResponseWriter, r *http.Request) {
	// M7: ListAgentsFiltered excludes the global cos by default; pass
	// ?role=cos explicitly to fetch it.
	list, err := s.app.ListAgentsFiltered(r.Context(), r.URL.Query().Get("leaderId"), r.URL.Query().Get("role"))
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
	if in.Role == shared.RoleCoS {
		writeError(w, shared.BadArg("role=cos is not allowed; use POST /api/v1/cos"))
		return
	}
	if in.Role == shared.RoleNiuma {
		if strings.TrimSpace(in.LeaderID) == "" {
			writeError(w, shared.BadArg("leaderId is required when role=niuma"))
			return
		}
		created, cerr := s.app.CreateNiuma(r.Context(), in.LeaderID, shared.WorkerCreateInput{
			Name: in.Name, Runtime: in.Runtime, Model: in.Model, Provider: in.Provider,
			RoleTemplate: firstNonEmptyString(in.RoleTemplate), ProjectID: in.DefaultProjectID,
			NodeID: in.NodeID,
			Prompt: in.Prompt, Skills: in.Skills, CustomSkills: in.CustomSkills,
			Inherit: in.InheritLeaderConfig, Config: in.Config,
		}, shared.BossMemberID)
		if cerr != nil {
			writeError(w, cerr)
			return
		}
		writeOK(w, shared.CreateAgentResult{
			Agent: created.Agent, RoomID: created.RoomID, Config: created.Config,
			EffectiveConfig: created.EffectiveConfig,
		})
		return
	}
	if in.Role != "" && in.Role != shared.RoleLeader {
		writeError(w, shared.BadArg("role must be leader|niuma"))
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
	rooms, err := s.app.BossRooms(r.Context(), r.URL.Query().Get("agentId"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"rooms": rooms})
}

func (s *Server) handleGetRoom(w http.ResponseWriter, r *http.Request) {
	if !s.bossRoomAllowed(w, r) {
		return
	}
	detail, err := s.app.GetRoom(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, detail)
}

func (s *Server) handleListMessages(w http.ResponseWriter, r *http.Request) {
	if !s.bossRoomAllowed(w, r) {
		return
	}
	afterSeq := queryInt64(r, "afterSeq", 0)
	limit := queryInt(r, "limit", 50)
	page, err := s.app.ListMessagesPage(r.Context(), r.PathValue("id"),
		r.URL.Query().Get("threadRootId"), afterSeq, limit,
		app.MessagePageOptions{
			BeforeSeq:       queryInt64(r, "beforeSeq", 0),
			AroundSeq:       queryInt64(r, "aroundSeq", 0),
			AroundMessageID: r.URL.Query().Get("aroundMessageId"),
		})
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, page)
}

func (s *Server) handlePostMessage(w http.ResponseWriter, r *http.Request) {
	if !s.bossRoomAllowed(w, r) {
		return
	}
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
	if !s.bossRoomAllowed(w, r) {
		return
	}
	room, err := s.app.CloseRoom(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"room": room})
}

// ----- M4 boss read APIs -----

func (s *Server) handleListProjects(w http.ResponseWriter, r *http.Request) {
	projects, err := s.app.BossProjects(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"projects": projects})
}

func (s *Server) handleGetProject(w http.ResponseWriter, r *http.Request) {
	detail, err := s.app.BossProjectDetail(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, detail)
}

func (s *Server) handleListIssues(w http.ResponseWriter, r *http.Request) {
	list, err := s.app.BossIssues(r.Context(), r.URL.Query().Get("projectId"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"issues": list})
}

func (s *Server) handleGetIssue(w http.ResponseWriter, r *http.Request) {
	detail, err := s.app.BossIssueDetail(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, detail)
}

func (s *Server) handleCreateIssue(w http.ResponseWriter, r *http.Request) {
	var in app.IssueCreateInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	issue, err := s.app.BossCreateIssue(r.Context(), r.PathValue("id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"issue": issue})
}

func (s *Server) handlePatchIssue(w http.ResponseWriter, r *http.Request) {
	var in app.IssuePatchInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	issue, err := s.app.BossUpdateIssue(r.Context(), r.PathValue("id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"issue": issue})
}

func (s *Server) handleIssueChanges(w http.ResponseWriter, r *http.Request) {
	limit := 0
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			writeError(w, shared.BadArg("limit must be an integer"))
			return
		}
		limit = n
	}
	changes, err := s.app.BossIssueChanges(r.Context(), r.PathValue("id"), limit)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"changes": changes})
}

func (s *Server) handleListTasks(w http.ResponseWriter, r *http.Request) {
	list, err := s.app.BossTasksFiltered(r.Context(), r.URL.Query().Get("issueId"), r.URL.Query().Get("assigneeAgentId"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"tasks": list})
}

func (s *Server) handleGetTask(w http.ResponseWriter, r *http.Request) {
	task, err := s.app.BossTask(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, task)
}

// handleListStaleTasks implements GET /api/v1/tasks/stale (Boss token): tasks
// carrying task-truth flags worth attention (stale / unowned non-terminal /
// awaitingAcceptance). Flags are derived on read; no stored task is changed.
func (s *Server) handleListStaleTasks(w http.ResponseWriter, r *http.Request) {
	tasks, err := s.app.BossFlaggedTasks(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"tasks": tasks})
}

// handleReconcileIssueTasks implements POST
// /api/v1/issues/{id}/tasks/reconcile (Boss token): the explicit audited
// path to converge linked open tasks for a terminal issue or reset stale
// in_progress tasks to backlog. Body: {reason, dryRun?}.
func (s *Server) handleReconcileIssueTasks(w http.ResponseWriter, r *http.Request) {
	var in shared.TaskReconcileInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	res, err := s.app.BossReconcileIssueTasks(r.Context(), r.PathValue("id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, res)
}

func (s *Server) handleKnowledgeTree(w http.ResponseWriter, r *http.Request) {
	tree, err := s.app.KnowledgeTree(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, tree)
}

func (s *Server) handleKnowledgeFile(w http.ResponseWriter, r *http.Request) {
	relPath := r.URL.Query().Get("path")
	if strings.TrimSpace(relPath) == "" {
		writeError(w, shared.BadArg("path is required"))
		return
	}
	file, err := s.app.KnowledgeFile(r.Context(), r.PathValue("id"), relPath)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, file)
}

// handleWriteKnowledgeFile implements PUT /api/v1/projects/{id}/knowledge/file
// with body {path, content}: Boss whole-file overwrite/create of ordinary
// project markdown (whiteboard *.board.jsonl must use the board ops route).
func (s *Server) handleWriteKnowledgeFile(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	result, err := s.app.BossWriteKnowledgeFile(r.Context(), r.PathValue("id"), in.Path, in.Content)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, result)
}

// ----- settings / token -----

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.app.Settings()
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, cfg)
}

func (s *Server) handlePatchSettings(w http.ResponseWriter, r *http.Request) {
	defer func() { _ = r.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeError(w, shared.BadArg("read request body failed"))
		return
	}
	if !json.Valid(raw) {
		writeError(w, shared.BadArg("settings patch must be valid JSON"))
		return
	}
	cfg, restartRequired, serr := s.app.UpdateSettings(raw)
	if serr != nil {
		writeError(w, serr)
		return
	}
	writeOK(w, map[string]any{"settings": cfg, "restartRequired": restartRequired})
}

func (s *Server) handleRotateToken(w http.ResponseWriter, r *http.Request) {
	rotated, err := s.app.RotateBossToken(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, rotated)
}

func (s *Server) handleGitStatus(w http.ResponseWriter, r *http.Request) {
	writeOK(w, s.app.GitStatus())
}

// ----- B1 team + issue lifecycle (boss API) -----

func (s *Server) handleListWorkers(w http.ResponseWriter, r *http.Request) {
	workers, err := s.app.ListWorkers(r.Context(), r.PathValue("id"), r.URL.Query().Get("status"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"leaderId": r.PathValue("id"), "workers": workers})
}

func (s *Server) handleCreateWorker(w http.ResponseWriter, r *http.Request) {
	var in shared.WorkerCreateInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	created, cerr := s.app.CreateNiuma(r.Context(), r.PathValue("id"), in, shared.BossMemberID)
	if cerr != nil {
		writeError(w, cerr)
		return
	}
	writeOK(w, map[string]any{
		"agent":  created.Agent,
		"roomId": created.RoomID,
		"config": created.Config,
	})
}

func (s *Server) handleCancelIssue(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Reason string `json:"reason,omitempty"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body)
	req, err := s.app.BossCancelIssue(r.Context(), r.PathValue("id"), body.Reason)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"issue": req})
}

func (s *Server) handleReopenIssue(w http.ResponseWriter, r *http.Request) {
	req, err := s.app.BossReopenIssue(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"issue": req})
}

// bossRoomAllowed guards boss access to agent-only work rooms (lead ruling Q3).
func (s *Server) bossRoomAllowed(w http.ResponseWriter, r *http.Request) bool {
	visible, err := s.app.RoomVisibleToBoss(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return false
	}
	if !visible {
		writeError(w, shared.Forbidden("work rooms are agent-only (leader↔niuma); boss reads team state via /api/v1/agents"))
		return false
	}
	return true
}

// ----- N16 config audit query / rollback (boss API) -----

func (s *Server) handleListConfigAudits(w http.ResponseWriter, r *http.Request) {
	limit := queryInt(r, "limit", 20)
	audits, err := s.app.BossConfigAudits(r.Context(), r.PathValue("id"), limit)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"agentId": r.PathValue("id"), "audits": audits})
}

func (s *Server) handleRollbackConfig(w http.ResponseWriter, r *http.Request) {
	var body struct {
		AuditID string `json:"auditId"`
		Confirm bool   `json:"confirm"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, err)
		return
	}
	detail, cerr := s.app.BossConfigRollback(r.Context(), r.PathValue("id"), body.AuditID, body.Confirm)
	if cerr != nil {
		writeError(w, cerr)
		return
	}
	writeOK(w, detail)
}

// ----- shared skills repository (v4) -----

func (s *Server) handleListSkills(w http.ResponseWriter, r *http.Request) {
	includeDisabled := r.URL.Query().Get("includeDisabled") == "1" || r.URL.Query().Get("includeDisabled") == "true"
	skills, err := s.app.ListSkillsRepo(r.Context(), r.URL.Query().Get("q"), includeDisabled)
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"skills": skills})
}

// handleSkillManifest returns the built-in skill metadata straight from the
// embedded skills/*.md frontmatter (the single source shared with the seed and
// role defaults), sorted by order.
func (s *Server) handleSkillManifest(w http.ResponseWriter, r *http.Request) {
	writeOK(w, map[string]any{"skills": agents.BuiltinSkillManifest()})
}

func (s *Server) handleCreateSkill(w http.ResponseWriter, r *http.Request) {
	var in app.SkillWriteInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	skill, cerr := s.app.CreateRepoSkill(r.Context(), "boss", "boss", in)
	if cerr != nil {
		writeError(w, cerr)
		return
	}
	writeOK(w, map[string]any{"skill": skill})
}

func (s *Server) handleGetSkill(w http.ResponseWriter, r *http.Request) {
	skill, err := s.app.GetSkillRepo(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"skill": skill})
}

func (s *Server) handlePatchSkill(w http.ResponseWriter, r *http.Request) {
	var in app.SkillPatchInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	skill, cerr := s.app.UpdateRepoSkill(r.Context(), "boss", "boss", r.PathValue("id"), in)
	if cerr != nil {
		writeError(w, cerr)
		return
	}
	writeOK(w, map[string]any{"skill": skill})
}

func (s *Server) handleDeleteSkill(w http.ResponseWriter, r *http.Request) {
	if err := s.app.DeleteRepoSkill(r.Context(), "boss", "boss", r.PathValue("id")); err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"ok": true})
}

// ----- first-run setup (onboarding v2) -----

// handleNameSuggestion returns a fresh slug + display name for the setup form;
// it does not create anything.
func (s *Server) handleNameSuggestion(w http.ResponseWriter, r *http.Request) {
	suggestion, err := s.app.SuggestAgentName(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, suggestion)
}

// handleCreateProject creates a project via the Boss API (onboarding step 06
// / projects page): shared create path, starter Playbook, boss audit + SSE.
func (s *Server) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	var in app.ProjectCreateInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	project, cerr := s.app.CreateProjectBy(r.Context(), shared.BossMemberID, in)
	if cerr != nil {
		writeError(w, cerr)
		return
	}
	writeOK(w, map[string]any{"project": project})
}

// handleUpdateProject is PATCH /api/v1/projects/{id}: the Boss edit path
// sharing UpdateProjectBy with the cos project_update tool.
func (s *Server) handleUpdateProject(w http.ResponseWriter, r *http.Request) {
	var in app.ProjectPatchInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	project, uerr := s.app.UpdateProjectBy(r.Context(), shared.BossMemberID, r.PathValue("id"), in)
	if uerr != nil {
		writeError(w, uerr)
		return
	}
	writeOK(w, map[string]any{"project": project})
}

// handleGetProjectPlaybook is GET /api/v1/projects/{id}/playbook.
func (s *Server) handleGetProjectPlaybook(w http.ResponseWriter, r *http.Request) {
	projectID, content, updatedAt, perr := s.app.ReadProjectPlaybook(r.Context(), r.PathValue("id"))
	if perr != nil {
		writeError(w, perr)
		return
	}
	writeOK(w, map[string]any{"projectId": projectID, "content": content, "updatedAt": updatedAt})
}

// handleUpdateProjectPlaybook is PUT /api/v1/projects/{id}/playbook (body
// {"content": ...}): Boss overwrite, audit as boss, notify cos + SSE.
func (s *Server) handleUpdateProjectPlaybook(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Content *string `json:"content"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	if in.Content == nil {
		writeError(w, shared.BadArg("content is required"))
		return
	}
	projectID, content, updatedAt, uerr := s.app.UpdateProjectPlaybook(r.Context(), shared.BossMemberID, r.PathValue("id"), *in.Content)
	if uerr != nil {
		writeError(w, uerr)
		return
	}
	writeOK(w, map[string]any{"projectId": projectID, "content": content, "updatedAt": updatedAt})
}
