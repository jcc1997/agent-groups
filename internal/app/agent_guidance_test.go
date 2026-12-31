package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/rooms"
	"agent-groups/internal/domain/shared"
)

// TestAgentFacingRequestCardGuidance pins the Agent-facing request/decision
// card contract on the tool surface. T3 (2026-12-27) showed Leaders and CoS
// only sending plain-text Final Rollups because neither the built-in guidance
// nor the room_say schema named the flat request/decision fields, leaving
// issues stuck at open.
func TestAgentFacingRequestCardGuidance(t *testing.T) {
	say := toolRegistry["room_say"].spec
	for _, want := range []string{
		`"kind":"handback"`, `"taskId"`, `"kind":"final_rollup"`, `"issueIds"`,
		`"kind":"proposal"`, `"type":"decision"`, `"request"`, `"approve"`,
		"同一条消息", "issue_update", "accepted",
	} {
		if !strings.Contains(say.Description, want) {
			t.Fatalf("room_say description missing %q", want)
		}
	}
	var schema struct {
		Properties struct {
			Messages struct {
				Items struct {
					Properties struct {
						Content struct {
							Description string `json:"description"`
						} `json:"content"`
					} `json:"properties"`
				} `json:"items"`
			} `json:"messages"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(say.InputSchema, &schema); err != nil {
		t.Fatalf("room_say schema is not valid JSON: %v", err)
	}
	contentDesc := schema.Properties.Messages.Items.Properties.Content.Description
	for _, want := range []string{`kind:"handback"`, `kind:"final_rollup"`, `kind:"proposal"`, `type:"decision"`, "issueIds", "approve", "同一条消息"} {
		if !strings.Contains(contentDesc, want) {
			t.Fatalf("room_say content schema missing %q: %s", want, contentDesc)
		}
	}

	update := toolRegistry["issue_update"].spec.Description
	for _, want := range []string{"accepted", "final_rollup", "decision"} {
		if !strings.Contains(update, want) {
			t.Fatalf("issue_update description missing %q", want)
		}
	}
}

// TestDocumentedRequestCardExamplesValidate pins that the exact flat card
// shapes documented in the common prompt and built-in skills parse and pass
// the real validation paths (a nested request object would fail here).
func TestDocumentedRequestCardExamplesValidate(t *testing.T) {
	requests := []struct {
		name    string
		role    string
		content string
		kind    string
	}{
		{"handback", shared.RoleNiuma, `[{"type":"request","kind":"handback","taskId":"task_1","body":"做完了"},"请确认"]`, shared.RequestKindHandback},
		{"final_rollup", shared.RoleLeader, `[{"type":"request","kind":"final_rollup","issueIds":["iss_1"],"body":"验收记录","url":"https://example.com"},"请验收"]`, shared.RequestKindFinalRollup},
		{"proposal", shared.RoleLeader, `[{"type":"request","kind":"proposal","title":"t","background":"b","desiredResult":"d","body":"b","projectId":"proj_1"}]`, shared.RequestKindProposal},
	}
	for _, tc := range requests {
		t.Run(tc.name, func(t *testing.T) {
			var content shared.Content
			if err := json.Unmarshal([]byte(tc.content), &content); err != nil {
				t.Fatalf("documented example does not parse: %v", err)
			}
			var part *shared.RequestContent
			for i := range content {
				if content[i].Type == shared.ContentTypeRequest {
					part = content[i].Request
				}
			}
			if part == nil {
				t.Fatalf("documented example has no request part: %s", tc.content)
			}
			if part.Kind != tc.kind {
				t.Fatalf("request kind = %q, want %q", part.Kind, tc.kind)
			}
			if serr := rooms.ValidateRequestPart(*part, tc.role); serr != nil {
				t.Fatalf("documented request rejected: %v", serr)
			}
		})
	}

	decisionCases := []struct {
		name    string
		content string
		wantErr bool
	}{
		{"approve", `[{"type":"decision","request":"msg_1","approve":true},"可以"]`, false},
		{"reject_with_reason", `[{"type":"decision","request":"msg_1","approve":false},"差一条"]`, false},
		{"reject_without_reason", `[{"type":"decision","request":"msg_1","approve":false}]`, true},
	}
	for _, tc := range decisionCases {
		t.Run(tc.name, func(t *testing.T) {
			var content shared.Content
			if err := json.Unmarshal([]byte(tc.content), &content); err != nil {
				t.Fatalf("documented decision does not parse: %v", err)
			}
			serr := rooms.ValidateDecisionContent(content, "content", 0)
			if tc.wantErr && serr == nil {
				t.Fatalf("expected validation error, got nil")
			}
			if !tc.wantErr && serr != nil {
				t.Fatalf("documented decision rejected: %v", serr)
			}
		})
	}
}

// TestAgentGuidanceNamingToolDescriptions pins #20 T1: the two agent creation
// entry points tell callers to omit name by default and let the internal names
// generator derive slug + display name; only an explicit display name from the
// CoS/Boss layer is passed. Both descriptions are returned by MCP tools/list to
// every role, so neither may name Boss (agent_create says "明确指定").
func TestAgentGuidanceNamingToolDescriptions(t *testing.T) {
	guidanceContainsAll(t, "agent_create description", toolRegistry["agent_create"].spec.Description,
		[]string{"省略 name", "names 生成器", "slug 与展示名", "Brave Alice", "除非明确指定显示名", "不要传 name", "不要自己编名字"},
		[]string{"Boss", "boss"})
	guidanceContainsAll(t, "worker_spawn description", toolRegistry["worker_spawn"].spec.Description,
		[]string{"省略 name", "names 生成器", "slug 与展示名", "Brave Alice", "除非 CoS 明确指定显示名", "不要传 name", "不要自己编名字"},
		[]string{"Boss", "boss"})

	guidanceContainsAll(t, "agent_create name schema", guidanceToolProps(t, "agent_create")["name"].Description,
		[]string{"可选", "除非明确指定显示名", "省略 name", "names 生成器", "按 slug 生成展示名", "Brave Alice", "不要自己编名字"},
		[]string{"Boss", "boss"})
	guidanceContainsAll(t, "worker_spawn name schema", guidanceToolProps(t, "worker_spawn")["name"].Description,
		[]string{"可选", "除非 CoS 明确指定显示名", "省略 name", "names 生成器", "按 slug 生成展示名", "Brave Alice", "不要自己编名字"},
		[]string{"Boss", "boss"})
}

func TestAgentCreateSchemaNamesOpenCodeAndModelFormat(t *testing.T) {
	create := toolRegistry["agent_create"].spec
	var schema struct {
		Properties map[string]struct {
			Description string `json:"description"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(create.InputSchema, &schema); err != nil {
		t.Fatalf("agent_create schema is not valid JSON: %v", err)
	}
	if got := schema.Properties["runtime"].Description; !strings.Contains(got, "opencode") {
		t.Fatalf("agent_create runtime description = %q, want opencode listed", got)
	}
	if got := schema.Properties["model"].Description; !strings.Contains(got, "node_list") || !strings.Contains(got, "provider/model") {
		t.Fatalf("agent_create model description = %q, want node_list + provider/model guidance", got)
	}
	if got := schema.Properties["provider"].Description; !strings.Contains(got, "OpenCode") {
		t.Fatalf("agent_create provider description = %q, want OpenCode scope noted", got)
	}
}

func TestAgentRuntimeValidationNamesOpenCode(t *testing.T) {
	for _, in := range []shared.CreateAgentInput{{}, {Runtime: "bogus"}} {
		err := agents.ValidateCreate(in)
		if err == nil {
			t.Fatalf("ValidateCreate(%+v) succeeded, want error", in)
		}
		if !strings.Contains(err.Error(), "opencode") {
			t.Fatalf("ValidateCreate(%+v) error = %q, want opencode listed", in, err.Error())
		}
	}
}

// TestAgentFacingPromptAndSkillGuidance pins the built-in guidance fixes from
// the static Agent-as-user review: a tool overview in the common prompt,
// interrupt as a room_say top-level parameter, task_create/task_assign and
// mentions-based routing for new tasks, task_read/playbook_read, agent_start
// after creating a leader, board tools for the whiteboard draft, duplicate
// checks for Proposals, Final Rollup evidence consistency, and issue_update
// Frame write-back.
func TestAgentFacingPromptAndSkillGuidance(t *testing.T) {
	common := agents.CommonPrompt()
	for _, want := range []string{
		"## 工具一览", "`room_say`", "`room_read`", "`task_create`", "`work_overview`",
		"`kb_search`", "`knowledge_list`", "`board_edit`", "`hub_search`",
		"`worker_spawn`", "`agent_start`", "`skill_update`", "`node_list`",
		"`page_router`", "`settings_update`", "`token_usage`",
	} {
		if !strings.Contains(common, want) {
			t.Fatalf("CommonPrompt missing tool overview entry %q", want)
		}
	}
	skillWants := map[string][]string{
		"talk-to-leaders":   {"`room_say` 的顶层参数 `interrupt: true`", "CoS 在 Leader 房", "Leader 在团队房", "`agent_get`", "`agent_list`", "`lastError`", "`agent_update`", "`agent_restart`", "`agent_continue`", "running/starting/stalled", "`worker_*`"},
		"lead-niuma":        {"`task_create`", "`task_assign`", "ownerAgentId 填该 Niuma 的 agentId", "`mentions: [niumaAgentId]`", "空 = 全体 Niuma", "文本里的「@名字」不路由", "`worker_list`", "`lastError`", "`worker_config`", "`worker_restart`", "`worker_continue`", "`worker_reset_session`", "`worker_archive`", "换节点/权限找 CoS"},
		"do-task":           {"`task_read`", "`playbook_read`", "taskId 填自己的任务"},
		"kickoff-project":   {"`agent_start`", "Niuma 创建即启动"},
		"advance-issue":     {"`issue_list`", "`hub_search`", "自检表", "交付范围", "字节数/sha", "issue 主分支", "不自行 merge main", "issue 验收请求"},
		"review-frame":      {"issue 主分支", "不新增 kind", "merge 成功才", "不进 main", "列全"},
		"write-frame":       {"`issue_update`", "只改 frame"},
		"chat-requirements": {"`board_edit`", "`board_read`"},
	}
	for id, wants := range skillWants {
		_, content := agents.SkillContent(id)
		for _, want := range wants {
			if !strings.Contains(content, want) {
				t.Fatalf("skill %q missing %q", id, want)
			}
		}
	}
	_, talk := agents.SkillContent("talk-to-leaders")
	if strings.Contains(talk, "用 `interrupt` 告诉") {
		t.Fatalf("talk-to-leaders still frames interrupt as a tool")
	}
	_, lead := agents.SkillContent("lead-niuma")
	for _, stale := range []string{"派 task 在主对话 @ 那位 Niuma", "主对话里不 @ 人"} {
		if strings.Contains(lead, stale) {
			t.Fatalf("lead-niuma still claims text @ routes assignment: %q", stale)
		}
	}
}

// TestCoSPageContextGuidance pins the PRD-02 stripped page-context contract:
// the Boss page context never reaches any agent, so CoS must confirm the
// current page with page_router action=current before acting on "this page",
// and only then push/replace. The shared tool descriptions are visible to
// every role, so page_router names the page without Boss-layer wording.
func TestCoSPageContextGuidance(t *testing.T) {
	spec := toolRegistry["page_router"].spec
	for _, want := range []string{"页面上下文不随消息送达", "先调 action=current", "push/replace"} {
		if !strings.Contains(spec.Description, want) {
			t.Fatalf("page_router description missing %q: %s", want, spec.Description)
		}
	}
	for _, banned := range []string{"Boss", "boss"} {
		if strings.Contains(spec.Description, banned) {
			t.Fatalf("page_router description must not name %q: %s", banned, spec.Description)
		}
	}
	var schema struct {
		Properties struct {
			Action struct {
				Description string `json:"description"`
			} `json:"action"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(spec.InputSchema, &schema); err != nil {
		t.Fatalf("page_router schema is not valid JSON: %v", err)
	}
	for _, want := range []string{"current", "当前页", "页面上下文不随消息送达"} {
		if !strings.Contains(schema.Properties.Action.Description, want) {
			t.Fatalf("page_router action description missing %q: %s", want, schema.Properties.Action.Description)
		}
	}
	if strings.Contains(schema.Properties.Action.Description, "Boss") {
		t.Fatalf("page_router action description must not name Boss: %s", schema.Properties.Action.Description)
	}
	if !strings.Contains(agents.CommonPrompt(), "页面上下文不随消息送达") {
		t.Fatalf("CommonPrompt missing page context rule")
	}
	if !strings.Contains(agents.CoSPrompt(), "Boss 的页面上下文不会附在消息里") {
		t.Fatalf("CoSPrompt missing page context rule")
	}
	for _, id := range []string{"show-boss-page", "chat-requirements"} {
		_, content := agents.SkillContent(id)
		for _, want := range []string{"页面上下文不会附在消息里", "`action=current`", "跨项目"} {
			if !strings.Contains(content, want) {
				t.Fatalf("skill %q missing %q", id, want)
			}
		}
	}
}

// TestTaskOwnerRoleGuards covers the task owner role guard: task_assign and
// task_update reject a runnable owner that is neither the caller itself nor a
// niuma (so Leaders/CoS are never assignees); task_create rejects a non-niuma
// explicit owner with a role error instead of the "not runnable" wording; self,
// empty and niuma assignments keep working.
func TestTaskOwnerRoleGuards(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderA, _, _ := env.createLeader("Role Leader A")
	leaderB, _, _ := env.createLeader("Role Leader B")
	cosID, _ := env.seedCoS()
	for _, id := range []string{leaderA, leaderB, cosID} {
		if err := env.store.UpdateAgentStatus(ctx, id, shared.AgentIdle, "sess-role", nowString()); err != nil {
			t.Fatalf("make %s idle: %v", id, err)
		}
	}
	worker, _, _ := env.spawnWorker(leaderA, map[string]any{"name": "Role Worker"})
	if err := env.store.UpdateAgentStatus(ctx, worker, shared.AgentIdle, "sess-role-w", nowString()); err != nil {
		t.Fatalf("make worker idle: %v", err)
	}
	proj, toolErr := env.createProjectAsBoss(t, map[string]any{"name": "role-guard"})
	if toolErr != nil {
		t.Fatalf("project create: %v", toolErr)
	}
	projectID := truthMap(t, proj)["id"].(string)
	issueOut, toolErr := env.issueCreateLegacy(leaderA, map[string]any{"projectId": projectID, "title": "role guard issue"})
	if toolErr != nil {
		t.Fatalf("issue create: %v", toolErr)
	}
	issueID := truthMap(t, issueOut)["id"].(string)
	taskOut, toolErr := env.callTool(leaderA, "task_create", map[string]any{"issueId": issueID, "title": "role guard task"})
	if toolErr != nil {
		t.Fatalf("task_create: %v", toolErr)
	}
	taskID := truthMap(t, taskOut)["id"].(string)

	requireRoleRejection := func(tag string, toolErr *shared.Error, checkTask bool) {
		t.Helper()
		if toolErr == nil || toolErr.Code != shared.CodeForbidden {
			t.Fatalf("%s: want FORBIDDEN, got %v", tag, toolErr)
		}
		if !strings.Contains(toolErr.Message, "task owner must be a niuma") {
			t.Fatalf("%s: message = %q, want role guidance", tag, toolErr.Message)
		}
		if strings.Contains(toolErr.Message, "not runnable") || strings.Contains(toolErr.Hint, "not runnable") {
			t.Fatalf("%s: role error still uses runnable wording: message=%q hint=%q", tag, toolErr.Message, toolErr.Hint)
		}
		if checkTask {
			task, found, err := env.store.GetTask(ctx, taskID)
			if err != nil || !found {
				t.Fatalf("%s: get task found=%v err=%v", tag, found, err)
			}
			if task.OwnerAgentID != leaderA || task.Status != shared.TaskBacklog {
				t.Fatalf("%s changed task: %+v", tag, task)
			}
			if got := truthAuditDetails(t, env, "task.assign", taskID); len(got) != 0 {
				t.Fatalf("%s wrote task.assign audit: %v", tag, got)
			}
			if got := truthAuditDetails(t, env, "task.assign.rejected", taskID); len(got) != 0 {
				t.Fatalf("%s wrote task.assign.rejected audit: %v", tag, got)
			}
		}
	}

	for _, tc := range []struct{ name, actor, owner string }{
		{"leader task_assign to runnable leader", leaderA, leaderB},
		{"leader task_assign to runnable cos", leaderA, cosID},
		{"cos task_assign to runnable leader", cosID, leaderB},
	} {
		_, toolErr := env.callTool(tc.actor, "task_assign", map[string]any{"taskId": taskID, "ownerAgentId": tc.owner})
		requireRoleRejection(tc.name, toolErr, true)
	}
	for _, tc := range []struct{ name, actor, owner string }{
		{"leader task_update to runnable leader", leaderA, leaderB},
		{"leader task_update to runnable cos", leaderA, cosID},
		{"cos task_update to runnable leader", cosID, leaderB},
	} {
		_, toolErr := env.callTool(tc.actor, "task_update", map[string]any{"taskId": taskID, "ownerAgentId": tc.owner})
		requireRoleRejection(tc.name, toolErr, true)
	}

	beforeTasks, _ := env.store.ListTasks(ctx, issueID)
	for _, tc := range []struct{ name, actor, owner string }{
		{"leader task_create owner=leader", leaderA, leaderB},
		{"leader task_create owner=cos", leaderA, cosID},
		{"cos task_create owner=leader", cosID, leaderB},
		{"cos task_create owner=cos", cosID, cosID},
	} {
		_, toolErr := env.callTool(tc.actor, "task_create", map[string]any{
			"issueId": issueID, "title": tc.name, "ownerAgentId": tc.owner,
		})
		requireRoleRejection(tc.name, toolErr, false)
	}
	afterTasks, _ := env.store.ListTasks(ctx, issueID)
	if len(afterTasks) != len(beforeTasks) {
		t.Fatalf("rejected task_create created tasks: %d -> %d", len(beforeTasks), len(afterTasks))
	}

	// Self / empty / niuma semantics remain intact.
	taskOwner := func(tag string, out any, toolErr *shared.Error, wantOwner, wantStatus string) {
		t.Helper()
		if toolErr != nil {
			t.Fatalf("%s: %v", tag, toolErr)
		}
		m := truthMap(t, out)
		gotOwner, _ := m["ownerAgentId"].(string)
		if gotOwner != wantOwner || m["status"] != wantStatus {
			t.Fatalf("%s: owner=%q status=%v, want owner=%q status=%s (out=%v)", tag, gotOwner, m["status"], wantOwner, wantStatus, m)
		}
	}
	assignedSelf, toolErr := env.callTool(leaderA, "task_assign", map[string]any{"taskId": taskID, "ownerAgentId": leaderA})
	taskOwner("task_assign self", assignedSelf, toolErr, leaderA, shared.TaskInProgress)
	cleared, toolErr := env.callTool(leaderA, "task_assign", map[string]any{"taskId": taskID, "ownerAgentId": ""})
	taskOwner("task_assign clear", cleared, toolErr, "", shared.TaskBacklog)
	assignedNiuma, toolErr := env.callTool(leaderA, "task_assign", map[string]any{"taskId": taskID, "ownerAgentId": worker})
	taskOwner("task_assign niuma", assignedNiuma, toolErr, worker, shared.TaskInProgress)
	updatedSelf, toolErr := env.callTool(leaderA, "task_update", map[string]any{"taskId": taskID, "ownerAgentId": leaderA})
	taskOwner("task_update self", updatedSelf, toolErr, leaderA, shared.TaskInProgress)
	updatedClear, toolErr := env.callTool(leaderA, "task_update", map[string]any{"taskId": taskID, "ownerAgentId": ""})
	taskOwner("task_update clear", updatedClear, toolErr, "", shared.TaskBacklog)
	updatedNiuma, toolErr := env.callTool(leaderA, "task_update", map[string]any{"taskId": taskID, "ownerAgentId": worker})
	taskOwner("task_update niuma", updatedNiuma, toolErr, worker, shared.TaskInProgress)
}

// TestKBIndexRequiresLeaderOrCos pins kb_index as a write-side project
// knowledge operation: niuma is rejected, Leader and CoS can rebuild the index.
func TestKBIndexRequiresLeaderOrCos(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("KB Leader")
	workerID, _, _ := env.spawnWorker(leaderID, map[string]any{"name": "KB Worker"})
	cosID, _ := env.seedCoS()
	proj, toolErr := env.createProjectAsBoss(t, map[string]any{"name": "kb-index"})
	if toolErr != nil {
		t.Fatalf("project create: %v", toolErr)
	}
	projectID := truthMap(t, proj)["id"].(string)
	if _, toolErr := env.callTool(workerID, "kb_index", map[string]any{"projectId": projectID}); toolErr == nil || toolErr.Code != shared.CodeToolForbidden {
		t.Fatalf("niuma kb_index: want TOOL_FORBIDDEN, got %v", toolErr)
	}
	for _, actor := range []string{leaderID, cosID} {
		if _, toolErr := env.callTool(actor, "kb_index", map[string]any{"projectId": projectID}); toolErr != nil {
			t.Fatalf("kb_index as %s: %v", actor, toolErr)
		}
	}
}

type guidanceSchemaProp struct {
	Description string `json:"description"`
	Type        string `json:"type"`
}

func guidanceToolProps(t *testing.T, name string) map[string]guidanceSchemaProp {
	t.Helper()
	def, ok := toolRegistry[name]
	if !ok {
		t.Fatalf("tool %s not registered", name)
	}
	var schema struct {
		Properties map[string]guidanceSchemaProp `json:"properties"`
	}
	if err := json.Unmarshal(def.spec.InputSchema, &schema); err != nil {
		t.Fatalf("%s schema is not valid JSON: %v", name, err)
	}
	return schema.Properties
}

func guidanceContainsAll(t *testing.T, label, text string, wants, banned []string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Fatalf("%s missing %q: %q", label, want, text)
		}
	}
	for _, bad := range banned {
		if strings.Contains(text, bad) {
			t.Fatalf("%s must not contain %q: %q", label, bad, text)
		}
	}
}

// TestAgentFacingToolDescriptionsAndHints pins the tool descriptions, schema
// descriptions, role hints and error hints fixed by the static review.
func TestAgentFacingToolDescriptionsAndHints(t *testing.T) {
	say := toolRegistry["room_say"].spec.Description
	guidanceContainsAll(t, "room_say description", say,
		[]string{
			"空 = 全体 Niuma", "文本「@名字」不参与路由", "强制召回房间里的 Leader",
			"notice 仅 Leader 在 Leader 房", "handback 仅 Niuma", "final_rollup、proposal 仅 Leader",
			"decision 由请求接收方发", "CoS 的 mentions", "顶层参数 interrupt",
		},
		[]string{"mentions 仅由 boss/cos 触发强制召回 Leader", "Boss", "boss/cos"},
	)
	sayProps := guidanceToolProps(t, "room_say")
	guidanceContainsAll(t, "room_say mentions schema", sayProps["mentions"].Description,
		[]string{"空 = 全体 Niuma", "文本「@名字」不路由", "强制召回房间里的 Leader", "CoS 的 mentions"},
		[]string{"仅 boss/cos 的 mention 生效", "Boss", "boss/cos"},
	)
	rawSaySchema := string(toolRegistry["room_say"].spec.InputSchema)
	guidanceContainsAll(t, "room_say kind schema", rawSaySchema,
		[]string{`"kind":{"type":"string","enum":["text","notice"]`, "notice（仅 Leader 在 Leader 房，且仅 Leader 可发）"}, nil)
	guidanceContainsAll(t, "room_say interrupt schema", sayProps["interrupt"].Description,
		[]string{"顶层参数", "CoS 在 Leader 房", "Leader 在团队房"}, nil)

	guidanceContainsAll(t, "room_read description", toolRegistry["room_read"].spec.Description,
		[]string{"当前 site 房间"}, []string{"直聊"})
	guidanceContainsAll(t, "room_read room schema", guidanceToolProps(t, "room_read")["room"].Description,
		[]string{"当前 site 房间"}, []string{"直聊"})

	guidanceContainsAll(t, "worker_list description", toolRegistry["worker_list"].spec.Description,
		[]string{"leader 专用"}, nil)
	guidanceContainsAll(t, "worker_list status schema", guidanceToolProps(t, "worker_list")["status"].Description,
		[]string{"created|starting|idle|running|stalled|stopped|error|archived"}, nil)
	spawnProps := guidanceToolProps(t, "worker_spawn")
	for _, field := range []string{"provider", "roleTemplate"} {
		if spawnProps[field].Description == "" {
			t.Fatalf("worker_spawn schema missing %s description", field)
		}
	}
	for _, tool := range []string{"agent_create", "agent_update", "worker_spawn"} {
		if _, ok := guidanceToolProps(t, tool)["customSkills"]; ok {
			t.Fatalf("%s schema still advertises legacy customSkills (not rendered)", tool)
		}
	}

	for _, tool := range []string{"knowledge_list", "knowledge_read", "knowledge_search"} {
		guidanceContainsAll(t, tool+" description", toolRegistry[tool].spec.Description,
			[]string{"Niuma 不可读", "共享根", "root=project 与 kb_", "kb_* 是项目知识快捷入口"},
			[]string{"Boss", "boss 根"})
	}
	guidanceContainsAll(t, "knowledge_write description", toolRegistry["knowledge_write"].spec.Description,
		[]string{"agent 根任意角色可写本人目录", "共享根/project 根仅 Leader/CoS 可写", "root=project 与 kb_write", "kb_* 是项目知识快捷入口"},
		[]string{"Boss", "boss 根"})
	guidanceContainsAll(t, "knowledge_append description", toolRegistry["knowledge_append"].spec.Description,
		[]string{"agent 根任意角色可写本人目录", "共享根/project 根仅 Leader/CoS 可写", "root=project 与 kb_write"},
		[]string{"Boss", "boss 根"})
	guidanceContainsAll(t, "knowledge_delete description", toolRegistry["knowledge_delete"].spec.Description,
		[]string{"agent 根任意角色可删本人目录", "共享根/project 根仅 Leader/CoS 可删", "root=project 与 kb_delete"},
		[]string{"Boss", "boss 根"})
	for _, tool := range []string{"kb_search", "kb_read", "kb_context"} {
		guidanceContainsAll(t, tool+" description", toolRegistry[tool].spec.Description,
			[]string{"任意角色可读", "同一项目知识库", "kb_* 是项目知识快捷入口"}, nil)
	}
	for _, tool := range []string{"kb_write", "kb_delete", "kb_index"} {
		guidanceContainsAll(t, tool+" description", toolRegistry[tool].spec.Description,
			[]string{"Leader/CoS", "同一项目知识库"}, nil)
	}
	if !strings.Contains(toolRegistry["kb_index"].spec.Description, "仅 Leader/CoS") {
		t.Fatalf("kb_index description missing role restriction: %s", toolRegistry["kb_index"].spec.Description)
	}

	slug := guidanceToolProps(t, "skill_update")["slug"].Description
	guidanceContainsAll(t, "skill_update slug schema", slug,
		[]string{"leader 可改任何 leader 创建的技能", "cos 可改除 platform 外任何技能"},
		[]string{"仅能改自己创建的技能"},
	)

	for _, status := range []string{shared.IssueAccepted, shared.IssueClosed} {
		for name, serr := range map[string]*shared.Error{
			"create": validateIssueCreateStatus(status),
			"update": validateIssueUpdateStatus(status),
		} {
			if serr == nil || serr.Code != shared.CodeConflict {
				t.Fatalf("issue %s %s: want CONFLICT, got %v", name, status, serr)
			}
			guidanceContainsAll(t, "issue "+name+" status hint", serr.Hint,
				[]string{"final_rollup", "room_say", "decision", "CoS"},
				[]string{"submit acceptance", "acceptance", "Boss"})
		}
	}

	env := newAppEnv(t)
	notCaughtUp := env.app.sayNotCaughtUpError(context.Background(), shared.Agent{}, []shared.Message{{
		ID: "msg_blocking", RoomID: "room_not_caught_up", Seq: 4,
	}}, "")
	guidanceContainsAll(t, "NOT_CAUGHT_UP hint", notCaughtUp.Hint,
		[]string{"details.messages", "blocking new message", "already marked read", "room_say", "room_read", "roomId", "room_not_caught_up", "reply_to"},
		[]string{"wait", "restart", "CoS", "cursor", "dead-letter", "envelope", "delivery", "room_enter", "agent_retry", "switch_model", "memory_capture"},
	)
	if strings.Index(notCaughtUp.Hint, "room_say") > strings.Index(notCaughtUp.Hint, "room_read") {
		t.Fatalf("NOT_CAUGHT_UP hint should lead with room_say (direct reply) before room_read: %q", notCaughtUp.Hint)
	}
	guidanceContainsAll(t, "delivery.failed hint", deliveryFailureHint,
		[]string{"未丢弃", "不会自动", "按管理链", "lead-niuma", "talk-to-leaders", "Niuma 找自己的 Leader"},
		noticeHintStepToolWords,
	)
}

// noticeHintStepToolWords are the recovery-step tool names (and Boss) that
// agent.error / delivery.failed hints must no longer expand: the hints keep
// only event facts plus a short skill reference, while the recovery steps
// live in the role prompts and skills.
var noticeHintStepToolWords = []string{
	"worker_config", "worker_continue", "worker_restart", "worker_start", "worker_list",
	"node_list", "agent_update", "agent_continue", "agent_restart", "agent_get", "agent_start",
	"delivery_requeue", "switch_model", "agent_retry", "memory_capture", "Boss",
}

// TestDeliveryFailureHint pins that the delivery.failed hint is shortened to
// the event facts (not dropped; no auto-restart/reassign/replay) plus a short
// skill reference, without expanding recovery tools or naming Boss.
func TestDeliveryFailureHint(t *testing.T) {
	guidanceContainsAll(t, "delivery.failed hint", deliveryFailureHint,
		[]string{"未丢弃", "不会自动", "重启", "改派", "重放", "按管理链", "lead-niuma", "talk-to-leaders", "Niuma 找自己的 Leader"},
		noticeHintStepToolWords,
	)
}

// TestDeliveryRequeueHintsAreExecutable pins AG-06: the delivery_requeue
// rejections name the actual target agent, current site room and delivery
// room with their ids, say who must call room_enter (only a Leader can; a
// Niuma cannot) or send a new message via room_say, and never tell the CoS
// caller to enter the delivery room itself.
func TestDeliveryRequeueHintsAreExecutable(t *testing.T) {
	ctx := context.Background()

	t.Run("site mismatch for leader", func(t *testing.T) {
		f := setupDeadLettered(t, nil)
		secID, _ := f.env.seedCoS()
		otherRoom := f.env.createSharedRoom(t, "Other Site", f.agentID)
		if _, err := f.env.app.RoomEnter(ctx, f.agentID, otherRoom); err != nil {
			t.Fatalf("move leader site: %v", err)
		}
		agent, found, err := f.env.store.GetAgent(ctx, f.agentID)
		if err != nil || !found {
			t.Fatalf("get agent: found=%v err=%v", found, err)
		}
		deliveryRoom, found, err := f.env.store.GetRoom(ctx, f.roomID)
		if err != nil || !found {
			t.Fatalf("get delivery room: found=%v err=%v", found, err)
		}
		_, toolErr := f.env.callTool(secID, "delivery_requeue", map[string]any{"deliveryId": f.rowID})
		if toolErr == nil || toolErr.Code != shared.CodeConflict {
			t.Fatalf("delivery_requeue with site mismatch = %v, want CONFLICT", toolErr)
		}
		guidanceContainsAll(t, "delivery_requeue site mismatch hint", toolErr.Hint,
			[]string{
				agent.Name, "agentId=" + f.agentID, agent.ID,
				"site room", f.roomID, otherRoom, "Other Site",
				"delivery room", deliveryRoom.Title,
				"room_enter", `"roomId":"` + f.roomID + `"`,
				"room_say", "new message",
				"delivery_requeue", f.rowID, "nothing was changed",
			},
			[]string{"enter the delivery room first"},
		)
		if strings.Index(toolErr.Hint, "room_enter") > strings.Index(toolErr.Hint, "room_say") {
			t.Fatalf("site mismatch hint should offer room_enter before resending: %q", toolErr.Hint)
		}
		row, found, err := f.env.store.GetDelivery(ctx, f.rowID)
		if err != nil || !found || row.Status != shared.DeliveryFailed {
			t.Fatalf("rejected requeue changed the dead-letter row: found=%v err=%v row=%+v", found, err, row)
		}
	})

	t.Run("agent not runnable", func(t *testing.T) {
		f := setupDeadLettered(t, nil)
		secID, _ := f.env.seedCoS()
		if err := f.env.store.UpdateAgentStatus(ctx, f.agentID, shared.AgentError, "sess-bp", nowString()); err != nil {
			t.Fatalf("set agent error: %v", err)
		}
		_, toolErr := f.env.callTool(secID, "delivery_requeue", map[string]any{"deliveryId": f.rowID})
		if toolErr == nil || toolErr.Code != shared.CodeConflict {
			t.Fatalf("delivery_requeue to error agent = %v, want CONFLICT", toolErr)
		}
		guidanceContainsAll(t, "delivery_requeue not runnable hint", toolErr.Hint,
			[]string{"agentId=" + f.agentID, "agent_continue", "agent_restart", `"agentId":"` + f.agentID + `"`, f.rowID, "nothing was changed"},
			[]string{"start or recover the agent first"},
		)
	})

	t.Run("node checkpoint unknown", func(t *testing.T) {
		f := setupDeadLettered(t, nil)
		secID, _ := f.env.seedCoS()
		f.env.app.broker.applySnapshot(f.nodeID, nil)
		_, toolErr := f.env.callTool(secID, "delivery_requeue", map[string]any{"deliveryId": f.rowID})
		if toolErr == nil || toolErr.Code != shared.CodeConflict {
			t.Fatalf("requeue without node projection = %v, want CONFLICT", toolErr)
		}
		guidanceContainsAll(t, "delivery_requeue unknown checkpoint hint", toolErr.Hint,
			[]string{"agentId=" + f.agentID, "node_list", f.nodeID, "delivery_requeue", f.rowID, "new message", "roomId=" + f.roomID, "nothing was changed"},
			[]string{"wait for the node snapshot"},
		)
	})
}

// TestRoomEnterNiumaHintIsActionable pins the niuma side of AG-06: a rejected
// room_enter tells the Niuma what it can do instead of just refusing.
func TestRoomEnterNiumaHintIsActionable(t *testing.T) {
	e := newM7Env(t)
	leaderID, _ := e.createLeader("Room Leader")
	niumaID, officeRoom := e.createNiuma(leaderID, "Room Niuma")
	_, toolErr := e.callTool(niumaID, "room_enter", map[string]any{"roomId": officeRoom})
	if toolErr == nil || toolErr.Code != shared.CodeForbidden {
		t.Fatalf("niuma room_enter = %v, want FORBIDDEN", toolErr)
	}
	guidanceContainsAll(t, "niuma room_enter hint", toolErr.Hint,
		[]string{"niuma cannot room_enter", "room_read", "room_say", "team room", "Leader"},
		[]string{"room_enter first", "CoS"},
	)
}

// TestDeliveryRequeueSiteHintPerRole pins the role-specific action in the
// AG-06 site mismatch hint: a Leader can call room_enter itself, a Niuma is
// fixed to its team room and must receive a new message instead.
func TestDeliveryRequeueSiteHintPerRole(t *testing.T) {
	site := shared.Room{ID: "room_site", Title: "Team Room"}
	delivery := shared.Room{ID: "room_delivery", Title: "Delivery Room"}
	siteID, siteTitle, deliveryID, deliveryTitle := site.ID, site.Title, delivery.ID, delivery.Title
	commonWants := []string{siteID, siteTitle, deliveryID, deliveryTitle, "delivery_requeue", "dlv_1", "nothing was changed"}

	leaderHint := deliveryRequeueSiteHint(shared.Agent{ID: "agent_leader", Role: shared.RoleLeader, Name: "Hana"}, siteID, siteTitle, deliveryID, deliveryTitle, "dlv_1")
	guidanceContainsAll(t, "delivery_requeue leader hint", leaderHint,
		append(append([]string{}, commonWants...), "Hana", "agentId=agent_leader", "site room", "delivery room", "room_enter", `"roomId":"room_delivery"`, "room_say", "new message", "deliveryId"),
		[]string{"enter the delivery room first"},
	)

	niumaHint := deliveryRequeueSiteHint(shared.Agent{ID: "agent_niuma", Role: shared.RoleNiuma, Name: "Nia"}, siteID, siteTitle, deliveryID, deliveryTitle, "dlv_1")
	guidanceContainsAll(t, "delivery_requeue niuma hint", niumaHint,
		append(append([]string{}, commonWants...), "Nia", "agentId=agent_niuma", "cannot room_enter", "team room", "room_say", "new message", "roomId="+siteID),
		[]string{"enter the delivery room first", "Have Nia call room_enter"},
	)

	unaddressed := deliveryRequeueUnaddressedHint(shared.Agent{ID: "agent_niuma", Role: shared.RoleNiuma, Name: "Nia"}, siteID, siteTitle)
	guidanceContainsAll(t, "delivery_requeue unaddressed hint", unaddressed,
		[]string{"Nia", "agentId=agent_niuma", siteID, siteTitle, "not addressed", "room_say", "roomId=" + siteID, `mentions:["agent_niuma"]`, "nothing was changed"},
		[]string{"enter the delivery room first", "room_enter"},
	)
}

// TestAgentHintsPutExecutablePathsBeforeBossSteps pins AG-16: Agent-visible
// rejections name the tool the caller can actually run (and the parameters /
// ids it needs) first, and only then point to a CoS/management UI step when
// that is the only path left. Team-visible hints never name Boss (AG-14).
func TestAgentHintsPutExecutablePathsBeforeBossSteps(t *testing.T) {
	ctx := context.Background()
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("Hint Leader")
	cosID, _ := env.seedCoS()

	// Non-CoS callers of agent_* are sent to worker_* / CoS, not an HTTP API.
	_, toolErr := env.callTool(leaderID, "agent_list", map[string]any{})
	if toolErr == nil || toolErr.Code != shared.CodeToolForbidden {
		t.Fatalf("leader agent_list = %v, want TOOL_FORBIDDEN", toolErr)
	}
	guidanceContainsAll(t, "agent_* non-cos hint", toolErr.Hint,
		[]string{"worker_list", "worker_config", "worker_spawn", "worker_start", "CoS", "ask the CoS to make this change"},
		[]string{"HTTP API", "leaders/niuma keep", "Boss", "boss", "Settings"},
	)
	if strings.Index(toolErr.Hint, "worker_list") > strings.Index(toolErr.Hint, "ask the CoS") {
		t.Fatalf("agent_* non-cos hint should lead with agent tools: %q", toolErr.Hint)
	}

	// Creating the singleton cos is a one-time onboarding step; inspect first.
	_, toolErr = env.callTool(cosID, "agent_create", map[string]any{"role": "cos", "name": "S2", "runtime": "dsh"})
	if toolErr == nil || toolErr.Code != shared.CodeCoSExists {
		t.Fatalf("agent_create cos = %v, want COS_EXISTS", toolErr)
	}
	guidanceContainsAll(t, "agent_create cos hint", toolErr.Hint,
		[]string{"agent_create", "leader|niuma", "agent_list", `"role":"cos"`, "agent_get", "POST /api/v1/cos", "onboarding step 06"},
		[]string{"use POST /api/v1/cos (onboarding step 06); agent_create only supports", "Boss", "boss"},
	)
	if strings.Index(toolErr.Hint, "agent_list") > strings.Index(toolErr.Hint, "POST /api/v1/cos") {
		t.Fatalf("agent_create cos hint should offer agent_list before the HTTP path: %q", toolErr.Hint)
	}

	// allowCreateNiuma=false: CoS agent_update path first, then ask the CoS.
	if _, err := env.app.UpdateAgentConfig(ctx, leaderID, []byte(`{"permissions":{"allowCreateNiuma":false}}`)); err != nil {
		t.Fatalf("disable allowCreateNiuma: %v", err)
	}
	_, toolErr = env.callTool(leaderID, "worker_spawn", map[string]any{"name": "n1", "runtime": shared.RuntimeFake})
	if toolErr == nil || toolErr.Code != shared.CodeToolForbidden {
		t.Fatalf("worker_spawn allowCreateNiuma=false = %v, want TOOL_FORBIDDEN", toolErr)
	}
	guidanceContainsAll(t, "worker_spawn allowCreateNiuma hint", toolErr.Hint,
		[]string{"agent_update", `"agentId":"` + leaderID + `"`, `"allowCreateNiuma":true`, leaderID, "CoS", "ask the CoS"},
		[]string{"boss can enable", "Boss", "boss", "Settings"},
	)
	if strings.Index(toolErr.Hint, "agent_update") > strings.Index(toolErr.Hint, "ask the CoS") {
		t.Fatalf("allowCreateNiuma hint should offer agent_update before asking the CoS: %q", toolErr.Hint)
	}

	// max_niuma: free a slot with worker_stop/worker_archive or CoS agent_update.
	if _, err := env.app.UpdateAgentConfig(ctx, leaderID, []byte(`{"permissions":{"allowCreateNiuma":true,"maxNiuma":1}}`)); err != nil {
		t.Fatalf("set maxNiuma: %v", err)
	}
	_, _, _ = env.spawnWorker(leaderID, map[string]any{"name": "n1", "runtime": shared.RuntimeFake})
	_, toolErr = env.callTool(leaderID, "worker_spawn", map[string]any{"name": "n2", "runtime": shared.RuntimeFake})
	if toolErr == nil || toolErr.Code != shared.CodeConflict {
		t.Fatalf("second worker_spawn = %v, want CONFLICT", toolErr)
	}
	guidanceContainsAll(t, "max_niuma hint", toolErr.Hint,
		[]string{"worker_list", "worker_stop", "worker_archive", "agentId", "agent_update", "leaderId", `"maxNiuma"`, "CoS", "ask the CoS"},
		[]string{"boss/cos", "ask the boss/cos", "Boss", "boss", "Settings"},
	)
	if strings.Index(toolErr.Hint, "agent_update") > strings.Index(toolErr.Hint, "ask the CoS") {
		t.Fatalf("max_niuma hint should offer agent_update before asking the CoS: %q", toolErr.Hint)
	}

	// Incompatible node: agent can pick another nodeId; CoS/management step last.
	incompatErr, ok := shared.AsError(nodeIncompatibleError(shared.Node{ID: "node_old", Name: "old-node", Version: "v1.0.0"}))
	if !ok {
		t.Fatalf("nodeIncompatibleError is not a structured error")
	}
	guidanceContainsAll(t, "node compatibility hint", incompatErr.Hint,
		[]string{"node_list", "nodeId", "node_old", "compatible", "ask the CoS", "Settings → 执行节点 → 更新", "/update"},
		[]string{"update the node first", "Boss", "boss"},
	)
	if strings.Index(incompatErr.Hint, "node_list") > strings.Index(incompatErr.Hint, "ask the CoS") {
		t.Fatalf("node compatibility hint should offer node_list before asking the CoS: %q", incompatErr.Hint)
	}

	// No online node: node_list first, then ask the CoS to start/join a node.
	noNode := newNodeModeEnv(t)
	_, err := noNode.app.defaultNodeID(ctx)
	serr, ok := shared.AsError(err)
	if !ok || serr.Code != shared.CodeNodeOffline {
		t.Fatalf("defaultNodeID without nodes = %v, want NODE_OFFLINE", err)
	}
	guidanceContainsAll(t, "no online node hint", serr.Hint,
		[]string{"node_list", "nodeId", "ask the CoS", "ag-node", "Setup step 05", "Settings → 执行节点"},
		[]string{"start or join an ag-node first", "Boss", "boss"},
	)
	if strings.Index(serr.Hint, "node_list") > strings.Index(serr.Hint, "ask the CoS") {
		t.Fatalf("no online node hint should offer node_list before asking the CoS: %q", serr.Hint)
	}

	// Multiple online nodes: node_list + nodeId, not a UI creation form.
	addTestNode(t, noNode, "node-a", fakeCaps, nil)
	addTestNode(t, noNode, "node-b", fakeCaps, nil)
	_, err = noNode.app.defaultNodeID(ctx)
	serr, ok = shared.AsError(err)
	if !ok || serr.Code != shared.CodeBadArg {
		t.Fatalf("defaultNodeID with multiple nodes = %v, want BAD_ARG", err)
	}
	guidanceContainsAll(t, "multiple nodes hint", serr.Hint,
		[]string{"node_list", "nodeId", "online"},
		[]string{"create form"},
	)
}

// TestAgentErrorNoticeHintsByRecipientRole pins the management-chain hint on
// agent.error notices: each recipient branch keeps only the event fact, its
// management-chain ownership and a short skill reference; recovery steps and
// tool names live in role prompts/skills, and no hint names them or Boss.
func TestAgentErrorNoticeHintsByRecipientRole(t *testing.T) {
	banned := noticeHintStepToolWords
	leaderHint := agentErrorNoticeHint(shared.RoleNiuma, shared.RoleLeader)
	guidanceContainsAll(t, "niuma->leader hint", leaderHint,
		[]string{"你名下 Niuma 出错", "按管理链", "lead-niuma", "「Niuma 出错」"}, banned)

	cosNiumaHint := agentErrorNoticeHint(shared.RoleNiuma, shared.RoleCoS)
	guidanceContainsAll(t, "niuma->cos hint", cosNiumaHint,
		[]string{"已通知它的 Leader", "talk-to-leaders", "「Niuma 出错」", "兜底"}, banned)

	cosLeaderHint := agentErrorNoticeHint(shared.RoleLeader, shared.RoleCoS)
	guidanceContainsAll(t, "leader->cos hint", cosLeaderHint,
		[]string{"按管理链", "由你处理", "talk-to-leaders", "「Leader 没回 / 出错」"}, banned)

	defaultHint := agentErrorNoticeHint("", "")
	guidanceContainsAll(t, "default hint", defaultHint,
		[]string{"按管理链", "Niuma 找 Leader", "Leader 找 CoS"}, banned)

	if leaderHint == cosNiumaHint || cosNiumaHint == cosLeaderHint || leaderHint == cosLeaderHint {
		t.Fatalf("role hints must stay distinct: leader=%q cosNiuma=%q cosLeader=%q", leaderHint, cosNiumaHint, cosLeaderHint)
	}
}

// TestAgentErrorNoticePayloadHintPerRecipient pins that one Niuma error
// episode writes distinct per-recipient hints: the Leader notice keeps the
// event fact + lead-niuma reference while the CoS notice keeps "already
// notified its Leader" + talk-to-leaders fallback, without expanding tools.
func TestAgentErrorNoticePayloadHintPerRecipient(t *testing.T) {
	f := newManagerFixture(t)
	managerInjectError(t, f.env, f.niumaA)

	payloadHint := func(agentID string) string {
		t.Helper()
		waitUntil(t, "agent.error notice for "+agentID, func() bool {
			return len(agentErrorNotices(t, f.env, agentID)) == 1
		})
		var payload map[string]any
		if err := json.Unmarshal(agentErrorNotices(t, f.env, agentID)[0].Payload, &payload); err != nil {
			t.Fatalf("notice payload: %v", err)
		}
		hint, _ := payload["hint"].(string)
		if hint == "" {
			t.Fatalf("notice payload missing hint: %v", payload)
		}
		return hint
	}
	leaderHint := payloadHint(f.leaderA)
	cosHint := payloadHint(f.cosID)
	guidanceContainsAll(t, "niuma error leader notice hint", leaderHint,
		[]string{"你名下 Niuma 出错", "按管理链", "lead-niuma", "「Niuma 出错」"},
		noticeHintStepToolWords)
	guidanceContainsAll(t, "niuma error cos notice hint", cosHint,
		[]string{"已通知它的 Leader", "talk-to-leaders", "「Niuma 出错」", "兜底"},
		noticeHintStepToolWords)
	if leaderHint == cosHint {
		t.Fatalf("leader and cos notices share one hint, want role-specific hints")
	}
}

// TestCommonPromptToolOverviewRegistered pins that every tool named in the
// common prompt's tool overview is registered and that the manager tools are
// all listed with the right role wording.
func TestCommonPromptToolOverviewRegistered(t *testing.T) {
	common := agents.CommonPrompt()
	idx := strings.Index(common, "## 工具一览")
	if idx < 0 {
		t.Fatalf("CommonPrompt missing 工具一览")
	}
	section := common[idx:]
	if end := strings.Index(section, "\n## "); end > 0 {
		section = section[:end]
	}
	seen := map[string]bool{}
	parts := strings.Split(section, "`")
	for i := 1; i < len(parts); i += 2 {
		name := strings.TrimSpace(parts[i])
		if name == "" || strings.HasSuffix(name, "*") {
			continue
		}
		seen[name] = true
		if _, ok := toolRegistry[name]; !ok {
			t.Fatalf("CommonPrompt tool overview names unregistered tool %q", name)
		}
	}
	for _, tool := range []string{
		"worker_config", "worker_start", "worker_restart", "worker_continue", "worker_reset_session", "worker_archive",
		"agent_restart", "agent_continue", "agent_reset_session", "agent_delete",
	} {
		if !seen[tool] {
			t.Fatalf("CommonPrompt tool overview missing manager tool %q", tool)
		}
	}
}

// TestLanguageConfigIsEnvHintOnly pins AG-13: the language field only writes
// the advisory AG_AGENT_LANGUAGE environment variable. The schemas say so
// explicitly and setting language=en leaves the built-in Chinese prompt and
// tool surface untouched.
func TestLanguageConfigIsEnvHintOnly(t *testing.T) {
	type prop struct {
		Type        string   `json:"type"`
		Description string   `json:"description"`
		Enum        []string `json:"enum"`
	}
	propsOf := func(tool string) map[string]prop {
		t.Helper()
		def, ok := toolRegistry[tool]
		if !ok {
			t.Fatalf("tool %s not registered", tool)
		}
		var schema struct {
			Properties map[string]prop `json:"properties"`
		}
		if err := json.Unmarshal(def.spec.InputSchema, &schema); err != nil {
			t.Fatalf("%s schema is not valid JSON: %v", tool, err)
		}
		return schema.Properties
	}
	wants := []string{"AG_AGENT_LANGUAGE", "环境变量", "不翻译", "内置提示词", "zh", "en"}
	for _, tool := range []string{"agent_create", "agent_update"} {
		p, ok := propsOf(tool)["language"]
		if !ok {
			t.Fatalf("%s schema missing language property", tool)
		}
		if p.Type != "string" {
			t.Fatalf("%s language type = %q, want string", tool, p.Type)
		}
		for _, want := range wants {
			if !strings.Contains(p.Description, want) {
				t.Fatalf("%s language description missing %q: %s", tool, want, p.Description)
			}
		}
		if got := strings.Join(p.Enum, ","); got != "zh,en" {
			t.Fatalf("%s language enum = %q, want zh,en", tool, got)
		}
	}
	for _, tool := range []string{"worker_spawn", "worker_config"} {
		desc := propsOf(tool)["config"].Description
		for _, want := range []string{"AG_AGENT_LANGUAGE", "不翻译", "内置提示词"} {
			if !strings.Contains(desc, want) {
				t.Fatalf("%s config description missing %q: %s", tool, want, desc)
			}
		}
	}

	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("Language Leader")
	ctx := context.Background()
	if _, err := env.app.UpdateAgentConfig(ctx, leaderID, []byte(`{"language":"en"}`)); err != nil {
		t.Fatalf("set language en: %v", err)
	}
	ag, found, err := env.store.GetAgent(ctx, leaderID)
	if err != nil || !found {
		t.Fatalf("get leader: found=%v err=%v", found, err)
	}
	spec, serr := env.app.buildAgentSpec(ctx, ag)
	if serr != nil {
		t.Fatalf("buildAgentSpec: %v", serr)
	}
	if spec.Env["AG_AGENT_LANGUAGE"] != "en" {
		t.Fatalf("AG_AGENT_LANGUAGE = %q, want en", spec.Env["AG_AGENT_LANGUAGE"])
	}
	if !strings.Contains(spec.SystemPrompt, agents.CommonPrompt()) ||
		!strings.Contains(spec.SystemPrompt, "你是 Agent Groups 上的一位团队成员") ||
		!strings.Contains(spec.SystemPrompt, "共同提示词") {
		t.Fatalf("language=en must not translate the built-in Chinese prompt")
	}
}

// TestTeamVisibleTextDoesNotNameBoss pins AG-14: tool descriptions/schemas
// (sent to every role), the shared/Leader/Niuma prompts and default skills,
// Leader/Niuma personas, and representative team-visible error hints only
// name CoS, never Boss. Boss stays in the CoS layer (prompt and CoS skills).
func TestTeamVisibleTextDoesNotNameBoss(t *testing.T) {
	hasBoss := func(s string) bool {
		return strings.Contains(strings.ToLower(s), "boss") || strings.Contains(strings.ToLower(s), "secretary")
	}
	specs := (&App{}).ToolSpecs()
	if len(specs) != wantToolCount {
		t.Fatalf("tool specs = %d, want %d", len(specs), wantToolCount)
	}
	for _, spec := range specs {
		text := spec.Description + "\n" + string(spec.InputSchema)
		// "boss" remains only as the technical knowledge-root enum value.
		cleaned := strings.ReplaceAll(text, `"boss"`, "")
		if hasBoss(cleaned) {
			t.Fatalf("tool %s description/schema names Boss: %s", spec.Name, text)
		}
	}

	for name, text := range map[string]string{
		"common prompt": agents.CommonPrompt(),
		"leader prompt": agents.LeaderPrompt(),
		"niuma prompt":  agents.NiumaPrompt(),
	} {
		if hasBoss(text) {
			t.Fatalf("%s names Boss", name)
		}
	}
	teamSkills := append(append([]string{}, agents.DefaultLeaderSkillIDs...), agents.DefaultNiumaSkillIDs...)
	for _, id := range teamSkills {
		_, content := agents.SkillContent(id)
		if hasBoss(content) {
			t.Fatalf("team skill %q names Boss", id)
		}
	}
	for _, seed := range agents.PersonaSeeds() {
		if seed.Role == shared.RoleCoS {
			continue
		}
		if hasBoss(seed.Name + "\n" + seed.Description + "\n" + seed.Body) {
			t.Fatalf("persona %s names Boss", seed.ID)
		}
	}

	// Boss-layer wording stays in the CoS prompt and CoS skills.
	if !strings.Contains(agents.CoSPrompt(), "Boss") {
		t.Fatalf("CoS prompt should keep Boss-layer wording")
	}
	for _, id := range agents.DefaultCoSSkillIDs {
		_, content := agents.SkillContent(id)
		if !strings.Contains(content, "Boss") {
			t.Fatalf("CoS skill %q should keep Boss-layer wording", id)
		}
	}

	// Representative team-visible error paths: message and hint never name Boss.
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, _ := env.createLeader("Team Text Leader")
	errs := map[string]*shared.Error{}
	stopped := shared.Agent{ID: "agent_stopped", Name: "Stopped Niuma", Role: shared.RoleNiuma, Status: shared.AgentStopped}
	errs["task owner runnable"] = taskOwnerRunnableError(stopped.ID, stopped.Name, stopped, true)
	if e, ok := shared.AsError(nodeIncompatibleError(shared.Node{ID: "node_x", Name: "node-x", Version: "v0.1.0"})); ok {
		errs["node incompatible"] = e
	}
	noNode := newNodeModeEnv(t)
	if _, err := noNode.app.defaultNodeID(ctx); err != nil {
		if e, ok := shared.AsError(err); ok {
			errs["default node"] = e
		}
	}
	if e := env.app.requireProjectWriter(ctx, leaderID); e != nil {
		errs["project writer"] = e
	}
	for name, e := range errs {
		if e == nil {
			t.Fatalf("%s: expected an error", name)
		}
		if hasBoss(e.Message + " " + e.Hint) {
			t.Fatalf("%s error names Boss: message=%q hint=%q", name, e.Message, e.Hint)
		}
	}
	// Notice author labels for Leader/Niuma never show Boss, even for a
	// legacy raw-Boss message; CoS keeps the "Boss 说的" marker.
	rawBoss := shared.Message{AuthorID: shared.BossMemberID, AuthorKind: shared.AuthorBoss}
	cosViewer := shared.Agent{ID: "cos-1", Role: shared.RoleCoS}
	if got := env.app.noticeAuthorNameForAgent(ctx, cosViewer, shared.Message{AuthorID: "cos-1", AuthorKind: shared.AuthorCoS, BossAuthored: true}); !strings.Contains(got, "Boss 说的") {
		t.Fatalf("CoS notice author = %q, want Boss marker", got)
	}
	for _, role := range []string{shared.RoleLeader, shared.RoleNiuma} {
		got := env.app.noticeAuthorNameForAgent(ctx, shared.Agent{ID: "agent-" + role, Role: role}, rawBoss)
		if hasBoss(got) {
			t.Fatalf("%s notice author names Boss: %q", role, got)
		}
	}
}
