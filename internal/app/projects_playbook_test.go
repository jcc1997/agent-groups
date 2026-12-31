package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/work"
)

func projectAuditCount(t *testing.T, env *appEnv, action, target string) int {
	t.Helper()
	var n int
	if err := env.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action = ? AND target = ?`, action, target).Scan(&n); err != nil {
		t.Fatalf("count audit %s/%s: %v", action, target, err)
	}
	return n
}

func latestProjectAudit(t *testing.T, env *appEnv, action, target string) (actor, delegatedBy, detail string) {
	t.Helper()
	if err := env.db.QueryRow(
		`SELECT actor_id, COALESCE(delegated_by, ''), detail FROM audit_log WHERE action = ? AND target = ? ORDER BY id DESC LIMIT 1`,
		action, target,
	).Scan(&actor, &delegatedBy, &detail); err != nil {
		t.Fatalf("latest audit %s/%s: %v", action, target, err)
	}
	return actor, delegatedBy, detail
}

func requireStarterPlaybook(t *testing.T, content string) {
	t.Helper()
	for _, heading := range []string{"## Track", "## Frame", "## Brief", "## Handback", "## Rollup", "## Proposal", "## 文档"} {
		if !strings.Contains(content, heading) {
			t.Fatalf("starter playbook missing %q:\n%s", heading, content)
		}
	}
	for _, want := range []string{
		"还没有分。做过两三个 issue、看得出分几条线之后再分。",
		"先问再做：发布、删除、花钱、对外发消息",
		"没做到和没验证的写在最前",
		"有变化就说：做完了什么、卡在哪、接下来做什么",
		"背景、几个方案和代价、推荐哪个",
		"外部开发者单独 clone 仓库",
		"放仓库：产品、架构、代码、运行、测试、发布等外部开发者需要的文档",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("starter playbook missing PRD 8.7 text %q:\n%s", want, content)
		}
	}
	if strings.Contains(content, "- 名称：") || strings.Contains(content, "- 名称：负责什么") {
		t.Fatalf("starter playbook must not contain a Track placeholder item: %q", content)
	}
}

func TestProjectPlaybookStarterToolsAndIsolation(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, _ := env.createLeader("周")
	workerID, _, _ := env.spawnWorker(leaderID, map[string]any{"name": "开发"})
	cosID, _ := env.seedCoS()

	beforeCreate := env.app.Bus().LastID()
	created, toolErr := env.callToolFull(cosID, "project_create", map[string]any{
		"name": "记账本", "description": "家庭账本",
	})
	if toolErr != nil {
		t.Fatalf("cos project_create: %v", toolErr)
	}
	project := created.(map[string]any)
	projectID := project["id"].(string)
	starter := project["playbook"].(string)
	requireStarterPlaybook(t, starter)
	raw, found, err := env.store.GetProject(ctx, projectID)
	if err != nil || !found {
		t.Fatalf("stored project found=%v err=%v", found, err)
	}
	if raw.Playbook != starter || raw.ArchivedAt != "" {
		t.Fatalf("new project stored playbook/archivedAt = %d/%q", len(raw.Playbook), raw.ArchivedAt)
	}
	actor, delegated, detail := latestProjectAudit(t, env, "project.create", projectID)
	if actor != cosID || delegated != shared.BossMemberID || !strings.Contains(detail, "playbookLength") || strings.Contains(detail, "## Frame") {
		t.Fatalf("project.create audit actor=%s delegated=%s detail=%s", actor, delegated, detail)
	}

	// project_read carries the starter Playbook for the Leader (full payload).
	read, toolErr := env.callToolFull(leaderID, "project_read", map[string]any{"projectId": projectID})
	if toolErr != nil {
		t.Fatalf("project_read: %v", toolErr)
	}
	if got := read.(map[string]any)["project"].(map[string]any)["playbook"].(string); got != starter {
		t.Fatalf("project_read playbook mismatch")
	}

	// Every role can playbook_read; projectId/content/updatedAt are returned.
	for _, actorID := range []string{leaderID, workerID, cosID} {
		res, rerr := env.callToolFull(actorID, "playbook_read", map[string]any{"projectId": projectID})
		if rerr != nil {
			t.Fatalf("playbook_read as %s: %v", actorID, rerr)
		}
		m := res.(map[string]any)
		if m["projectId"] != projectID || m["content"] != starter || m["updatedAt"] == "" {
			t.Fatalf("playbook_read as %s = %v", actorID, m)
		}
	}

	// CoS overwrites the Playbook; audit keeps only lengths/previews.
	customA := "# Playbook\n\n## Track\n- 名称：记账\n\n## Frame\n" + strings.Repeat("甲", 50) +
		"\n\n## Brief\nb\n\n## Handback\nh\n\n## Rollup\nr\n\n## Proposal\np\nTAIL_SECRET_DO_NOT_AUDIT"
	beforeUpdate := env.app.Bus().LastID()
	updated, toolErr := env.callToolFull(cosID, "playbook_update", map[string]any{
		"projectId": projectID, "content": customA,
	})
	if toolErr != nil {
		t.Fatalf("cos playbook_update: %v", toolErr)
	}
	updatedMap := updated.(map[string]any)
	if updatedMap["projectId"] != projectID || updatedMap["content"] != customA || updatedMap["updatedAt"] == "" {
		t.Fatalf("playbook_update result = %v", updatedMap)
	}
	stored, _, found, err := env.store.GetProjectPlaybook(ctx, projectID)
	if err != nil || !found || stored != customA {
		t.Fatalf("stored playbook found=%v err=%v equal=%v", found, err, stored == customA)
	}
	actor, delegated, detail = latestProjectAudit(t, env, "playbook.update", projectID)
	if actor != cosID || delegated != shared.BossMemberID {
		t.Fatalf("playbook.update audit actor=%s delegated=%s", actor, delegated)
	}
	var detailMap map[string]any
	if json.Unmarshal([]byte(detail), &detailMap) != nil || !strings.Contains(detail, "playbook") || !strings.Contains(detail, "length") {
		t.Fatalf("playbook.update audit detail = %s", detail)
	}
	if strings.Contains(detail, "TAIL_SECRET_DO_NOT_AUDIT") || len(detail) > 1000 {
		t.Fatalf("playbook.update audit leaked full playbook: %s", detail)
	}
	// playbook.updated SSE event carries projectId and is Boss-visible.
	replay, _, cancel := env.app.Bus().Subscribe(beforeUpdate, 128)
	cancel()
	foundUpdatedEvent := false
	for _, ev := range replay {
		if ev.Type != "playbook.updated" {
			continue
		}
		var payload map[string]any
		if json.Unmarshal(ev.Data, &payload) == nil && payload["projectId"] == projectID {
			foundUpdatedEvent = true
			if !env.app.BossEventVisible(ev.Type, ev.Data) {
				t.Fatalf("BossEventVisible rejected playbook.updated")
			}
		}
	}
	if !foundUpdatedEvent {
		t.Fatalf("no playbook.updated event for %s", projectID)
	}

	// Leader and Niuma cannot overwrite it and produce no write/audit.
	auditBefore := projectAuditCount(t, env, "playbook.update", projectID)
	for _, actorID := range []string{leaderID, workerID} {
		if _, derr := env.callTool(actorID, "playbook_update", map[string]any{
			"projectId": projectID, "content": "hijacked",
		}); derr == nil || derr.Code != shared.CodeToolForbidden {
			t.Fatalf("playbook_update as %s: want TOOL_FORBIDDEN, got %v", actorID, derr)
		}
	}
	stored, _, _, _ = env.store.GetProjectPlaybook(ctx, projectID)
	if stored != customA {
		t.Fatalf("rejected playbook_update changed content")
	}
	if got := projectAuditCount(t, env, "playbook.update", projectID); got != auditBefore {
		t.Fatalf("rejected playbook_update wrote audit: %d -> %d", auditBefore, got)
	}

	// Second project: independent Playbook, Boss update path, cross-project isolation.
	p2Any, p2Err := env.createProjectAsBoss(t, map[string]any{
		"name": "旅行", "repoUrl": "https://example.invalid/travel.git", "defaultBranch": "main",
	})
	if p2Err != nil {
		t.Fatalf("boss project create: %v", p2Err)
	}
	p2 := p2Any.(map[string]any)
	p2ID := p2["id"].(string)
	requireStarterPlaybook(t, p2["playbook"].(string))
	if p2["repoUrl"] != "https://example.invalid/travel.git" || p2["defaultBranch"] != "main" {
		t.Fatalf("boss project location = %v", p2)
	}
	customB := "# Playbook\n\n## Track\n- 名称：旅行\n"
	if _, uerr := env.callTool(cosID, "playbook_update", map[string]any{"projectId": p2ID, "content": customB}); uerr != nil {
		t.Fatalf("cos playbook_update p2: %v", uerr)
	}
	bossContent := "# Playbook\n\n## Track\n- 名称：Boss 版旅行\n"
	beforeBossPlaybook := env.app.Bus().LastID()
	if pid, content, updatedAt, perr := env.app.UpdateProjectPlaybook(ctx, shared.BossMemberID, p2ID, bossContent); perr != nil || pid != p2ID || content != bossContent || updatedAt == "" {
		t.Fatalf("boss playbook update = %s %q %q %v", pid, content, updatedAt, perr)
	}
	readA, readAErr := env.callToolFull(leaderID, "playbook_read", map[string]any{"projectId": projectID})
	if readAErr != nil || readA.(map[string]any)["content"] != customA {
		t.Fatalf("project A playbook after B update = %v err=%v", readA, readAErr)
	}
	readB, readBErr := env.callToolFull(leaderID, "playbook_read", map[string]any{"projectId": p2ID})
	if readBErr != nil || readB.(map[string]any)["content"] != bossContent {
		t.Fatalf("project B playbook = %v err=%v", readB, readBErr)
	}
	replayProject, _, cancelProject := env.app.Bus().Subscribe(beforeBossPlaybook, 64)
	cancelProject()
	if len(replayProject) == 0 {
		t.Fatalf("boss playbook update published no events")
	}

	// Legacy row with empty stored Playbook reads as starter without writing.
	legacyID := "proj_legacy_empty_playbook"
	if err := env.store.CreateProject(ctx, shared.Project{
		ID: legacyID, Name: "legacy", Status: shared.ProjectActive,
		CreatedAt: nowString(), UpdatedAt: nowString(),
	}); err != nil {
		t.Fatalf("create legacy project: %v", err)
	}
	legacyRead, legacyErr := env.callToolFull(leaderID, "playbook_read", map[string]any{"projectId": legacyID})
	if legacyErr != nil || legacyRead.(map[string]any)["content"] != work.StarterPlaybook() {
		t.Fatalf("legacy playbook_read = %v err=%v", legacyRead, legacyErr)
	}
	legacyStored, _, _, _ := env.store.GetProjectPlaybook(ctx, legacyID)
	if legacyStored != "" {
		t.Fatalf("legacy read wrote starter into DB: %q", legacyStored)
	}
	legacyDetail, detailErr := env.app.BossProjectDetail(ctx, legacyID)
	if detailErr != nil || legacyDetail.Project.Playbook != work.StarterPlaybook() {
		t.Fatalf("BossProjectDetail legacy playbook err=%v len=%d", detailErr, len(legacyDetail.Project.Playbook))
	}

	// Create event is publish(project.updated) with projectId.
	createReplay, _, cancelCreate := env.app.Bus().Subscribe(beforeCreate, 128)
	cancelCreate()
	foundCreateEvent := false
	for _, ev := range createReplay {
		if ev.Type != "project.updated" {
			continue
		}
		var payload map[string]any
		if json.Unmarshal(ev.Data, &payload) == nil && payload["projectId"] == projectID {
			foundCreateEvent = true
			if !env.app.BossEventVisible(ev.Type, ev.Data) {
				t.Fatalf("BossEventVisible rejected project.updated")
			}
		}
	}
	if !foundCreateEvent {
		t.Fatalf("no project.updated event for create %s", projectID)
	}
}

func TestProjectLocationArchiveAndPermissions(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, _ := env.createLeader("周")
	workerID, _, _ := env.spawnWorker(leaderID, map[string]any{"name": "开发"})
	cosID, _ := env.seedCoS()
	nodeID := "node_location_test"
	if err := env.store.CreateNode(ctx, shared.Node{ID: nodeID, Name: "devbox", CreatedAt: nowString()}); err != nil {
		t.Fatalf("create node: %v", err)
	}

	// project_create / project_update are CoS-only: Leader and Niuma are
	// FORBIDDEN and write nothing.
	for _, actorID := range []string{leaderID, workerID} {
		if _, derr := env.callTool(actorID, "project_create", map[string]any{"name": "forbidden"}); derr == nil || derr.Code != shared.CodeToolForbidden {
			t.Fatalf("project_create as %s: want TOOL_FORBIDDEN, got %v", actorID, derr)
		}
	}
	projects, err := env.store.ListProjects(ctx)
	if err != nil || len(projects) != 0 {
		t.Fatalf("forbidden create wrote projects=%v err=%v", projects, err)
	}

	// Location validation on create.
	invalidCreates := []struct {
		name    string
		args    map[string]any
		wantSub string
	}{
		{"repo+machine", map[string]any{"name": "x", "repoUrl": "https://example.invalid/x.git", "nodeId": nodeID, "directory": "/srv/x"}, "both"},
		{"nodeId only", map[string]any{"name": "x", "nodeId": nodeID}, "together"},
		{"directory only", map[string]any{"name": "x", "directory": "/srv/x"}, "together"},
		{"missing node", map[string]any{"name": "x", "nodeId": "node_missing", "directory": "/srv/x"}, "nodeId not found"},
	}
	for _, tc := range invalidCreates {
		_, verr := env.callTool(cosID, "project_create", tc.args)
		if verr == nil || (verr.Code != shared.CodeBadArg && verr.Code != shared.CodeNotFound) || !strings.Contains(verr.Message, tc.wantSub) {
			t.Fatalf("create %s: want BAD_ARG/NotFound containing %q, got %v", tc.name, tc.wantSub, verr)
		}
	}

	// Valid repo project.
	repoAny, toolErr := env.callToolFull(cosID, "project_create", map[string]any{
		"name": "repo-proj", "description": "r", "repoUrl": "https://example.invalid/r.git", "defaultBranch": "main",
	})
	if toolErr != nil {
		t.Fatalf("create repo project: %v", toolErr)
	}
	repoMap := repoAny.(map[string]any)
	repoID := repoMap["id"].(string)
	if repoMap["repoUrl"] != "https://example.invalid/r.git" || repoMap["defaultBranch"] != "main" || repoMap["nodeId"] != nil || repoMap["directory"] != nil {
		t.Fatalf("created repo project = %v", repoMap)
	}

	// Valid machine project.
	machineAny, toolErr := env.callToolFull(cosID, "project_create", map[string]any{
		"name": "machine-proj", "nodeId": nodeID, "directory": "/srv/machine",
	})
	if toolErr != nil {
		t.Fatalf("create machine project: %v", toolErr)
	}
	machine := machineAny.(map[string]any)
	if machine["nodeId"] != nodeID || machine["directory"] != "/srv/machine" || machine["repoUrl"] != nil {
		t.Fatalf("created machine project = %v", machine)
	}

	// Invalid update (would leave repo/machine mixed) is rejected without write.
	if _, uerr := env.callTool(cosID, "project_update", map[string]any{
		"projectId": repoID, "nodeId": nodeID, "directory": "/srv/new",
	}); uerr == nil || uerr.Code != shared.CodeBadArg {
		t.Fatalf("mixed location update: want BAD_ARG, got %v", uerr)
	}
	if _, uerr := env.callTool(cosID, "project_update", map[string]any{
		"projectId": repoID, "repoUrl": "", "defaultBranch": "", "nodeId": nodeID,
	}); uerr == nil || uerr.Code != shared.CodeBadArg {
		t.Fatalf("missing directory update: want BAD_ARG, got %v", uerr)
	}
	beforeBadNode, _, _ := env.store.GetProject(ctx, repoID)
	if _, uerr := env.callTool(cosID, "project_update", map[string]any{
		"projectId": repoID, "repoUrl": "", "defaultBranch": "", "nodeId": "node_missing", "directory": "/srv/new",
	}); uerr == nil || (uerr.Code != shared.CodeBadArg && uerr.Code != shared.CodeNotFound) {
		t.Fatalf("missing node update: want BAD_ARG/NotFound, got %v", uerr)
	}
	afterBadNode, _, _ := env.store.GetProject(ctx, repoID)
	if afterBadNode != beforeBadNode {
		t.Fatalf("invalid update mutated project: %+v -> %+v", beforeBadNode, afterBadNode)
	}

	// Switch repo -> machine location, then clear machine with empty strings.
	switchedAny, uerr := env.callToolFull(cosID, "project_update", map[string]any{
		"projectId": repoID, "repoUrl": "", "defaultBranch": "", "nodeId": nodeID, "directory": "/srv/repo",
	})
	if uerr != nil {
		t.Fatalf("switch to machine location: %v", uerr)
	}
	switched := switchedAny.(map[string]any)
	if switched["nodeId"] != nodeID || switched["directory"] != "/srv/repo" || switched["repoUrl"] != nil || switched["defaultBranch"] != nil {
		t.Fatalf("switched location = %v", switched)
	}
	clearedAny, uerr := env.callToolFull(cosID, "project_update", map[string]any{
		"projectId": repoID, "nodeId": "", "directory": "",
	})
	if uerr != nil {
		t.Fatalf("clear machine location: %v", uerr)
	}
	cleared := clearedAny.(map[string]any)
	if cleared["nodeId"] != nil || cleared["directory"] != nil || cleared["repoUrl"] != nil {
		t.Fatalf("cleared location = %v", cleared)
	}

	// Leader/Niuma updates are FORBIDDEN and produce no write/audit.
	beforeForbidden, _, _ := env.store.GetProject(ctx, repoID)
	auditBefore := projectAuditCount(t, env, "project.update", repoID)
	for _, actorID := range []string{leaderID, workerID} {
		if _, derr := env.callTool(actorID, "project_update", map[string]any{
			"projectId": repoID, "description": "hijacked", "status": "archived",
		}); derr == nil || derr.Code != shared.CodeToolForbidden {
			t.Fatalf("project_update as %s: want TOOL_FORBIDDEN, got %v", actorID, derr)
		}
	}
	afterForbidden, _, _ := env.store.GetProject(ctx, repoID)
	if afterForbidden != beforeForbidden {
		t.Fatalf("forbidden update mutated project")
	}
	if got := projectAuditCount(t, env, "project.update", repoID); got != auditBefore {
		t.Fatalf("forbidden update wrote audit: %d -> %d", auditBefore, got)
	}

	// Create an issue, archive, then unarchive: data stays, archived_at toggles.
	if _, ierr := env.issueCreateLegacy(leaderID, map[string]any{"projectId": repoID, "title": "保留 issue"}); ierr != nil {
		t.Fatalf("issue_create: %v", ierr)
	}
	beforeArchiveBus := env.app.Bus().LastID()
	archivedAny, uerr := env.callToolFull(cosID, "project_update", map[string]any{"projectId": repoID, "status": "archived"})
	if uerr != nil {
		t.Fatalf("archive project: %v", uerr)
	}
	archived := archivedAny.(map[string]any)
	if archived["status"] != shared.ProjectArchived || archived["archivedAt"] == "" || archived["archivedAt"] == nil {
		t.Fatalf("archived project = %v", archived)
	}
	storedArchived, found, err := env.store.GetProject(ctx, repoID)
	if err != nil || !found || storedArchived.ArchivedAt == "" {
		t.Fatalf("stored archived project = %+v found=%v err=%v", storedArchived, found, err)
	}
	if issues, lerr := env.store.ListIssues(ctx, repoID); lerr != nil || len(issues) != 1 {
		t.Fatalf("archived project lost issues: %v err=%v", issues, lerr)
	}
	auditActor, auditDelegated, auditDetail := latestProjectAudit(t, env, "project.update", repoID)
	if auditActor != cosID || auditDelegated != shared.BossMemberID || !strings.Contains(auditDetail, "status") || !strings.Contains(auditDetail, "archived") {
		t.Fatalf("project.update archive audit actor=%s delegated=%s detail=%s", auditActor, auditDelegated, auditDetail)
	}
	replayArchive, _, cancelArchive := env.app.Bus().Subscribe(beforeArchiveBus, 64)
	cancelArchive()
	foundArchiveEvent := false
	for _, ev := range replayArchive {
		if ev.Type != "project.updated" {
			continue
		}
		var payload map[string]any
		if json.Unmarshal(ev.Data, &payload) == nil && payload["projectId"] == repoID {
			foundArchiveEvent = true
		}
	}
	if !foundArchiveEvent {
		t.Fatalf("archive did not publish project.updated for %s", repoID)
	}

	activeAny, uerr := env.callToolFull(cosID, "project_update", map[string]any{"projectId": repoID, "status": "active"})
	if uerr != nil {
		t.Fatalf("unarchive project: %v", uerr)
	}
	active := activeAny.(map[string]any)
	if active["status"] != shared.ProjectActive || active["archivedAt"] != nil {
		t.Fatalf("reactivated project = %v", active)
	}
	storedActive, _, _ := env.store.GetProject(ctx, repoID)
	if storedActive.ArchivedAt != "" {
		t.Fatalf("reactivated archived_at = %q", storedActive.ArchivedAt)
	}
	if _, uerr := env.callTool(cosID, "project_update", map[string]any{"projectId": repoID, "status": "bogus"}); uerr == nil || uerr.Code != shared.CodeBadArg {
		t.Fatalf("invalid status: want BAD_ARG, got %v", uerr)
	}
}

func TestWorkChangedNotifyBossProjectAndPlaybook(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	cosID, _ := env.seedCoS()
	created, cerr := env.createProjectAsBoss(t, map[string]any{"name": "记账本", "description": "d"})
	if cerr != nil {
		t.Fatalf("create project: %v", cerr)
	}
	projectID := created.(map[string]any)["id"].(string)

	newName := "记账本二"
	updated, uerr := env.app.UpdateProjectBy(ctx, shared.BossMemberID, projectID, ProjectPatchInput{Name: &newName})
	if uerr != nil || updated.Name != newName {
		t.Fatalf("boss update project = %+v err=%v", updated, uerr)
	}
	notices, err := env.store.ListNotices(ctx, cosID, "", 50)
	if err != nil {
		t.Fatalf("list notices: %v", err)
	}
	foundNameNotice := false
	for _, n := range notices {
		if n.Kind != "work.changed" {
			continue
		}
		var payload map[string]any
		if json.Unmarshal(n.Payload, &payload) != nil {
			t.Fatalf("notice payload invalid: %s", n.Payload)
		}
		msg, _ := payload["message"].(string)
		if strings.Contains(msg, "Boss") && strings.Contains(msg, "名字") && strings.Contains(msg, "记账本") && strings.Contains(msg, "记账本二") {
			foundNameNotice = true
			if payload["projectId"] != projectID || payload["projectName"] != newName {
				t.Fatalf("notice payload = %v", payload)
			}
			if line := noticeSystemLine(n); !strings.Contains(line, "Boss") || !strings.Contains(line, "记账本") {
				t.Fatalf("noticeSystemLine = %q", line)
			}
		}
	}
	if !foundNameNotice {
		t.Fatalf("boss project update produced no CoS notice: %+v", notices)
	}

	if _, _, _, perr := env.app.UpdateProjectPlaybook(ctx, shared.BossMemberID, projectID, "# Playbook\n\n## Track\n- 名称：新轨道\n"); perr != nil {
		t.Fatalf("boss update playbook: %v", perr)
	}
	notices, err = env.store.ListNotices(ctx, cosID, "", 50)
	if err != nil {
		t.Fatalf("list notices after playbook: %v", err)
	}
	foundPlaybookNotice := false
	for _, n := range notices {
		if n.Kind != "work.changed" {
			continue
		}
		msg := ""
		var payload map[string]any
		if json.Unmarshal(n.Payload, &payload) == nil {
			msg, _ = payload["message"].(string)
		}
		if strings.Contains(msg, "Boss") && strings.Contains(msg, "记账本二") && strings.Contains(msg, "Playbook") {
			foundPlaybookNotice = true
		}
	}
	if !foundPlaybookNotice {
		t.Fatalf("boss playbook update produced no CoS notice: %+v", notices)
	}

	// Failed Boss writes do not add notices.
	beforeFailed := len(notices)
	emptyName := "   "
	if _, uerr := env.app.UpdateProjectBy(ctx, shared.BossMemberID, projectID, ProjectPatchInput{Name: &emptyName}); uerr == nil {
		t.Fatalf("empty name update succeeded")
	}
	if _, _, _, perr := env.app.UpdateProjectPlaybook(ctx, shared.BossMemberID, "proj_missing", "x"); perr == nil {
		t.Fatalf("missing project playbook update succeeded")
	}
	noticesAfter, err := env.store.ListNotices(ctx, cosID, "", 50)
	if err != nil || len(noticesAfter) != beforeFailed {
		t.Fatalf("failed writes changed notices: %d -> %d err=%v", beforeFailed, len(noticesAfter), err)
	}

	// Helper works with a nil dispatcher (no panic) and keeps message payload.
	bare := &App{store: env.store}
	bare.notifyWorkChanged(ctx, cosID, projectID, newName, "Boss 改了项目『记账本二』的描述", []string{"description"})
	afterBare, err := env.store.ListNotices(ctx, cosID, "", 50)
	if err != nil || len(afterBare) != len(noticesAfter)+1 {
		t.Fatalf("nil-dispatcher notice count = %d want %d err=%v", len(afterBare), len(noticesAfter)+1, err)
	}
}

func TestPlaybookUpdateRejectsMissingOrEmptyContent(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	cosID, _ := env.seedCoS()
	created, toolErr := env.callToolFull(cosID, "project_create", map[string]any{"name": "guard"})
	if toolErr != nil {
		t.Fatalf("project_create: %v", toolErr)
	}
	projectID := created.(map[string]any)["id"].(string)
	original := "# Playbook\n\n## Track\n- 名称：原始\n\n## Frame\nORIGINAL_CUSTOM_BODY"
	if _, uerr := env.callTool(cosID, "playbook_update", map[string]any{
		"projectId": projectID, "content": original,
	}); uerr != nil {
		t.Fatalf("seed custom playbook: %v", uerr)
	}
	auditBefore := projectAuditCount(t, env, "playbook.update", projectID)
	noticesBefore, err := env.store.ListNotices(ctx, cosID, "", 50)
	if err != nil {
		t.Fatalf("list notices: %v", err)
	}
	beforeFailures := env.app.Bus().LastID()

	// Tool path: omitted content, explicit empty, and whitespace-only are all BAD_ARG.
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"missing", map[string]any{"projectId": projectID}},
		{"empty", map[string]any{"projectId": projectID, "content": ""}},
		{"whitespace", map[string]any{"projectId": projectID, "content": "  \n\t "}},
	} {
		_, derr := env.callTool(cosID, "playbook_update", tc.args)
		if derr == nil || derr.Code != shared.CodeBadArg || !strings.Contains(strings.ToLower(derr.Message), "content") {
			t.Fatalf("playbook_update %s: want BAD_ARG mentioning content, got %v", tc.name, derr)
		}
	}
	// App layer (shared by Boss HTTP) rejects the same inputs directly.
	for _, tc := range []struct {
		name   string
		actor  string
		fields string
	}{
		{"boss empty", shared.BossMemberID, ""},
		{"boss whitespace", shared.BossMemberID, " \t\n "},
		{"cos empty", cosID, ""},
		{"cos whitespace", cosID, "   "},
	} {
		_, _, _, aerr := env.app.UpdateProjectPlaybook(ctx, tc.actor, projectID, tc.fields)
		se, ok := shared.AsError(aerr)
		if aerr == nil || !ok || se.Code != shared.CodeBadArg || !strings.Contains(strings.ToLower(se.Message), "content") {
			t.Fatalf("UpdateProjectPlaybook %s: want BAD_ARG mentioning content, got %v", tc.name, aerr)
		}
	}

	stored, _, found, gerr := env.store.GetProjectPlaybook(ctx, projectID)
	if gerr != nil || !found || stored != original {
		t.Fatalf("rejected updates changed stored playbook: found=%v err=%v equal=%v", found, gerr, stored == original)
	}
	readBack, rerr := env.callTool(cosID, "playbook_read", map[string]any{"projectId": projectID})
	if rerr != nil || readBack.(map[string]any)["content"] != original {
		t.Fatalf("playbook_read after rejected updates = %v err=%v", readBack, rerr)
	}
	if got := projectAuditCount(t, env, "playbook.update", projectID); got != auditBefore {
		t.Fatalf("rejected updates wrote audit: %d -> %d", auditBefore, got)
	}
	noticesAfter, err := env.store.ListNotices(ctx, cosID, "", 50)
	if err != nil || len(noticesAfter) != len(noticesBefore) {
		t.Fatalf("rejected updates wrote notices: %d -> %d err=%v", len(noticesBefore), len(noticesAfter), err)
	}
	failReplay, _, cancelFail := env.app.Bus().Subscribe(beforeFailures, 128)
	cancelFail()
	for _, ev := range failReplay {
		if ev.Type == "playbook.updated" || ev.Type == "project.updated" {
			t.Fatalf("rejected updates published %s", ev.Type)
		}
	}

	// A legal non-empty content still saves, audits, and publishes.
	newer := "# Playbook\n\n## Track\n- 名称：新版本\n"
	beforeLegal := env.app.Bus().LastID()
	if _, uerr := env.callTool(cosID, "playbook_update", map[string]any{
		"projectId": projectID, "content": newer,
	}); uerr != nil {
		t.Fatalf("legal playbook_update: %v", uerr)
	}
	stored, _, _, _ = env.store.GetProjectPlaybook(ctx, projectID)
	if stored != newer {
		t.Fatalf("legal update stored %q, want %q", stored, newer)
	}
	if got := projectAuditCount(t, env, "playbook.update", projectID); got != auditBefore+1 {
		t.Fatalf("legal update audit count = %d, want %d", got, auditBefore+1)
	}
	legalReplay, _, cancelLegal := env.app.Bus().Subscribe(beforeLegal, 64)
	cancelLegal()
	foundEvent := false
	for _, ev := range legalReplay {
		if ev.Type != "playbook.updated" {
			continue
		}
		var payload map[string]any
		if json.Unmarshal(ev.Data, &payload) == nil && payload["projectId"] == projectID {
			foundEvent = true
		}
	}
	if !foundEvent {
		t.Fatalf("legal update did not publish playbook.updated")
	}
}

// project_create / project_read carry the starter Playbook (~1.2KB since the
// Hub-vs-repo doc boundary section landed), so they keep a dedicated inline
// budget: a freshly created project must come back inline instead of spilling
// to node-local tmp. An agent that was created but not started yet cannot
// persist that spill (the Node does not own it → TOOL_FORBIDDEN) and only a
// preview would survive, losing the project id.
func TestProjectToolsInlineBudget(t *testing.T) {
	if got := toolInlineByteBudget("project_create"); got != projectInlineBytes {
		t.Fatalf("project_create inline budget = %d, want %d", got, projectInlineBytes)
	}
	if got := toolInlineByteBudget("project_read"); got != projectInlineBytes {
		t.Fatalf("project_read inline budget = %d, want %d", got, projectInlineBytes)
	}
	if projectInlineBytes <= maxInlineBytes {
		t.Fatalf("projectInlineBytes = %d, want > generic %d", projectInlineBytes, maxInlineBytes)
	}
	env := newAppEnv(t)
	cosID, _ := env.seedCoS()
	out, toolErr := env.callTool(cosID, "project_create", map[string]any{
		"name": "边界项目", "description": "metadata only",
	})
	if toolErr != nil {
		t.Fatalf("project_create: %v", toolErr)
	}
	project, ok := out.(map[string]any)
	if !ok {
		t.Fatalf("project_create result = %#v, want a map", out)
	}
	if tr, _ := project["truncated"].(bool); tr {
		t.Fatalf("project_create result spilled to the truncation envelope: %v", project)
	}
	if id, _ := project["id"].(string); id == "" {
		t.Fatalf("project_create did not return an inline id: %v", project)
	}
	if pb, _ := project["playbook"].(string); pb == "" {
		t.Fatalf("project_create did not return the starter playbook: %v", project)
	}
}
