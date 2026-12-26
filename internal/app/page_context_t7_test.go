package app

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
	"agent-groups/internal/runtime"
)

func t7AssertNoPageContext(t *testing.T, label string, m map[string]any) {
	t.Helper()
	for _, key := range []string{"viewUrl", "viewId"} {
		if _, has := m[key]; has {
			t.Fatalf("%s leaked %s: %v", label, key, m)
		}
	}
	raw, _ := json.Marshal(m)
	for _, needle := range []string{"viewUrl", "viewId", "bossAuthored", "当时在看"} {
		if strings.Contains(string(raw), needle) {
			t.Fatalf("%s leaked %s: %s", label, needle, raw)
		}
	}
}

// t7AssertNoViewContext checks that a CoS message view carries no Boss page
// context (viewUrl/viewId) while still allowing the bossAuthored marker.
func t7AssertNoViewContext(t *testing.T, label string, m map[string]any, viewURL string) {
	t.Helper()
	for _, key := range []string{"viewUrl", "viewId"} {
		if _, has := m[key]; has {
			t.Fatalf("%s leaked %s: %v", label, key, m)
		}
	}
	raw, _ := json.Marshal(m)
	for _, needle := range []string{"viewUrl", "viewId", "当时在看"} {
		if strings.Contains(string(raw), needle) {
			t.Fatalf("%s leaked %s: %s", label, needle, raw)
		}
	}
	if viewURL != "" && strings.Contains(string(raw), viewURL) {
		t.Fatalf("%s leaked view URL %s: %s", label, viewURL, raw)
	}
}

func TestBossPageContextPersistenceVisibilityAndReplay(t *testing.T) {
	e := newM7EnvWindow(t, 20*time.Millisecond)
	leader, leaderRoom := e.createLeader("Leader")
	niuma, office := e.createNiuma(leader, "阿牛")
	cosID, bossRoom := e.seedCoS()

	connLeader, verr := e.app.RegisterPageView("view-leader")
	if verr != nil {
		t.Fatalf("register view-leader: %v", verr)
	}
	connOffice, verr := e.app.RegisterPageView("view-office")
	if verr != nil {
		t.Fatalf("register view-office: %v", verr)
	}
	t.Cleanup(func() {
		e.app.UnregisterPageView(connLeader)
		e.app.UnregisterPageView(connOffice)
	})
	e.app.RecordSpoken("view-office")
	e.app.RecordViewURL("view-office", "/initial")

	// Boss leader-room message carries page context end to end.
	msg, err := e.app.BossSendMessage(e.ctx, leaderRoom, shared.BossMessageInput{
		Kind: shared.MessageText, Content: shared.TextContent("按钮放底部"),
		ViewID: "view-leader", ViewURL: "/projects/p1/issues/i1#task-1",
	})
	if err != nil {
		t.Fatalf("boss page-context message: %v", err)
	}
	if msg.ViewID != "view-leader" || msg.ViewURL != "/projects/p1/issues/i1#task-1" {
		t.Fatalf("returned message context = viewId:%q viewUrl:%q", msg.ViewID, msg.ViewURL)
	}
	stored, found, serr := e.store.GetMessage(e.ctx, msg.ID)
	if serr != nil || !found || stored.ViewID != "view-leader" || stored.ViewURL != "/projects/p1/issues/i1#task-1" {
		t.Fatalf("stored message context = %+v found=%v err=%v", stored, found, serr)
	}
	rawMsg, _ := json.Marshal(msg)
	if !strings.Contains(string(rawMsg), `"viewUrl":"/projects/p1/issues/i1#task-1"`) || strings.Contains(string(rawMsg), `"viewId"`) {
		t.Fatalf("message JSON context = %s", rawMsg)
	}
	// Boss message updated T1 page-router state: last-spoken + known URL.
	if got := e.app.PageRouterCurrent(); got.Status != PageStatusOK || got.URL != "/projects/p1/issues/i1#task-1" {
		t.Fatalf("PageRouterCurrent after boss message = %+v, want view-leader URL", got)
	}

	// Boss REST page retains viewUrl.
	page, perr := e.app.ListMessagesPage(e.ctx, leaderRoom, "", 0, 50)
	if perr != nil {
		t.Fatalf("boss ListMessagesPage: %v", perr)
	}
	var bossView *shared.Message
	for i := range page.Messages {
		if page.Messages[i].ID == msg.ID {
			bossView = &page.Messages[i]
		}
	}
	if bossView == nil || bossView.ViewURL != "/projects/p1/issues/i1#task-1" {
		t.Fatalf("boss page view = %+v", bossView)
	}
	pageRaw, _ := json.Marshal(page.Messages)
	if !strings.Contains(string(pageRaw), `"viewUrl":"/projects/p1/issues/i1#task-1"`) || strings.Contains(string(pageRaw), `"viewId"`) {
		t.Fatalf("boss page JSON leaked/missing context: %s", pageRaw)
	}

	// CoS room_read keeps bossAuthored but strips the Boss page context; the
	// Leader room_read strips both marker and context.
	cosView := t6MessageIn(t6ReadMessages(t, e, cosID, map[string]any{"roomId": leaderRoom, "afterSeq": 0}), msg.ID)
	if cosView == nil || cosView["bossAuthored"] != true {
		t.Fatalf("CoS room_read view = %v", cosView)
	}
	t7AssertNoViewContext(t, "CoS room_read", cosView, "/projects/p1/issues/i1#task-1")
	leaderView := t6MessageIn(t6ReadMessages(t, e, leader, map[string]any{"roomId": leaderRoom, "afterSeq": 0}), msg.ID)
	if leaderView == nil || leaderView["authorId"] != cosID {
		t.Fatalf("leader room_read view = %v", leaderView)
	}
	t7AssertNoPageContext(t, "leader room_read", leaderView)
	leaderRaw, _ := json.Marshal(leaderView)
	if strings.Contains(string(leaderRaw), "/projects/p1/issues/i1#task-1") {
		t.Fatalf("leader room_read leaked view URL: %s", leaderRaw)
	}

	// Boss room message is delivered to CoS without any page context: the
	// envelope never carries viewUrl or a "当时在看" annotation.
	bossMsg, err := e.app.BossSendMessage(e.ctx, bossRoom, shared.BossMessageInput{
		Kind: shared.MessageText, Content: shared.TextContent("CoS 上下文"),
		ViewID: "view-leader", ViewURL: "/projects/p2#thread-9",
	})
	if err != nil {
		t.Fatalf("boss room context message: %v", err)
	}
	cosEnvelope := t6WaitEnvelope(t, e, cosID, "CoS 上下文")
	for _, needle := range []string{"/projects/p2#thread-9", "当时在看", "viewUrl", "viewId"} {
		if strings.Contains(cosEnvelope, needle) {
			t.Fatalf("CoS envelope leaked page context %q:\n%s", needle, cosEnvelope)
		}
	}
	if got := e.app.PageRouterCurrent(); got.Status != PageStatusOK || got.URL != "/projects/p2#thread-9" {
		t.Fatalf("PageRouterCurrent after boss room message = %+v", got)
	}
	// CoS can still read the current site through page_router action=current.
	if out, terr := e.callTool(cosID, "page_router", map[string]any{"action": "current"}); terr != nil {
		t.Fatalf("CoS page_router current: %v", terr)
	} else if out["status"] != PageStatusOK || out["url"] != "/projects/p2#thread-9" {
		t.Fatalf("CoS page_router current = %v, want ok /projects/p2#thread-9", out)
	}

	// Team room (office) message: CoS sees context, Leader/Niuma never do.
	officeMsg, err := e.app.BossSendMessage(e.ctx, office, shared.BossMessageInput{
		Kind: shared.MessageText, Content: shared.TextContent("办公室上下文"),
		ViewID: "view-office", ViewURL: "/projects/p3#team",
		Mentions: []string{leader, niuma},
	})
	if err != nil {
		t.Fatalf("office context message: %v", err)
	}
	cosOffice := t6MessageIn(t6ReadMessages(t, e, cosID, map[string]any{"roomId": office, "afterSeq": 0}), officeMsg.ID)
	if cosOffice == nil || cosOffice["bossAuthored"] != true {
		t.Fatalf("CoS office room_read view = %v", cosOffice)
	}
	t7AssertNoViewContext(t, "CoS office room_read", cosOffice, "/projects/p3#team")
	for name, agentID := range map[string]string{"leader": leader, "niuma": niuma} {
		view := t6MessageIn(t6ReadMessages(t, e, agentID, map[string]any{"roomId": office, "afterSeq": 0}), officeMsg.ID)
		if view == nil || view["authorId"] != cosID {
			t.Fatalf("%s office room_read view = %v", name, view)
		}
		t7AssertNoPageContext(t, name+" office room_read", view)
		raw, _ := json.Marshal(view)
		if strings.Contains(string(raw), "/projects/p3#team") {
			t.Fatalf("%s office room_read leaked view URL: %s", name, raw)
		}
		envelope := t6WaitEnvelope(t, e, agentID, "办公室上下文")
		if strings.Contains(envelope, "/projects/p3#team") || strings.Contains(envelope, "当时在看") || strings.Contains(envelope, "viewUrl") {
			t.Fatalf("%s office envelope leaked view context:\n%s", name, envelope)
		}
		t6NoBossTrace(t, name+" office envelope", envelope)
	}

	// Replay path (delivery_replay.go) strips view context for team agents.
	beforeSends := len(e.rt.sendsFor(leader))
	idsJSON, _ := json.Marshal([]string{officeMsg.ID})
	if _, ierr := e.store.InsertDeliveryWithSeq(e.ctx, shared.Delivery{
		ID: id.New("dlv"), AgentID: leader, RoomID: office, MessageIDs: string(idsJSON),
		RequestedMode: string(runtime.ModeFollowup), Status: shared.DeliveryPending, CreatedAt: nowString(),
	}); ierr != nil {
		t.Fatalf("insert replay delivery: %v", ierr)
	}
	unlock := e.app.lockAgentDelivery(leader)
	remaining := e.app.replayPendingForAgentLocked(e.ctx, leader)
	unlock()
	if remaining {
		t.Fatalf("leader replay still has pending rows")
	}
	leaderSends := e.rt.sendsFor(leader)
	if len(leaderSends) <= beforeSends {
		t.Fatalf("leader replay did not send: before=%d now=%d", beforeSends, len(leaderSends))
	}
	replayed := leaderSends[len(leaderSends)-1].text
	if !strings.Contains(replayed, "办公室上下文") || strings.Contains(replayed, "/projects/p3#team") || strings.Contains(replayed, "当时在看") {
		t.Fatalf("leader replay envelope leaked/missing view context:\n%s", replayed)
	}
	// CoS replay carries no view context either (no viewUrl / 当时在看).
	cosBefore := len(e.rt.sendsFor(cosID))
	bossIDs, _ := json.Marshal([]string{bossMsg.ID})
	if _, ierr := e.store.InsertDeliveryWithSeq(e.ctx, shared.Delivery{
		ID: id.New("dlv"), AgentID: cosID, RoomID: bossRoom, MessageIDs: string(bossIDs),
		RequestedMode: string(runtime.ModeFollowup), Status: shared.DeliveryPending, CreatedAt: nowString(),
	}); ierr != nil {
		t.Fatalf("insert cos replay delivery: %v", ierr)
	}
	unlock = e.app.lockAgentDelivery(cosID)
	remaining = e.app.replayPendingForAgentLocked(e.ctx, cosID)
	unlock()
	if remaining {
		t.Fatalf("cos replay still has pending rows")
	}
	cosSends := e.rt.sendsFor(cosID)
	if len(cosSends) <= cosBefore {
		t.Fatalf("cos replay did not send: before=%d now=%d", cosBefore, len(cosSends))
	}
	cosReplay := cosSends[len(cosSends)-1].text
	if !strings.Contains(cosReplay, "CoS 上下文") {
		t.Fatalf("cos replay envelope missing message text:\n%s", cosReplay)
	}
	for _, needle := range []string{"/projects/p2#thread-9", "当时在看", "viewUrl", "viewId"} {
		if strings.Contains(cosReplay, needle) {
			t.Fatalf("cos replay envelope leaked page context %q:\n%s", needle, cosReplay)
		}
	}

	// DecorateMessageForAgent strips both viewId (internal) and viewUrl for
	// CoS while keeping the BossAuthored marker; Boss views keep both fields.
	cosAgent, foundAgent, aerr := e.store.GetAgent(e.ctx, cosID)
	if aerr != nil || !foundAgent {
		t.Fatalf("load cos agent: found=%v err=%v", foundAgent, aerr)
	}
	storedOffice, foundOffice, serrOffice := e.store.GetMessage(e.ctx, officeMsg.ID)
	if serrOffice != nil || !foundOffice {
		t.Fatalf("load office message: found=%v err=%v", foundOffice, serrOffice)
	}
	decoratedCos := e.app.DecorateMessageForAgent(e.ctx, cosAgent, storedOffice)
	if decoratedCos.ViewID != "" || decoratedCos.ViewURL != "" || !decoratedCos.BossAuthored {
		t.Fatalf("CoS DecorateMessageForAgent = viewId:%q viewUrl:%q bossAuthored:%v, want stripped context + marker",
			decoratedCos.ViewID, decoratedCos.ViewURL, decoratedCos.BossAuthored)
	}
	decoratedBoss := e.app.DecorateMessage(e.ctx, storedOffice)
	if decoratedBoss.ViewID != "view-office" || decoratedBoss.ViewURL != "/projects/p3#team" {
		t.Fatalf("Boss DecorateMessage = viewId:%q viewUrl:%q, want retained context",
			decoratedBoss.ViewID, decoratedBoss.ViewURL)
	}
}

func TestBossPageContextValidationAndIdempotentReplay(t *testing.T) {
	e := newM7Env(t)
	_, leaderRoom := e.createLeader("Leader")
	_, _ = e.seedCoS()
	if _, verr := e.app.RegisterPageView("view-1"); verr != nil {
		t.Fatalf("register view-1: %v", verr)
	}
	if _, verr := e.app.RegisterPageView("view-2"); verr != nil {
		t.Fatalf("register view-2: %v", verr)
	}
	e.app.RecordSpoken("view-2")
	e.app.RecordViewURL("view-2", "/second")

	first, err := e.app.BossSendMessage(e.ctx, leaderRoom, shared.BossMessageInput{
		Kind: shared.MessageText, Content: shared.TextContent("幂等上下文"),
		ClientRequestID: "ctx-req-1", ViewID: "view-1", ViewURL: "/first",
	})
	if err != nil {
		t.Fatalf("first context message: %v", err)
	}
	if got := e.app.PageRouterCurrent(); got.Status != PageStatusOK || got.URL != "/first" {
		t.Fatalf("current after first = %+v, want view-1 /first", got)
	}
	// Re-establish view-2 as last-spoken; replaying the same clientRequestId
	// with different context must return the stored message with no side effect.
	e.app.RecordSpoken("view-2")
	e.app.RecordViewURL("view-2", "/second")
	again, err := e.app.BossSendMessage(e.ctx, leaderRoom, shared.BossMessageInput{
		Kind: shared.MessageText, Content: shared.TextContent("幂等上下文"),
		ClientRequestID: "ctx-req-1", ViewID: "view-1", ViewURL: "/changed",
	})
	if err != nil {
		t.Fatalf("replayed context message: %v", err)
	}
	if again.ID != first.ID || again.ViewURL != "/first" {
		t.Fatalf("replayed message = id:%s viewUrl:%q, want %s /first", again.ID, again.ViewURL, first.ID)
	}
	if got := e.app.PageRouterCurrent(); got.Status != PageStatusOK || got.URL != "/second" {
		t.Fatalf("current after idempotent replay = %+v, want view-2 /second", got)
	}
	var count int
	if err := e.db.QueryRow(`SELECT count(*) FROM messages`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("messages after replay = %d err=%v, want 1", count, err)
	}

	// Invalid context on every Boss message entry is BAD_ARG with no row and
	// no page-router side effect.
	badInputs := []shared.BossMessageInput{
		{Kind: shared.MessageText, Content: shared.TextContent("x"), ViewID: "bad/id", ViewURL: "/ok"},
		{Kind: shared.MessageText, Content: shared.TextContent("x"), ViewID: strings.Repeat("a", 129), ViewURL: "/ok"},
		{Kind: shared.MessageText, Content: shared.TextContent("x"), ViewID: "view-1", ViewURL: "https://example.com/x"},
		{Kind: shared.MessageText, Content: shared.TextContent("x"), ViewID: "view-1", ViewURL: "//evil.example/x"},
		{Kind: shared.MessageText, Content: shared.TextContent("x"), ViewID: "view-1", ViewURL: `/a\b`},
		{Kind: shared.MessageText, Content: shared.TextContent("x"), ViewID: "view-1", ViewURL: "/a b"},
		{Kind: shared.MessageText, Content: shared.TextContent("x"), ViewID: "view-1", ViewURL: "/a//b"},
		{Kind: shared.MessageText, Content: shared.Content{shared.DecisionPart(shared.DecisionContent{Request: "msg_missing", Approve: true})}, ViewID: "view-1", ViewURL: "https://example.com/x"},
	}
	for i, in := range badInputs {
		if _, serr := e.app.BossSendMessage(e.ctx, leaderRoom, in); serr == nil {
			t.Fatalf("bad context input %d: got nil error", i)
		} else if se, ok := shared.AsError(serr); !ok || se.Code != shared.CodeBadArg {
			t.Fatalf("bad context input %d err = %v, want BAD_ARG", i, serr)
		}
	}
	if err := e.db.QueryRow(`SELECT count(*) FROM messages`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("messages after bad inputs = %d err=%v, want 1", count, err)
	}
	if got := e.app.PageRouterCurrent(); got.Status != PageStatusOK || got.URL != "/second" {
		t.Fatalf("current after bad inputs = %+v, want unchanged view-2 /second", got)
	}
}

func TestBossPageContextRequestDecisionPersistsAndRecords(t *testing.T) {
	e, leader, leaderRoom, _, _, _ := t5Env(t)
	if _, verr := e.app.RegisterPageView("view-req"); verr != nil {
		t.Fatalf("register view-req: %v", verr)
	}
	req := t5SendRequest(t, e, leader, leaderRoom, shared.RequestKindProposal, "请确认", "", "")
	reqID := messageID(t, req)

	// Request-decision entry: Boss approves a request with a decision part.
	decApprove, err := e.app.BossSendMessage(e.ctx, leaderRoom, shared.BossMessageInput{
		Kind: shared.MessageText,
		Content: shared.Content{
			shared.DecisionPart(shared.DecisionContent{Request: reqID, Approve: true}),
			shared.TextPart("同意"),
		},
		ViewID: "view-req", ViewURL: "/projects/req#decision",
	})
	if err != nil {
		t.Fatalf("boss request-decision with context: %v", err)
	}
	if decApprove.ViewURL != "/projects/req#decision" || decApprove.ViewID != "view-req" {
		t.Fatalf("request-decision returned context = %+v", decApprove)
	}
	storedReqDec, found, serr := e.store.GetMessage(e.ctx, decApprove.ID)
	if serr != nil || !found || storedReqDec.ViewURL != "/projects/req#decision" || storedReqDec.ViewID != "view-req" {
		t.Fatalf("stored request-decision context = %+v found=%v err=%v", storedReqDec, found, serr)
	}
	if got := e.app.PageRouterCurrent(); got.Status != PageStatusOK || got.URL != "/projects/req#decision" {
		t.Fatalf("current after request-decision = %+v", got)
	}
}
