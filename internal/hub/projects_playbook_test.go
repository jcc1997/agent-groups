package hub

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

func TestProjectPlaybookHTTPBossPatchSSEAndCoSNotice(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	_, leaderToken, _ := env.createLeader("周", "fake", "")
	status, body := env.do(http.MethodPost, "/api/v1/cos", env.boss, map[string]any{"runtime": "fake"})
	if status != http.StatusOK {
		t.Fatalf("create cos = %d %v", status, body)
	}
	cosData := body["data"].(map[string]any)
	cosID := cosData["agent"].(map[string]any)["id"].(string)
	nodeID := "node_books_http"
	if err := env.store.CreateNode(ctx, shared.Node{ID: nodeID, Name: "books-node", CreatedAt: time.Now().UTC().Format(time.RFC3339)}); err != nil {
		t.Fatalf("create node: %v", err)
	}

	// Boss HTTP create accepts repo fields and writes the starter Playbook.
	status, body = env.do(http.MethodPost, "/api/v1/projects", env.boss, map[string]any{
		"name": "记账本", "description": "原始描述",
		"repoUrl": "https://example.invalid/books.git", "defaultBranch": "main",
	})
	if status != http.StatusOK {
		t.Fatalf("create project = %d %v", status, body)
	}
	project := dataOf(t, body)["project"].(map[string]any)
	projectID := project["id"].(string)
	if project["repoUrl"] != "https://example.invalid/books.git" || project["defaultBranch"] != "main" {
		t.Fatalf("created project location = %v", project)
	}
	starter, _ := project["playbook"].(string)
	for _, heading := range []string{"## Track", "## Frame", "## Brief", "## Handback", "## Rollup", "## Proposal"} {
		if !strings.Contains(starter, heading) {
			t.Fatalf("created project playbook missing %q: %q", heading, starter)
		}
	}
	for _, want := range []string{
		"还没有分。做过两三个 issue、看得出分几条线之后再分。",
		"先问再做：发布、删除、花钱、对外发消息",
		"没做到和没验证的写在最前",
		"有变化就说：做完了什么、卡在哪、接下来做什么",
		"背景、几个方案和代价、推荐哪个",
	} {
		if !strings.Contains(starter, want) {
			t.Fatalf("created project playbook missing PRD 8.7 text %q: %q", want, starter)
		}
	}
	if strings.Contains(starter, "- 名称：") {
		t.Fatalf("created project playbook must not contain a Track placeholder item: %q", starter)
	}
	var createActor, createDetail string
	if err := env.db.QueryRow(
		`SELECT actor_id, detail FROM audit_log WHERE action = 'project.create' AND target = ? ORDER BY id DESC LIMIT 1`, projectID,
	).Scan(&createActor, &createDetail); err != nil {
		t.Fatalf("project.create audit: %v", err)
	}
	if createActor != "boss" || !strings.Contains(createDetail, "playbookLength") {
		t.Fatalf("project.create audit actor=%s detail=%s", createActor, createDetail)
	}

	// GET Playbook returns the starter.
	status, body = env.do(http.MethodGet, "/api/v1/projects/"+projectID+"/playbook", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET playbook = %d %v", status, body)
	}
	pb := dataOf(t, body)
	if pb["projectId"] != projectID || pb["content"] != starter || pb["updatedAt"] == "" {
		t.Fatalf("GET playbook data = %v", pb)
	}

	// Open the Boss SSE stream before editing; both project.updated and
	// playbook.updated must arrive with projectId.
	after := env.app.Bus().LastID()
	sseCtx, cancelSSE := context.WithCancel(context.Background())
	defer cancelSSE()
	req, err := http.NewRequestWithContext(sseCtx, http.MethodGet, env.server.URL+"/api/v1/events?after="+fmt.Sprintf("%d", after), nil)
	if err != nil {
		t.Fatalf("new SSE request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+env.boss)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("open SSE: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("SSE status = %d", resp.StatusCode)
	}
	br := bufio.NewReader(resp.Body)

	// Boss PATCH updates project metadata, archives (archivedAt) and audits as boss.
	status, body = env.do(http.MethodPatch, "/api/v1/projects/"+projectID, env.boss, map[string]any{
		"name": "记账本二", "description": "新描述", "status": "archived",
	})
	if status != http.StatusOK {
		t.Fatalf("PATCH project = %d %v", status, body)
	}
	patched := dataOf(t, body)["project"].(map[string]any)
	if patched["name"] != "记账本二" || patched["description"] != "新描述" || patched["status"] != shared.ProjectArchived || patched["archivedAt"] == "" {
		t.Fatalf("patched project = %v", patched)
	}
	waitSSEEvent := func(want string) map[string]any {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			ev, ok := readSSEFrame(t, br, time.Until(deadline))
			if !ok {
				break
			}
			if ev["type"] != want {
				continue
			}
			data, _ := ev["data"].(map[string]any)
			if data["projectId"] == projectID {
				return data
			}
		}
		return nil
	}
	if ev := waitSSEEvent("project.updated"); ev == nil {
		t.Fatalf("Boss SSE did not receive project.updated for %s", projectID)
	}

	// Boss PUT Playbook overwrites and emits playbook.updated.
	custom := "# Playbook\n\n## Track\n- 名称：记账\n\n## Frame\ncustom-http\n\n## Brief\nb\n\n## Handback\nh\n\n## Rollup\nr\n\n## Proposal\np\nHTTP_TAIL_SECRET"
	status, body = env.do(http.MethodPut, "/api/v1/projects/"+projectID+"/playbook", env.boss, map[string]any{"content": custom})
	if status != http.StatusOK {
		t.Fatalf("PUT playbook = %d %v", status, body)
	}
	putData := dataOf(t, body)
	if putData["projectId"] != projectID || putData["content"] != custom || putData["updatedAt"] == "" {
		t.Fatalf("PUT playbook data = %v", putData)
	}
	if ev := waitSSEEvent("playbook.updated"); ev == nil {
		t.Fatalf("Boss SSE did not receive playbook.updated for %s", projectID)
	}
	status, body = env.do(http.MethodGet, "/api/v1/projects/"+projectID+"/playbook", env.boss, nil)
	if status != http.StatusOK || dataOf(t, body)["content"] != custom {
		t.Fatalf("GET updated playbook = %d %v", status, body)
	}

	// Missing, empty, or whitespace-only content is BAD_ARG on HTTP PUT too;
	// failures leave content/audit/notices/SSE untouched.
	var playbookAuditsBefore int
	if err := env.db.QueryRow(
		`SELECT COUNT(*) FROM audit_log WHERE action = 'playbook.update' AND target = ?`, projectID,
	).Scan(&playbookAuditsBefore); err != nil {
		t.Fatalf("count playbook audits: %v", err)
	}
	noticesBeforeReject, err := env.store.ListNotices(ctx, cosID, "", 50)
	if err != nil {
		t.Fatalf("list notices before reject: %v", err)
	}
	busBeforeReject := env.app.Bus().LastID()
	for _, tc := range []struct {
		name string
		body map[string]any
	}{
		{"missing content", map[string]any{}},
		{"empty content", map[string]any{"content": ""}},
		{"whitespace content", map[string]any{"content": "  \n\t "}},
	} {
		status, body = env.do(http.MethodPut, "/api/v1/projects/"+projectID+"/playbook", env.boss, tc.body)
		if status != http.StatusBadRequest {
			t.Fatalf("PUT playbook %s = %d %v, want 400", tc.name, status, body)
		}
		errObj, _ := body["error"].(map[string]any)
		code, _ := errObj["code"].(string)
		msg, _ := errObj["message"].(string)
		if code != shared.CodeBadArg || !strings.Contains(strings.ToLower(msg), "content") {
			t.Fatalf("PUT playbook %s error = %v, want BAD_ARG mentioning content", tc.name, body)
		}
	}
	status, body = env.do(http.MethodGet, "/api/v1/projects/"+projectID+"/playbook", env.boss, nil)
	if status != http.StatusOK || dataOf(t, body)["content"] != custom {
		t.Fatalf("GET playbook after rejected PUTs = %d %v", status, body)
	}
	var playbookAuditsAfter int
	if err := env.db.QueryRow(
		`SELECT COUNT(*) FROM audit_log WHERE action = 'playbook.update' AND target = ?`, projectID,
	).Scan(&playbookAuditsAfter); err != nil {
		t.Fatalf("count playbook audits after reject: %v", err)
	}
	if playbookAuditsAfter != playbookAuditsBefore {
		t.Fatalf("rejected PUTs wrote audit: %d -> %d", playbookAuditsBefore, playbookAuditsAfter)
	}
	noticesAfterReject, err := env.store.ListNotices(ctx, cosID, "", 50)
	if err != nil || len(noticesAfterReject) != len(noticesBeforeReject) {
		t.Fatalf("rejected PUTs wrote notices: %d -> %d err=%v", len(noticesBeforeReject), len(noticesAfterReject), err)
	}
	rejectReplay, _, cancelRejectReplay := env.app.Bus().Subscribe(busBeforeReject, 128)
	cancelRejectReplay()
	for _, ev := range rejectReplay {
		if ev.Type == "playbook.updated" || ev.Type == "project.updated" {
			t.Fatalf("rejected PUT published %s", ev.Type)
		}
	}

	// Audits: actor boss, detail carries changed fields/summary, no full Playbook.
	var actor, detail string
	if err := env.db.QueryRow(
		`SELECT actor_id, detail FROM audit_log WHERE action = 'project.update' AND target = ? ORDER BY id DESC LIMIT 1`, projectID,
	).Scan(&actor, &detail); err != nil {
		t.Fatalf("project.update audit: %v", err)
	}
	if actor != "boss" || !strings.Contains(detail, "changed") || !strings.Contains(detail, "name") ||
		!strings.Contains(detail, "status") || !strings.Contains(detail, "archived") {
		t.Fatalf("project.update audit actor=%s detail=%s", actor, detail)
	}
	if err := env.db.QueryRow(
		`SELECT actor_id, detail FROM audit_log WHERE action = 'playbook.update' AND target = ? ORDER BY id DESC LIMIT 1`, projectID,
	).Scan(&actor, &detail); err != nil {
		t.Fatalf("playbook.update audit: %v", err)
	}
	if actor != "boss" || !strings.Contains(detail, "length") || !strings.Contains(detail, "preview") {
		t.Fatalf("playbook.update audit actor=%s detail=%s", actor, detail)
	}
	if strings.Contains(detail, "HTTP_TAIL_SECRET") || len(detail) > 1000 {
		t.Fatalf("playbook.update audit leaked full playbook: %s", detail)
	}

	// CoS received system notices for both Boss changes (message includes Boss + name/summary).
	notices, err := env.store.ListNotices(ctx, cosID, "", 50)
	if err != nil {
		t.Fatalf("list notices: %v", err)
	}
	var nameNotice, playbookNotice string
	for _, n := range notices {
		if n.Kind != "work.changed" {
			continue
		}
		var payload map[string]any
		if json.Unmarshal(n.Payload, &payload) != nil {
			t.Fatalf("notice payload invalid: %s", n.Payload)
		}
		msg, _ := payload["message"].(string)
		if strings.Contains(msg, "Boss") && strings.Contains(msg, "记账本") && (strings.Contains(msg, "名字") || strings.Contains(msg, "描述")) {
			nameNotice = msg
		}
		if strings.Contains(msg, "Boss") && strings.Contains(msg, "记账本二") && strings.Contains(msg, "Playbook") {
			playbookNotice = msg
		}
	}
	if nameNotice == "" {
		t.Fatalf("missing CoS project-change notice: %+v", notices)
	}
	if playbookNotice == "" {
		t.Fatalf("missing CoS playbook-change notice: %+v", notices)
	}

	// HTTP location validation + clearing via PATCH; second project via POST with node.
	if status, body = env.do(http.MethodPost, "/api/v1/projects", env.boss, map[string]any{"name": "x", "nodeId": nodeID}); status != http.StatusBadRequest {
		t.Fatalf("POST missing directory = %d %v, want 400", status, body)
	}
	if status, body = env.do(http.MethodPatch, "/api/v1/projects/"+projectID, env.boss, map[string]any{
		"nodeId": nodeID, "directory": "/srv/books",
	}); status != http.StatusBadRequest {
		t.Fatalf("PATCH mixed repo+machine = %d %v, want 400", status, body)
	}
	if status, body = env.do(http.MethodPatch, "/api/v1/projects/"+projectID, env.boss, map[string]any{
		"repoUrl": "", "defaultBranch": "", "nodeId": nodeID, "directory": "/srv/books",
	}); status != http.StatusOK {
		t.Fatalf("PATCH switch to machine = %d %v", status, body)
	}
	machinePatched := dataOf(t, body)["project"].(map[string]any)
	if machinePatched["nodeId"] != nodeID || machinePatched["directory"] != "/srv/books" || machinePatched["repoUrl"] != nil {
		t.Fatalf("machine-patched project = %v", machinePatched)
	}
	if status, body = env.do(http.MethodPatch, "/api/v1/projects/"+projectID, env.boss, map[string]any{
		"nodeId": "", "directory": "",
	}); status != http.StatusOK {
		t.Fatalf("PATCH clear location = %d %v", status, body)
	}
	cleared := dataOf(t, body)["project"].(map[string]any)
	if cleared["nodeId"] != nil || cleared["directory"] != nil {
		t.Fatalf("cleared project location = %v", cleared)
	}
	status, body = env.do(http.MethodPost, "/api/v1/projects", env.boss, map[string]any{
		"name": "机器项目", "nodeId": nodeID, "directory": "/srv/machine",
	})
	if status != http.StatusOK {
		t.Fatalf("POST machine project = %d %v", status, body)
	}
	machineProject := dataOf(t, body)["project"].(map[string]any)
	machineID := machineProject["id"].(string)
	if machineProject["nodeId"] != nodeID || machineProject["directory"] != "/srv/machine" {
		t.Fatalf("machine project = %v", machineProject)
	}
	// Cross-project isolation via HTTP.
	status, body = env.do(http.MethodGet, "/api/v1/projects/"+machineID+"/playbook", env.boss, nil)
	if status != http.StatusOK || dataOf(t, body)["content"] != starter {
		t.Fatalf("machine project playbook not isolated: %d %v", status, body)
	}
	if status, body = env.do(http.MethodGet, "/api/v1/projects/"+projectID+"/playbook", env.boss, nil); status != http.StatusOK || dataOf(t, body)["content"] != custom {
		t.Fatalf("first project playbook changed by second project: %d %v", status, body)
	}

	// Unarchive clears archivedAt.
	status, body = env.do(http.MethodPatch, "/api/v1/projects/"+projectID, env.boss, map[string]any{"status": "active"})
	if status != http.StatusOK {
		t.Fatalf("PATCH unarchive = %d %v", status, body)
	}
	active := dataOf(t, body)["project"].(map[string]any)
	if active["status"] != shared.ProjectActive || active["archivedAt"] != nil {
		t.Fatalf("active project = %v", active)
	}

	// Boss-only routes reject missing/leader tokens without writing.
	for _, tc := range []struct {
		method, path, token string
		body                any
		wantStatus          int
	}{
		{http.MethodPatch, "/api/v1/projects/" + projectID, "", map[string]any{"name": "nope"}, http.StatusUnauthorized},
		{http.MethodGet, "/api/v1/projects/" + projectID + "/playbook", "", nil, http.StatusUnauthorized},
		{http.MethodPut, "/api/v1/projects/" + projectID + "/playbook", "", map[string]any{"content": "nope"}, http.StatusUnauthorized},
		{http.MethodPatch, "/api/v1/projects/" + projectID, leaderToken, map[string]any{"name": "nope"}, http.StatusForbidden},
		{http.MethodGet, "/api/v1/projects/" + projectID + "/playbook", leaderToken, nil, http.StatusForbidden},
		{http.MethodPut, "/api/v1/projects/" + projectID + "/playbook", leaderToken, map[string]any{"content": "nope"}, http.StatusForbidden},
	} {
		if status, body := env.do(tc.method, tc.path, tc.token, tc.body); status != tc.wantStatus {
			t.Fatalf("%s %s token=%q = %d %v, want %d", tc.method, tc.path, tc.token, status, body, tc.wantStatus)
		}
	}
	if status, body = env.do(http.MethodGet, "/api/v1/projects/"+projectID+"/playbook", env.boss, nil); status != http.StatusOK || dataOf(t, body)["content"] != custom {
		t.Fatalf("rejected writes mutated playbook: %d %v", status, body)
	}
}
