package app

import (
	"fmt"
	"strconv"
	"testing"
	"time"

	"agent-groups/internal/nodewire"
	"agent-groups/internal/protocol"
)

var nodeTurnViewAckAt = time.Date(2027, 1, 2, 8, 30, 0, 0, time.UTC)

func ntvBool(v bool) *bool { return &v }

func describeNodeTurnView(v NodeTurnView) string {
	active := "nil"
	if v.TurnActive != nil {
		active = strconv.FormatBool(*v.TurnActive)
	}
	ack := "-"
	if !v.LastAckedAt.IsZero() {
		ack = v.LastAckedAt.UTC().Format(time.RFC3339Nano)
	}
	return fmt.Sprintf("boot=%q state=%q active=%s token=%q rev=%d seq=%d applied=%d mode=%q degraded=%t reason=%q ack=%s",
		v.BootID, v.ProcessState, active, v.TurnToken, v.TurnRev, v.TurnSeq,
		v.LastAppliedSeq, v.LastAppliedMode, v.LastAppliedDegraded, v.LastAppliedDegradeReason, ack)
}

// legacyActive is a pre-TurnRev projection: no BootID, no TurnRev, EventSeq 10.
func legacyActive() NodeTurnView {
	return NodeTurnView{
		ProcessState: nodewire.ProcessStateActive,
		TurnActive:   ntvBool(true),
		TurnToken:    "turn-legacy",
		TurnSeq:      10,
		LastAckedAt:  nodeTurnViewAckAt,
	}
}

// versionedActive is a TurnRev projection (boot-1, rev 5, seq 10, applied 4).
func versionedActive() NodeTurnView {
	return NodeTurnView{
		BootID:                   "boot-1",
		ProcessState:             nodewire.ProcessStateActive,
		TurnActive:               ntvBool(true),
		TurnToken:                "turn-1",
		TurnRev:                  5,
		TurnSeq:                  10,
		LastAppliedSeq:           4,
		LastAppliedMode:          "followup",
		LastAppliedDegraded:      true,
		LastAppliedDegradeReason: "agent-idle",
		LastAckedAt:              nodeTurnViewAckAt,
	}
}

func TestNodeTurnViewApplySnapshot(t *testing.T) {
	tests := []struct {
		name    string
		prev    NodeTurnView
		snap    nodewire.AgentSnapshot
		applied bool
		want    NodeTurnView
	}{
		{
			name: "first snapshot from zero",
			prev: NodeTurnView{},
			snap: nodewire.AgentSnapshot{
				BootID: "boot-1", ProcessState: nodewire.ProcessStateActive,
				EventSeq: 3, TurnRev: 2, LastAppliedSeq: 1,
			},
			applied: true,
			want: NodeTurnView{
				BootID: "boot-1", ProcessState: nodewire.ProcessStateActive,
				TurnSeq: 3, TurnRev: 2, LastAppliedSeq: 1,
			},
		},
		{
			name: "old node snapshot without TurnActive is unknown not guessed",
			prev: legacyActive(),
			snap: nodewire.AgentSnapshot{
				ProcessState: nodewire.ProcessStateActive,
			},
			applied: true,
			want: NodeTurnView{
				ProcessState: nodewire.ProcessStateActive,
				TurnSeq:      10, // max(prev.TurnSeq, snap.EventSeq)
			},
		},
		{
			name: "stopped snapshot clears active turn at rev 0",
			prev: legacyActive(),
			snap: nodewire.AgentSnapshot{
				ProcessState: nodewire.ProcessStateStopped,
				TurnActive:   ntvBool(true), TurnToken: "turn-ignored",
			},
			applied: true,
			want: NodeTurnView{
				ProcessState: nodewire.ProcessStateStopped,
				TurnActive:   ntvBool(false),
				TurnSeq:      10,
			},
		},
		{
			name: "sleeping snapshot clears active turn on newer rev",
			prev: versionedActive(),
			snap: nodewire.AgentSnapshot{
				BootID: "boot-1", ProcessState: nodewire.ProcessStateSleeping,
				TurnActive: ntvBool(true), TurnToken: "turn-stale",
				TurnRev: 6, EventSeq: 11, LastAppliedSeq: 4,
			},
			applied: true,
			want: NodeTurnView{
				BootID: "boot-1", ProcessState: nodewire.ProcessStateSleeping,
				TurnActive: ntvBool(false),
				TurnRev:    6, TurnSeq: 11, LastAppliedSeq: 4,
			},
		},
		{
			name:    "stale lower TurnRev discarded wholesale",
			prev:    versionedActive(),
			snap:    nodewire.AgentSnapshot{BootID: "boot-1", ProcessState: nodewire.ProcessStateSleeping, TurnRev: 4, EventSeq: 20, LastAppliedSeq: 9},
			applied: false,
			want:    versionedActive(),
		},
		{
			name:    "stale equal TurnRev older EventSeq discarded wholesale",
			prev:    versionedActive(),
			snap:    nodewire.AgentSnapshot{BootID: "boot-1", ProcessState: nodewire.ProcessStateActive, TurnRev: 5, EventSeq: 9, LastAppliedSeq: 4},
			applied: false,
			want:    versionedActive(),
		},
		{
			name:    "stale equal TurnRev and EventSeq older LastAppliedSeq discarded",
			prev:    versionedActive(),
			snap:    nodewire.AgentSnapshot{BootID: "boot-1", ProcessState: nodewire.ProcessStateActive, TurnRev: 5, EventSeq: 10, LastAppliedSeq: 3, LastAppliedMode: "steer"},
			applied: false,
			want:    versionedActive(),
		},
		{
			name:    "versioned projection rejects rev-less snapshot",
			prev:    versionedActive(),
			snap:    nodewire.AgentSnapshot{BootID: "boot-1", ProcessState: nodewire.ProcessStateActive, EventSeq: 99, LastAppliedSeq: 9},
			applied: false,
			want:    versionedActive(),
		},
		{
			name:    "legacy older positive EventSeq discarded",
			prev:    legacyActive(),
			snap:    nodewire.AgentSnapshot{ProcessState: nodewire.ProcessStateSleeping, EventSeq: 9, TurnActive: ntvBool(false)},
			applied: false,
			want:    legacyActive(),
		},
		{
			name: "legacy seq 0 accepted and keeps max TurnSeq",
			prev: legacyActive(),
			snap: nodewire.AgentSnapshot{
				ProcessState: nodewire.ProcessStateSleeping, EventSeq: 0, TurnActive: ntvBool(false),
			},
			applied: true,
			want: NodeTurnView{
				ProcessState: nodewire.ProcessStateSleeping,
				TurnActive:   ntvBool(false),
				TurnSeq:      10,
			},
		},
		{
			name: "legacy zero prev seq accepts positive seq",
			prev: NodeTurnView{ProcessState: nodewire.ProcessStateActive},
			snap: nodewire.AgentSnapshot{
				ProcessState: nodewire.ProcessStateActive, EventSeq: 3, TurnActive: ntvBool(true), TurnToken: "turn-a",
			},
			applied: true,
			want: NodeTurnView{
				ProcessState: nodewire.ProcessStateActive,
				TurnActive:   ntvBool(true),
				TurnToken:    "turn-a",
				TurnSeq:      3,
			},
		},
		{
			name: "newer TurnRev accepted with lower EventSeq and keeps max TurnSeq",
			prev: versionedActive(),
			snap: nodewire.AgentSnapshot{
				BootID: "boot-1", ProcessState: nodewire.ProcessStateActive,
				TurnActive: ntvBool(true), TurnToken: "", // inherit prev token
				TurnRev: 6, EventSeq: 1, LastAppliedSeq: 4,
			},
			applied: true,
			want: NodeTurnView{
				BootID: "boot-1", ProcessState: nodewire.ProcessStateActive,
				TurnActive: ntvBool(true), TurnToken: "turn-1",
				TurnRev: 6, TurnSeq: 10, LastAppliedSeq: 4,
			},
		},
		{
			name: "active false snapshot clears token even when snapshot echoes one",
			prev: versionedActive(),
			snap: nodewire.AgentSnapshot{
				BootID: "boot-1", ProcessState: nodewire.ProcessStateActive,
				TurnActive: ntvBool(false), TurnToken: "turn-echo",
				TurnRev: 5, EventSeq: 10, LastAppliedSeq: 4,
			},
			applied: true,
			want: NodeTurnView{
				BootID: "boot-1", ProcessState: nodewire.ProcessStateActive,
				TurnActive: ntvBool(false),
				TurnRev:    5, TurnSeq: 10, LastAppliedSeq: 4,
			},
		},
		{
			name: "active true snapshot replaces token",
			prev: versionedActive(),
			snap: nodewire.AgentSnapshot{
				BootID: "boot-1", ProcessState: nodewire.ProcessStateActive,
				TurnActive: ntvBool(true), TurnToken: "turn-2",
				TurnRev: 6, EventSeq: 12, LastAppliedSeq: 5,
			},
			applied: true,
			want: NodeTurnView{
				BootID: "boot-1", ProcessState: nodewire.ProcessStateActive,
				TurnActive: ntvBool(true), TurnToken: "turn-2",
				TurnRev: 6, TurnSeq: 12, LastAppliedSeq: 5,
			},
		},
		{
			name: "snapshot writes applied fields and drops ack freshness",
			prev: NodeTurnView{BootID: "boot-1", LastAckedAt: nodeTurnViewAckAt},
			snap: nodewire.AgentSnapshot{
				BootID: "boot-1", ProcessState: nodewire.ProcessStateActive,
				LastAppliedSeq: 7, LastAppliedMode: "followup",
				LastAppliedDegraded: true, LastAppliedDegradeReason: "agent-idle",
				TurnRev: 3, EventSeq: 7,
			},
			applied: true,
			want: NodeTurnView{
				BootID: "boot-1", ProcessState: nodewire.ProcessStateActive,
				LastAppliedSeq: 7, LastAppliedMode: "followup",
				LastAppliedDegraded: true, LastAppliedDegradeReason: "agent-idle",
				TurnRev: 3, TurnSeq: 7,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := tt.prev
			got := v.ApplySnapshot(tt.snap)
			if got != tt.applied {
				t.Fatalf("ApplySnapshot applied = %v, want %v (view=%s)", got, tt.applied, describeNodeTurnView(v))
			}
			if d, w := describeNodeTurnView(v), describeNodeTurnView(tt.want); d != w {
				t.Fatalf("view after snapshot:\n got %s\nwant %s", d, w)
			}
		})
	}
}

func TestNodeTurnViewBootReset(t *testing.T) {
	t.Run("snapshot boot change resets ordering and old state", func(t *testing.T) {
		v := versionedActive()
		applied := v.ApplySnapshot(nodewire.AgentSnapshot{
			BootID: "boot-2", ProcessState: nodewire.ProcessStateActive,
			TurnActive: ntvBool(true), TurnToken: "turn-new",
			TurnRev: 1, EventSeq: 1, LastAppliedSeq: 1,
		})
		if !applied {
			t.Fatalf("new-boot low-seq snapshot was rejected")
		}
		want := NodeTurnView{
			BootID: "boot-2", ProcessState: nodewire.ProcessStateActive,
			TurnActive: ntvBool(true), TurnToken: "turn-new",
			TurnRev: 1, TurnSeq: 1, LastAppliedSeq: 1,
		}
		if d, w := describeNodeTurnView(v), describeNodeTurnView(want); d != w {
			t.Fatalf("view after boot change:\n got %s\nwant %s", d, w)
		}
	})

	t.Run("event legacy upgrade resets prior EventSeq ordering", func(t *testing.T) {
		v := legacyActive() // BootID "", TurnSeq 10
		applied := v.ApplyEvent(nodewire.AgentEvent{
			Type: protocol.EventTurnStarted, TurnToken: "turn-boot",
			BootID: "boot-1", TurnRev: 1, EventSeq: 1,
		})
		if !applied {
			t.Fatalf("new-boot event was rejected")
		}
		want := NodeTurnView{
			BootID: "boot-1", TurnActive: ntvBool(true), TurnToken: "turn-boot",
			TurnRev: 1, TurnSeq: 1,
		}
		if d, w := describeNodeTurnView(v), describeNodeTurnView(want); d != w {
			t.Fatalf("view after boot upgrade event:\n got %s\nwant %s", d, w)
		}
	})

	t.Run("snapshot boot downgrade to legacy resets prior state", func(t *testing.T) {
		v := versionedActive()
		applied := v.ApplySnapshot(nodewire.AgentSnapshot{
			BootID: "", ProcessState: nodewire.ProcessStateSleeping,
			TurnActive: ntvBool(false),
		})
		if !applied {
			t.Fatalf("boot->legacy snapshot was rejected")
		}
		want := NodeTurnView{
			ProcessState: nodewire.ProcessStateSleeping,
			TurnActive:   ntvBool(false),
		}
		if d, w := describeNodeTurnView(v), describeNodeTurnView(want); d != w {
			t.Fatalf("view after boot downgrade:\n got %s\nwant %s", d, w)
		}
	})

	t.Run("event boot downgrade resets process state too", func(t *testing.T) {
		v := versionedActive()
		applied := v.ApplyEvent(nodewire.AgentEvent{
			Type: protocol.EventTurnStarted, TurnToken: "turn-legacy", BootID: "",
		})
		if !applied {
			t.Fatalf("boot->legacy event was rejected")
		}
		want := NodeTurnView{
			TurnActive: ntvBool(true), TurnToken: "turn-legacy",
		}
		if d, w := describeNodeTurnView(v), describeNodeTurnView(want); d != w {
			t.Fatalf("view after boot downgrade event:\n got %s\nwant %s", d, w)
		}
	})

	t.Run("ack boot change resets and accepts lower applied seq", func(t *testing.T) {
		v := versionedActive() // applied 4, lastAcked at nodeTurnViewAckAt
		at := nodeTurnViewAckAt.Add(time.Minute)
		if !v.ApplyAck(nodewire.Ack{
			BootID: "boot-2", Seq: 1, AppliedMode: "steer",
			ProcessState: nodewire.ProcessStateActive,
			TurnActive:   ntvBool(true), TurnToken: "turn-2",
			TurnRev: 1, EventSeq: 1,
		}, nodewire.TypeAgentDeliver, at) {
			t.Fatalf("new-boot ack was ignored")
		}
		want := NodeTurnView{
			BootID: "boot-2", ProcessState: nodewire.ProcessStateActive,
			TurnActive: ntvBool(true), TurnToken: "turn-2",
			TurnRev: 1, TurnSeq: 1, LastAppliedSeq: 1, LastAppliedMode: "steer",
			LastAckedAt: at,
		}
		if d, w := describeNodeTurnView(v), describeNodeTurnView(want); d != w {
			t.Fatalf("view after boot change ack:\n got %s\nwant %s", d, w)
		}
	})

	t.Run("same boot keeps ordering", func(t *testing.T) {
		v := versionedActive()
		if v.ApplyEvent(nodewire.AgentEvent{
			Type: protocol.EventTurnFinished, BootID: "boot-1", TurnRev: 4, EventSeq: 20,
		}) {
			t.Fatalf("same-boot older TurnRev event was accepted")
		}
		if d, w := describeNodeTurnView(v), describeNodeTurnView(versionedActive()); d != w {
			t.Fatalf("same-boot stale event changed view:\n got %s\nwant %s", d, w)
		}
	})
}

func TestNodeTurnViewApplyEvent(t *testing.T) {
	tests := []struct {
		name    string
		prev    NodeTurnView
		ev      nodewire.AgentEvent
		applied bool
		want    NodeTurnView
	}{
		{
			name:    "legacy turn.started becomes active with token",
			prev:    NodeTurnView{},
			ev:      nodewire.AgentEvent{Type: protocol.EventTurnStarted, TurnToken: "turn-a"},
			applied: true,
			want:    NodeTurnView{TurnActive: ntvBool(true), TurnToken: "turn-a"},
		},
		{
			name:    "legacy turn.finished becomes inactive and clears token",
			prev:    legacyActive(),
			ev:      nodewire.AgentEvent{Type: protocol.EventTurnFinished, TurnToken: "turn-legacy"},
			applied: true,
			want: NodeTurnView{
				ProcessState: nodewire.ProcessStateActive,
				TurnActive:   ntvBool(false),
				TurnSeq:      10,
				LastAckedAt:  nodeTurnViewAckAt,
			},
		},
		{
			name: "versioned turn.started accepted and advances rev/seq",
			prev: versionedActive(),
			ev: nodewire.AgentEvent{
				Type: protocol.EventTurnStarted, TurnToken: "turn-2",
				BootID: "boot-1", TurnRev: 6, EventSeq: 12,
			},
			applied: true,
			want: NodeTurnView{
				BootID: "boot-1", ProcessState: nodewire.ProcessStateActive,
				TurnActive: ntvBool(true), TurnToken: "turn-2",
				TurnRev: 6, TurnSeq: 12, LastAppliedSeq: 4,
				LastAppliedMode: "followup", LastAppliedDegraded: true,
				LastAppliedDegradeReason: "agent-idle", LastAckedAt: nodeTurnViewAckAt,
			},
		},
		{
			name: "versioned older TurnRev rejected",
			prev: versionedActive(),
			ev: nodewire.AgentEvent{
				Type: protocol.EventTurnFinished, BootID: "boot-1", TurnRev: 4, EventSeq: 99,
			},
			applied: false,
			want:    versionedActive(),
		},
		{
			name: "versioned equal TurnRev accepted (existing applyTurnActive rule)",
			prev: versionedActive(),
			ev: nodewire.AgentEvent{
				Type: protocol.EventTurnFinished, BootID: "boot-1", TurnRev: 5, EventSeq: 9,
			},
			applied: true,
			want: NodeTurnView{
				BootID: "boot-1", ProcessState: nodewire.ProcessStateActive,
				TurnActive: ntvBool(false),
				TurnRev:    5, TurnSeq: 10, LastAppliedSeq: 4,
				LastAppliedMode: "followup", LastAppliedDegraded: true,
				LastAppliedDegradeReason: "agent-idle", LastAckedAt: nodeTurnViewAckAt,
			},
		},
		{
			name:    "versioned projection rejects unversioned seq-less event",
			prev:    versionedActive(),
			ev:      nodewire.AgentEvent{Type: protocol.EventTurnFinished, BootID: "boot-1"},
			applied: false,
			want:    versionedActive(),
		},
		{
			name: "versioned projection accepts unversioned newer EventSeq",
			prev: versionedActive(),
			ev: nodewire.AgentEvent{
				Type: protocol.EventTurnFinished, BootID: "boot-1", EventSeq: 11,
			},
			applied: true,
			want: NodeTurnView{
				BootID: "boot-1", ProcessState: nodewire.ProcessStateActive,
				TurnActive: ntvBool(false),
				TurnRev:    5, TurnSeq: 11, LastAppliedSeq: 4,
				LastAppliedMode: "followup", LastAppliedDegraded: true,
				LastAppliedDegradeReason: "agent-idle", LastAckedAt: nodeTurnViewAckAt,
			},
		},
		{
			name:    "legacy older positive EventSeq rejected",
			prev:    legacyActive(),
			ev:      nodewire.AgentEvent{Type: protocol.EventTurnFinished, EventSeq: 9},
			applied: false,
			want:    legacyActive(),
		},
		{
			name:    "legacy seq 0 event accepted and keeps TurnSeq",
			prev:    legacyActive(),
			ev:      nodewire.AgentEvent{Type: protocol.EventTurnFinished},
			applied: true,
			want: NodeTurnView{
				ProcessState: nodewire.ProcessStateActive,
				TurnActive:   ntvBool(false),
				TurnSeq:      10,
				LastAckedAt:  nodeTurnViewAckAt,
			},
		},
		{
			name: "token-only update refreshes token while active",
			prev: versionedActive(),
			ev: nodewire.AgentEvent{
				Type: protocol.EventStatus, TurnToken: "turn-1b",
				BootID: "boot-1", TurnRev: 6, EventSeq: 11,
			},
			applied: true,
			want: NodeTurnView{
				BootID: "boot-1", ProcessState: nodewire.ProcessStateActive,
				TurnActive: ntvBool(true), TurnToken: "turn-1b",
				TurnRev: 6, TurnSeq: 11, LastAppliedSeq: 4,
				LastAppliedMode: "followup", LastAppliedDegraded: true,
				LastAppliedDegradeReason: "agent-idle", LastAckedAt: nodeTurnViewAckAt,
			},
		},
		{
			name: "token ignored when turn known inactive",
			prev: func() NodeTurnView {
				v := versionedActive()
				v.TurnActive = ntvBool(false)
				v.TurnToken = ""
				return v
			}(),
			ev: nodewire.AgentEvent{
				Type: protocol.EventStatus, TurnToken: "turn-stray",
				BootID: "boot-1", TurnRev: 6, EventSeq: 11,
			},
			applied: true,
			want: NodeTurnView{
				BootID: "boot-1", ProcessState: nodewire.ProcessStateActive,
				TurnActive: ntvBool(false), TurnToken: "",
				TurnRev: 6, TurnSeq: 11, LastAppliedSeq: 4,
				LastAppliedMode: "followup", LastAppliedDegraded: true,
				LastAppliedDegradeReason: "agent-idle", LastAckedAt: nodeTurnViewAckAt,
			},
		},
		{
			name:    "status event without turn evidence ignored",
			prev:    versionedActive(),
			ev:      nodewire.AgentEvent{Type: protocol.EventStatus, SessionID: "sess-1"},
			applied: false,
			want:    versionedActive(),
		},
		{
			name:    "event with boot evidence only resets to new boot",
			prev:    versionedActive(),
			ev:      nodewire.AgentEvent{Type: protocol.EventStatus, BootID: "boot-2"},
			applied: true,
			want:    NodeTurnView{BootID: "boot-2"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := tt.prev
			got := v.ApplyEvent(tt.ev)
			if got != tt.applied {
				t.Fatalf("ApplyEvent applied = %v, want %v (view=%s)", got, tt.applied, describeNodeTurnView(v))
			}
			if d, w := describeNodeTurnView(v), describeNodeTurnView(tt.want); d != w {
				t.Fatalf("view after event:\n got %s\nwant %s", d, w)
			}
		})
	}
}

func TestNodeTurnViewApplyAck(t *testing.T) {
	at := nodeTurnViewAckAt.Add(time.Minute)
	tests := []struct {
		name      string
		prev      NodeTurnView
		ack       nodewire.Ack
		frameType string
		at        time.Time
		applied   bool
		want      NodeTurnView
	}{
		{
			name: "ack advances applied fields and freshness",
			prev: versionedActive(),
			ack: nodewire.Ack{
				BootID: "boot-1", Seq: 5, AppliedMode: "steer", Degraded: ntvBool(false),
				ProcessState: nodewire.ProcessStateActive,
				TurnActive:   ntvBool(true), TurnToken: "turn-1",
				TurnRev: 5, EventSeq: 10,
			},
			frameType: nodewire.TypeAgentDeliver,
			at:        at,
			applied:   true,
			want: NodeTurnView{
				BootID: "boot-1", ProcessState: nodewire.ProcessStateActive,
				TurnActive: ntvBool(true), TurnToken: "turn-1",
				TurnRev: 5, TurnSeq: 10, LastAppliedSeq: 5,
				LastAppliedMode: "steer", LastAppliedDegraded: false,
				LastAppliedDegradeReason: "", LastAckedAt: at,
			},
		},
		{
			name: "ack with lower seq keeps applied fields but records freshness",
			prev: versionedActive(),
			ack: nodewire.Ack{
				BootID: "boot-1", Seq: 3, AppliedMode: "steer", Degraded: ntvBool(false),
				ProcessState: nodewire.ProcessStateActive,
				TurnActive:   ntvBool(true), TurnToken: "turn-1",
				TurnRev: 5, EventSeq: 10,
			},
			frameType: nodewire.TypeAgentDeliver,
			at:        at,
			applied:   true,
			want: NodeTurnView{
				BootID: "boot-1", ProcessState: nodewire.ProcessStateActive,
				TurnActive: ntvBool(true), TurnToken: "turn-1",
				TurnRev: 5, TurnSeq: 10, LastAppliedSeq: 4,
				LastAppliedMode: "followup", LastAppliedDegraded: true,
				LastAppliedDegradeReason: "agent-idle", LastAckedAt: at,
			},
		},
		{
			name:      "legacy start ack defaults processState to active",
			prev:      NodeTurnView{},
			ack:       nodewire.Ack{Seq: 1},
			frameType: nodewire.TypeAgentStart,
			at:        at,
			applied:   true,
			want: NodeTurnView{
				ProcessState:   nodewire.ProcessStateActive,
				LastAppliedSeq: 1, LastAckedAt: at,
			},
		},
		{
			name:      "legacy deliver ack defaults processState to active",
			prev:      NodeTurnView{},
			ack:       nodewire.Ack{},
			frameType: nodewire.TypeAgentDeliver,
			at:        at,
			applied:   true,
			want: NodeTurnView{
				ProcessState: nodewire.ProcessStateActive,
				LastAckedAt:  at,
			},
		},
		{
			name: "legacy stop ack defaults processState to stopped",
			prev: versionedActive(),
			ack: nodewire.Ack{
				BootID: "boot-1", TurnRev: 6, EventSeq: 11, TurnActive: ntvBool(false),
			},
			frameType: nodewire.TypeAgentStop,
			at:        at,
			applied:   true,
			want: NodeTurnView{
				BootID: "boot-1", ProcessState: nodewire.ProcessStateStopped,
				TurnActive: ntvBool(false),
				TurnRev:    6, TurnSeq: 11, LastAppliedSeq: 4,
				LastAppliedMode: "followup", LastAppliedDegraded: true,
				LastAppliedDegradeReason: "agent-idle", LastAckedAt: at,
			},
		},
		{
			name: "cancel ack without ProcessState leaves processState unchanged",
			prev: versionedActive(),
			ack: nodewire.Ack{
				BootID: "boot-1", TurnRev: 5, EventSeq: 10,
				TurnActive: ntvBool(true), TurnToken: "turn-1",
			},
			frameType: nodewire.TypeAgentCancel,
			at:        at,
			applied:   true,
			want: NodeTurnView{
				BootID: "boot-1", ProcessState: nodewire.ProcessStateActive,
				TurnActive: ntvBool(true), TurnToken: "turn-1",
				TurnRev: 5, TurnSeq: 10, LastAppliedSeq: 4,
				LastAppliedMode: "followup", LastAppliedDegraded: true,
				LastAppliedDegradeReason: "agent-idle", LastAckedAt: at,
			},
		},
		{
			name: "explicit ack ProcessState wins over frame default",
			prev: NodeTurnView{BootID: "boot-1"},
			ack: nodewire.Ack{
				BootID: "boot-1", ProcessState: nodewire.ProcessStateSleeping,
			},
			frameType: nodewire.TypeAgentDeliver,
			at:        at,
			applied:   true,
			want: NodeTurnView{
				BootID: "boot-1", ProcessState: nodewire.ProcessStateSleeping,
				LastAckedAt: at,
			},
		},
		{
			name:      "error ack ignored",
			prev:      versionedActive(),
			ack:       nodewire.Ack{BootID: "boot-2", Seq: 99, ProcessState: nodewire.ProcessStateStopped, ErrorCode: "BOOM"},
			frameType: nodewire.TypeAgentStop,
			at:        at,
			applied:   false,
			want:      versionedActive(),
		},
		{
			name:      "error text ack ignored",
			prev:      versionedActive(),
			ack:       nodewire.Ack{BootID: "boot-2", Seq: 99, Error: "failed"},
			frameType: nodewire.TypeAgentDeliver,
			at:        at,
			applied:   false,
			want:      versionedActive(),
		},
		{
			name: "stale turn part rejected while ack state still applied",
			prev: versionedActive(),
			ack: nodewire.Ack{
				BootID: "boot-1", Seq: 6, AppliedMode: "followup",
				ProcessState: nodewire.ProcessStateActive,
				TurnActive:   ntvBool(false), TurnRev: 4, EventSeq: 99,
			},
			frameType: nodewire.TypeAgentDeliver,
			at:        at,
			applied:   true,
			want: NodeTurnView{
				BootID: "boot-1", ProcessState: nodewire.ProcessStateActive,
				TurnActive: ntvBool(true), TurnToken: "turn-1",
				TurnRev: 5, TurnSeq: 10, LastAppliedSeq: 6,
				LastAppliedMode: "followup", LastAppliedDegraded: true,
				LastAckedAt: at,
			},
		},
		{
			name: "legacy ack turn.started accepted with seq 0 and inherits token",
			prev: legacyActive(),
			ack: nodewire.Ack{
				TurnActive: ntvBool(true), TurnToken: "",
			},
			frameType: nodewire.TypeAgentDeliver,
			at:        at,
			applied:   true,
			want: NodeTurnView{
				ProcessState: nodewire.ProcessStateActive,
				TurnActive:   ntvBool(true), TurnToken: "turn-legacy",
				TurnSeq: 10, LastAckedAt: at,
			},
		},
		{
			name: "ack inactive clears token",
			prev: versionedActive(),
			ack: nodewire.Ack{
				BootID: "boot-1", TurnRev: 6, EventSeq: 11,
				TurnActive: ntvBool(false), TurnToken: "turn-echo",
				ProcessState: nodewire.ProcessStateActive,
			},
			frameType: nodewire.TypeAgentDeliver,
			at:        at,
			applied:   true,
			want: NodeTurnView{
				BootID: "boot-1", ProcessState: nodewire.ProcessStateActive,
				TurnActive: ntvBool(false),
				TurnRev:    6, TurnSeq: 11, LastAppliedSeq: 4,
				LastAppliedMode: "followup", LastAppliedDegraded: true,
				LastAppliedDegradeReason: "agent-idle", LastAckedAt: at,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := tt.prev
			got := v.ApplyAck(tt.ack, tt.frameType, tt.at)
			if got != tt.applied {
				t.Fatalf("ApplyAck applied = %v, want %v (view=%s)", got, tt.applied, describeNodeTurnView(v))
			}
			if d, w := describeNodeTurnView(v), describeNodeTurnView(tt.want); d != w {
				t.Fatalf("view after ack:\n got %s\nwant %s", d, w)
			}
		})
	}
}

func TestNodeTurnViewQuery(t *testing.T) {
	tests := []struct {
		name string
		view NodeTurnView
		want NodeTurnQuery
	}{
		{
			name: "zero view is unknown and not busy",
			view: NodeTurnView{},
			want: NodeTurnQuery{},
		},
		{
			name: "nil TurnActive never surfaces a stale token",
			view: NodeTurnView{ProcessState: " active ", TurnToken: "turn-stale"},
			want: NodeTurnQuery{ProcessState: "active"},
		},
		{
			name: "active turn exposes trimmed token and freshness",
			view: NodeTurnView{
				ProcessState: nodewire.ProcessStateActive,
				TurnActive:   ntvBool(true),
				TurnToken:    " turn-1 ",
				LastAckedAt:  nodeTurnViewAckAt,
			},
			want: NodeTurnQuery{
				Known: true, Active: true, Token: "turn-1",
				ProcessState: nodewire.ProcessStateActive,
				FreshAt:      nodeTurnViewAckAt,
			},
		},
		{
			name: "known inactive hides token",
			view: NodeTurnView{
				ProcessState: nodewire.ProcessStateSleeping,
				TurnActive:   ntvBool(false),
				TurnToken:    "turn-stale",
			},
			want: NodeTurnQuery{
				Known: true, Active: false,
				ProcessState: nodewire.ProcessStateSleeping,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.view.Query()
			if got != tt.want {
				t.Fatalf("Query() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// TestNodeTurnViewSequence walks one agent through the legacy -> booted ->
// ack/stale-snapshot ordering the Hub broker applies today, asserting the
// single Query answer at each step.
func TestNodeTurnViewSequence(t *testing.T) {
	var v NodeTurnView
	if !v.ApplySnapshot(nodewire.AgentSnapshot{
		ProcessState: nodewire.ProcessStateActive,
		TurnActive:   ntvBool(true), TurnToken: "legacy-t1", EventSeq: 10,
	}) {
		t.Fatalf("legacy active snapshot rejected")
	}
	if q := v.Query(); !q.Known || !q.Active || q.Token != "legacy-t1" {
		t.Fatalf("after legacy active query = %+v", q)
	}

	// Legacy sleep at EventSeq 0 converges to inactive.
	if !v.ApplySnapshot(nodewire.AgentSnapshot{
		ProcessState: nodewire.ProcessStateSleeping,
		TurnActive:   ntvBool(false), EventSeq: 0,
	}) {
		t.Fatalf("legacy sleep snapshot rejected")
	}
	if q := v.Query(); !q.Known || q.Active {
		t.Fatalf("after legacy sleep query = %+v", q)
	}

	// Upgrade to a booted node with low EventSeq/TurnRev 1.
	if !v.ApplySnapshot(nodewire.AgentSnapshot{
		BootID: "boot-up", ProcessState: nodewire.ProcessStateActive,
		TurnActive: ntvBool(false), EventSeq: 1, TurnRev: 1,
	}) {
		t.Fatalf("boot upgrade snapshot rejected")
	}
	// turn.started event at rev 2 / seq 2.
	if !v.ApplyEvent(nodewire.AgentEvent{
		Type: protocol.EventTurnStarted, BootID: "boot-up",
		TurnToken: "turn-2", TurnRev: 2, EventSeq: 2,
	}) {
		t.Fatalf("turn.started event rejected")
	}
	// Ack echoes turn rev 2, encodes applied seq 5, EventSeq 3.
	if !v.ApplyAck(nodewire.Ack{
		BootID: "boot-up", Seq: 5, AppliedMode: "followup",
		ProcessState: nodewire.ProcessStateActive,
		TurnActive:   ntvBool(true), TurnToken: "turn-2",
		TurnRev: 2, EventSeq: 3,
	}, nodewire.TypeAgentDeliver, nodeTurnViewAckAt) {
		t.Fatalf("deliver ack ignored")
	}
	q := v.Query()
	if !q.Known || !q.Active || q.Token != "turn-2" ||
		q.ProcessState != nodewire.ProcessStateActive || !q.FreshAt.Equal(nodeTurnViewAckAt) {
		t.Fatalf("after ack query = %+v", q)
	}
	// Delayed snapshot at equal TurnRev but older EventSeq than the ack is stale.
	if v.ApplySnapshot(nodewire.AgentSnapshot{
		BootID: "boot-up", ProcessState: nodewire.ProcessStateSleeping,
		TurnActive: ntvBool(false), EventSeq: 2, TurnRev: 2, LastAppliedSeq: 5,
	}) {
		t.Fatalf("stale equal-rev snapshot accepted")
	}
	q = v.Query()
	if !q.Known || !q.Active || q.Token != "turn-2" || !q.FreshAt.Equal(nodeTurnViewAckAt) {
		t.Fatalf("after stale snapshot query = %+v", q)
	}
	if v.LastAppliedSeq != 5 || v.TurnSeq != 3 || v.TurnRev != 2 || v.BootID != "boot-up" {
		t.Fatalf("after stale snapshot view = %s", describeNodeTurnView(v))
	}
}
