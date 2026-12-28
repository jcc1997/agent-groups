package nodewire

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"agent-groups/internal/protocol"
)

// TestP1OptionalWireFieldsRoundTrip verifies the P1 additive protocol fields:
// new fields survive JSON round-trips, are omitted when empty (old peers keep
// parsing), and old {seq}-only heartbeat / epoch-less hello/frame still decode.
func TestP1OptionalWireFieldsRoundTrip(t *testing.T) {
	// Frame without epoch must not emit the key (old-peer JSON unchanged).
	raw, err := json.Marshal(Frame{ID: "f1", Type: TypeNodeHeartbeat, Payload: json.RawMessage(`{"seq":1}`)})
	if err != nil {
		t.Fatalf("marshal legacy frame: %v", err)
	}
	if strings.Contains(string(raw), `"epoch"`) {
		t.Fatalf("legacy frame emitted epoch key: %s", raw)
	}
	var legacyFrame Frame
	if err := json.Unmarshal([]byte(`{"type":"node.heartbeat","payload":{"seq":7}}`), &legacyFrame); err != nil {
		t.Fatalf("unmarshal legacy frame: %v", err)
	}
	if legacyFrame.Epoch != "" || legacyFrame.Type != TypeNodeHeartbeat {
		t.Fatalf("legacy frame = %+v", legacyFrame)
	}

	// Frame with epoch round-trips.
	withEpoch, err := json.Marshal(Frame{ID: "f2", Type: TypeNodeAck, Epoch: "epoch-abc", Payload: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatalf("marshal epoch frame: %v", err)
	}
	if !strings.Contains(string(withEpoch), `"epoch":"epoch-abc"`) {
		t.Fatalf("epoch frame missing epoch: %s", withEpoch)
	}
	var epochFrame Frame
	if err := json.Unmarshal(withEpoch, &epochFrame); err != nil || epochFrame.Epoch != "epoch-abc" {
		t.Fatalf("epoch frame roundtrip = %+v err=%v", epochFrame, err)
	}

	// Hello compatibility: old hello has no epoch; new hello round-trips it.
	var oldHello Hello
	if err := json.Unmarshal([]byte(`{"protocol":1,"version":"old","platform":"linux","arch":"amd64"}`), &oldHello); err != nil {
		t.Fatalf("unmarshal legacy hello: %v", err)
	}
	if oldHello.Epoch != "" || oldHello.Protocol != ProtocolVersion {
		t.Fatalf("legacy hello = %+v", oldHello)
	}
	newHello := Hello{
		Protocol: ProtocolVersion, Version: "new", Platform: "linux", Arch: "amd64",
		Epoch: "epoch-1", Capabilities: json.RawMessage(`{"toolOutput":true}`),
	}
	helloRaw, err := json.Marshal(newHello)
	if err != nil {
		t.Fatalf("marshal new hello: %v", err)
	}
	var helloRT Hello
	if err := json.Unmarshal(helloRaw, &helloRT); err != nil {
		t.Fatalf("unmarshal new hello: %v", err)
	}
	if helloRT.Epoch != "epoch-1" || helloRT.Protocol != ProtocolVersion {
		t.Fatalf("new hello roundtrip = %+v", helloRT)
	}

	// Heartbeat compatibility: old {seq} still decodes; new digest round-trips.
	hbRaw, err := json.Marshal(Heartbeat{Seq: 3})
	if err != nil {
		t.Fatalf("marshal legacy heartbeat: %v", err)
	}
	if string(hbRaw) != `{"seq":3}` {
		t.Fatalf("legacy heartbeat JSON = %s, want {\"seq\":3}", hbRaw)
	}
	var oldHB Heartbeat
	if err := json.Unmarshal([]byte(`{"seq":9}`), &oldHB); err != nil || oldHB.Seq != 9 || oldHB.Epoch != "" || len(oldHB.Agents) != 0 || oldHB.SentAt != "" {
		t.Fatalf("legacy heartbeat decode = %+v err=%v", oldHB, err)
	}
	want := AgentDigest{
		AgentID: "a1", ProcessState: ProcessStateActive, QueueDepth: 2, QueueFull: true,
		LastAppliedSeq: 11, EventSeq: 12, SessionID: "sess-1", TurnActive: true,
		LastEventAt: "2026-12-21T00:00:00Z", TurnToken: "turn-1", TurnRev: 7,
	}
	hb := Heartbeat{
		Seq: 4, Epoch: "epoch-1", SentAt: "2026-12-21T00:00:01Z",
		Agents: []AgentDigest{want},
	}
	fullHB, err := json.Marshal(hb)
	if err != nil {
		t.Fatalf("marshal full heartbeat: %v", err)
	}
	for _, field := range []string{`"epoch"`, `"sentAt"`, `"agents"`, `"queueDepth"`, `"queueFull"`, `"lastAppliedSeq"`, `"eventSeq"`, `"sessionId"`, `"turnActive"`, `"lastEventAt"`, `"turnToken"`, `"turnRev"`} {
		if !strings.Contains(string(fullHB), field) {
			t.Fatalf("full heartbeat missing %s: %s", field, fullHB)
		}
	}
	var hbRT Heartbeat
	if err := json.Unmarshal(fullHB, &hbRT); err != nil {
		t.Fatalf("unmarshal full heartbeat: %v", err)
	}
	if hbRT.Seq != 4 || hbRT.Epoch != "epoch-1" || hbRT.SentAt != hb.SentAt || len(hbRT.Agents) != 1 || hbRT.Agents[0] != want {
		t.Fatalf("heartbeat roundtrip = %+v want digest %+v", hbRT, want)
	}
	// Old node digest JSON (no turnToken/turnRev) decodes as no token/rev; a
	// new digest omits the additive fields when empty.
	var legacyDigest AgentDigest
	if err := json.Unmarshal([]byte(`{"agentId":"a1","processState":"active","turnActive":true}`), &legacyDigest); err != nil {
		t.Fatalf("unmarshal legacy digest: %v", err)
	}
	if legacyDigest.TurnToken != "" || legacyDigest.TurnRev != 0 || !legacyDigest.TurnActive {
		t.Fatalf("legacy digest = %+v, want active with empty token/rev", legacyDigest)
	}
	emptyDigestRaw, err := json.Marshal(AgentDigest{AgentID: "a1"})
	if err != nil {
		t.Fatalf("marshal empty digest: %v", err)
	}
	if strings.Contains(string(emptyDigestRaw), "turnToken") || strings.Contains(string(emptyDigestRaw), "turnRev") {
		t.Fatalf("empty digest emitted optional token fields: %s", emptyDigestRaw)
	}

	// Ping / pong frame types and payload round-trips.
	if TypeNodePing != "node.ping" || TypeNodePong != "node.pong" {
		t.Fatalf("ping/pong types = %q/%q", TypeNodePing, TypeNodePong)
	}
	pingRaw, err := json.Marshal(NodePing{Seq: 7, SentAt: "2026-12-21T00:00:02Z"})
	if err != nil {
		t.Fatalf("marshal ping: %v", err)
	}
	var ping NodePing
	if err := json.Unmarshal(pingRaw, &ping); err != nil || ping.Seq != 7 || ping.SentAt == "" {
		t.Fatalf("ping roundtrip = %+v err=%v", ping, err)
	}
	pongRaw, err := json.Marshal(NodePong{Seq: 7, EchoSeq: 7, SentAt: "2026-12-21T00:00:03Z"})
	if err != nil {
		t.Fatalf("marshal pong: %v", err)
	}
	var pong NodePong
	if err := json.Unmarshal(pongRaw, &pong); err != nil || pong.Seq != 7 || pong.EchoSeq != 7 || pong.SentAt == "" {
		t.Fatalf("pong roundtrip = %+v err=%v", pong, err)
	}
}

// TestAgentEventErrorClassificationOptional verifies the explicit error
// classification fields are additive/omitempty: an old node event omits them
// (Hub treats it as non-recoverable), and a new event round-trips them.
func TestAgentEventErrorClassificationOptional(t *testing.T) {
	legacyRaw, err := json.Marshal(AgentEvent{AgentID: "a1", Type: EventStatus, Status: "error", Error: "TURN_TIMEOUT: old"})
	if err != nil {
		t.Fatalf("marshal legacy event: %v", err)
	}
	for _, key := range []string{"errorCode", "errorRetryable", "errorRecoverable"} {
		if strings.Contains(string(legacyRaw), key) {
			t.Fatalf("legacy event emitted optional %q: %s", key, legacyRaw)
		}
	}
	var legacy AgentEvent
	if err := json.Unmarshal(legacyRaw, &legacy); err != nil {
		t.Fatalf("unmarshal legacy event: %v", err)
	}
	if legacy.ErrorRecoverable || legacy.ErrorRetryable || legacy.ErrorCode != "" {
		t.Fatalf("legacy event classification = %+v, want zero/false", legacy)
	}

	want := AgentEvent{
		AgentID: "a1", Type: EventStatus, Status: "stalled", Error: "TURN_TIMEOUT: retryable",
		SessionID: "sess-1", ErrorCode: "TURN_TIMEOUT", ErrorRetryable: true, ErrorRecoverable: true,
	}
	raw, err := json.Marshal(want)
	if err != nil {
		t.Fatalf("marshal classified event: %v", err)
	}
	for _, field := range []string{`"errorCode":"TURN_TIMEOUT"`, `"errorRetryable":true`, `"errorRecoverable":true`} {
		if !strings.Contains(string(raw), field) {
			t.Fatalf("classified event missing %s: %s", field, raw)
		}
	}
	var got AgentEvent
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal classified event: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("classified event roundtrip = %+v, want %+v", got, want)
	}
}

// TestAgentEventUsageOptional verifies the additive turn-usage field is
// omitempty on legacy events and round-trips new usage payloads.
func TestAgentEventUsageOptional(t *testing.T) {
	legacyRaw, err := json.Marshal(AgentEvent{AgentID: "a1", Type: EventTurnFinished, Status: "completed"})
	if err != nil {
		t.Fatalf("marshal legacy event: %v", err)
	}
	if strings.Contains(string(legacyRaw), `"usage"`) {
		t.Fatalf("legacy event emitted usage: %s", legacyRaw)
	}
	var legacy AgentEvent
	if err := json.Unmarshal(legacyRaw, &legacy); err != nil {
		t.Fatalf("unmarshal legacy event: %v", err)
	}
	if legacy.Usage != nil {
		t.Fatalf("legacy event usage = %#v, want nil", legacy.Usage)
	}

	usage := map[string]any{
		"input": 10.0, "output": 5.0, "reasoning": 2.0,
		"cache": map[string]any{"read": 1.0, "write": 1.0},
	}
	raw, err := json.Marshal(AgentEvent{AgentID: "a1", Type: EventTurnFinished, Usage: usage})
	if err != nil {
		t.Fatalf("marshal usage event: %v", err)
	}
	if !strings.Contains(string(raw), `"usage":{`) {
		t.Fatalf("usage event missing usage: %s", raw)
	}
	var got AgentEvent
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal usage event: %v", err)
	}
	if !reflect.DeepEqual(got.Usage, usage) {
		t.Fatalf("usage roundtrip = %#v, want %#v", got.Usage, usage)
	}
}

// TestModelCapabilitiesOptionalWireFields verifies the model-discovery wire
// additions are additive/omitempty: legacy hello/heartbeat/ack JSON without
// them decodes cleanly, new frames round-trip capabilities, and the refresh
// frame type/payload stays compatible.
func TestModelCapabilitiesOptionalWireFields(t *testing.T) {
	if TypeNodeModelsRefresh != "hub.node.models.refresh" {
		t.Fatalf("TypeNodeModelsRefresh = %q, want hub.node.models.refresh", TypeNodeModelsRefresh)
	}

	// Legacy heartbeat (no capabilities) decodes; new heartbeat omits an empty
	// capabilities field and round-trips a populated one.
	var legacyHB Heartbeat
	if err := json.Unmarshal([]byte(`{"seq":3}`), &legacyHB); err != nil || legacyHB.Capabilities != nil {
		t.Fatalf("legacy heartbeat = %+v err=%v", legacyHB, err)
	}
	emptyHB, err := json.Marshal(Heartbeat{Seq: 4})
	if err != nil || strings.Contains(string(emptyHB), "capabilities") {
		t.Fatalf("heartbeat without capabilities = %s err=%v", emptyHB, err)
	}
	caps := json.RawMessage(`{"modelsRefresh":true,"runtimes":[{"id":"claude","models":["sonnet","opus","haiku"],"modelsSource":"catalog","modelsStatus":"ok"}]}`)
	fullHB, err := json.Marshal(Heartbeat{Seq: 5, Capabilities: caps})
	if err != nil {
		t.Fatalf("marshal heartbeat with capabilities: %v", err)
	}
	var hbRT Heartbeat
	if err := json.Unmarshal(fullHB, &hbRT); err != nil {
		t.Fatalf("unmarshal heartbeat with capabilities: %v", err)
	}
	if hbRT.Seq != 5 || !strings.Contains(string(hbRT.Capabilities), `"modelsRefresh":true`) {
		t.Fatalf("heartbeat capabilities roundtrip = %+v", hbRT)
	}

	// Legacy runtime capability entry (only id/version, no model fields) is
	// valid capabilities JSON; new ack carries capabilities, legacy ack omits.
	var legacyHello Hello
	if err := json.Unmarshal([]byte(`{"protocol":1,"capabilities":{"runtimes":[{"id":"codex","version":"1.2.3"}]}}`), &legacyHello); err != nil || legacyHello.Protocol != ProtocolVersion {
		t.Fatalf("legacy hello decode = %+v err=%v", legacyHello, err)
	}
	var legacyAck Ack
	if err := json.Unmarshal([]byte(`{"commandId":"c1","errorCode":"","error":""}`), &legacyAck); err != nil || legacyAck.Capabilities != nil {
		t.Fatalf("legacy ack decode = %+v err=%v", legacyAck, err)
	}
	ackRaw, err := json.Marshal(Ack{CommandID: "c1", Capabilities: caps})
	if err != nil || !strings.Contains(string(ackRaw), `"capabilities"`) {
		t.Fatalf("ack with capabilities = %s err=%v", ackRaw, err)
	}

	// Refresh request: optional runtime is omitted when empty, set otherwise.
	reqRaw, err := json.Marshal(ModelsRefresh{CommandID: "cmd-1"})
	if err != nil || strings.Contains(string(reqRaw), "runtime") {
		t.Fatalf("refresh without runtime = %s err=%v", reqRaw, err)
	}
	var req ModelsRefresh
	if err := json.Unmarshal([]byte(`{"commandId":"cmd-1","runtime":"opencode"}`), &req); err != nil || req.CommandID != "cmd-1" || req.Runtime != "opencode" {
		t.Fatalf("refresh decode = %+v err=%v", req, err)
	}
}

// TestAgentSpecLegacyDecodeAndOmitEmpty verifies an old/minimal wire AgentSpec
// still decodes (absent additive fields stay zero) and a minimal spec emits
// only the required v1 keys — never Hub-local cwd/worktreePath/env fields.
func TestAgentSpecLegacyDecodeAndOmitEmpty(t *testing.T) {
	var legacy AgentSpec
	if err := json.Unmarshal([]byte(`{"agentId":"a1","runtime":"codex","token":"tok"}`), &legacy); err != nil {
		t.Fatalf("unmarshal legacy AgentSpec: %v", err)
	}
	if legacy.AgentID != "a1" || legacy.Runtime != "codex" || legacy.Token != "tok" {
		t.Fatalf("legacy AgentSpec core = %+v", legacy)
	}
	if legacy.Model != "" || legacy.Provider != "" || legacy.SessionID != "" ||
		legacy.PermissionMode != "" || legacy.MCPURL != "" || legacy.TokenEnv != "" ||
		legacy.GitAuthorName != "" || legacy.GitAuthorEmail != "" ||
		legacy.GitCommitterName != "" || legacy.GitCommitterEmail != "" ||
		legacy.Role != "" || legacy.LeaderID != "" || legacy.RoleTemplate != "" ||
		legacy.ProjectID != "" || legacy.MaxNiuma != 0 || legacy.Branch != "" ||
		legacy.SystemPrompt != "" || legacy.Skills != nil || legacy.SkillMode != "" ||
		legacy.Guidance != "" || legacy.TurnTimeoutMs != 0 || legacy.FollowupQueueMax != 0 {
		t.Fatalf("legacy AgentSpec absent fields not zero: %+v", legacy)
	}

	raw, err := json.Marshal(AgentSpec{
		AgentSpec: protocol.AgentSpec{AgentID: "a1", Runtime: "codex"},
		Token:     "tok",
	})
	if err != nil {
		t.Fatalf("marshal minimal AgentSpec: %v", err)
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(raw, &keys); err != nil {
		t.Fatalf("decode minimal AgentSpec JSON: %v", err)
	}
	want := map[string]bool{"agentId": true, "runtime": true, "token": true}
	if len(keys) != len(want) {
		t.Fatalf("minimal AgentSpec JSON keys = %v, want only %v: %s", keys, want, raw)
	}
	for k := range want {
		if _, ok := keys[k]; !ok {
			t.Fatalf("minimal AgentSpec JSON missing %q: %s", k, raw)
		}
	}
}
