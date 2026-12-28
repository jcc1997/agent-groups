package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"testing"

	"agent-groups/internal/domain/rooms"
	"agent-groups/internal/domain/shared"
)

// inboxFake is a pure in-memory inboxStore. It implements only the narrow
// store surface the Inbox rules need, so visibility tests need no SQLite or App.
type inboxFake struct {
	rooms     map[string]shared.Room
	agents    map[string]shared.Agent
	members   map[string][]shared.RoomMember
	followers map[string]map[string]bool
	cursors   map[string]map[string]int64
	msgs      map[string][]shared.Message
	errs      map[string]error
	pageCalls int
}

func newInboxFake() *inboxFake {
	return &inboxFake{
		rooms:     map[string]shared.Room{},
		agents:    map[string]shared.Agent{},
		members:   map[string][]shared.RoomMember{},
		followers: map[string]map[string]bool{},
		cursors:   map[string]map[string]int64{},
		msgs:      map[string][]shared.Message{},
		errs:      map[string]error{},
	}
}

func (f *inboxFake) fail(key string, err error) {
	if err == nil {
		err = errors.New("injected failure")
	}
	f.errs[key] = err
}

func (f *inboxFake) err(key string) error { return f.errs[key] }

func (f *inboxFake) addAgent(id, role string) shared.Agent {
	ag := shared.Agent{ID: id, Role: role, Name: id}
	f.agents[id] = ag
	return ag
}

func (f *inboxFake) addRoom(id, kind string) shared.Room {
	r := shared.Room{ID: id, Kind: kind, Status: shared.RoomOpen, Title: id}
	f.rooms[id] = r
	return r
}

func (f *inboxFake) addMember(roomID, agentID, role string) {
	f.members[roomID] = append(f.members[roomID], shared.RoomMember{
		ID: "mbr_" + roomID + "_" + agentID, RoomID: roomID, AgentID: agentID, Role: role,
	})
}

func (f *inboxFake) follow(rootID, agentID string) {
	if f.followers[rootID] == nil {
		f.followers[rootID] = map[string]bool{}
	}
	f.followers[rootID][agentID] = true
}

func (f *inboxFake) setCursor(agentID, scope string, seq int64) {
	if f.cursors[agentID] == nil {
		f.cursors[agentID] = map[string]int64{}
	}
	f.cursors[agentID][scope] = seq
}

func (f *inboxFake) addMsg(m shared.Message) {
	if m.ID == "" {
		m.ID = fmt.Sprintf("m_%s_%d", m.RoomID, m.Seq)
	}
	if len(m.Mentions) == 0 {
		m.Mentions = json.RawMessage("[]")
	}
	if m.Kind == "" {
		m.Kind = shared.MessageText
	}
	f.msgs[m.RoomID] = append(f.msgs[m.RoomID], m)
}

func (f *inboxFake) sortedRoomMsgs(roomID string) []shared.Message {
	out := append([]shared.Message(nil), f.msgs[roomID]...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	return out
}

func (f *inboxFake) GetRoom(_ context.Context, id string) (shared.Room, bool, error) {
	if err := f.err("room:" + id); err != nil {
		return shared.Room{}, false, err
	}
	r, ok := f.rooms[id]
	return r, ok, nil
}

func (f *inboxFake) GetAgent(_ context.Context, id string) (shared.Agent, bool, error) {
	if err := f.err("agent:" + id); err != nil {
		return shared.Agent{}, false, err
	}
	a, ok := f.agents[id]
	return a, ok, nil
}

func (f *inboxFake) RoomAgentMembers(_ context.Context, roomID string) ([]shared.RoomMember, error) {
	if err := f.err("members:" + roomID); err != nil {
		return nil, err
	}
	return append([]shared.RoomMember(nil), f.members[roomID]...), nil
}

func (f *inboxFake) IsThreadFollower(_ context.Context, rootMessageID, memberID string) (bool, error) {
	if err := f.err("followers:" + rootMessageID); err != nil {
		return false, err
	}
	return f.followers[rootMessageID][memberID], nil
}

func (f *inboxFake) CursorGet(_ context.Context, memberID, scope string) (int64, error) {
	if err := f.err("cursor:" + memberID + ":" + scope); err != nil {
		return 0, err
	}
	return f.cursors[memberID][scope], nil
}

func (f *inboxFake) RoomMessagesAfter(_ context.Context, roomID string, afterSeq int64, limit int) ([]shared.Message, error) {
	f.pageCalls++
	if err := f.err("messages:" + roomID); err != nil {
		return nil, err
	}
	all := f.sortedRoomMsgs(roomID)
	out := make([]shared.Message, 0, min(limit, len(all)))
	for _, m := range all {
		if m.Seq <= afterSeq {
			continue
		}
		if len(out) >= limit {
			break
		}
		out = append(out, m)
	}
	return out, nil
}

func (f *inboxFake) MessagesAfter(_ context.Context, roomID, threadRootID string, afterSeq int64, limit int) ([]shared.Message, error) {
	f.pageCalls++
	if err := f.err("thread:" + roomID + ":" + threadRootID); err != nil {
		return nil, err
	}
	all := f.sortedRoomMsgs(roomID)
	out := make([]shared.Message, 0, min(limit, len(all)))
	for _, m := range all {
		if m.ThreadRootID != threadRootID || m.Seq <= afterSeq {
			continue
		}
		if len(out) >= limit {
			break
		}
		out = append(out, m)
	}
	return out, nil
}

func inboxMentions(ids ...string) json.RawMessage {
	if ids == nil {
		ids = []string{}
	}
	raw, _ := json.Marshal(ids)
	return raw
}

func inboxMsg(roomID string, seq int64, threadRootID, authorID string, boss bool, mentions ...string) shared.Message {
	id := fmt.Sprintf("m_%s_%d", roomID, seq)
	if threadRootID != "" {
		id = fmt.Sprintf("m_%s_%d_%s", roomID, seq, threadRootID)
	}
	return shared.Message{
		ID: id, RoomID: roomID, Seq: seq, ThreadRootID: threadRootID,
		AuthorID: authorID, BossAuthored: boss, Mentions: inboxMentions(mentions...),
		Content: shared.TextContent("msg"), Kind: shared.MessageText,
	}
}

func TestInboxDeliveryMatrix(t *testing.T) {
	ctx := context.Background()
	f := newInboxFake()
	f.addAgent("leader", shared.RoleLeader)
	f.addAgent("niuma_a", shared.RoleNiuma)
	f.addAgent("niuma_b", shared.RoleNiuma)
	f.addAgent("niuma_c", shared.RoleNiuma) // not an office member
	f.addAgent("cos", shared.RoleCoS)
	office := f.addRoom("office", shared.RoomOffice)
	leaderRoom := f.addRoom("leader_room", shared.RoomLeader)
	closedOffice := f.addRoom("closed_office", shared.RoomOffice)
	closedOffice.Status = shared.RoomClosed
	f.addMember(office.ID, "leader", shared.RoleLeader)
	f.addMember(office.ID, "niuma_a", shared.RoleNiuma)
	f.addMember(office.ID, "niuma_b", shared.RoleNiuma)
	f.follow("root_a", "niuma_a")

	cases := []struct {
		name       string
		viewer     Viewer
		msg        shared.Message
		want       DeliveryDecision
		wantErrKey string
	}{
		{
			name:   "non-office site match",
			viewer: Viewer{Agent: shared.Agent{ID: "leader"}, SiteRoomID: leaderRoom.ID, SiteOK: true},
			msg:    inboxMsg(leaderRoom.ID, 1, "", "cos", false),
			want:   DeliveryAllowed,
		},
		{
			name:   "non-office site mismatch",
			viewer: Viewer{Agent: shared.Agent{ID: "leader"}, SiteRoomID: office.ID, SiteOK: true},
			msg:    inboxMsg(leaderRoom.ID, 1, "", "cos", false),
			want:   DeliverySiteMismatch,
		},
		{
			name:   "non-office no site",
			viewer: Viewer{Agent: shared.Agent{ID: "leader"}, SiteRoomID: leaderRoom.ID, SiteOK: false},
			msg:    inboxMsg(leaderRoom.ID, 1, "", "cos", false),
			want:   DeliverySiteMismatch,
		},
		{
			name:   "office niuma main addressed to leader only",
			viewer: Viewer{Agent: shared.Agent{ID: "niuma_a"}, SiteRoomID: office.ID, SiteOK: true},
			msg:    inboxMsg(office.ID, 2, "", "niuma_b", false, "leader"),
			want:   DeliveryOfficeUnaddressed,
		},
		{
			name:   "office niuma main explicitly mentioned",
			viewer: Viewer{Agent: shared.Agent{ID: "niuma_a"}, SiteRoomID: "elsewhere", SiteOK: true},
			msg:    inboxMsg(office.ID, 2, "", "niuma_b", false, "niuma_a"),
			want:   DeliveryAllowed,
		},
		{
			name:   "office leader receives niuma main regardless of site",
			viewer: Viewer{Agent: shared.Agent{ID: "leader"}, SiteRoomID: leaderRoom.ID, SiteOK: true},
			msg:    inboxMsg(office.ID, 3, "", "niuma_a", false),
			want:   DeliveryAllowed,
		},
		{
			name:   "office niuma main without mentions reaches every niuma",
			viewer: Viewer{Agent: shared.Agent{ID: "niuma_b"}, SiteRoomID: "elsewhere", SiteOK: false},
			msg:    inboxMsg(office.ID, 4, "", "leader", false),
			want:   DeliveryAllowed,
		},
		{
			name:   "office niuma main with mentions only addressed",
			viewer: Viewer{Agent: shared.Agent{ID: "niuma_b"}, SiteRoomID: office.ID, SiteOK: true},
			msg:    inboxMsg(office.ID, 4, "", "leader", false, "niuma_a"),
			want:   DeliveryOfficeUnaddressed,
		},
		{
			name:   "office author never receives own message",
			viewer: Viewer{Agent: shared.Agent{ID: "leader"}, SiteRoomID: office.ID, SiteOK: true},
			msg:    inboxMsg(office.ID, 5, "", "leader", false),
			want:   DeliveryOfficeUnaddressed,
		},
		{
			name:   "office non-member is not addressed",
			viewer: Viewer{Agent: shared.Agent{ID: "niuma_c"}, SiteRoomID: office.ID, SiteOK: true},
			msg:    inboxMsg(office.ID, 6, "", "leader", false),
			want:   DeliveryOfficeUnaddressed,
		},
		{
			name:   "office thread reply reaches participating niuma",
			viewer: Viewer{Agent: shared.Agent{ID: "niuma_a"}, SiteRoomID: office.ID, SiteOK: true},
			msg:    inboxMsg(office.ID, 7, "root_a", "leader", false, "niuma_b"),
			want:   DeliveryAllowed,
		},
		{
			name:   "office thread reply hidden from non-participant niuma",
			viewer: Viewer{Agent: shared.Agent{ID: "niuma_b"}, SiteRoomID: office.ID, SiteOK: true},
			msg:    inboxMsg(office.ID, 7, "root_a", "leader", false, "niuma_a"),
			want:   DeliveryOfficeUnaddressed,
		},
		{
			name:   "office thread root visible to follower as context",
			viewer: Viewer{Agent: shared.Agent{ID: "niuma_a"}, SiteRoomID: office.ID, SiteOK: true},
			msg:    inboxMsg(office.ID, 8, "", "leader", false),
			want:   DeliveryAllowed,
		},
		{
			name:   "office niuma thread reply reaches leader",
			viewer: Viewer{Agent: shared.Agent{ID: "leader"}, SiteRoomID: leaderRoom.ID, SiteOK: true},
			msg:    inboxMsg(office.ID, 9, "root_a", "niuma_b", false),
			want:   DeliveryAllowed,
		},
		{
			name:   "boss-authored main mentions leader only",
			viewer: Viewer{Agent: shared.Agent{ID: "leader"}, SiteRoomID: leaderRoom.ID, SiteOK: true},
			msg:    inboxMsg(office.ID, 10, "", "cos", true, "leader"),
			want:   DeliveryAllowed,
		},
		{
			name:   "boss-authored main not defaulted to niuma",
			viewer: Viewer{Agent: shared.Agent{ID: "niuma_a"}, SiteRoomID: office.ID, SiteOK: true},
			msg:    inboxMsg(office.ID, 10, "", "cos", true, "leader"),
			want:   DeliveryOfficeUnaddressed,
		},
		{
			name:   "boss-authored main explicit mention reaches niuma",
			viewer: Viewer{Agent: shared.Agent{ID: "niuma_a"}, SiteRoomID: office.ID, SiteOK: true},
			msg:    inboxMsg(office.ID, 10, "", "cos", true, "niuma_a"),
			want:   DeliveryAllowed,
		},
		{
			name:   "boss-authored thread root reaches leader",
			viewer: Viewer{Agent: shared.Agent{ID: "leader"}, SiteRoomID: "elsewhere", SiteOK: true},
			msg:    inboxMsg(office.ID, 11, "root_a", "cos", true),
			want:   DeliveryAllowed,
		},
		{
			name:   "boss-authored thread reply reaches follower niuma",
			viewer: Viewer{Agent: shared.Agent{ID: "niuma_a"}, SiteRoomID: office.ID, SiteOK: true},
			msg:    inboxMsg(office.ID, 12, "root_a", "cos", true),
			want:   DeliveryAllowed,
		},
		{
			name:   "boss-authored thread reply hidden from non-follower niuma",
			viewer: Viewer{Agent: shared.Agent{ID: "niuma_b"}, SiteRoomID: office.ID, SiteOK: true},
			msg:    inboxMsg(office.ID, 12, "root_a", "cos", true),
			want:   DeliveryOfficeUnaddressed,
		},
		{
			name:   "legacy non-routable office author uses site rule match",
			viewer: Viewer{Agent: shared.Agent{ID: "leader"}, SiteRoomID: office.ID, SiteOK: true},
			msg:    inboxMsg(office.ID, 13, "", "legacy_boss", false),
			want:   DeliveryAllowed,
		},
		{
			name:   "legacy non-routable office author uses site rule mismatch",
			viewer: Viewer{Agent: shared.Agent{ID: "leader"}, SiteRoomID: leaderRoom.ID, SiteOK: true},
			msg:    inboxMsg(office.ID, 13, "", "legacy_boss", false),
			want:   DeliverySiteMismatch,
		},
		{
			name:   "closed office falls back to site rule",
			viewer: Viewer{Agent: shared.Agent{ID: "leader"}, SiteRoomID: closedOffice.ID, SiteOK: true},
			msg:    inboxMsg(closedOffice.ID, 1, "", "niuma_a", false),
			want:   DeliveryAllowed,
		},
	}

	var ib Inbox
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ib.Delivery(ctx, f, tc.viewer, tc.msg)
			if tc.wantErrKey != "" {
				if err == nil {
					t.Fatalf("expected error")
				}
				return
			}
			if err != nil {
				t.Fatalf("Delivery error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("Delivery = %v, want %v", got, tc.want)
			}
		})
	}

	t.Run("store errors propagate", func(t *testing.T) {
		f.fail("room:"+office.ID, errors.New("boom"))
		defer delete(f.errs, "room:"+office.ID)
		if _, err := ib.Delivery(ctx, f, Viewer{Agent: shared.Agent{ID: "leader"}}, inboxMsg(office.ID, 1, "", "leader", false)); err == nil {
			t.Fatalf("expected room error")
		}
		f.fail("members:"+office.ID, errors.New("boom"))
		defer delete(f.errs, "members:"+office.ID)
		f.rooms[office.ID] = shared.Room{ID: office.ID, Kind: shared.RoomOffice, Status: shared.RoomOpen}
		if _, err := ib.Delivery(ctx, f, Viewer{Agent: shared.Agent{ID: "leader"}}, inboxMsg(office.ID, 1, "", "leader", false)); err == nil {
			t.Fatalf("expected member error")
		}
	})

	if _, err := ib.OfficeAddressed(ctx, f, "niuma_a", inboxMsg(office.ID, 20, "", "leader", false)); err != nil {
		t.Fatalf("OfficeAddressed error: %v", err)
	}
	if ok, _ := ib.OfficeAddressed(ctx, f, "niuma_b", inboxMsg(office.ID, 21, "", "leader", false, "niuma_a")); ok {
		t.Fatalf("OfficeAddressed(niuma_b) = true, want false")
	}
}

func TestInboxReadVisibilityMatrix(t *testing.T) {
	ctx := context.Background()
	f := newInboxFake()
	f.addAgent("leader", shared.RoleLeader)
	f.addAgent("niuma_a", shared.RoleNiuma)
	f.addAgent("niuma_b", shared.RoleNiuma)
	f.addAgent("cos", shared.RoleCoS)
	office := f.addRoom("office", shared.RoomOffice)
	leaderRoom := f.addRoom("leader_room", shared.RoomLeader)
	f.addMember(office.ID, "leader", shared.RoleLeader)
	f.addMember(office.ID, "niuma_a", shared.RoleNiuma)
	f.addMember(office.ID, "niuma_b", shared.RoleNiuma)
	f.follow("root_a", "niuma_a")

	var ib Inbox
	leaderV := Viewer{Agent: f.agents["leader"], Room: office}
	niumaAV := Viewer{Agent: f.agents["niuma_a"], Room: office}
	niumaBV := Viewer{Agent: f.agents["niuma_b"], Room: office}
	nonOfficeV := Viewer{Agent: f.agents["niuma_a"], Room: leaderRoom}

	leaderMainNoMentions := inboxMsg(office.ID, 1, "", "leader", false)
	niumaBToA := inboxMsg(office.ID, 2, "", "leader", false, "niuma_a")
	threadReply := inboxMsg(office.ID, 3, "root_a", "leader", false, "niuma_a")
	ownNiumaMsg := inboxMsg(office.ID, 4, "", "niuma_a", false)
	legacyMsg := inboxMsg(office.ID, 5, "", "legacy_boss", false)
	bossAuthored := inboxMsg(office.ID, 6, "", "cos", true, "niuma_a")

	cases := []struct {
		name       string
		viewer     Viewer
		msg        shared.Message
		want       bool
		explicit   bool // use CanReadThread
		ignoring   bool // use CanReadIgnoringSite with viewer.Agent.ID
		wantErrKey string
	}{
		{name: "non-office always readable", viewer: nonOfficeV, msg: inboxMsg(leaderRoom.ID, 1, "", "cos", false), want: true},
		{name: "office leader sees all main", viewer: leaderV, msg: leaderMainNoMentions, want: true},
		{name: "office leader sees unrelated thread", viewer: leaderV, msg: inboxMsg(office.ID, 9, "other", "niuma_a", false), want: true},
		{name: "office niuma sees addressed main", viewer: niumaAV, msg: niumaBToA, want: true},
		{name: "office niuma hidden from unaddressed main", viewer: niumaBV, msg: niumaBToA, want: false},
		{name: "office niuma sees own message", viewer: niumaAV, msg: ownNiumaMsg, want: true},
		{name: "office niuma sees participated thread", viewer: niumaAV, msg: threadReply, want: true},
		{name: "office niuma hidden from unrelated thread", viewer: niumaBV, msg: threadReply, want: false},
		{name: "office niuma hidden from boss-authored unaddressed", viewer: niumaBV, msg: bossAuthored, want: false},
		{name: "explicit thread overrides office niuma denial", viewer: niumaBV, msg: threadReply, explicit: true, want: true},
		{name: "explicit thread keeps non-office visibility", viewer: nonOfficeV, msg: inboxMsg(leaderRoom.ID, 2, "", "cos", false), explicit: true, want: true},
		{name: "ignoring-site own ordinary message hidden", viewer: niumaAV, msg: ownNiumaMsg, ignoring: true, want: false},
		{name: "ignoring-site own boss-authored CoS message visible", viewer: Viewer{Agent: f.agents["cos"]}, msg: inboxMsg(leaderRoom.ID, 3, "", "cos", true), ignoring: true, want: true},
		{name: "ignoring-site own boss-authored non-CoS hidden", viewer: Viewer{Agent: f.agents["leader"]}, msg: inboxMsg(leaderRoom.ID, 4, "", "leader", true), ignoring: true, want: false},
		{name: "ignoring-site office addressed visible", viewer: niumaAV, msg: niumaBToA, ignoring: true, want: true},
		{name: "ignoring-site office unaddressed hidden", viewer: niumaBV, msg: niumaBToA, ignoring: true, want: false},
		{name: "ignoring-site legacy non-routable visible", viewer: niumaAV, msg: legacyMsg, ignoring: true, want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var (
				got bool
				err error
			)
			switch {
			case tc.ignoring:
				got, err = ib.CanReadIgnoringSite(ctx, f, tc.viewer.Agent.ID, tc.msg)
			case tc.explicit:
				got, err = ib.CanReadThread(ctx, f, tc.viewer, tc.msg)
			default:
				got, err = ib.CanRead(ctx, f, tc.viewer, tc.msg)
			}
			if err != nil {
				t.Fatalf("visibility error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("visibility = %v, want %v", got, tc.want)
			}
		})
	}

	t.Run("errors propagate", func(t *testing.T) {
		f.fail("agent:cos", errors.New("agent boom"))
		defer delete(f.errs, "agent:cos")
		if _, err := ib.CanReadIgnoringSite(ctx, f, "cos", inboxMsg(leaderRoom.ID, 1, "", "cos", true)); err == nil {
			t.Fatalf("expected agent error")
		}
		f.fail("members:"+office.ID, errors.New("members boom"))
		defer delete(f.errs, "members:"+office.ID)
		if _, err := ib.CanRead(ctx, f, niumaAV, niumaBToA); err == nil {
			t.Fatalf("expected member error")
		}
		if _, err := ib.CanReadThread(ctx, f, niumaAV, niumaBToA); err == nil {
			t.Fatalf("expected member error from thread visibility")
		}
	})
}

func TestInboxUnreadCursorsAndFloorMatrix(t *testing.T) {
	ctx := context.Background()
	f := newInboxFake()
	f.addAgent("leader", shared.RoleLeader)
	f.addAgent("niuma_a", shared.RoleNiuma)
	f.addAgent("niuma_b", shared.RoleNiuma)
	f.addAgent("cos", shared.RoleCoS)
	office := f.addRoom("office", shared.RoomOffice)
	leaderRoom := f.addRoom("leader_room", shared.RoomLeader)
	f.addMember(office.ID, "leader", shared.RoleLeader)
	f.addMember(office.ID, "niuma_a", shared.RoleNiuma)
	f.addMember(office.ID, "niuma_b", shared.RoleNiuma)
	f.follow("root_a", "niuma_a")

	// leader room timeline for cursor/floor/own tests
	f.addMsg(inboxMsg(leaderRoom.ID, 1, "", "cos", false))
	f.addMsg(inboxMsg(leaderRoom.ID, 2, "", "leader", false)) // own for leader
	f.addMsg(inboxMsg(leaderRoom.ID, 3, "", "cos", false))
	f.addMsg(inboxMsg(leaderRoom.ID, 4, "root_a", "cos", false)) // thread reply
	root := inboxMsg(leaderRoom.ID, 5, "", "cos", false)
	root.ThreadRootID = ""
	f.addMsg(root)
	f.addMsg(inboxMsg(leaderRoom.ID, 6, "root_a", "cos", false))

	leader := f.agents["leader"]

	caseUnread := []struct {
		name   string
		agent  shared.Agent
		room   shared.Room
		setup  func()
		floor  int64
		want   []int64
		wantNm int
	}{
		{
			name:  "initial excludes own messages",
			agent: leader, room: leaderRoom,
			want:   []int64{1, 3, 4, 5, 6},
			wantNm: 5,
		},
		{
			name:  "room cursor marks prefix read",
			agent: leader, room: leaderRoom,
			setup:  func() { f.setCursor("leader", rooms.RoomScope(leaderRoom.ID), 3) },
			want:   []int64{4, 5, 6},
			wantNm: 3,
		},
		{
			name:  "main cursor only covers main timeline",
			agent: leader, room: leaderRoom,
			setup: func() {
				f.setCursor("leader", rooms.RoomScope(leaderRoom.ID), 0)
				f.setCursor("leader", rooms.MainScope(leaderRoom.ID), 4)
			},
			// seq 4 is thread reply keyed root_a, main cursor does not read it
			want:   []int64{4, 5, 6},
			wantNm: 3,
		},
		{
			name:  "thread cursor marks root and replies of that thread",
			agent: leader, room: leaderRoom,
			setup: func() {
				f.setCursor("leader", rooms.MainScope(leaderRoom.ID), 0)
				f.setCursor("leader", rooms.ThreadScope("root_a"), 6)
			},
			want:   []int64{1, 3, 5},
			wantNm: 3,
		},
		{
			name:  "thread root keyed by own id cursor",
			agent: leader, room: leaderRoom,
			setup: func() {
				f.setCursor("leader", rooms.ThreadScope("root_a"), 0)
				f.setCursor("leader", rooms.ThreadScope(root.ID), 5)
			},
			// seq 4/6 reply root_a remain; root seq 5 is read by its own thread cursor
			want:   []int64{1, 3, 4, 6},
			wantNm: 4,
		},
		{
			name:  "resolved floor hides seq at or below floor",
			agent: leader, room: leaderRoom,
			setup:  func() { f.setCursor("leader", rooms.ThreadScope(root.ID), 0) },
			floor:  3,
			want:   []int64{4, 5, 6},
			wantNm: 3,
		},
		{
			name:  "BossAuthored own message is unread for CoS",
			agent: shared.Agent{ID: "cos", Role: shared.RoleCoS}, room: leaderRoom,
			setup: func() {
				f.setCursor("leader", rooms.RoomScope(leaderRoom.ID), 0)
				f.setCursor("leader", rooms.MainScope(leaderRoom.ID), 0)
				f.setCursor("leader", rooms.ThreadScope("root_a"), 0)
				f.setCursor("leader", rooms.ThreadScope(root.ID), 0)
				f.setCursor("cos", rooms.RoomScope(leaderRoom.ID), 0)
			},
			// CoS authored seq 1,3,4,5,6 with BossAuthored=false -> all own excluded;
			// seq 2 is leader-authored and remains unread.
			want:   []int64{2},
			wantNm: 1,
		},
	}

	var ib Inbox
	for _, tc := range caseUnread {
		t.Run(tc.name, func(t *testing.T) {
			if tc.setup != nil {
				tc.setup()
			}
			v := Viewer{Agent: tc.agent, Room: tc.room, Floor: tc.floor}
			got, err := ib.Unread(ctx, f, v)
			if err != nil {
				t.Fatalf("Unread error: %v", err)
			}
			gotSeqs := make([]int64, len(got))
			for i, m := range got {
				gotSeqs[i] = m.Seq
			}
			if !equalSeqs(gotSeqs, tc.want) {
				t.Fatalf("Unread seqs = %v, want %v", gotSeqs, tc.want)
			}
			n, err := ib.UnreadCount(ctx, f, v)
			if err != nil {
				t.Fatalf("UnreadCount error: %v", err)
			}
			if n != tc.wantNm {
				t.Fatalf("UnreadCount = %d, want %d", n, tc.wantNm)
			}
			has, err := ib.HasUnread(ctx, f, v)
			if err != nil {
				t.Fatalf("HasUnread error: %v", err)
			}
			if has != (len(tc.want) > 0) {
				t.Fatalf("HasUnread = %v, want %v", has, len(tc.want) > 0)
			}
		})
	}

	t.Run("office unread applies address visibility", func(t *testing.T) {
		f.addMsg(inboxMsg(office.ID, 1, "", "leader", false))                  // no mentions -> all niuma
		f.addMsg(inboxMsg(office.ID, 2, "", "niuma_b", false, "niuma_a"))      // addressed only to A
		f.addMsg(inboxMsg(office.ID, 3, "", "niuma_b", false, "niuma_b"))      // own for B, unaddressed for A
		f.addMsg(inboxMsg(office.ID, 4, "root_a", "leader", false, "niuma_b")) // participant A only
		msg5 := inboxMsg(office.ID, 5, "", "cos", true, "niuma_a")             // BossAuthored CoS
		f.addMsg(msg5)
		f.addMsg(inboxMsg(office.ID, 6, "", "niuma_a", false)) // own for A / unaddressed B
		aV := Viewer{Agent: f.agents["niuma_a"], Room: f.rooms[office.ID]}
		bV := Viewer{Agent: f.agents["niuma_b"], Room: f.rooms[office.ID]}
		gotA, err := ib.Unread(ctx, f, aV)
		if err != nil {
			t.Fatal(err)
		}
		// A: seq1 (leader no mention), seq2 addressed, seq4 thread follower, seq5 BossAuthored mention; own seq6 excluded
		if seqs := unreadSeqs(gotA); !equalSeqs(seqs, []int64{1, 2, 4, 5}) {
			t.Fatalf("A unread = %v, want [1 2 4 5]", seqs)
		}
		gotB, err := ib.Unread(ctx, f, bV)
		if err != nil {
			t.Fatal(err)
		}
		// B: seq1 leader no mention only; seq2 addressed to A; seq3 own; seq4 not follower; seq5 not mentioned; seq6 from A not addressed
		if seqs := unreadSeqs(gotB); !equalSeqs(seqs, []int64{1}) {
			t.Fatalf("B unread = %v, want [1]", seqs)
		}
		// CoS own BossAuthored message is visible/unread for CoS (author exception).
		f.addMsg(inboxMsg(office.ID, 7, "", "cos", true, "leader"))
		cosV := Viewer{Agent: f.agents["cos"], Room: f.rooms[office.ID]}
		gotCos, err := ib.Unread(ctx, f, cosV)
		if err != nil {
			t.Fatal(err)
		}
		if seqs := unreadSeqs(gotCos); !equalSeqs(seqs, []int64{1, 2, 3, 4, 5, 6, 7}) {
			t.Fatalf("CoS unread = %v, want [1 2 3 4 5 6 7]", seqs)
		}
	})
}

func TestInboxBlockingUnreadScopesFloorAndInflight(t *testing.T) {
	ctx := context.Background()
	f := newInboxFake()
	f.addAgent("leader", shared.RoleLeader)
	f.addAgent("niuma_a", shared.RoleNiuma)
	f.addAgent("niuma_b", shared.RoleNiuma)
	office := f.addRoom("office", shared.RoomOffice)
	f.addMember(office.ID, "leader", shared.RoleLeader)
	f.addMember(office.ID, "niuma_a", shared.RoleNiuma)
	f.addMember(office.ID, "niuma_b", shared.RoleNiuma)
	f.follow("root_a", "niuma_a")

	// leader view: messages 1..7
	f.addMsg(inboxMsg(office.ID, 1, "", "niuma_a", false)) // main
	f.addMsg(inboxMsg(office.ID, 2, "", "leader", false))  // own, ignored
	f.addMsg(inboxMsg(office.ID, 3, "", "niuma_b", false)) // main
	rootA := inboxMsg(office.ID, 4, "", "niuma_a", false)
	rootA.ID = "root_a"
	f.addMsg(rootA)                                              // main + thread root
	f.addMsg(inboxMsg(office.ID, 5, "root_a", "niuma_b", false)) // thread reply
	f.addMsg(inboxMsg(office.ID, 6, "", "cos", false))           // main
	f.addMsg(inboxMsg(office.ID, 7, "root_b", "niuma_b", false)) // other thread

	var ib Inbox
	leaderV := Viewer{Agent: f.agents["leader"], Room: f.rooms[office.ID]}

	t.Run("main scope", func(t *testing.T) {
		res, err := ib.BlockingUnread(ctx, f, leaderV, GateScopes{Main: true})
		if err != nil {
			t.Fatal(err)
		}
		if seqs := unreadSeqs(res.Messages); !equalSeqs(seqs, []int64{1, 3, 4, 6}) {
			t.Fatalf("main blockers = %v, want [1 3 4 6]", seqs)
		}
		if res.MainMaxSeq != 6 {
			t.Fatalf("main max seq = %d, want 6", res.MainMaxSeq)
		}
	})

	t.Run("thread scope", func(t *testing.T) {
		res, err := ib.BlockingUnread(ctx, f, leaderV, GateScopes{Threads: map[string]bool{"root_a": true}})
		if err != nil {
			t.Fatal(err)
		}
		if seqs := unreadSeqs(res.Messages); !equalSeqs(seqs, []int64{4, 5}) {
			t.Fatalf("thread blockers = %v, want [4 5]", seqs)
		}
		if res.ThreadMaxSeq["root_a"] != 5 {
			t.Fatalf("thread max seq = %d, want 5", res.ThreadMaxSeq["root_a"])
		}
		if res.MainMaxSeq != 0 {
			t.Fatalf("main max seq = %d, want 0", res.MainMaxSeq)
		}
	})

	t.Run("mixed scopes dedupe root blocker", func(t *testing.T) {
		res, err := ib.BlockingUnread(ctx, f, leaderV, GateScopes{
			Main:    true,
			Threads: map[string]bool{"root_a": true, "root_b": true},
		})
		if err != nil {
			t.Fatal(err)
		}
		if seqs := unreadSeqs(res.Messages); !equalSeqs(seqs, []int64{1, 3, 4, 5, 6, 7}) {
			t.Fatalf("mixed blockers = %v, want [1 3 4 5 6 7]", seqs)
		}
		if res.MainMaxSeq != 6 || res.ThreadMaxSeq["root_a"] != 5 || res.ThreadMaxSeq["root_b"] != 7 {
			t.Fatalf("max seqs main=%d root_a=%d root_b=%d", res.MainMaxSeq, res.ThreadMaxSeq["root_a"], res.ThreadMaxSeq["root_b"])
		}
	})

	t.Run("floor and cursor fold", func(t *testing.T) {
		res, err := ib.BlockingUnread(ctx, f, Viewer{
			Agent: f.agents["leader"], Room: f.rooms[office.ID], Floor: 4,
		}, GateScopes{Main: true, Threads: map[string]bool{"root_a": true}})
		if err != nil {
			t.Fatal(err)
		}
		if seqs := unreadSeqs(res.Messages); !equalSeqs(seqs, []int64{5, 6}) {
			t.Fatalf("floored blockers = %v, want [5 6]", seqs)
		}
		if res.MainMaxSeq != 6 || res.ThreadMaxSeq["root_a"] != 5 {
			t.Fatalf("floored max seqs main=%d root_a=%d", res.MainMaxSeq, res.ThreadMaxSeq["root_a"])
		}

		f.setCursor("leader", rooms.RoomScope(office.ID), 5)
		defer f.setCursor("leader", rooms.RoomScope(office.ID), 0)
		res, err = ib.BlockingUnread(ctx, f, leaderV, GateScopes{Main: true, Threads: map[string]bool{"root_a": true}})
		if err != nil {
			t.Fatal(err)
		}
		if seqs := unreadSeqs(res.Messages); !equalSeqs(seqs, []int64{6}) {
			t.Fatalf("cursor-floored blockers = %v, want [6]", seqs)
		}
	})

	t.Run("office visibility keeps only addressed blockers", func(t *testing.T) {
		// niuma_b participates in root_a; main messages 3 (authored by self) and 4/6 etc.
		bV := Viewer{Agent: f.agents["niuma_b"], Room: f.rooms[office.ID]}
		res, err := ib.BlockingUnread(ctx, f, bV, GateScopes{Main: true, Threads: map[string]bool{"root_a": true}})
		if err != nil {
			t.Fatal(err)
		}
		// B is not a member of root_a and the leader-authored thread reply only
		// mentions niuma_b; seq 1 and 3 are from niuma_a without mention; seq 2
		// is leader main without mentions (every niuma); seq 4/5/7 are unaddressed
		// or own; seq 6 legacy CoS author is not routable in the office table.
		if seqs := unreadSeqs(res.Messages); !equalSeqs(seqs, []int64{2}) {
			t.Fatalf("niuma_b blockers = %v, want [2]", seqs)
		}
	})

	t.Run("inflight suppresses blockers", func(t *testing.T) {
		v := leaderV
		v.Inflight = true
		res, err := ib.BlockingUnread(ctx, f, v, GateScopes{Main: true})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Messages) != 0 || res.MainMaxSeq != 0 {
			t.Fatalf("inflight result = %+v, want empty", res)
		}
	})

	t.Run("no scopes", func(t *testing.T) {
		res, err := ib.BlockingUnread(ctx, f, leaderV, GateScopes{})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Messages) != 0 || res.ThreadMaxSeq == nil {
			t.Fatalf("empty scope result = %+v", res)
		}
	})

	t.Run("cursor error propagates even when inflight", func(t *testing.T) {
		f.fail("cursor:leader:"+rooms.RoomScope(office.ID), errors.New("cursor boom"))
		defer delete(f.errs, "cursor:leader:"+rooms.RoomScope(office.ID))
		v := leaderV
		v.Inflight = true
		if _, err := ib.BlockingUnread(ctx, f, v, GateScopes{Main: true}); err == nil {
			t.Fatalf("expected cursor error")
		}
	})
}

func TestInboxPaginationBoundaries(t *testing.T) {
	ctx := context.Background()
	f := newInboxFake()
	f.addAgent("leader", shared.RoleLeader)
	room := f.addRoom("room", shared.RoomLeader)

	// 450 visible messages spread over raw pages of 200.
	for seq := int64(1); seq <= 450; seq++ {
		f.addMsg(inboxMsg(room.ID, seq, "", "cos", false))
	}
	v := Viewer{Agent: f.agents["leader"], Room: room}
	var ib Inbox

	got, err := ib.UnreadPage(ctx, f, v, 350)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 350 || got[0].Seq != 1 || got[349].Seq != 350 {
		t.Fatalf("UnreadPage(350) len=%d first=%v last=%v", len(got), firstSeq(got), lastSeq(got))
	}
	if f.pageCalls < 2 {
		t.Fatalf("expected UnreadPage to cross raw 200-message pages, calls=%d", f.pageCalls)
	}
	got, err = ib.UnreadPage(ctx, f, v, 500)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 450 {
		t.Fatalf("UnreadPage(500) len=%d, want 450", len(got))
	}

	// 600 unread messages span the 500-message unread scan pages.
	room2 := f.addRoom("room2", shared.RoomLeader)
	for seq := int64(1); seq <= 600; seq++ {
		f.addMsg(inboxMsg(room2.ID, seq, "", "cos", false))
	}
	v2 := Viewer{Agent: f.agents["leader"], Room: room2}
	all, err := ib.Unread(ctx, f, v2)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 600 || all[0].Seq != 1 || all[599].Seq != 600 {
		t.Fatalf("Unread(600) len=%d first=%v last=%v", len(all), firstSeq(all), lastSeq(all))
	}

	// HasUnread finds a blocker beyond the first 500-message page.
	room3 := f.addRoom("room3", shared.RoomLeader)
	for seq := int64(1); seq <= 500; seq++ {
		f.addMsg(inboxMsg(room3.ID, seq, "", "leader", false)) // own -> not unread
	}
	f.addMsg(inboxMsg(room3.ID, 501, "", "cos", false))
	v3 := Viewer{Agent: f.agents["leader"], Room: room3}
	has, err := ib.HasUnread(ctx, f, v3)
	if err != nil {
		t.Fatal(err)
	}
	if !has {
		t.Fatalf("HasUnread = false, want true beyond first raw page")
	}

	// BlockingUnread scans beyond the first unread page.
	res, err := ib.BlockingUnread(ctx, f, v3, GateScopes{Main: true})
	if err != nil {
		t.Fatal(err)
	}
	if seqs := unreadSeqs(res.Messages); !equalSeqs(seqs, []int64{501}) {
		t.Fatalf("BlockingUnread beyond page = %v, want [501]", seqs)
	}

	// VisibleHistoryAfter filters invisible office messages across raw pages.
	office := f.addRoom("office", shared.RoomOffice)
	f.addAgent("niuma_a", shared.RoleNiuma)
	f.addAgent("niuma_b", shared.RoleNiuma)
	f.addMember(office.ID, "leader", shared.RoleLeader)
	f.addMember(office.ID, "niuma_a", shared.RoleNiuma)
	f.addMember(office.ID, "niuma_b", shared.RoleNiuma)
	for seq := int64(1); seq <= 205; seq++ {
		// Only every 2nd message addressed to niuma_a; others are own/unaddressed.
		if seq%2 == 0 {
			f.addMsg(inboxMsg(office.ID, seq, "", "niuma_b", false, "niuma_a"))
		} else {
			f.addMsg(inboxMsg(office.ID, seq, "", "niuma_b", false))
		}
	}
	histV := Viewer{Agent: f.agents["niuma_a"], Room: office}
	hist, err := ib.VisibleHistoryAfter(ctx, f, histV, 0, 60)
	if err != nil {
		t.Fatal(err)
	}
	if len(hist) != 60 || hist[0].Seq != 2 || hist[len(hist)-1].Seq != 120 {
		t.Fatalf("history len=%d first=%v last=%v", len(hist), firstSeq(hist), lastSeq(hist))
	}

	// ThreadPage spans more than one 200-message reply page.
	threadRoom := f.addRoom("thread_room", shared.RoomOffice)
	root := inboxMsg(threadRoom.ID, 1, "", "leader", false)
	root.ID = "thread_root"
	f.addMsg(root)
	for seq := int64(2); seq <= 206; seq++ {
		f.addMsg(inboxMsg(threadRoom.ID, seq, root.ID, "leader", false))
	}
	threadV := Viewer{Agent: f.agents["niuma_b"], Room: threadRoom}
	// non-participant niuma can explicitly read the thread without following
	page, err := ib.ThreadPage(ctx, f, threadV, root, 0, 250)
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 206 || page[0].ID != root.ID || page[len(page)-1].Seq != 206 {
		t.Fatalf("thread page len=%d first=%v last=%v", len(page), page[0].ID, page[len(page)-1].Seq)
	}
	page, err = ib.ThreadPage(ctx, f, threadV, root, 100, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 5 || page[0].Seq != 101 || page[4].Seq != 105 {
		t.Fatalf("thread page afterSeq len=%d seqs=%v", len(page), unreadSeqs(page))
	}

	// BacklogUnread keeps the historical single-page backlog window (500).
	backlogRoom := f.addRoom("backlog_room", shared.RoomLeader)
	for seq := int64(1); seq <= 600; seq++ {
		f.addMsg(inboxMsg(backlogRoom.ID, seq, "", "cos", false))
	}
	backlogV := Viewer{Agent: f.agents["leader"], Room: backlogRoom}
	backlog, err := ib.BacklogUnread(ctx, f, backlogV)
	if err != nil {
		t.Fatal(err)
	}
	if len(backlog) != 500 {
		t.Fatalf("BacklogUnread len=%d, want single page 500", len(backlog))
	}
}

func TestInboxErrorPropagation(t *testing.T) {
	ctx := context.Background()
	f := newInboxFake()
	f.addAgent("leader", shared.RoleLeader)
	room := f.addRoom("room", shared.RoomLeader)
	f.addMsg(inboxMsg(room.ID, 1, "", "cos", false))
	v := Viewer{Agent: f.agents["leader"], Room: room}
	var ib Inbox

	f.fail("cursor:leader:"+rooms.RoomScope(room.ID), errors.New("cursor boom"))
	if _, err := ib.Unread(ctx, f, v); err == nil {
		t.Fatalf("Unread should propagate cursor error")
	}
	if n, err := ib.UnreadCount(ctx, f, v); err == nil || n != 0 {
		t.Fatalf("UnreadCount = (%d, %v), want (0, error)", n, err)
	}
	if _, err := ib.HasUnread(ctx, f, v); err == nil {
		t.Fatalf("HasUnread should propagate cursor error")
	}
	if _, err := ib.UnreadPage(ctx, f, v, 10); err == nil {
		t.Fatalf("UnreadPage should propagate cursor error")
	}
	if _, err := ib.BlockingUnread(ctx, f, v, GateScopes{Main: true}); err == nil {
		t.Fatalf("BlockingUnread should propagate cursor error")
	}
	if _, err := ib.BacklogUnread(ctx, f, v); err == nil {
		t.Fatalf("BacklogUnread should propagate cursor error")
	}
	delete(f.errs, "cursor:leader:"+rooms.RoomScope(room.ID))

	f.fail("messages:"+room.ID, errors.New("messages boom"))
	if _, err := ib.Unread(ctx, f, v); err == nil {
		t.Fatalf("Unread should propagate message page error")
	}
	if _, err := ib.VisibleHistoryAfter(ctx, f, v, 0, 10); err == nil {
		t.Fatalf("VisibleHistoryAfter should propagate message page error")
	}
	delete(f.errs, "messages:"+room.ID)

	office := f.addRoom("office", shared.RoomOffice)
	f.addAgent("niuma", shared.RoleNiuma)
	f.addMember(office.ID, "niuma", shared.RoleNiuma)
	ov := Viewer{Agent: f.agents["niuma"], Room: office}
	f.addMsg(inboxMsg(office.ID, 1, "", "leader", false))
	f.fail("members:"+office.ID, errors.New("members boom"))
	if _, err := ib.Unread(ctx, f, ov); err == nil {
		t.Fatalf("Unread should propagate member error")
	}
	if _, err := ib.CanRead(ctx, f, ov, inboxMsg(office.ID, 1, "", "leader", false)); err == nil {
		t.Fatalf("CanRead should propagate member error")
	}
	if _, err := ib.CanReadThread(ctx, f, ov, inboxMsg(office.ID, 1, "", "leader", false)); err == nil {
		t.Fatalf("CanReadThread should propagate member error")
	}
}

func TestInboxOfficeFanoutAndRoles(t *testing.T) {
	ctx := context.Background()
	f := newInboxFake()
	f.addAgent("leader", shared.RoleLeader)
	f.addAgent("niuma_a", shared.RoleNiuma)
	f.addAgent("niuma_b", shared.RoleNiuma)
	office := f.addRoom("office", shared.RoomOffice)
	f.addMember(office.ID, "leader", shared.RoleLeader)
	f.addMember(office.ID, "niuma_a", shared.RoleNiuma)
	f.addMember(office.ID, "niuma_b", shared.RoleNiuma)
	f.follow("root_x", "niuma_b")
	var ib Inbox

	roles, err := ib.OfficeRoles(ctx, f, office.ID)
	if err != nil {
		t.Fatal(err)
	}
	if roles.leaderID != "leader" || !roles.niuma["niuma_a"] || !roles.niuma["niuma_b"] {
		t.Fatalf("roles = %+v", roles)
	}

	// Leader main no mentions: all niuma except author.
	got, routed, err := ib.OfficeFanout(ctx, f, office.ID, "leader", inboxMsg(office.ID, 1, "", "leader", false))
	if err != nil || !routed {
		t.Fatalf("OfficeFanout routed=%v err=%v", routed, err)
	}
	if members := sortedStrings(got); !equalStrings(members, []string{"niuma_a", "niuma_b"}) {
		t.Fatalf("fanout = %v, want both niuma", got)
	}
	// Leader main mentions only A.
	got, _, err = ib.OfficeFanout(ctx, f, office.ID, "leader", inboxMsg(office.ID, 2, "", "leader", false, "niuma_a"))
	if err != nil {
		t.Fatal(err)
	}
	if members := sortedStrings(got); !equalStrings(members, []string{"niuma_a"}) {
		t.Fatalf("fanout mentions A = %v", got)
	}
	// Niuma author reaches leader (author excluded).
	got, _, err = ib.OfficeFanout(ctx, f, office.ID, "niuma_a", inboxMsg(office.ID, 3, "", "niuma_a", false))
	if err != nil {
		t.Fatal(err)
	}
	if members := sortedStrings(got); !equalStrings(members, []string{"leader"}) {
		t.Fatalf("niuma fanout = %v, want leader", got)
	}
	// Thread reply reaches leader + follower only.
	got, _, err = ib.OfficeFanout(ctx, f, office.ID, "leader", inboxMsg(office.ID, 4, "root_x", "leader", false))
	if err != nil {
		t.Fatal(err)
	}
	if members := sortedStrings(got); !equalStrings(members, []string{"niuma_b"}) {
		t.Fatalf("thread fanout = %v, want niuma_b", got)
	}
	// Non-routable legacy author does not use office fanout.
	got, routed, err = ib.OfficeFanout(ctx, f, office.ID, "leader", inboxMsg(office.ID, 5, "", "legacy", false))
	if err != nil || routed || len(got) != 0 {
		t.Fatalf("legacy fanout = (%v, %v, %v), want not routed", got, routed, err)
	}
}

func firstSeq(msgs []shared.Message) int64 {
	if len(msgs) == 0 {
		return 0
	}
	return msgs[0].Seq
}

func lastSeq(msgs []shared.Message) int64 {
	if len(msgs) == 0 {
		return 0
	}
	return msgs[len(msgs)-1].Seq
}

func unreadSeqs(msgs []shared.Message) []int64 {
	out := make([]int64, len(msgs))
	for i, m := range msgs {
		out[i] = m.Seq
	}
	return out
}

func equalSeqs(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func sortedStrings(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

var _ inboxStore = (*inboxFake)(nil)
