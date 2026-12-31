package app

import (
	"fmt"
	"testing"

	"agent-groups/internal/domain/shared"
)

// taskSearchFixture seeds two projects, three issues and four tasks across
// them so task_search can be checked for joins, filters, sorting and paging.
type taskSearchFixture struct {
	f        *t3TaskFixture
	tA1, tA2 map[string]any // issueA (leaderA) → workerA
	tB1      map[string]any // issueB (leaderB) → workerB
	tP2      map[string]any // issueP2 (leaderA, project 2) → workerA
}

func newTaskSearchFixture(t *testing.T) *taskSearchFixture {
	t.Helper()
	f := newT3TaskFixture(t)
	env, ctx := f.env, f.ctx

	tA1 := f.createTask(f.cos, f.issueA, "alpha 任务", map[string]any{
		"ownerAgentId": f.workerA,
		"branch":       "issue/alpha",
	})
	tA2 := f.createTask(f.cos, f.issueA, "beta 任务", map[string]any{
		"ownerAgentId": f.workerA,
		"dependsOn":    []any{tA1["id"]},
	})
	// mrUrl is only writable through task_update (task_create has no mrUrl arg).
	if _, toolErr := env.callTool(f.cos, "task_update", map[string]any{
		"taskId": tA2["id"], "mrUrl": "https://example.invalid/pull/1",
	}); toolErr != nil {
		t.Fatalf("task_update mrUrl: %v", toolErr)
	}
	tB1 := f.createTask(f.cos, f.issueB, "gamma 任务", map[string]any{
		"ownerAgentId": f.workerB,
	})
	tP2 := f.createTask(f.cos, f.issueP2, "delta 任务", map[string]any{
		"ownerAgentId": f.workerA,
		"brief":        "独有brief关键字 delta-brief",
	})
	fx := &taskSearchFixture{f: f, tA1: tA1, tA2: tA2, tB1: tB1, tP2: tP2}

	// Two notes on tA1 (summary: count 2, last = latest note). Insert directly
	// with distinct created_at so "last" is deterministic regardless of id.
	for i, note := range []shared.TaskNote{
		{ID: "note-tA1-1", TaskID: tA1["id"].(string), AuthorID: f.cos, Text: "第一条 note", CreatedAt: "2026-12-29T01:00:00Z"},
		{ID: "note-tA1-2", TaskID: tA1["id"].(string), AuthorID: f.leaderA, Text: "第二条 note 摘要", CreatedAt: "2026-12-29T02:00:00Z"},
	} {
		if err := env.store.InsertTaskNote(ctx, note); err != nil {
			t.Fatalf("insert note %d: %v", i, err)
		}
	}
	// Mark tB1 done so status filters and the "default excludes archived" case
	// are exercised against real state transitions.
	if _, toolErr := env.callTool(f.cos, "task_status", map[string]any{"taskId": tB1["id"], "status": "done"}); toolErr != nil {
		t.Fatalf("task_status done: %v", toolErr)
	}
	// Fixed updatedAt values make the updatedAt-desc ordering deterministic.
	for id, at := range map[string]string{
		tA1["id"].(string): "2026-12-30T01:00:00Z",
		tA2["id"].(string): "2026-12-30T03:00:00Z",
		tB1["id"].(string): "2026-12-30T02:00:00Z",
		tP2["id"].(string): "2026-12-30T04:00:00Z",
	} {
		task := f.storedTask(id)
		task.UpdatedAt = at
		if err := env.store.UpdateTask(ctx, task); err != nil {
			t.Fatalf("set updatedAt for %s: %v", id, err)
		}
	}
	return fx
}

func (fx *taskSearchFixture) search(actor string, args map[string]any) (taskSearchResultView, *shared.Error) {
	fx.f.t.Helper()
	if args == nil {
		args = map[string]any{}
	}
	out, toolErr := fx.f.env.callToolFull(actor, "task_search", args)
	if toolErr != nil {
		return taskSearchResultView{}, toolErr
	}
	m, ok := out.(map[string]any)
	if !ok {
		fx.f.t.Fatalf("task_search returned %T, want object", out)
	}
	view := taskSearchResultView{
		Raw:    m,
		Total:  int(m["total"].(float64)),
		Limit:  int(m["limit"].(float64)),
		Offset: int(m["offset"].(float64)),
	}
	for _, raw := range m["tasks"].([]any) {
		view.Tasks = append(view.Tasks, raw.(map[string]any))
	}
	return view, nil
}

type taskSearchResultView struct {
	Raw    map[string]any
	Tasks  []map[string]any
	Total  int
	Limit  int
	Offset int
}

func (v taskSearchResultView) ids() []string {
	out := make([]string, 0, len(v.Tasks))
	for _, t := range v.Tasks {
		out = append(out, t["id"].(string))
	}
	return out
}

func (fx *taskSearchFixture) id(t map[string]any) string { return t["id"].(string) }

func TestTaskSearchListsAcrossIssuesWithFieldsAndOrder(t *testing.T) {
	fx := newTaskSearchFixture(t)
	f := fx.f

	// Any role can read (leader, niuma, cos).
	for _, actor := range []string{f.leaderA, f.workerA, f.cos} {
		got, toolErr := fx.search(actor, nil)
		if toolErr != nil {
			t.Fatalf("task_search as %s: %v", actor, toolErr)
		}
		if got.Total != 4 || len(got.Tasks) != 4 {
			t.Fatalf("task_search as %s total=%d len=%d, want 4/4", actor, got.Total, len(got.Tasks))
		}
		if got.Limit != taskSearchDefaultLimit || got.Offset != 0 {
			t.Fatalf("task_search default paging = limit %d offset %d, want %d/0", got.Limit, got.Offset, taskSearchDefaultLimit)
		}
		// updatedAt desc; ties broken by issue/number/id.
		wantOrder := []string{fx.id(fx.tP2), fx.id(fx.tA2), fx.id(fx.tB1), fx.id(fx.tA1)}
		if diff := diffStrings(got.ids(), wantOrder); diff != "" {
			t.Fatalf("task_search order = %v, want %v (%s)", got.ids(), wantOrder, diff)
		}
	}

	got, toolErr := fx.search(f.cos, nil)
	if toolErr != nil {
		t.Fatalf("task_search: %v", toolErr)
	}
	byID := map[string]map[string]any{}
	for _, item := range got.Tasks {
		byID[item["id"].(string)] = item
	}
	a1 := byID[fx.id(fx.tA1)]
	if a1["issueId"] != f.issueA || a1["issueNumber"].(float64) != 1 || a1["issueTitle"] != "issue A" {
		t.Fatalf("tA1 issue fields = %v / %v / %v", a1["issueId"], a1["issueNumber"], a1["issueTitle"])
	}
	if a1["projectId"] != f.p1 || a1["projectName"] != "Task T3 One" {
		t.Fatalf("tA1 project fields = %v / %v", a1["projectId"], a1["projectName"])
	}
	if a1["ownerAgentId"] != f.workerA || a1["ownerName"] != "Worker A" {
		t.Fatalf("tA1 owner fields = %v / %v", a1["ownerAgentId"], a1["ownerName"])
	}
	if a1["branch"] != "issue/alpha" || a1["mrUrl"] != nil {
		t.Fatalf("tA1 branch/mrUrl = %v / %v", a1["branch"], a1["mrUrl"])
	}
	if a1["updatedAt"] != "2026-12-30T01:00:00Z" || a1["status"] != shared.TaskInProgress {
		t.Fatalf("tA1 updatedAt/status = %v / %v", a1["updatedAt"], a1["status"])
	}
	// Notes summary: count + last note (text, author, time); no full note list.
	notes, _ := a1["notes"].(map[string]any)
	if notes == nil || notes["count"].(float64) != 2 {
		t.Fatalf("tA1 notes = %v, want count 2", a1["notes"])
	}
	last, _ := notes["last"].(map[string]any)
	if last == nil || last["text"] != "第二条 note 摘要" || last["authorId"] != f.leaderA || last["authorName"] != "Leader A" {
		t.Fatalf("tA1 notes.last = %v", notes["last"])
	}
	// Brief/description全文 not inlined (use task_read for that).
	for _, leaked := range []string{"brief", "description", "completionCriteria"} {
		if _, ok := a1[leaked]; ok {
			t.Fatalf("task_search item leaks %q; list must stay lean", leaked)
		}
	}
	// tA2 dependsOn tA1 and carries the PR link.
	a2 := byID[fx.id(fx.tA2)]
	deps, _ := a2["dependsOnIds"].([]any)
	if len(deps) != 1 || deps[0] != fx.id(fx.tA1) {
		t.Fatalf("tA2 dependsOnIds = %v, want [%s]", a2["dependsOnIds"], fx.id(fx.tA1))
	}
	if a2["mrUrl"] != "https://example.invalid/pull/1" {
		t.Fatalf("tA2 mrUrl = %v", a2["mrUrl"])
	}
	if a2["branch"] != nil {
		t.Fatalf("tA2 branch = %v, want omitted", a2["branch"])
	}
	// Tasks without notes report count 0 and no last.
	b1 := byID[fx.id(fx.tB1)]
	bn, _ := b1["notes"].(map[string]any)
	if bn == nil || bn["count"].(float64) != 0 || bn["last"] != nil {
		t.Fatalf("tB1 notes = %v, want count 0 without last", b1["notes"])
	}
}

func TestTaskSearchFilters(t *testing.T) {
	fx := newTaskSearchFixture(t)
	f := fx.f
	cases := []struct {
		name string
		args map[string]any
		want []string
	}{
		{name: "owner", args: map[string]any{"ownerAgentId": f.workerA},
			want: []string{fx.id(fx.tP2), fx.id(fx.tA2), fx.id(fx.tA1)}},
		{name: "leader owns issue or owns owner", args: map[string]any{"leaderId": f.leaderB},
			want: []string{fx.id(fx.tB1)}},
		{name: "leader A covers issues and workers", args: map[string]any{"leaderId": f.leaderA},
			want: []string{fx.id(fx.tP2), fx.id(fx.tA2), fx.id(fx.tA1)}},
		{name: "status done", args: map[string]any{"status": "done"},
			want: []string{fx.id(fx.tB1)}},
		{name: "status in_progress", args: map[string]any{"status": "in_progress"},
			want: []string{fx.id(fx.tP2), fx.id(fx.tA2), fx.id(fx.tA1)}},
		{name: "has branch", args: map[string]any{"hasBranch": true},
			want: []string{fx.id(fx.tA1)}},
		{name: "has no branch", args: map[string]any{"hasBranch": false},
			want: []string{fx.id(fx.tP2), fx.id(fx.tA2), fx.id(fx.tB1)}},
		{name: "has PR", args: map[string]any{"hasPR": true},
			want: []string{fx.id(fx.tA2)}},
		{name: "has no PR", args: map[string]any{"hasPR": false},
			want: []string{fx.id(fx.tP2), fx.id(fx.tB1), fx.id(fx.tA1)}},
		{name: "project", args: map[string]any{"projectId": f.p2},
			want: []string{fx.id(fx.tP2)}},
		{name: "issue id", args: map[string]any{"issueId": f.issueA},
			want: []string{fx.id(fx.tA2), fx.id(fx.tA1)}},
		{name: "issue number + project", args: map[string]any{"projectId": f.p1, "issueNumber": 2},
			want: []string{fx.id(fx.tB1)}},
		// issue numbers are per project: #1 exists in both p1 (issueA) and p2 (issueP2).
		{name: "issue number across projects", args: map[string]any{"issueNumber": 1},
			want: []string{fx.id(fx.tP2), fx.id(fx.tA2), fx.id(fx.tA1)}},
		{name: "query title", args: map[string]any{"query": "ALPHA"},
			want: []string{fx.id(fx.tA1)}},
		{name: "query brief", args: map[string]any{"query": "delta-brief"},
			want: []string{fx.id(fx.tP2)}},
		{name: "updatedSince", args: map[string]any{"updatedSince": "2026-12-30T02:30:00Z"},
			want: []string{fx.id(fx.tP2), fx.id(fx.tA2)}},
		{name: "updatedSince date only", args: map[string]any{"updatedSince": "2026-12-30"},
			want: []string{fx.id(fx.tP2), fx.id(fx.tA2), fx.id(fx.tB1), fx.id(fx.tA1)}},
		{name: "no match", args: map[string]any{"status": "blocked"},
			want: []string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, toolErr := fx.search(f.cos, tc.args)
			if toolErr != nil {
				t.Fatalf("task_search %v: %v", tc.args, toolErr)
			}
			if got.Total != len(tc.want) {
				t.Fatalf("total = %d, want %d (tasks %v)", got.Total, len(tc.want), got.ids())
			}
			if diff := diffStrings(got.ids(), tc.want); diff != "" {
				t.Fatalf("ids = %v, want %v (%s)", got.ids(), tc.want, diff)
			}
		})
	}
}

func TestTaskSearchPagingExcludesArchivedAndValidatesArgs(t *testing.T) {
	fx := newTaskSearchFixture(t)
	f := fx.f
	env, ctx := f.env, f.ctx

	// limit/offset page over the deterministic order (total stays full count).
	paged, toolErr := fx.search(f.cos, map[string]any{"limit": 2, "offset": 1})
	if toolErr != nil {
		t.Fatalf("paged task_search: %v", toolErr)
	}
	if paged.Total != 4 || paged.Limit != 2 || paged.Offset != 1 {
		t.Fatalf("paged = total %d limit %d offset %d", paged.Total, paged.Limit, paged.Offset)
	}
	if diff := diffStrings(paged.ids(), []string{fx.id(fx.tA2), fx.id(fx.tB1)}); diff != "" {
		t.Fatalf("paged ids = %v (%s)", paged.ids(), diff)
	}
	// Offset past the end returns an empty page but keeps total.
	empty, toolErr := fx.search(f.cos, map[string]any{"limit": 2, "offset": 10})
	if toolErr != nil {
		t.Fatalf("offset-past-end task_search: %v", toolErr)
	}
	if empty.Total != 4 || len(empty.Tasks) != 0 {
		t.Fatalf("offset past end = total %d len %d, want 4/0", empty.Total, len(empty.Tasks))
	}

	// Archived issue tasks drop out by default and come back with includeArchived.
	issueB, found, err := env.store.GetIssue(ctx, f.issueB)
	if err != nil || !found {
		t.Fatalf("get issueB: found=%v err=%v", found, err)
	}
	issueB.ArchivedAt = "2026-12-30T05:00:00Z"
	if err := env.store.UpdateIssue(ctx, issueB); err != nil {
		t.Fatalf("archive issueB: %v", err)
	}
	noArchived, toolErr := fx.search(f.cos, nil)
	if toolErr != nil {
		t.Fatalf("task_search after archive: %v", toolErr)
	}
	if noArchived.Total != 3 || stringsContain(noArchived.ids(), fx.id(fx.tB1)) {
		t.Fatalf("archived issue task still listed: %v", noArchived.ids())
	}
	withArchived, toolErr := fx.search(f.cos, map[string]any{"includeArchived": true})
	if toolErr != nil {
		t.Fatalf("task_search includeArchived: %v", toolErr)
	}
	if withArchived.Total != 4 || !stringsContain(withArchived.ids(), fx.id(fx.tB1)) {
		t.Fatalf("includeArchived total=%d ids=%v, want 4 with archived", withArchived.Total, withArchived.ids())
	}

	// Strict decode + argument validation.
	badCases := []struct {
		name string
		args map[string]any
		code string
	}{
		{name: "unknown arg", args: map[string]any{"__bogus__": true}, code: shared.CodeBadArg},
		{name: "bad status", args: map[string]any{"status": "nope"}, code: shared.CodeBadArg},
		{name: "bad updatedSince", args: map[string]any{"updatedSince": "yesterday"}, code: shared.CodeBadArg},
		{name: "limit too big", args: map[string]any{"limit": taskSearchMaxLimit + 1}, code: shared.CodeBadArg},
		{name: "negative offset", args: map[string]any{"offset": -1}, code: shared.CodeBadArg},
		{name: "issueNumber zero", args: map[string]any{"issueNumber": 0}, code: shared.CodeBadArg},
		{name: "unknown issue", args: map[string]any{"issueId": "iss-missing"}, code: shared.CodeNotFound},
		{name: "unknown project", args: map[string]any{"projectId": "proj-missing"}, code: shared.CodeNotFound},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			_, toolErr := fx.search(f.cos, tc.args)
			if toolErr == nil {
				t.Fatalf("task_search %v succeeded, want %s", tc.args, tc.code)
			}
			if toolErr.Code != tc.code {
				t.Fatalf("code = %s (%s), want %s", toolErr.Code, toolErr.Message, tc.code)
			}
		})
	}
}

func diffStrings(got, want []string) string {
	if len(got) != len(want) {
		return "length differs"
	}
	for i := range got {
		if got[i] != want[i] {
			return fmt.Sprintf("index %d differs", i)
		}
	}
	return ""
}

func stringsContain(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}
